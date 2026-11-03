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
