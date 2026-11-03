package auth

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/store/storetest"
)

// Only the app password opens the qBittorrent API: not the account's
// password, not the API key.
func TestCheckAppPassword(t *testing.T) {
	f := newFixture(t, storetest.New(t))
	f.setup(t)
	sec := f.settings.Security()
	if err := f.auth.CheckAppPassword(sec.AppPassword, client); err != nil {
		t.Fatalf("the app password: %v", err)
	}
	for _, wrong := range []string{"", "a-good-password", sec.APIKey, sec.AppPassword + "x", sec.AppPassword[:31]} {
		if err := f.auth.CheckAppPassword(wrong, client); !errors.Is(err, ErrWrongAppPassword) {
			t.Errorf("%q: %v, want ErrWrongAppPassword", wrong, err)
		}
	}
	// A new app password replaces the old one at once.
	next, err := f.settings.RegenerateAppPassword(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.auth.CheckAppPassword(sec.AppPassword, client); !errors.Is(err, ErrWrongAppPassword) {
		t.Errorf("the old app password: %v", err)
	}
	if err := f.auth.CheckAppPassword(next, client); err != nil {
		t.Errorf("the new app password: %v", err)
	}
}

// An app with an old app password, on the same host as apps with the
// right one, fails every few seconds. That must not lock the others out,
// nor stop the account's own sign-in from that address, and the log gets
// one warning a minute, not one per request.
func TestAWrongAppPasswordLocksNobodyOut(t *testing.T) {
	f := newFixture(t, storetest.New(t))
	f.setup(t)
	var warnings counter
	f.auth.logger = slog.New(&warnings)
	right := f.settings.Security().AppPassword
	for range 50 {
		_ = f.auth.CheckAppPassword("an-old-app-password", client)
	}
	if err := f.auth.CheckAppPassword(right, client); err != nil {
		t.Errorf("an app with the right password, after 50 failures from its address: %v", err)
	}
	if _, _, err := f.auth.Login(context.Background(), "Dan", "a-good-password", client); err != nil {
		t.Errorf("signing in from that address: %v", err)
	}
	if n := warnings.n.Load(); n != 1 {
		t.Errorf("%d warnings for 50 failures in a minute, want 1", n)
	}
	f.advance(appFailureLogEvery + time.Second)
	_ = f.auth.CheckAppPassword("an-old-app-password", client)
	if n := warnings.n.Load(); n != 2 {
		t.Errorf("%d warnings after a minute, want 2", n)
	}
}

// counter is a log handler that counts warnings about app passwords.
type counter struct{ n atomic.Int64 }

func (c *counter) Enabled(context.Context, slog.Level) bool { return true }
func (c *counter) Handle(_ context.Context, r slog.Record) error {
	if r.Level == slog.LevelWarn && strings.Contains(r.Message, "wrong app password") {
		c.n.Add(1)
	}
	return nil
}
func (c *counter) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *counter) WithGroup(string) slog.Handler      { return c }
