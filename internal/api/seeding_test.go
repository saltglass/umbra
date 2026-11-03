package api

import "testing"

// Settings → Seeding: no goals at first; goals saved and read back; a
// category's own limits kept with it.
func TestSeedingSettings(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	var s map[string]any
	if c := e.do(t, "GET", "/settings/seeding", "", &s); c != 200 || s["ratio"] != nil || s["seedingMinutes"] != nil {
		t.Errorf("defaults: %d %v", c, s)
	}
	if c := e.do(t, "PUT", "/settings/seeding", `{"ratio":1.5,"seedingMinutes":null,"inactiveMinutes":60}`, &s); c != 200 || s["ratio"] != 1.5 || s["inactiveMinutes"] != 60.0 {
		t.Errorf("saved: %d %v", c, s)
	}
	if c := e.do(t, "PUT", "/settings/seeding", `{"ratio":-3,"seedingMinutes":null,"inactiveMinutes":null}`, nil); c != 422 {
		t.Errorf("a negative ratio: %d, want 422", c)
	}
	var d struct {
		Categories []map[string]any `json:"categories"`
	}
	if c := e.do(t, "PUT", "/settings/downloads", `{"categories":[{"name":"tv","folder":"","ratio":-1,"seedingMinutes":600,"downloadLimitKBs":100}]}`, &d); c != 200 {
		t.Fatalf("categories: %d", c)
	}
	if got := d.Categories[0]; got["ratio"] != -1.0 || got["seedingMinutes"] != 600.0 || got["downloadLimitKBs"] != 100.0 || got["inactiveMinutes"] != nil {
		t.Errorf("tv: %v", got)
	}
}
