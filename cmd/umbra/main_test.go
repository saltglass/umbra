package main

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/backup"
	"github.com/saltglass/umbra/internal/config"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/secrets"
)

func TestUnknownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"frobnicate"}, &out, &errOut); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "Usage") {
		t.Error("usage not shown")
	}
}

func TestResetAuthCreatesAdmin(t *testing.T) {
	t.Setenv("UMBRA_DATA_DIR", t.TempDir())
	var out, errOut bytes.Buffer
	if code := run([]string{"reset-auth"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Username: admin") || !strings.Contains(out.String(), "Password: ") {
		t.Errorf("output: %s", out.String())
	}
}

func TestHealthcheck(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"status":"OK"}`))
		}),
		ReadHeaderTimeout: time.Second,
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	t.Setenv("UMBRA_PORT", strconv.Itoa(port))
	var out, errOut bytes.Buffer
	if code := run([]string{"healthcheck"}, &out, &errOut); code != 0 {
		t.Errorf("healthy server: exit %d %s", code, errOut.String())
	}
	_ = srv.Shutdown(context.Background())
	if code := run([]string{"healthcheck"}, &out, &errOut); code != 1 {
		t.Errorf("stopped server: exit %d, want 1", code)
	}
}

// umbra restore puts a backup into an empty data folder and says whether the
// secret key there can read its stored passwords.
func TestRestore(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	cfg := config.Config{DataDir: src}
	app, err := openApp(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.Open(engine.Config{DataDir: src, Folder: t.TempDir(), ListenHost: "127.0.0.1", Network: engine.LoopbackNetwork{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "umbra-backup.tar.gz")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := backup.Write(ctx, f, app.db, eng, filepath.Join(src, "backups"), "v-test", time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	_ = eng.Close(ctx)
	_ = app.db.Close()

	restore := func(dir, key string) (int, string) {
		t.Setenv("UMBRA_DATA_DIR", dir)
		t.Setenv("UMBRA_SECRET_KEY", key)
		var out, errOut bytes.Buffer
		code := run([]string{"restore", file}, &out, &errOut)
		return code, out.String() + errOut.String()
	}
	if code, out := restore(t.TempDir(), ""); code != 0 || !strings.Contains(out, "Restored the settings and 0 torrents") || !strings.Contains(out, "put its secret key back") {
		t.Errorf("no key: %d %s", code, out)
	}
	withKey := t.TempDir()
	keyFile, _ := os.ReadFile(filepath.Join(src, secrets.KeyFileName))
	if err := os.WriteFile(filepath.Join(withKey, secrets.KeyFileName), keyFile, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := restore(withKey, ""); code != 0 || !strings.Contains(out, "The secret key matches") {
		t.Errorf("its key: %d %s", code, out)
	}
	if code, out := restore(t.TempDir(), "another-key-0123456789"); code != 0 || !strings.Contains(out, "isn't the one") {
		t.Errorf("another key: %d %s", code, out)
	}
	if code, out := restore(src, ""); code != 1 || !strings.Contains(out, "empty data folder") {
		t.Errorf("a folder in use: %d %s", code, out)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"restore"}, &out, &errOut); code != 2 {
		t.Errorf("no file: %d", code)
	}
}

// umbra restore --replace (the Mac app's restore) restores over a stopped
// Umbra and says where the data from before is kept; it refuses, changing
// nothing, when the secret key there can't read the backup's passwords.
func TestRestoreReplace(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	app, err := openApp(ctx, config.Config{DataDir: src}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.Open(engine.Config{DataDir: src, Folder: t.TempDir(), ListenHost: "127.0.0.1", Network: engine.LoopbackNetwork{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "umbra-backup.tar.gz")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := backup.Write(ctx, f, app.db, eng, filepath.Join(src, "backups"), "v-test", time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	_ = eng.Close(ctx)
	_ = app.db.Close()

	replace := func(dir string, args ...string) (int, string) {
		t.Setenv("UMBRA_DATA_DIR", dir)
		t.Setenv("UMBRA_SECRET_KEY", "")
		var out, errOut bytes.Buffer
		code := run(append([]string{"restore"}, args...), &out, &errOut)
		return code, out.String() + errOut.String()
	}
	if code, out := replace(src, "--replace", file); code != 0 || !strings.Contains(out, "Restored the settings") || !strings.Contains(out, "kept in "+filepath.Join(src, "before-restore-")) {
		t.Errorf("over its own Umbra: %d %s", code, out)
	}

	// Another Umbra, with its own secret key.
	other := t.TempDir()
	otherApp, err := openApp(ctx, config.Config{DataDir: other}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	_ = otherApp.db.Close()
	entries := func(dir string) int { e, _ := os.ReadDir(dir); return len(e) }
	n := entries(other)
	if code, out := replace(other, "--replace", file); code != 1 || !strings.Contains(out, "another secret key") {
		t.Errorf("another key: %d %s", code, out)
	}
	if entries(other) != n {
		t.Error("a refused restore changed the data folder")
	}
	_ = os.Remove(filepath.Join(other, secrets.KeyFileName))
	if code, out := replace(other, "--replace", file); code != 1 || !strings.Contains(out, "no secret key") {
		t.Errorf("no key: %d %s", code, out)
	}

	for _, args := range [][]string{{"--replace"}, {"--force", file}, {"--replace", file, "more"}} {
		if code, _ := replace(other, args...); code != 2 {
			t.Errorf("%v: %d, want 2", args, code)
		}
	}
}
