package settings

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/validation"
)

func TestSSOSettings(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	secret := "the-client-secret"
	up := SSOUpdate{Enabled: true, Issuer: " https://auth.example/application/o/umbra/ ", ClientID: "umbra", ClientSecret: &secret, RequiredGroup: "umbra-users"}
	got, err := s.SaveSSO(ctx, up)
	if err != nil || !got.Ready() || got.Issuer != "https://auth.example/application/o/umbra/" || got.ClientSecret != secret {
		t.Fatalf("saved %+v, %v", got, err)
	}
	// The secret is stored sealed, never as written.
	var raw string
	if err := db.DB.NewRaw("SELECT value FROM settings WHERE key = ?", GroupSSO).Scan(ctx, &raw); err != nil || strings.Contains(raw, secret) {
		t.Errorf("stored as %s (%v)", raw, err)
	}
	// Left out, the secret is kept; across a restart too.
	up.ClientSecret = nil
	if got, _ := s.SaveSSO(ctx, up); got.ClientSecret != secret {
		t.Errorf("kept secret = %q", got.ClientSecret)
	}
	db.Close()
	s2, db2 := open(t, path, key)
	defer db2.Close()
	if got := s2.SSO(); got.ClientSecret != secret || got.RequiredGroup != "umbra-users" {
		t.Errorf("after a restart: %+v", got)
	}
	// "" removes it (a public client).
	empty := ""
	up.ClientSecret = &empty
	if got, _ := s2.SaveSSO(ctx, up); got.ClientSecret != "" || !got.Ready() {
		t.Errorf("removed secret = %+v", got)
	}

	for name, bad := range map[string]SSOUpdate{
		"no issuer":     {Enabled: true, ClientID: "umbra"},
		"not an issuer": {Enabled: true, Issuer: "auth.example", ClientID: "umbra"},
		"no client":     {Enabled: true, Issuer: "https://auth.example/"},
	} {
		_, err := s2.SaveSSO(ctx, bad)
		if _, ok := validation.As(err); !ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Off is fine while password sign-in is on.
	if _, err := s2.SaveSSO(ctx, SSOUpdate{}); err != nil {
		t.Errorf("turning it off: %v", err)
	}
}
