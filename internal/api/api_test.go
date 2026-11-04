package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/events"
	"github.com/saltglass/umbra/internal/logs"
	"github.com/saltglass/umbra/internal/prefs"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/server"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store/storetest"
	"github.com/saltglass/umbra/internal/torrents"
)

type env struct {
	srv      *httptest.Server
	settings *settings.Service
	browser  *http.Client
	// logs is the Logs page's buffer; logger writes into it.
	logs   *logs.Buffer
	logger *slog.Logger
	// mailer stands in for the mail server (notifications_test.go).
	mailer *fakeMailer
	// prefs is the preferences store, for writing what an older version saved.
	prefs *prefs.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := storetest.New(t)
	box, err := secrets.New("test-secret-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	logBuf := logs.NewBuffer()
	logger := slog.New(logBuf.Handler(slog.DiscardHandler))
	st, err := settings.New(context.Background(), db, box, logger)
	if err != nil {
		t.Fatal(err)
	}
	a := auth.New(db, st, logger)
	svc := torrents.NewService(t.TempDir(), st, logger)
	svc.SetTune(func(c *engine.Config) {
		c.ListenPort, c.ListenHost = 0, "127.0.0.1"
		c.DHT, c.PEX = false, false
	})
	svc.Apply(torrents.WantedFrom(st))
	// As the app's own loop does (torrents.Service.Run), at once.
	st.OnChange(func(string) { svc.Apply(torrents.WantedFrom(st)) })
	t.Cleanup(svc.Close)
	broker := events.NewBroker()
	feed := NewFeed(svc, broker)
	feedCtx, stopFeed := context.WithCancel(context.Background())
	t.Cleanup(stopFeed)
	go feed.Run(feedCtx)
	mailer := &fakeMailer{}
	preferences := prefs.New(db)
	h := server.New(server.Options{
		Logger:   logger,
		Identify: a.Identify,
		API: Router(Deps{
			Settings: st, Auth: a, Preferences: preferences, Events: broker,
			Torrents: svc, Feed: feed,
			Logger: logger, Logs: logBuf, Mailer: mailer, Store: db, DataDir: t.TempDir(), StartedAt: time.Now(), Version: "test",
		}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &env{srv: srv, settings: st, browser: &http.Client{Jar: jar}, logs: logBuf, logger: logger, mailer: mailer, prefs: preferences}
}

// do sends a request as the browser (with its cookies) and decodes a JSON
// answer into out when given.
func (e *env) do(t *testing.T, method, path, body string, out any, headers ...string) int {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := e.browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, b)
		}
	}
	return resp.StatusCode
}

func TestSetupSignInAndOut(t *testing.T) {
	e := newEnv(t)

	var st map[string]any
	if c := e.do(t, "GET", "/auth/state", "", &st); c != 200 || st["setupRequired"] != true || st["authenticated"] != false {
		t.Fatalf("fresh state %d %v", c, st)
	}
	if c := e.do(t, "GET", "/system/status", "", nil); c != 401 {
		t.Errorf("status before sign-in: %d, want 401", c)
	}
	if c := e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"short"}`, nil); c != 422 {
		t.Errorf("weak password: %d, want 422", c)
	}
	if c := e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil); c != 204 {
		t.Fatalf("setup: %d", c)
	}
	if c := e.do(t, "POST", "/auth/setup", `{"username":"x","password":"another-password"}`, nil); c != 409 {
		t.Errorf("second setup: %d, want 409", c)
	}
	var status map[string]any
	if c := e.do(t, "GET", "/system/status", "", &status); c != 200 || status["version"] != "test" {
		t.Errorf("status after setup: %d %v", c, status)
	}
	if c := e.do(t, "POST", "/auth/logout", "", nil); c != 204 {
		t.Errorf("logout: %d", c)
	}
	if c := e.do(t, "GET", "/system/status", "", nil); c != 401 {
		t.Errorf("status after logout: %d, want 401", c)
	}
	if c := e.do(t, "POST", "/auth/login", `{"username":"dan","password":"wrong-password"}`, nil); c != 401 {
		t.Errorf("wrong password: %d", c)
	}
	if c := e.do(t, "POST", "/auth/login", `{"username":"DAN","password":"a-good-password"}`, nil); c != 204 {
		t.Errorf("login: %d", c)
	}
	if c := e.do(t, "POST", "/auth/password", `{"currentPassword":"nope","newPassword":"brand-new-password"}`, nil); c != 403 {
		t.Errorf("wrong current password: %d, want 403", c)
	}
	if c := e.do(t, "POST", "/auth/password", `{"currentPassword":"a-good-password","newPassword":"brand-new-password"}`, nil); c != 204 {
		t.Errorf("change password: %d", c)
	}
}

func TestAPIKey(t *testing.T) {
	e := newEnv(t)
	key := e.settings.Security().APIKey
	anon := &http.Client{}
	e.browser = anon
	if c := e.do(t, "GET", "/system/status", "", nil, "X-Api-Key", key); c != 200 {
		t.Errorf("right key: %d", c)
	}
	var er map[string]any
	if c := e.do(t, "GET", "/system/status", "", &er, "X-Api-Key", "wrong"); c != 401 || er["code"] != "invalid_api_key" {
		t.Errorf("wrong key: %d %v", c, er)
	}
	var got map[string]string
	if c := e.do(t, "POST", "/settings/security/api-key", "", &got, "X-Api-Key", key); c != 200 || got["apiKey"] == key {
		t.Fatalf("regenerate: %d %v", c, got)
	}
	if c := e.do(t, "GET", "/system/status", "", nil, "X-Api-Key", key); c != 401 {
		t.Errorf("old key still works: %d", c)
	}
}

// The app password is for the qBittorrent API only: here it's shown and
// replaced, never accepted in place of the API key.
func TestAppPassword(t *testing.T) {
	e := newEnv(t)
	key, app := e.settings.Security().APIKey, e.settings.Security().AppPassword
	e.browser = &http.Client{}
	var sec map[string]any
	if c := e.do(t, "GET", "/settings/security", "", &sec, "X-Api-Key", key); c != 200 || sec["appPassword"] != app {
		t.Errorf("security: %d, appPassword %v", c, sec["appPassword"])
	}
	if c := e.do(t, "GET", "/system/status", "", nil, "X-Api-Key", app); c != 401 {
		t.Errorf("the app password as the API key: %d, want 401", c)
	}
	var got map[string]string
	if c := e.do(t, "POST", "/settings/security/app-password", "", &got, "X-Api-Key", key); c != 200 || got["appPassword"] == app || len(got["appPassword"]) != 32 {
		t.Fatalf("regenerate: %d %v", c, got)
	}
	if e.settings.Security().AppPassword != got["appPassword"] || e.settings.Security().APIKey != key {
		t.Error("the new app password isn't the one in force, or the API key changed")
	}
}

func TestCrossSiteWritesRefused(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	c := e.do(t, "PUT", "/me/preferences", `{"theme":"light"}`, nil, "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example")
	if c != 403 {
		t.Errorf("cross-site write: %d, want 403", c)
	}
}

func TestPreferences(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)

	var p map[string]any
	if c := e.do(t, "GET", "/me/preferences", "", &p); c != 200 || len(p) != 0 {
		t.Fatalf("unsaved: %d %v", c, p)
	}
	good := `{"theme":"light","columns":[{"id":"name","width":300},{"id":"progress"}],"sort":{"column":"addedAt","desc":true},"detailPanelHeight":300}`
	if c := e.do(t, "PUT", "/me/preferences", good, nil); c != 200 {
		t.Fatalf("save: %d", c)
	}
	e.do(t, "GET", "/me/preferences", "", &p)
	if p["theme"] != "light" || len(p["columns"].([]any)) != 2 {
		t.Errorf("read back %v", p)
	}

	for name, bad := range map[string]string{
		"unknown field":   `{"colour":"red"}`,
		"unknown theme":   `{"theme":"pink"}`,
		"unknown column":  `{"columns":[{"id":"nope"}]}`,
		"duplicate":       `{"columns":[{"id":"name"},{"id":"name"}]}`,
		"panel too short": `{"detailPanelHeight":10}`,
	} {
		if c := e.do(t, "PUT", "/me/preferences", bad, nil); c != 400 && c != 422 {
			t.Errorf("%s: %d, want 400 or 422", name, c)
		}
	}
}

// The Appearance choices are saved and read back; a made-up font, corner
// style or colour is refused.
func TestPreferencesLook(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)

	good := `{"look":{"accent":"#1F5FA8","corners":"round","fontInterface":"inter","fontHeadings":"interface","fontNumbers":"device"}}`
	if c := e.do(t, "PUT", "/me/preferences", good, nil); c != 200 {
		t.Fatalf("save: %d", c)
	}
	var p map[string]any
	e.do(t, "GET", "/me/preferences", "", &p)
	look, _ := p["look"].(map[string]any)
	if look["accent"] != "#1F5FA8" || look["fontHeadings"] != "interface" {
		t.Errorf("read back %v", p)
	}

	for name, bad := range map[string]string{
		"looks are gone":     `{"look":{"preset":"paper"}}`,
		"colour name":        `{"look":{"accent":"red"}}`,
		"short colour":       `{"look":{"accent":"#fff"}}`,
		"colour with script": `{"look":{"accent":"#c8391a;background:url(x)"}}`,
		"unknown corners":    `{"look":{"corners":"pointy"}}`,
		"unknown font":       `{"look":{"fontInterface":"comic-sans"}}`,
		"font in wrong slot": `{"look":{"fontNumbers":"newsreader"}}`,
		"unknown look field": `{"look":{"shadow":"deep"}}`,
	} {
		if c := e.do(t, "PUT", "/me/preferences", bad, nil); c != 400 && c != 422 {
			t.Errorf("%s: %d, want 400 or 422", name, c)
		}
	}
}

// Preferences saved by an older version come back without the fields the
// spec no longer has (look.preset, gone in 0.2.0), so the browser, which
// sends back what it read, can still save.
func TestPreferencesDropFieldsNoLongerInTheSpec(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	var me map[string]any
	e.do(t, "GET", "/auth/state", "", &me)
	user, _ := me["user"].(map[string]any)
	id, _ := user["id"].(float64)
	old := `{"theme":"dark","look":{"preset":"classic","accent":"#8b5cf6"}}`
	if err := e.prefs.Put(context.Background(), prefs.UserOwner(int64(id)), json.RawMessage(old)); err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	e.do(t, "GET", "/me/preferences", "", &p)
	look, _ := p["look"].(map[string]any)
	if _, ok := look["preset"]; ok || look["accent"] != "#8b5cf6" || p["theme"] != "dark" {
		t.Fatalf("read back %v", p)
	}
	body, _ := json.Marshal(p)
	if c := e.do(t, "PUT", "/me/preferences", string(body), nil); c != 200 {
		t.Errorf("saving what was read: %d", c)
	}
}

func TestSecuritySettings(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	var s map[string]any
	body := `{"localLoginEnabled":true,"bypassNetworks":["192.168.1.5"],"trustedProxies":[],"sessionDays":7}`
	if c := e.do(t, "PUT", "/settings/security", body, &s); c != 200 {
		t.Fatalf("save: %d %v", c, s)
	}
	if s["bypassNetworks"].([]any)[0] != "192.168.1.5/32" {
		t.Errorf("saved %v", s)
	}
	var er map[string]any
	if c := e.do(t, "PUT", "/settings/security", `{"localLoginEnabled":true,"bypassNetworks":["x"],"trustedProxies":[],"sessionDays":7}`, &er); c != 422 {
		t.Errorf("bad network: %d %v", c, er)
	}
}

// The VPN's forwarded port is set, shown with the VPN's status, checked,
// and turned off with 0.
func TestVPNForwardedPort(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	if c := e.do(t, "PUT", "/vpn/port-forwarding", `{"port":41234}`, nil); c != 204 {
		t.Fatalf("save: %d", c)
	}
	var v map[string]any
	if e.do(t, "GET", "/vpn", "", &v); v["forwardedPort"] != float64(41234) {
		t.Errorf("status: %v", v)
	}
	var er struct {
		Fields map[string]string `json:"fields"`
	}
	if c := e.do(t, "PUT", "/vpn/port-forwarding", `{"port":80}`, &er); c != 422 || er.Fields["port"] == "" {
		t.Errorf("port 80: %d %+v", c, er)
	}
	e.do(t, "PUT", "/vpn/port-forwarding", `{"port":0}`, nil)
	v = nil
	if e.do(t, "GET", "/vpn", "", &v); v["forwardedPort"] != nil {
		t.Errorf("off, still shows %v", v["forwardedPort"])
	}
}

// The map of public operations in api.go must match `security: []` in the
// spec, so neither can open an endpoint the other doesn't know about.
func TestPublicOperationsMatchSpec(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	inSpec := map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if op.Security != nil && len(*op.Security) == 0 {
				inSpec[method+" "+path] = true
			}
		}
	}
	for k := range inSpec {
		if !publicOperations[k] {
			t.Errorf("%s is public in the spec but not in publicOperations", k)
		}
	}
	for k := range publicOperations {
		if !inSpec[k] {
			t.Errorf("%s is in publicOperations but not marked security: [] in the spec", k)
		}
	}
}
