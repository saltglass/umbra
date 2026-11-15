package api

import (
	"testing"

	"github.com/saltglass/umbra/internal/auth"
)

const launchToken = "launch-token-0123456789abcdef0123456789"

// The app that started Umbra, sending its launch token over loopback (the
// test server is on 127.0.0.1), is the owner before any account exists;
// everyone else sees what they always did.
func TestLaunchTokenBeforeAnyAccount(t *testing.T) {
	e := newEnv(t)
	e.auth.SetLaunchToken(launchToken)
	launch := []string{auth.LaunchTokenHeader, launchToken}

	var st map[string]any
	if c := e.do(t, "GET", "/auth/state", "", &st, launch...); c != 200 || st["setupRequired"] != false ||
		st["authenticated"] != true || st["via"] != "launch" || st["user"] != nil {
		t.Errorf("with the token: %d %v", c, st)
	}
	st = nil
	if c := e.do(t, "GET", "/auth/state", "", &st); c != 200 || st["setupRequired"] != true || st["authenticated"] != false {
		t.Errorf("without it: %d %v", c, st)
	}
	st = nil
	if c := e.do(t, "GET", "/auth/state", "", &st, auth.LaunchTokenHeader, "wrong"); c != 200 || st["setupRequired"] != true || st["authenticated"] != false {
		t.Errorf("wrong token: %d %v", c, st)
	}

	var status map[string]any
	if c := e.do(t, "GET", "/system/status", "", &status, launch...); c != 200 || status["version"] != "test" {
		t.Errorf("status: %d %v", c, status)
	}
	if c := e.do(t, "GET", "/system/status", "", nil, auth.LaunchTokenHeader, "wrong"); c != 401 {
		t.Errorf("wrong token: %d, want 401", c)
	}
	if c := e.do(t, "GET", "/system/status", "", nil); c != 401 {
		t.Errorf("no token: %d, want 401", c)
	}
	if c := e.do(t, "GET", "/settings/security", "", nil, launch...); c != 200 {
		t.Errorf("settings: %d", c)
	}

	// No account: preferences are the shared ones, as for the bypass list.
	if c := e.do(t, "PUT", "/me/preferences", `{"theme":"light"}`, nil, launch...); c != 200 {
		t.Errorf("save preferences: %d", c)
	}
	var p map[string]any
	if c := e.do(t, "GET", "/me/preferences", "", &p, launch...); c != 200 || p["theme"] != "light" {
		t.Errorf("preferences: %d %v", c, p)
	}

	// What needs an account says so.
	var er map[string]any
	if c := e.do(t, "POST", "/auth/password", `{"currentPassword":"a","newPassword":"another-good-password"}`, &er, launch...); c != 400 || er["code"] != "no_account" {
		t.Errorf("change password: %d %v", c, er)
	}
	// A backup it can have (see TestDownloadBackupByIdentity).
	if c := e.do(t, "GET", "/system/backup", "", nil, launch...); c != 200 {
		t.Errorf("backup: %d", c)
	}

	// Creating the account still works, and then the token still does.
	if c := e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil); c != 204 {
		t.Fatalf("setup: %d", c)
	}
	st = nil
	if c := e.do(t, "GET", "/auth/state", "", &st, launch...); c != 200 || st["via"] != "launch" || st["setupRequired"] != false {
		t.Errorf("after setup: %d %v", c, st)
	}
}
