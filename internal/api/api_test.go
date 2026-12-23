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
	// auth is the auth service, for setting a launch token (launch_test.go).
	auth *auth.Service
	// out is everything logged, debug lines too, as it would reach stdout
	// (desktop_test.go checks no ticket gets there).
	out *syncBuffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, nil)
}

// newEnvWith is newEnv with a chance to set up the torrent service before
// the engine first starts (as serve does for UMBRA_HOLD_UNTIL_VPN).
func newEnvWith(t *testing.T, before func(*torrents.Service)) *env {
	t.Helper()
	db := storetest.New(t)
	box, err := secrets.New("test-secret-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	logBuf := logs.NewBuffer()
	out := &syncBuffer{}
	logger := slog.New(logBuf.Handler(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug})))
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
	if before != nil {
		before(svc)
	}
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
		Logger:    logger,
		Identify:  a.Identify,
		CheckHost: a.CheckHost,
		Desktop: func(next http.Handler) http.Handler {
			return DesktopStart(a, "", logger, next)
		},
		API: Router(Deps{
			Settings: st, Auth: a, Preferences: preferences, Events: broker,
			Torrents: svc, Feed: feed,
			Logger: logger, Logs: logBuf, Mailer: mailer, Store: db, DataDir: t.TempDir(), StartedAt: time.Now(), Version: "test",
		}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &env{srv: srv, settings: st, browser: &http.Client{Jar: jar}, logs: logBuf, logger: logger, mailer: mailer, prefs: preferences, auth: a, out: out}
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
	if _, there := status["loopbackOnly"]; there {
		t.Errorf("loopbackOnly sent by an Umbra that isn't kept on this computer: %v", status)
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

// testVPNConf is a WireGuard config for a server on this computer that
// isn't there: the engine starts behind it and stays connecting, reaching
// nothing beyond 127.0.0.1.
const testVPNConf = "[Interface]\nPrivateKey = yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=\nAddress = 10.2.0.2/32\n\n" +
	"[Peer]\nPublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=\nEndpoint = 127.0.0.1:9\nAllowedIPs = 0.0.0.0/0\n"

// Saved VPNs (M9): added, listed without their configs, each with its own
// forwarded port, edited, put in use, ordered and removed, with switching
// set; unknown ids are 404s and bad input is explained.
func TestSavedVPNs(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	type profile struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		InUse         bool   `json:"inUse"`
		Endpoint      string `json:"endpoint"`
		ForwardedPort int    `json:"forwardedPort"`
	}
	type status struct {
		Configured    bool      `json:"configured"`
		ForwardedPort int       `json:"forwardedPort"`
		Saved         []profile `json:"saved"`
		Failover      struct {
			Enabled bool `json:"enabled"`
			Minutes int  `json:"minutes"`
		} `json:"failover"`
	}
	var er struct {
		Fields map[string]string `json:"fields"`
	}
	conf, _ := json.Marshal(testVPNConf)
	get := func() (st status) {
		t.Helper()
		var raw json.RawMessage
		if c := e.do(t, "GET", "/vpn", "", &raw); c != 200 {
			t.Fatalf("GET /vpn: %d", c)
		}
		if strings.Contains(string(raw), "yAnz5TF") || strings.Contains(string(raw), "PrivateKey") {
			t.Fatal("GET /vpn shows a private key")
		}
		_ = json.Unmarshal(raw, &st)
		return st
	}

	if st := get(); st.Configured || len(st.Saved) != 0 || st.Failover.Enabled || st.Failover.Minutes != 5 {
		t.Errorf("before any VPN: %+v", st)
	}
	if c := e.do(t, "POST", "/vpn/configs", `{"config":"nonsense","forwardedPort":80}`, &er); c != 422 || er.Fields["config"] == "" || er.Fields["port"] == "" {
		t.Errorf("a bad config: %d %+v", c, er)
	}
	var a, b profile
	if c := e.do(t, "POST", "/vpn/configs", `{"config":`+string(conf)+`,"forwardedPort":41234}`, &a); c != 201 || a.Name != "127.0.0.1" || !a.InUse || a.Endpoint != "127.0.0.1:9" {
		t.Fatalf("add: %d %+v", c, a)
	}
	if c := e.do(t, "POST", "/vpn/configs", `{"config":`+string(conf)+`,"name":"Backup"}`, &b); c != 201 || b.InUse || b.Name != "Backup" {
		t.Fatalf("add a second: %d %+v", c, b)
	}
	if st := get(); !st.Configured || len(st.Saved) != 2 || st.ForwardedPort != 41234 || st.Saved[0].ForwardedPort != 41234 || st.Saved[1].ForwardedPort != 0 {
		t.Errorf("two saved: %+v", st)
	}

	if c := e.do(t, "PATCH", "/vpn/configs/"+b.ID, `{"forwardedPort":52000,"name":"Zurich"}`, nil); c != 204 {
		t.Errorf("edit: %d", c)
	}
	if c := e.do(t, "PATCH", "/vpn/configs/"+b.ID, `{"forwardedPort":5}`, &er); c != 422 || er.Fields["port"] == "" {
		t.Errorf("port 5: %d %+v", c, er)
	}
	if c := e.do(t, "POST", "/vpn/configs/"+b.ID+"/use", "", nil); c != 204 {
		t.Errorf("use: %d", c)
	}
	if st := get(); st.ForwardedPort != 52000 || !st.Saved[1].InUse || st.Saved[1].Name != "Zurich" || st.Saved[0].InUse {
		t.Errorf("after using the second: %+v", st)
	}

	if c := e.do(t, "PUT", "/vpn/order", `{"ids":["`+b.ID+`"]}`, &er); c != 422 || er.Fields["ids"] == "" {
		t.Errorf("an order missing one: %d %+v", c, er)
	}
	if c := e.do(t, "PUT", "/vpn/order", `{"ids":["`+b.ID+`","`+a.ID+`"]}`, nil); c != 204 {
		t.Errorf("order: %d", c)
	}
	if st := get(); st.Saved[0].ID != b.ID {
		t.Errorf("after ordering: %+v", st.Saved)
	}
	if c := e.do(t, "PUT", "/vpn/failover", `{"enabled":true,"minutes":0}`, &er); c != 422 || er.Fields["minutes"] == "" {
		t.Errorf("0 minutes: %d %+v", c, er)
	}
	if c := e.do(t, "PUT", "/vpn/failover", `{"enabled":true,"minutes":10}`, nil); c != 204 {
		t.Errorf("failover: %d", c)
	}
	if st := get(); !st.Failover.Enabled || st.Failover.Minutes != 10 {
		t.Errorf("failover: %+v", st.Failover)
	}

	for _, req := range [][2]string{{"PATCH", "/vpn/configs/nothere"}, {"DELETE", "/vpn/configs/nothere"}, {"POST", "/vpn/configs/nothere/use"}} {
		if c := e.do(t, req[0], req[1], `{"name":"x"}`, nil); c != 404 {
			t.Errorf("%s %s: %d, want 404", req[0], req[1], c)
		}
	}

	// Removing the one in use moves to the other; removing the last holds.
	if c := e.do(t, "DELETE", "/vpn/configs/"+b.ID, "", nil); c != 204 {
		t.Errorf("remove: %d", c)
	}
	if st := get(); len(st.Saved) != 1 || !st.Saved[0].InUse || st.ForwardedPort != 41234 {
		t.Errorf("after removing the one in use: %+v", st)
	}
	e.do(t, "DELETE", "/vpn/configs/"+a.ID, "", nil)
	var held map[string]any
	if e.do(t, "GET", "/vpn", "", &held); held["state"] != "held" || held["configured"] != false || held["heldReason"] != "vpnRemoved" {
		t.Errorf("after removing the last: %v", held)
	}
	var tr map[string]any
	if e.do(t, "GET", "/transfer", "", &tr); tr["vpn"] != "held" || tr["vpnHeldReason"] != "vpnRemoved" {
		t.Errorf("the top bar after removing the last: %v", tr)
	}
	// Held, so a torrent's web address isn't fetched, and the Add dialog
	// says what to do.
	expectNoFetch(t, e, "The VPN was removed, so nothing is downloaded: add a VPN in Settings → VPN, or choose to start without one")
}

// expectNoFetch adds a torrent by its web address while held: refused with
// these words, and the address never asked.
func expectNoFetch(t *testing.T, e *env, words string) {
	t.Helper()
	asked := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()
	var er struct {
		Fields map[string]string `json:"fields"`
	}
	if c := e.do(t, "POST", "/torrents/inspect", `{"url":"`+srv.URL+`/x.torrent"}`, &er); c != 422 || !strings.Contains(er.Fields["url"], words) {
		t.Errorf("add by address while held: %d %+v", c, er)
	}
	if asked {
		t.Error("the address was fetched while held")
	}
}

// UMBRA_HOLD_UNTIL_VPN (the Mac app): a new install is held, and both the
// VPN page and the top bar's totals say why, so a client can word it
// ("no VPN yet", not "the VPN was removed"). "Start without VPN" releases
// it; so does adding a VPN.
func TestANewInstallHeldUntilAVPNSaysWhy(t *testing.T) {
	hold := func(s *torrents.Service) { s.HoldUntilVPN() }
	vpnAndTransfer := func(e *env) (vpn, tr map[string]any) {
		t.Helper()
		if c := e.do(t, "GET", "/vpn", "", &vpn); c != 200 {
			t.Fatalf("GET /vpn: %d", c)
		}
		if c := e.do(t, "GET", "/transfer", "", &tr); c != 200 {
			t.Fatalf("GET /transfer: %d", c)
		}
		return vpn, tr
	}

	e := newEnvWith(t, hold)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	vpn, tr := vpnAndTransfer(e)
	msg, _ := vpn["message"].(string)
	if vpn["state"] != "held" || vpn["heldReason"] != "noVpnYet" || vpn["configured"] != false ||
		!strings.Contains(msg, "No VPN is set up yet") {
		t.Errorf("a new install: %v", vpn)
	}
	if tr["vpn"] != "held" || tr["vpnHeldReason"] != "noVpnYet" {
		t.Errorf("a new install's top bar: %v", tr)
	}
	expectNoFetch(t, e, "No VPN is set up yet, so nothing is downloaded")
	if c := e.do(t, "POST", "/vpn/start-without", "", nil); c != 204 {
		t.Fatalf("start without: %d", c)
	}
	vpn, tr = vpnAndTransfer(e)
	if _, ok := vpn["heldReason"]; vpn["state"] != "none" || ok {
		t.Errorf("after start without: %v", vpn)
	}
	if _, ok := tr["vpnHeldReason"]; tr["vpn"] != "none" || ok {
		t.Errorf("the top bar after start without: %v", tr)
	}

	e = newEnvWith(t, hold)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	conf, _ := json.Marshal(testVPNConf)
	if c := e.do(t, "POST", "/vpn/configs", `{"config":`+string(conf)+`}`, nil); c != 201 {
		t.Fatalf("add a VPN: %d", c)
	}
	vpn, tr = vpnAndTransfer(e)
	if _, ok := vpn["heldReason"]; vpn["state"] == "held" || vpn["state"] == "none" || ok {
		t.Errorf("after adding a VPN: %v", vpn)
	}
	if _, ok := tr["vpnHeldReason"]; tr["vpn"] == "held" || ok {
		t.Errorf("the top bar after adding a VPN: %v", tr)
	}

	// The setting off: a new install runs without a VPN, as always.
	e = newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	vpn, tr = vpnAndTransfer(e)
	if _, ok := vpn["heldReason"]; vpn["state"] != "none" || ok || tr["vpn"] != "none" {
		t.Errorf("a new install without the setting: %v %v", vpn, tr)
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
