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
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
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
  restore --replace <file>
               Replace this data folder's settings and torrent list with a
               backup's (Umbra must be stopped). All or nothing: the file
               is checked in full first, and the data from before is kept
               in before-restore-<date and time> inside the data folder.
               Refused if the secret key here can't read the backup's
               passwords. Downloaded files aren't touched
  healthcheck  Exit 0 if the local server answers /ping, 1 otherwise
  version      Print the version

Bootstrap settings come from environment variables:
  UMBRA_DATA_DIR, UMBRA_PORT (default 7979), UMBRA_URL_BASE, UMBRA_SECRET_KEY

Recovery: starting with UMBRA_RESET_AUTH=true turns password sign-in back on
(without changing any password). Remove it again afterwards.

Running as an app's private helper (all off unless set):
  UMBRA_LISTEN=127.0.0.1:0      listen there instead (port 0: any free port)
  UMBRA_ADDR_FILE=<file>        write the address listened on to this file
  UMBRA_LAUNCH_TOKEN=<token>    requests sending it in X-Umbra-Launch-Token
                                over loopback are the owner (32+ characters;
                                needs UMBRA_LISTEN on a loopback address)
  UMBRA_EXIT_WITH_PARENT=true   shut down when standard input closes
  UMBRA_HOLD_UNTIL_VPN=true     with no VPN saved, keep torrents held (no
                                network at all) until one is added or
                                "Start without VPN" is chosen (remembered)
  UMBRA_SHARE_ANYWHERE=true     the app holding the launch token (only it)
                                may make torrents from files anywhere on
                                this computer, not just the download
                                folders; never Umbra's own data folder
                                (needs UMBRA_LAUNCH_TOKEN)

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
		return serve(os.Stdin, stdout, stderr)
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

// engineStartWait is how long serve waits for the engine's first start
// before it answers requests anyway. Starting normally takes well under a
// second; this only matters if starting hangs. It is kept below the Mac
// app's own 20 seconds for a helper to come up, so a slow engine never
// makes the app give up on a server that is otherwise fine.
var engineStartWait = 10 * time.Second

// slowEngineStartForTests delays the engine's background start by this
// much. Only tests set it: on a fast computer the engine starts in well
// under a millisecond, too quickly for a test to tell whether the server
// waited for it. On a busy one (several helpers starting at once) the
// background start can be late to begin, which this imitates. Zero
// (always, outside tests) changes nothing.
var slowEngineStartForTests time.Duration

// serve runs the server until SIGINT or SIGTERM (or, with
// UMBRA_EXIT_WITH_PARENT, until stdin closes), logging to stdout.
func serve(stdin io.Reader, stdout, stderr io.Writer) int {
	cfg, ok := loadConfig(stderr)
	if !ok {
		return 1
	}
	// Before anything can log it.
	logs.HideValue(cfg.LaunchToken)
	// Every line also goes to the Logs page's buffer, secrets hidden first.
	logBuf := logs.NewBuffer()
	logger := slog.New(logBuf.Handler(slog.NewTextHandler(stdout, nil)))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if cfg.ExitWithParent {
		// The app that started Umbra holds the other end of stdin; when it
		// ends, stdin closes and Umbra shuts down as on SIGTERM.
		var parentGone context.CancelFunc
		ctx, parentGone = context.WithCancel(ctx)
		defer parentGone()
		go func() {
			_, _ = io.Copy(io.Discard, stdin)
			logger.Info("standard input closed: the app that started Umbra has gone")
			parentGone()
		}()
	}

	app, err := openApp(ctx, cfg, logger)
	if err != nil {
		logger.Error("startup failed", "error", err)
		return 1
	}
	defer func() { _ = app.db.Close() }()
	if cfg.LaunchToken != "" {
		app.auth.SetLaunchToken(cfg.LaunchToken)
		logger.Info("UMBRA_LAUNCH_TOKEN is set: the app holding it is let in over loopback")
	}

	if cfg.ResetAuth {
		if err := app.settings.EnableLocalLogin(ctx); err != nil {
			logger.Error("UMBRA_RESET_AUTH: can't turn password sign-in back on", "error", err)
			return 1
		}
		logger.Warn("UMBRA_RESET_AUTH is set: password sign-in has been turned back on. Remove the variable once you're back in.")
	}

	// Listening first means the real port is known (UMBRA_LISTEN may ask
	// for any free one), and a port in use stops Umbra before anything
	// else starts.
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.ListenAddr())
	if err != nil {
		logger.Error("can't listen", "address", cfg.ListenAddr(), "error", err)
		return 1
	}
	defer func() { _ = ln.Close() }() // Serve and Shutdown close it too
	addr := ln.Addr().String()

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
	if cfg.HoldUntilVPN {
		// Before the engine's first start, so that start is already held.
		svc.HoldUntilVPN()
		logger.Info("UMBRA_HOLD_UNTIL_VPN is set: with no VPN saved, torrents stay held until one is added or you choose to start without one")
	}
	if cfg.ShareAnywhere {
		svc.ShareAnywhere()
		logger.Info("UMBRA_SHARE_ANYWHERE is set: the app holding the launch token (and no one else) may make torrents from files anywhere on this computer, except Umbra's data folder. Meant only for a private listener such as the Mac app's")
	}
	engineDone := make(chan struct{})
	go func() {
		defer close(engineDone)
		time.Sleep(slowEngineStartForTests) // zero outside tests
		svc.Run(engineCtx)
	}()
	// closeEngine stops the engine and waits while it saves its records.
	closeEngine := func() {
		stopEngine()
		select {
		case <-engineDone:
		case <-time.After(20 * time.Second):
			logger.Warn("the engine didn't stop in time")
		}
	}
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
		BaseContext: func(net.Listener) context.Context { return baseCtx },
		Handler: server.New(server.Options{
			URLBase:  cfg.URLBase,
			Logger:   logger,
			Identify: app.auth.Identify,
			API: api.Router(api.Deps{
				Settings:     app.settings,
				Auth:         app.auth,
				Preferences:  prefs.New(app.db),
				Events:       broker,
				Torrents:     svc,
				Feed:         feed,
				Logger:       logger,
				Logs:         logBuf,
				Mailer:       mailer,
				Store:        app.db,
				DataDir:      cfg.DataDir,
				URLBase:      cfg.URLBase,
				StartedAt:    time.Now(),
				LoopbackOnly: cfg.LoopbackOnly,
				Version:      buildinfo.Version,
			}),
			QBT: qbt.Router(qbt.Deps{
				Auth: app.auth, Settings: app.settings, Torrents: svc, Logger: logger, URLBase: cfg.URLBase,
			}),
			UI:        ui.Handler(cfg.URLBase),
			CheckHost: app.auth.CheckHost,
			Desktop: func(next http.Handler) http.Handler {
				return api.DesktopStart(app.auth, cfg.URLBase, logger, next)
			},
			ClientAddr: app.auth.ClientAddr,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	// Wait for the engine's first start before answering anyone, so a
	// request that comes early finds the engine there instead of "the
	// torrent engine isn't running" (the Mac app starts several helpers at
	// once and asks straight away). The port is already open, so early
	// connections simply wait in its queue meanwhile. If the engine can't
	// start (the VPN fails, another program has the peer port), Umbra
	// still comes up and the page says why, as before. And if starting
	// hangs, Umbra stops waiting after engineStartWait and answers anyway,
	// the engine coming up later as it always did.
	select {
	case <-svc.Started():
	case <-time.After(engineStartWait):
		logger.Warn("the engine is taking a long time to start; answering requests meanwhile", "waited", engineStartWait)
	case <-ctx.Done():
		// Asked to stop while starting: carry on to the shutdown below.
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	// The address file is written once Umbra is answering, engine started
	// (or its problem known): to an app reading it, it means "ready".
	if cfg.AddrFile != "" {
		if err := writeAddrFile(cfg.AddrFile, addr); err != nil {
			logger.Error("UMBRA_ADDR_FILE: can't write the address", "file", cfg.AddrFile, "error", err)
			_ = srv.Close()
			closeEngine()
			return 1
		}
	}
	started := []any{"version", buildinfo.Version, "port", ln.Addr().(*net.TCPAddr).Port, "url_base", cfg.URLBase}
	if cfg.Listen != "" {
		started = append(started, "address", addr)
	}
	logger.Info("umbra started", started...)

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
	closeEngine()
	return 0
}

// writeAddrFile puts addr in file, readable by this user only. It goes to
// a temporary file in the same folder first and is renamed into place, so
// a reader never sees it half written.
func writeAddrFile(file, addr string) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // fails harmlessly once renamed
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(addr); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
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
// secret key there can read the passwords stored in it. With --replace it
// restores over the Umbra already there instead (see backup.Replace); that
// is how the Mac app restores, with its helper stopped.
func restore(args []string, stdout, stderr io.Writer) int {
	replace := false
	if len(args) > 0 && args[0] == "--replace" {
		replace = true
		args = slices.Delete(slices.Clone(args), 0, 1)
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		_, _ = fmt.Fprint(stderr, "usage: umbra restore [--replace] <backup file>\n")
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
	if replace {
		return restoreReplacing(cfg, f, stdout, stderr)
	}
	res, err := backup.Restore(cfg.DataDir, f, buildinfo.Version)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "restore failed: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Restored the settings and %d torrents into %s, from a backup made %s by Umbra %s.\n",
		res.Torrents, cfg.DataDir, res.Created.Local().Format("2 January 2006 15:04"), res.Version)

	// The stored passwords need the key they were sealed with. Never make
	// a new one here (secrets.LoadKey would): that would hide the problem.
	key := existingKey(cfg)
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
	match, err := keyMatches(cfg.DBPath(), key)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "couldn't check the secret key: %v\n", err)
		return 0
	}
	if !match {
		_, _ = fmt.Fprint(stdout, `
The secret key here isn't the one this backup's passwords were sealed
with. Put the old key back (secret.key, or UMBRA_SECRET_KEY) before
starting Umbra, or the stored passwords have to be entered again.
`)
		return 0
	}
	_, _ = fmt.Fprintln(stdout, "The secret key matches. Start Umbra as usual.")
	return 0
}

// restoreReplacing is `umbra restore --replace`. Unlike a restore into an
// empty folder, it refuses a backup whose passwords the secret key here
// can't read: replacing working settings with unreadable ones (a VPN that
// can't be used, an app password that's gone) would lose more than it
// gives back. Nothing is changed when it refuses.
func restoreReplacing(cfg config.Config, f io.Reader, stdout, stderr io.Writer) int {
	key := existingKey(cfg)
	accept := func(restored string) error {
		if key == "" {
			return errors.New("this data folder has no secret key (secret.key), so the backup's saved passwords and VPNs couldn't be read here. Nothing was changed")
		}
		match, err := keyMatches(filepath.Join(restored, config.DBFileName), key)
		if err != nil {
			return fmt.Errorf("couldn't check the secret key: %w", err)
		}
		if !match {
			return errors.New("this backup's saved passwords and VPNs were sealed with another secret key than this Umbra's, so they couldn't be read here. Nothing was changed")
		}
		return nil
	}
	res, err := backup.Replace(cfg.DataDir, f, buildinfo.Version, time.Now(), accept)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "restore failed: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Restored the settings and %d torrents into %s, from a backup made %s by Umbra %s.\n",
		res.Torrents, cfg.DataDir, res.Created.Local().Format("2 January 2006 15:04"), res.Version)
	if res.KeptIn != "" {
		_, _ = fmt.Fprintf(stdout, "The settings and torrent list from before are kept in %s.\n", res.KeptIn)
	}
	return 0
}

// existingKey is the secret key Umbra would use, without making one:
// UMBRA_SECRET_KEY, else the data folder's secret.key; empty if neither.
func existingKey(cfg config.Config) string {
	if cfg.SecretKey != "" {
		return cfg.SecretKey
	}
	b, err := os.ReadFile(filepath.Join(cfg.DataDir, secrets.KeyFileName)) //nolint:gosec // inside the data folder
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// keyMatches says whether key reads the passwords sealed in the settings
// database at dbPath.
func keyMatches(dbPath, key string) (bool, error) {
	box, err := secrets.New(key)
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = db.Close() }()
	return settings.KeyMatches(ctx, db, box)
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
	addr, err := healthcheckAddr(cfg)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	url := "http://" + addr + "/ping"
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

// healthcheckAddr is where the local server should be answering: the
// address it wrote to UMBRA_ADDR_FILE, else UMBRA_LISTEN, else UMBRA_PORT
// on 127.0.0.1. A wildcard host (all interfaces) is asked on loopback.
func healthcheckAddr(cfg config.Config) (string, error) {
	listen := net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port))
	if cfg.Listen != "" {
		listen = cfg.Listen
	}
	if cfg.AddrFile != "" {
		b, err := os.ReadFile(cfg.AddrFile)
		if err != nil {
			return "", fmt.Errorf("can't read UMBRA_ADDR_FILE: %w", err)
		}
		listen = strings.TrimSpace(string(b))
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	if port == "0" {
		return "", errors.New("UMBRA_LISTEN has port 0 (any free port): set UMBRA_ADDR_FILE so the real one can be found")
	}
	if ip, err := netip.ParseAddr(host); host == "" || (err == nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
		if err == nil && ip.Is6() && !ip.Is4In6() {
			host = "::1"
		}
	}
	return net.JoinHostPort(host, port), nil
}
