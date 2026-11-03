package settings

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/store"
	"github.com/saltglass/umbra/internal/validation"
)

func open(t *testing.T, path, key string) (*Service, *store.Store) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, ""); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, db, box, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

const key = "test-secret-key-0123456789"

func TestDefaultsAndAPIKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	sec := s.Security()
	if !sec.LocalLoginEnabled || sec.SessionDays != 30 || len(sec.BypassNetworks) != 0 {
		t.Errorf("defaults = %+v", sec)
	}
	if len(sec.APIKey) != 32 {
		t.Fatalf("API key %q not generated", sec.APIKey)
	}
	if len(sec.AppPassword) != 32 || sec.AppPassword == sec.APIKey {
		t.Fatalf("app password %q not generated, or the same as the API key", sec.AppPassword)
	}
	_ = db.Close()

	// Both survive a restart and are stored encrypted.
	s2, db2 := open(t, path, key)
	defer db2.Close()
	if s2.Security().APIKey != sec.APIKey || s2.Security().AppPassword != sec.AppPassword {
		t.Error("API key or app password changed on restart")
	}
	var raw string
	if err := db2.DB.NewRaw("SELECT value FROM settings WHERE key = 'security'").Scan(context.Background(), &raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, sec.APIKey) || strings.Contains(raw, sec.AppPassword) {
		t.Error("API key or app password stored in plain text")
	}
}

// An install from before the app password existed gets one on its next
// start, and keeps its API key.
func TestAppPasswordAddedToAnOlderInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	apiKey := s.Security().APIKey
	if _, err := db.DB.NewRaw("UPDATE settings SET value = json_remove(value, '$.appPasswordSealed') WHERE key = 'security'").Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s2, db2 := open(t, path, key)
	defer db2.Close()
	if sec := s2.Security(); len(sec.AppPassword) != 32 || sec.APIKey != apiKey {
		t.Errorf("after the upgrade: app password %q, API key kept %v", sec.AppPassword, sec.APIKey == apiKey)
	}
}

func TestRegenerateAppPassword(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	old, apiKey := s.Security().AppPassword, s.Security().APIKey
	p, err := s.RegenerateAppPassword(context.Background())
	if err != nil || p == old || s.Security().AppPassword != p || s.Security().APIKey != apiKey {
		t.Fatalf("regenerate = %q, %v", p, err)
	}
}

func TestChangedSecretKeyKeepsSealedValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	orig := s.Security().APIKey
	_ = db.Close()

	// Started with the wrong key: the API key can't be read, and isn't
	// replaced either, so the right key brings it back.
	wrong, db2 := open(t, path, "another-key-entirely-123")
	if wrong.Security().APIKey != "" {
		t.Error("undecryptable key should read as empty")
	}
	if _, err := wrong.SaveSecurity(context.Background(), SecurityUpdate{LocalLoginEnabled: true, SessionDays: 7}); err != nil {
		t.Fatal(err)
	}
	_ = db2.Close()

	right, db3 := open(t, path, key)
	defer db3.Close()
	if right.Security().APIKey != orig {
		t.Error("the original API key was lost")
	}
}

func TestSaveSecurityValidates(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()

	_, err := s.SaveSecurity(ctx, SecurityUpdate{
		LocalLoginEnabled: false,
		BypassNetworks:    []string{"nope", "0.0.0.0/0"},
		SessionDays:       0,
	})
	errs, ok := validation.As(err)
	if !ok {
		t.Fatalf("want validation errors, got %v", err)
	}
	for _, f := range []string{"bypassNetworks", "sessionDays", "localLoginEnabled"} {
		if errs[f] == "" {
			t.Errorf("no error for %s: %v", f, errs)
		}
	}

	sec, err := s.SaveSecurity(ctx, SecurityUpdate{
		LocalLoginEnabled: true,
		BypassNetworks:    []string{" 192.168.1.5 ", "10.0.2.0/24", "10.0.2.7/24", "::ffff:192.168.1.5"},
		TrustedProxies:    []string{"10.0.2.2"},
		SessionDays:       14,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"192.168.1.5/32", "10.0.2.0/24"}
	if len(sec.BypassNetworks) != 2 || sec.BypassNetworks[0] != want[0] || sec.BypassNetworks[1] != want[1] {
		t.Errorf("bypass = %v, want %v", sec.BypassNetworks, want)
	}
	if len(Prefixes(sec.TrustedProxies)) != 1 {
		t.Errorf("proxies = %v", sec.TrustedProxies)
	}
}

func TestRegenerateAPIKeyNotifies(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	var got string
	s.OnChange(func(g string) { got = g })
	old := s.Security().APIKey
	k, err := s.RegenerateAPIKey(context.Background())
	if err != nil || k == old || s.Security().APIKey != k {
		t.Fatalf("regenerate = %q, %v", k, err)
	}
	if got != GroupSecurity {
		t.Errorf("listener got %q", got)
	}
}
