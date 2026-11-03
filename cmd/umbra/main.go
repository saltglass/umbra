// Command umbra is the Umbra server and its maintenance subcommands.
//
//	umbra serve        run the web server (the default when no subcommand is given)
//	umbra reset-auth   turn password sign-in back on and print a new password
//	umbra healthcheck  exit 0 if the local server answers /ping, 1 otherwise
//	umbra version      print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/saltglass/umbra/internal/api"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/backup"
	"github.com/saltglass/umbra/internal/buildinfo"
	"github.com/saltglass/umbra/internal/config"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/events"
	"github.com/saltglass/umbra/internal/logs"
	"github.com/saltglass/umbra/internal/notify"
	"github.com/saltglass/umbra/internal/prefs"
	"github.com/saltglass/umbra/internal/qbt"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/server"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store"
	"github.com/saltglass/umbra/internal/torrents"
	"github.com/saltglass/umbra/internal/ui"
)

const usage = `Usage: umbra <command>

Commands:
  serve        Run the web server (default); upgrades the database first
  reset-auth   Locked out? Turns password sign-in back on, gives the first
               account a new random password (printed once), ends all sessions
  restore <file>
               Put a backup (System → Backup in the web UI) into an empty
               data folder; then start Umbra as usual
  healthcheck  Exit 0 if the local server answers /ping, 1 otherwise
  version      Print the version

Bootstrap settings come from environment variables:
  UMBRA_DATA_DIR, UMBRA_PORT (default 7979), UMBRA_URL_BASE, UMBRA_SECRET_KEY

Recovery: starting with UMBRA_RESET_AUTH=true turns password sign-in back on
(without changing any password). Remove it again afterwards.

Development: UMBRA_LOOPBACK_ONLY=true keeps Umbra on 127.0.0.1 (nothing beyond it
is reached, not even the IP check) with the DHT and peer exchange off.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches to a subcommand and returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		return serve(stderr)
	case "reset-auth":
		return resetAuth(stdout, stderr)
	case "restore":
		return restore(args[1:], stdout, stderr)
	case "healthcheck":
		return healthcheck(stderr)
	case "version", "--version", "-v":
		_, _ = fmt.Fprintln(stdout, buildinfo.Version)
		return 0
	case "help", "--help", "-h":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

func loadConfig(stderr io.Writer) (config.Config, bool) {
	cfg, err := config.FromEnv()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "configuration error:\n%v\n", err)
		return cfg, false
	}
	return cfg, true
}

func serve(stderr io.Writer) int {
	cfg, ok := loadConfig(stderr)
	if !ok {
		return 1
	}
	// Every line also goes to the Logs page's buffer, secrets hidden first.
	logBuf := logs.NewBuffer()
	logger := slog.New(logBuf.Handler(slog.NewTextHandler(os.Stdout, nil)))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, err := openApp(ctx, cfg, logger)
	if err != nil {
		logger.Error("startup failed", "error", err)
		return 1
	}
	defer func() { _ = app.db.Close() }()

	if cfg.ResetAuth {
		if err := app.settings.EnableLocalLogin(ctx); err != nil {
			logger.Error("UMBRA_RESET_AUTH: can't turn password sign-in back on", "error", err)
			return 1
		}
		logger.Warn("UMBRA_RESET_AUTH is set: password sign-in has been turned back on. Remove the variable once you're back in.")
	}

	broker := events.NewBroker()
	app.settings.OnChange(func(group string) {
		broker.Publish(events.Event{Type: events.SettingsChanged, Data: map[string]string{"group": group}})
	})

	baseCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	go pruneSessionsDaily(baseCtx, app.auth, logger)

	// The torrent engine runs until shutdown; it saves its records as it
	// closes, which the server waits for (engineDone).
	engineCtx, stopEngine := context.WithCancel(context.Background())
	defer stopEngine()
	svc := torrents.NewService(cfg.DataDir, app.settings, logger)
	if cfg.LoopbackOnly {
		logger.Warn("UMBRA_LOOPBACK_ONLY is set: Umbra reaches nothing beyond 127.0.0.1, and the DHT and peer exchange are off (for development)")
		svc.KeepToLoopback()
		svc.SetTune(func(c *engine.Config) {
			c.ListenHost = "127.0.0.1"
			c.DHT, c.PEX = false, false
		})
	}
	engineDone := make(chan struct{})
	go func() {
		defer close(engineDone)
		svc.Run(engineCtx)
	}()
	feed := api.NewFeed(svc, broker)
	go feed.Run(baseCtx)

	// Settings → Notifications' emails go out over the computer's own
	// network (never the engine's VPN); in development, only to 127.0.0.1.
	mailer := &notify.Mailer{Network: engine.OSNetwork{}}
	if cfg.LoopbackOnly {
		mailer.Network = engine.LoopbackNetwork{}
	}
	go notify.NewWatcher(app.settings, watched{svc}, mailer, logger).Run(baseCtx)

	srv := &http.Server{
		Addr:        net.JoinHostPort("", strconv.Itoa(cfg.Port)),
		BaseContext: func(net.Listener) context.Context { return baseCtx },
		Handler: server.New(server.Options{
			URLBase:  cfg.URLBase,
			Logger:   logger,
			Identify: app.auth.Identify,
			API: api.Router(api.Deps{
				Settings:    app.settings,
				Auth:        app.auth,
				Preferences: prefs.New(app.db),
				Events:      broker,
				Torrents:    svc,
				Feed:        feed,
				Logger:      logger,
				Logs:        logBuf,
				Mailer:      mailer,
				Store:       app.db,
				DataDir:     cfg.DataDir,
				URLBase:     cfg.URLBase,
				StartedAt:   time.Now(),
				Version:     buildinfo.Version,
			}),
			QBT: qbt.Router(qbt.Deps{
				Auth: app.auth, Settings: app.settings, Torrents: svc, Logger: logger, URLBase: cfg.URLBase,
			}),
			UI:         ui.Handler(cfg.URLBase),
			ClientAddr: app.auth.ClientAddr,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	logger.Info("umbra started", "version", buildinfo.Version, "port", cfg.Port, "url_base", cfg.URLBase)

	select {
	case err := <-errCh:
		logger.Error("server stopped", "error", err)
		return 1
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	cancelRequests() // ends live-update streams so Shutdown needn't wait for them
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("shutdown failed", "error", err)
	}
	stopEngine()
	select {
	case <-engineDone:
	case <-time.After(20 * time.Second):
		logger.Warn("the engine didn't stop in time")
	}
	return 0
}

// watched is the engine as the notification emails see it.
type watched struct{ *torrents.Service }

// Torrents is every torrent, or nil while the engine isn't running.
func (w watched) Torrents() []engine.Status {
	e, err := w.Engine()
	if err != nil {
		return nil
	}
	return e.List()
}

// pruneSessionsDaily deletes expired sessions once a day. They can't be
// used anyway; this keeps the table small.
func pruneSessionsDaily(ctx context.Context, a *auth.Service, logger *slog.Logger) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		if n, err := a.PruneSessions(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("can't remove expired sessions", "error", err)
		} else if n > 0 {
			logger.Info("removed expired sessions", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type appServices struct {
	db       *store.Store
	settings *settings.Service
	auth     *auth.Service
}

func openApp(ctx context.Context, cfg config.Config, logger *slog.Logger) (*appServices, error) {
	db, err := openDatabase(ctx, cfg, logger)
	if err != nil {
		return nil, err
	}
	key, generated, err := secrets.LoadKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if generated {
		logger.Warn("UMBRA_SECRET_KEY is not set, so a key was generated in the data folder. "+
			"Back it up: without it, stored credentials can't be read.",
			"file", filepath.Join(cfg.DataDir, secrets.KeyFileName))
	}
	box, err := secrets.New(key)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	st, err := settings.New(ctx, db, box, logger)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &appServices{db: db, settings: st, auth: auth.New(db, st, logger)}, nil
}

func resetAuth(stdout, stderr io.Writer) int {
	cfg, ok := loadConfig(stderr)
	if !ok {
		return 1
	}
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	app, err := openApp(ctx, cfg, logger)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "reset-auth failed: %v\n", err)
		return 1
	}
	defer func() { _ = app.db.Close() }()

	username, password, err := app.auth.ResetAuth(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "reset-auth failed: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, `Password sign-in is on and every session has ended.

  Username: %s
  Password: %s

Sign in with these, then change the password under your account menu.
This password is not shown again.
`, username, password)
	return 0
}

// restore puts a backup into the (empty) data folder, and says whether the
// secret key there can read the passwords stored in it.
func restore(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprint(stderr, "usage: umbra restore <backup file>\n")
		return 2
	}
	cfg, ok := loadConfig(stderr)
	if !ok {
		return 1
	}
	f, err := os.Open(args[0]) //nolint:gosec // the backup file the person named
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "restore failed: %v\n", err)
		return 1
	}
	defer func() { _ = f.Close() }()
	res, err := backup.Restore(cfg.DataDir, f)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "restore failed: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Restored the settings and %d torrents into %s, from a backup made %s by Umbra %s.\n",
		res.Torrents, cfg.DataDir, res.Created.Local().Format("2 January 2006 15:04"), res.Version)

	// The stored passwords need the key they were sealed with. Never make
	// a new one here (secrets.LoadKey would): that would hide the problem.
	key := cfg.SecretKey
	if key == "" {
		if b, err := os.ReadFile(filepath.Join(cfg.DataDir, secrets.KeyFileName)); err == nil { //nolint:gosec // inside the data folder
			key = strings.TrimSpace(string(b))
		}
	}
	if key == "" {
		_, _ = fmt.Fprintf(stdout, `
Before starting Umbra, put its secret key back: copy secret.key from the
old data folder into

  %s

(or set UMBRA_SECRET_KEY as before). Without it, the stored passwords
(the app password, the VPN config, the mail password, the API key) can't
be read and have to be entered again.
`, cfg.DataDir)
		return 0
	}
	ctx := context.Background()
	box, err := secrets.New(key)
	if err == nil {
		var db *store.Store
		if db, err = store.Open(ctx, cfg.DBPath()); err == nil {
			var match bool
			match, err = settings.KeyMatches(ctx, db, box)
			_ = db.Close()
			if err == nil && !match {
				_, _ = fmt.Fprint(stdout, `
The secret key here isn't the one this backup's passwords were sealed
with. Put the old key back (secret.key, or UMBRA_SECRET_KEY) before
starting Umbra, or the stored passwords have to be entered again.
`)
				return 0
			}
		}
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "couldn't check the secret key: %v\n", err)
		return 0
	}
	_, _ = fmt.Fprintln(stdout, "The secret key matches. Start Umbra as usual.")
	return 0
}

// checkWritable fails early, with advice, when the data folder can't be
// written (a common Docker volume-ownership mistake).
func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return fmt.Errorf("umbra can't write to its data folder %s (running as user %d:%d). "+
			"Make the folder writable by that user. (%w)", dir, os.Getuid(), os.Getgid(), err)
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	return nil
}

func openDatabase(ctx context.Context, cfg config.Config, logger *slog.Logger) (*store.Store, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data folder %s: %w", cfg.DataDir, err)
	}
	if err := checkWritable(cfg.DataDir); err != nil {
		return nil, err
	}
	db, err := store.Open(ctx, cfg.DBPath())
	if err != nil {
		return nil, err
	}
	res, err := db.Migrate(ctx, filepath.Join(cfg.DataDir, "backups"))
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if res.Applied > 0 {
		logger.Info("database upgraded", "from", res.From, "to", res.To, "backup", res.Backup)
	} else {
		logger.Info("database ready", "schema_version", res.To)
	}
	return db, nil
}

// healthcheck asks the local server for /ping. Container images have no
// curl, so their HEALTHCHECK runs `umbra healthcheck`.
func healthcheck(stderr io.Writer) int {
	cfg, ok := loadConfig(stderr)
	if !ok {
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	url := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port)) + "/ping"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = fmt.Fprintln(stderr, "unhealthy: /ping answered", resp.Status)
		return 1
	}
	return 0
}
