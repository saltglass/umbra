package settings

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/validation"
)

func TestNotificationsSettings(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)

	// Off at first, with every kind of email chosen for when it's on.
	if got := s.Notifications(); got != DefaultNotifications() || got.Ready() {
		t.Errorf("defaults: %+v", got)
	}

	password := "the-mail-password"
	n := DefaultNotifications()
	n.Enabled, n.Host, n.Username = true, " smtp.example.com ", "umbra@example.com"
	n.From, n.To = "Umbra <umbra@example.com>", "dan@example.com, other@example.com"
	got, err := s.SaveNotifications(ctx, NotificationsUpdate{Notifications: n, Password: &password})
	if err != nil || !got.Ready() || got.Host != "smtp.example.com" || got.Password != password {
		t.Fatalf("saved %+v, %v", got, err)
	}
	// The password is stored sealed, never as written.
	var raw string
	if err := db.DB.NewRaw("SELECT value FROM settings WHERE key = ?", GroupNotifications).Scan(ctx, &raw); err != nil || strings.Contains(raw, password) {
		t.Errorf("stored as %s (%v)", raw, err)
	}
	// Left out, the password is kept; across a restart too.
	n.OnFinished = false
	if got, _ := s.SaveNotifications(ctx, NotificationsUpdate{Notifications: n}); got.Password != password || got.OnFinished {
		t.Errorf("kept: %+v", got)
	}
	db.Close()
	s2, db2 := open(t, path, key)
	defer db2.Close()
	if got := s2.Notifications(); got.Password != password || got.OnFinished || !got.OnVPN || got.To != n.To {
		t.Errorf("after a restart: %+v", got)
	}
	// Checking what's on the page saves nothing, and uses the stored password.
	n.Port = 465
	if got, err := s2.CheckNotifications(NotificationsUpdate{Notifications: n}); err != nil || got.Port != 465 || got.Password != password {
		t.Errorf("checked: %+v, %v", got, err)
	}
	if s2.Notifications().Port != 587 {
		t.Error("checking saved")
	}
	// "" removes the password.
	empty := ""
	if got, _ := s2.SaveNotifications(ctx, NotificationsUpdate{Notifications: n, Password: &empty}); got.Password != "" {
		t.Errorf("removed: %+v", got)
	}

	on := func(change func(*Notifications)) NotificationsUpdate {
		n := DefaultNotifications()
		n.Enabled, n.Host, n.From, n.To = true, "smtp.example.com", "umbra@example.com", "dan@example.com"
		change(&n)
		return NotificationsUpdate{Notifications: n}
	}
	for name, c := range map[string]struct {
		u     NotificationsUpdate
		field string
	}{
		"no server":           {on(func(n *Notifications) { n.Host = "" }), "host"},
		"an address":          {on(func(n *Notifications) { n.Host = "smtp://smtp.example.com:587" }), "host"},
		"no from":             {on(func(n *Notifications) { n.From = "" }), "from"},
		"a bad from":          {on(func(n *Notifications) { n.From = "umbra" }), "from"},
		"no to":               {on(func(n *Notifications) { n.To = "" }), "to"},
		"a bad to":            {on(func(n *Notifications) { n.To = "dan@example.com; x" }), "to"},
		"port 0":              {on(func(n *Notifications) { n.Port = 0 }), "port"},
		"unknown security":    {on(func(n *Notifications) { n.Security = "ssl" }), "security"},
		"password over plain": {on(func(n *Notifications) { n.Security, n.Username = MailPlain, "me" }), "security"},
	} {
		_, err := s2.SaveNotifications(ctx, c.u)
		if errs, ok := validation.As(err); !ok || errs[c.field] == "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// No encryption is fine with no password, or on this computer.
	for name, u := range map[string]NotificationsUpdate{
		"a relay":       on(func(n *Notifications) { n.Security, n.Port = MailPlain, 25 }),
		"this computer": on(func(n *Notifications) { n.Security, n.Host, n.Username = MailPlain, "127.0.0.1", "me" }),
		"an IPv6 host":  on(func(n *Notifications) { n.Host = "::1" }),
	} {
		if _, err := s2.SaveNotifications(ctx, u); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Off, half-filled fields are kept: they're filled in before turning it on.
	if _, err := s2.SaveNotifications(ctx, NotificationsUpdate{Notifications: Notifications{Port: 587, Security: MailSTARTTLS, Host: "smtp.example.com"}}); err != nil {
		t.Errorf("half-filled while off: %v", err)
	}
}
