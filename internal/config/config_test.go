package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	cfg, err := Parse(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 7979 || cfg.DataDir != "data" || cfg.URLBase != "" || cfg.ResetAuth {
		t.Errorf("defaults = %+v", cfg)
	}
	if cfg.DBPath() != filepath.Join("data", "umbra.db") {
		t.Errorf("DBPath = %s", cfg.DBPath())
	}
}

func TestValues(t *testing.T) {
	cfg, err := Parse(env(map[string]string{
		"UMBRA_PORT":          "8000",
		"UMBRA_DATA_DIR":      "/config",
		"UMBRA_URL_BASE":      "umbra/",
		"UMBRA_SECRET_KEY":    "k",
		"UMBRA_RESET_AUTH":    "TRUE",
		"UMBRA_LOOPBACK_ONLY": "1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 8000 || cfg.DataDir != "/config" || cfg.URLBase != "/umbra" || cfg.SecretKey != "k" || !cfg.ResetAuth || !cfg.LoopbackOnly {
		t.Errorf("parsed = %+v", cfg)
	}
}

func TestURLBase(t *testing.T) {
	for in, want := range map[string]string{"": "", "/": "", "umbra": "/umbra", "/umbra/": "/umbra", "/a/b": "/a/b"} {
		got, err := normalizeURLBase(in)
		if err != nil || got != want {
			t.Errorf("normalizeURLBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"a b", "a?b", "a//b", "../x", `a\b`} {
		if _, err := normalizeURLBase(bad); err == nil {
			t.Errorf("normalizeURLBase(%q) should fail", bad)
		}
	}
}

func TestEveryProblemReported(t *testing.T) {
	_, err := Parse(env(map[string]string{"UMBRA_PORT": "x", "UMBRA_URL_BASE": "a b", "UMBRA_RESET_AUTH": "maybe"}))
	if err == nil {
		t.Fatal("want errors")
	}
	for _, s := range []string{"UMBRA_PORT", "UMBRA_URL_BASE", "UMBRA_RESET_AUTH"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error doesn't mention %s: %v", s, err)
		}
	}
}

// The helper-process settings are all off unless set.
func TestHelperSettingsOffByDefault(t *testing.T) {
	cfg, err := Parse(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "" || cfg.AddrFile != "" || cfg.LaunchToken != "" || cfg.ExitWithParent || cfg.HoldUntilVPN {
		t.Errorf("defaults = %+v", cfg)
	}
	if got := cfg.ListenAddr(); got != ":7979" {
		t.Errorf("ListenAddr = %q, want :7979", got)
	}
	cfg.Port = 8000
	if got := cfg.ListenAddr(); got != ":8000" {
		t.Errorf("ListenAddr = %q, want :8000", got)
	}
}

const goodToken = "0123456789abcdef0123456789abcdef"

func TestHelperSettings(t *testing.T) {
	cfg, err := Parse(env(map[string]string{
		"UMBRA_LISTEN":           " 127.0.0.1:0 ",
		"UMBRA_ADDR_FILE":        "/run/umbra/addr",
		"UMBRA_LAUNCH_TOKEN":     goodToken,
		"UMBRA_EXIT_WITH_PARENT": "yes",
		"UMBRA_HOLD_UNTIL_VPN":   "true",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:0" || cfg.ListenAddr() != "127.0.0.1:0" || cfg.AddrFile != "/run/umbra/addr" ||
		cfg.LaunchToken != goodToken || !cfg.ExitWithParent || !cfg.HoldUntilVPN {
		t.Errorf("parsed = %+v", cfg)
	}
	for _, ok := range []string{"127.0.0.1:7979", "[::1]:0", ":0", "0.0.0.0:65535", "localhost:8080"} {
		if _, err := Parse(env(map[string]string{"UMBRA_LISTEN": ok})); err != nil {
			t.Errorf("UMBRA_LISTEN=%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"127.0.0.1", "7979", "127.0.0.1:x", "127.0.0.1:65536", "127.0.0.1:-1", "::1:80"} {
		if _, err := Parse(env(map[string]string{"UMBRA_LISTEN": bad})); err == nil || !strings.Contains(err.Error(), "UMBRA_LISTEN") {
			t.Errorf("UMBRA_LISTEN=%q: want an error, got %v", bad, err)
		}
	}
	if _, err := Parse(env(map[string]string{"UMBRA_EXIT_WITH_PARENT": "sometimes"})); err == nil || !strings.Contains(err.Error(), "UMBRA_EXIT_WITH_PARENT") {
		t.Errorf("bad UMBRA_EXIT_WITH_PARENT: %v", err)
	}
	for _, off := range []string{"", "0", "false", "no"} {
		if cfg, err := Parse(env(map[string]string{"UMBRA_EXIT_WITH_PARENT": off})); err != nil || cfg.ExitWithParent {
			t.Errorf("UMBRA_EXIT_WITH_PARENT=%q: %v %v", off, cfg.ExitWithParent, err)
		}
		if cfg, err := Parse(env(map[string]string{"UMBRA_HOLD_UNTIL_VPN": off})); err != nil || cfg.HoldUntilVPN {
			t.Errorf("UMBRA_HOLD_UNTIL_VPN=%q: %v %v", off, cfg.HoldUntilVPN, err)
		}
	}
	if _, err := Parse(env(map[string]string{"UMBRA_HOLD_UNTIL_VPN": "maybe"})); err == nil || !strings.Contains(err.Error(), "UMBRA_HOLD_UNTIL_VPN") {
		t.Errorf("bad UMBRA_HOLD_UNTIL_VPN: %v", err)
	}
}

// Umbra refuses to start with a launch token it can't keep to loopback, or
// one too short to be safe, and never says what the token was.
func TestLaunchTokenNeedsLoopbackAndLength(t *testing.T) {
	for _, loopback := range []string{"127.0.0.1:0", "127.0.0.5:7979", "[::1]:0", "[::ffff:127.0.0.1]:0"} {
		if _, err := Parse(env(map[string]string{"UMBRA_LISTEN": loopback, "UMBRA_LAUNCH_TOKEN": goodToken})); err != nil {
			t.Errorf("UMBRA_LISTEN=%q: %v", loopback, err)
		}
	}
	for _, listen := range []string{"", ":0", "0.0.0.0:0", "[::]:0", "192.168.1.5:0", "localhost:0"} {
		_, err := Parse(env(map[string]string{"UMBRA_LISTEN": listen, "UMBRA_LAUNCH_TOKEN": goodToken}))
		if err == nil || !strings.Contains(err.Error(), "UMBRA_LAUNCH_TOKEN needs UMBRA_LISTEN") {
			t.Errorf("UMBRA_LISTEN=%q: want refusal, got %v", listen, err)
		} else if strings.Contains(err.Error(), goodToken) {
			t.Errorf("the error shows the token: %v", err)
		}
	}
	short := goodToken[:31]
	_, err := Parse(env(map[string]string{"UMBRA_LISTEN": "127.0.0.1:0", "UMBRA_LAUNCH_TOKEN": short}))
	if err == nil || !strings.Contains(err.Error(), "at least 32") {
		t.Errorf("short token: %v", err)
	} else if strings.Contains(err.Error(), short) {
		t.Errorf("the error shows the token: %v", err)
	}
}

// UMBRA_SHARE_ANYWHERE is off unless set, and needs the launch token:
// only the app that started Umbra may use it, so without a token it would
// silently do nothing.
func TestShareAnywhere(t *testing.T) {
	if cfg, err := Parse(env(nil)); err != nil || cfg.ShareAnywhere {
		t.Errorf("default: %v %v", cfg.ShareAnywhere, err)
	}
	for _, off := range []string{"", "0", "false", "no"} {
		if cfg, err := Parse(env(map[string]string{"UMBRA_SHARE_ANYWHERE": off})); err != nil || cfg.ShareAnywhere {
			t.Errorf("UMBRA_SHARE_ANYWHERE=%q: %v %v", off, cfg.ShareAnywhere, err)
		}
	}
	cfg, err := Parse(env(map[string]string{"UMBRA_LISTEN": "127.0.0.1:0", "UMBRA_LAUNCH_TOKEN": goodToken, "UMBRA_SHARE_ANYWHERE": "true"}))
	if err != nil || !cfg.ShareAnywhere {
		t.Errorf("with a launch token: %v %v", cfg.ShareAnywhere, err)
	}
	if _, err := Parse(env(map[string]string{"UMBRA_SHARE_ANYWHERE": "true"})); err == nil || !strings.Contains(err.Error(), "UMBRA_SHARE_ANYWHERE needs UMBRA_LAUNCH_TOKEN") {
		t.Errorf("without a launch token: %v", err)
	}
	if _, err := Parse(env(map[string]string{"UMBRA_SHARE_ANYWHERE": "maybe"})); err == nil || !strings.Contains(err.Error(), "UMBRA_SHARE_ANYWHERE must be true or false") {
		t.Errorf("bad UMBRA_SHARE_ANYWHERE: %v", err)
	}
}
