package qbt

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/settings"
)

// The qBittorrent API's security, all in one place (docs/m3-plan.md, step
// 7). What opens /api/v2 is the app password (Settings → Security), sent
// by login, HTTP Basic or Bearer, or an address on the bypass list;
// nothing else does:
//
//   - no password: every address but auth/login is refused
//     (TestEveryAddressNeedsSigningIn);
//   - the wrong password, the account's password, the native API key and
//     the web UI's session (TestOnlyTheAppPasswordOpensIt,
//     TestAWrongAppPasswordIsRefused);
//   - many wrong tries lock nobody out, the right password still works
//     (TestWrongTriesLockNobodyOut);
//   - sessions end on logout, on a new app password and after an hour
//     unused (TestSessionsEnd);
//   - the bypass list, and a forged X-Forwarded-For (TestBypassList);
//   - the native API's launch token, even over loopback
//     (TestTheLaunchTokenDoesNotOpenIt), and a desktop app window's desktop
//     session (TestADesktopSessionDoesNotOpenIt);
//   - the bypass list while a launch token is set
//     (TestTheBypassListIsIgnoredWithALaunchToken);
//   - a page on another site (TestAnotherSitesPageIsRefused);
//   - no answer gives away a secret (TestNoAnswerHoldsASecret).

// Every address but auth/login answers 403 to a caller with nothing, as
// qBittorrent does, whatever the method. Walking the router means a new
// address can't be added outside the signed-in group by mistake.
func TestEveryAddressNeedsSigningIn(t *testing.T) {
	e := newEnv(t)
	routes, ok := e.router.(chi.Routes)
	if !ok {
		t.Fatalf("the router is a %T, not chi's", e.router)
	}
	walked := map[string]bool{}
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if route == "/auth/login" {
			return nil
		}
		walked[method+" "+route] = true
		if code, body, _ := e.call(t, method, route); code != http.StatusForbidden {
			t.Errorf("%s %s with nothing: %d %q, want 403", method, route, code, body)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The walk reached the addresses that matter most.
	for _, r := range []string{
		"POST /torrents/add", "POST /torrents/delete", "POST /app/setPreferences", "GET /app/preferences",
		"GET /sync/maindata", "POST /torrents/setLocation", "POST /auth/logout",
	} {
		if !walked[r] {
			t.Errorf("the walk missed %s (of %d)", r, len(walked))
		}
	}
}

// A wrong app password is refused however it's sent, with qBittorrent's
// answers: 401 for Basic and login, 403 for Bearer.
func TestAWrongAppPasswordIsRefused(t *testing.T) {
	e := newEnv(t)
	app := e.settings.Security().AppPassword
	wrong := strings.Repeat("0", len(app))
	for name, c := range map[string]struct {
		headers []string
		want    int
	}{
		"Basic":                                {[]string{"Authorization", basic("radarr", wrong)}, 401},
		"Bearer":                               {[]string{"Authorization", "Bearer " + wrong}, 403},
		"Basic, one letter off":                {[]string{"Authorization", basic("radarr", app[:len(app)-1]+"x")}, 401},
		"Basic, the right one in the username": {[]string{"Authorization", basic(app, "")}, 401},
		"Bearer, empty":                        {[]string{"Authorization", "Bearer "}, 403},
	} {
		if code, body, _ := e.call(t, "GET", "/torrents/info", c.headers...); code != c.want {
			t.Errorf("%s: %d %q, want %d", name, code, body, c.want)
		}
	}
	code, body, h := e.call(t, "POST", "/auth/login", "form", url.Values{"username": {"radarr"}, "password": {wrong}}.Encode())
	if code != 401 || body != "Unauthorized" || h.Get("Set-Cookie") != "" {
		t.Errorf("login with a wrong password: %d %q, cookie %q", code, body, h.Get("Set-Cookie"))
	}
}

// Wrong passwords never lock anyone out (unlike qBittorrent, whose ban
// shuts out every app behind the same proxy): the app password is 128
// random bits, too many to guess. After a stream of wrong tries from the
// same address, the right one still works at once.
func TestWrongTriesLockNobodyOut(t *testing.T) {
	e := newEnv(t)
	app := e.settings.Security().AppPassword
	for range 50 {
		e.call(t, "POST", "/auth/login", "form", "username=radarr&password=guess")
		e.call(t, "GET", "/app/version", "Authorization", basic("radarr", "guess"))
	}
	if code, _, _ := e.call(t, "GET", "/app/version", "Authorization", basic("radarr", app)); code != 200 {
		t.Errorf("the right password after 100 wrong ones: %d, want 200", code)
	}
	e.sid(t, app) // fails the test unless login still works
}

// No answer an app can get holds the app password, the API key or the
// account's password: not the preferences (qBittorrent's have a
// web_ui_password field and an API key), not the list, not sync/maindata.
func TestNoAnswerHoldsASecret(t *testing.T) {
	e := newEnv(t)
	e.add(t, "a-film", "radarr", "x")
	sec := e.settings.Security()
	app := basic("", sec.AppPassword)
	for _, path := range []string{
		"/app/preferences", "/app/buildInfo", "/torrents/info", "/sync/maindata", "/transfer/info",
		"/torrents/categories", "/torrents/tags",
	} {
		code, body, _ := e.call(t, "GET", path, "Authorization", app)
		if code != 200 {
			t.Errorf("%s: %d", path, code)
		}
		for name, secret := range map[string]string{
			"the app password": sec.AppPassword, "the API key": sec.APIKey, "the account's password": "a-good-password",
		} {
			if strings.Contains(body, secret) {
				t.Errorf("%s gives away %s", path, name)
			}
		}
	}
}

// Only the app password opens the qBittorrent API, by any of the three
// ways apps send it; the account's password, the native API key and the
// web UI's session don't. The answers are qBittorrent's.
func TestOnlyTheAppPasswordOpensIt(t *testing.T) {
	e := newEnv(t)
	sec := e.settings.Security()
	app := sec.AppPassword
	for _, c := range []struct {
		name    string
		headers []string
		want    int
	}{
		{"nothing", nil, 403},
		{"Basic, the app password", []string{"Authorization", basic("anyone", app)}, 200},
		{"Basic, no username", []string{"Authorization", basic("", app)}, 200},
		{"Bearer, the app password", []string{"Authorization", "Bearer " + app}, 200},
		{"Basic, the account's password", []string{"Authorization", basic("dan", "a-good-password")}, 401},
		{"Basic, the API key", []string{"Authorization", basic("dan", sec.APIKey)}, 401},
		{"Bearer, the API key", []string{"Authorization", "Bearer " + sec.APIKey}, 403},
		{"X-Api-Key, the API key", []string{"X-Api-Key", sec.APIKey}, 403},
		{"the web UI's session", []string{"Cookie", auth.SessionCookie + "=" + e.webSession}, 403},
		{"a made-up SID", []string{"Cookie", SessionCookie + "=k3J9zQpW0aXvT2bN7yLcR5mE"}, 403},
		{"Basic, garbage", []string{"Authorization", "Basic !!!"}, 401},
	} {
		code, body, _ := e.call(t, "GET", "/app/version", c.headers...)
		if code != c.want {
			t.Errorf("%s: %d %q, want %d", c.name, code, body, c.want)
		}
		if code == 200 && body != appVersion {
			t.Errorf("%s: version %q", c.name, body)
		}
	}
	// auth/login: an empty 204 with the cookie, or 401.
	if code, body, _ := e.call(t, "POST", "/auth/login", "form", "username=dan&password=a-good-password"); code != 401 || body != "Unauthorized" {
		t.Errorf("login with the account's password: %d %q", code, body)
	}
	sid := e.sid(t, app)
	if code, _, _ := e.call(t, "GET", "/app/version", "Cookie", SessionCookie+"="+sid); code != 200 {
		t.Errorf("with the session: %d", code)
	}
	if code, _, _ := e.call(t, "GET", "/auth/login"); code != 405 {
		t.Errorf("GET auth/login: %d, want 405", code)
	}
}

// The launch token (UMBRA_LAUNCH_TOKEN) lets the app that started Umbra
// into the native API only: here it is just another unknown header, over
// loopback (the test server's address) as anywhere.
func TestTheLaunchTokenDoesNotOpenIt(t *testing.T) {
	e := newEnv(t)
	const token = "launch-token-0123456789abcdef0123456789"
	e.auth.SetLaunchToken(token)
	for _, path := range []string{"/app/version", "/torrents/info", "/sync/maindata"} {
		if code, body, _ := e.call(t, "GET", path, auth.LaunchTokenHeader, token); code != 403 {
			t.Errorf("%s with the launch token: %d %q, want 403", path, code, body)
		}
	}
	if code, body, _ := e.call(t, "POST", "/auth/login", auth.LaunchTokenHeader, token, "form", "username=x&password="+token); code != 401 {
		t.Errorf("login with the launch token as the password: %d %q", code, body)
	}
}

// A desktop app window's desktop session (the launch owner, by a cookie)
// is for the native API only: here it is just an unknown cookie.
func TestADesktopSessionDoesNotOpenIt(t *testing.T) {
	e := newEnv(t)
	e.auth.SetLaunchToken("launch-token-0123456789abcdef0123456789")
	ticket, err := e.auth.NewDesktopTicket()
	if err != nil {
		t.Fatal(err)
	}
	desktop, err := e.auth.StartDesktopSession(ticket)
	if err != nil || desktop == "" {
		t.Fatalf("desktop session: %q %v", desktop, err)
	}
	for _, cookie := range []string{auth.SessionCookie + "=" + desktop, SessionCookie + "=" + desktop} {
		for _, path := range []string{"/app/version", "/torrents/info", "/sync/maindata"} {
			if code, body, _ := e.call(t, "GET", path, "Cookie", cookie); code != 403 {
				t.Errorf("%s with %s: %d %q, want 403", path, cookie, code, body)
			}
		}
	}
}

// A bypass list holding 127.0.0.1 lets nothing in while a launch token is
// set (an app's private helper), as in the native API; without one it does.
func TestTheBypassListIsIgnoredWithALaunchToken(t *testing.T) {
	e := newEnv(t)
	sec := e.settings.Security()
	if _, err := e.settings.SaveSecurity(context.Background(), settings.SecurityUpdate{
		LocalLoginEnabled: true, BypassNetworks: []string{"127.0.0.1/32"}, SessionDays: sec.SessionDays,
	}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.call(t, "GET", "/app/version"); code != 200 {
		t.Fatalf("bypass list, no launch token: %d", code)
	}
	e.auth.SetLaunchToken("launch-token-0123456789abcdef0123456789")
	if code, body, _ := e.call(t, "GET", "/app/version"); code != 403 {
		t.Errorf("bypass list with a launch token: %d %q, want 403", code, body)
	}
	// The app password still works.
	if code, _, _ := e.call(t, "GET", "/app/version", "Authorization", "Bearer "+sec.AppPassword); code != 200 {
		t.Errorf("app password with a launch token: %d", code)
	}
}

// A session ends on logout, on a new app password, and after an hour
// unused, as in qBittorrent; the apps then sign in again.
func TestSessionsEnd(t *testing.T) {
	e := newEnv(t)
	app := e.settings.Security().AppPassword
	works := func(sid string) bool {
		code, _, _ := e.call(t, "GET", "/app/version", "Cookie", SessionCookie+"="+sid)
		return code == 200
	}

	sid := e.sid(t, app)
	if code, _, _ := e.call(t, "POST", "/auth/logout", "Cookie", SessionCookie+"="+sid); code != 200 {
		t.Errorf("logout: %d", code)
	}
	if works(sid) {
		t.Error("a session works after logout")
	}

	sid = e.sid(t, app)
	if _, err := e.settings.RegenerateAppPassword(context.Background()); err != nil {
		t.Fatal(err)
	}
	if works(sid) {
		t.Error("a session works after the app password was replaced")
	}

	sid = e.sid(t, e.settings.Security().AppPassword)
	clock := time.Now()
	e.h.sessions.now = func() time.Time { return clock }
	clock = clock.Add(sessionTimeout - time.Minute)
	if !works(sid) {
		t.Error("a session ended before its hour")
	}
	clock = clock.Add(sessionTimeout - time.Minute) // used a minute ago: still alive
	if !works(sid) {
		t.Error("using a session didn't keep it alive")
	}
	clock = clock.Add(sessionTimeout + time.Second)
	if works(sid) {
		t.Error("a session outlived an hour unused")
	}
}

// The bypass list lets an address in with nothing, as in qBittorrent; a
// wrong password from it is still refused, and a forged X-Forwarded-For
// from outside the trusted proxies doesn't get in.
func TestBypassList(t *testing.T) {
	e := newEnv(t)
	if code, _, _ := e.call(t, "GET", "/app/version", "X-Forwarded-For", "127.0.0.1"); code != 403 {
		t.Fatalf("before the bypass list: %d", code)
	}
	save := func(bypass, proxies []string) {
		t.Helper()
		sec := e.settings.Security()
		_, err := e.settings.SaveSecurity(context.Background(), settings.SecurityUpdate{
			LocalLoginEnabled: true, BypassNetworks: bypass, TrustedProxies: proxies, SessionDays: sec.SessionDays,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	save([]string{"127.0.0.1"}, nil)
	if code, _, _ := e.call(t, "GET", "/app/version"); code != 200 {
		t.Errorf("from the bypass list: %d", code)
	}
	if code, _, _ := e.call(t, "GET", "/app/version", "Authorization", basic("dan", "wrong")); code != 401 {
		t.Errorf("a wrong password from the bypass list: %d, want 401", code)
	}
	if code, _, _ := e.call(t, "POST", "/auth/login", "form", "username=x&password=y"); code != 204 {
		t.Errorf("login from the bypass list: %d, want 204", code)
	}

	// Only 10.9.9.9 is bypassed; the test's requests come from 127.0.0.1,
	// claiming to be 10.9.9.9. Believed only from a trusted proxy.
	save([]string{"10.9.9.9"}, nil)
	if code, _, _ := e.call(t, "GET", "/app/version", "X-Forwarded-For", "10.9.9.9"); code != 403 {
		t.Errorf("a forged X-Forwarded-For: %d, want 403", code)
	}
	save([]string{"10.9.9.9"}, []string{"127.0.0.1"})
	if code, _, _ := e.call(t, "GET", "/app/version", "X-Forwarded-For", "10.9.9.9"); code != 200 {
		t.Errorf("X-Forwarded-For from a trusted proxy: %d, want 200", code)
	}
}

// A page on another site, open in a browser, can't sign in or change
// anything, even from the bypass list. Reading stays possible (the
// browser keeps the answer from that page).
func TestAnotherSitesPageIsRefused(t *testing.T) {
	e := newEnv(t)
	app := e.settings.Security().AppPassword
	for _, h := range [][]string{
		{"Origin", "https://evil.example"},
		{"Sec-Fetch-Site", "cross-site"},
	} {
		code, _, _ := e.call(t, "POST", "/auth/login", "form", "username=x&password="+app, h[0], h[1])
		if code != 401 {
			t.Errorf("login with %s: %d, want 401", h[0], code)
		}
		code, _, _ = e.call(t, "POST", "/app/version", "Authorization", basic("", app), h[0], h[1])
		if code != 401 {
			t.Errorf("POST with %s: %d, want 401", h[0], code)
		}
	}
	// Umbra's own pages (an alternative web UI served by it) are fine.
	host := strings.TrimPrefix(e.srv.URL, "http://")
	if code, _, _ := e.call(t, "POST", "/app/version", "Authorization", basic("", app), "Origin", "http://"+host); code != 200 {
		t.Errorf("same-origin POST: %d", code)
	}
}
