package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/server"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/ui"
)

// Signing a desktop app's window in (auth/desktop.go): the app swaps its
// launch token for a ticket, the window opens /desktop/start with it and
// gets a desktop session's cookie.

// syncBuffer is a bytes.Buffer safe for the server's goroutines to log to.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// window is the app's web view: its own cookies, and it doesn't follow
// redirects, so each step can be checked.
type window struct {
	e      *env
	client *http.Client
}

func newWindow(e *env) *window {
	jar, _ := cookiejar.New(nil)
	return &window{e: e, client: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// send fetches a path from the server's root, with optional header pairs.
func (w *window) send(t *testing.T, method, path string, headers ...string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, w.e.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := w.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// ticket asks for a ticket with the launch token, as the app does.
func (e *env) ticket(t *testing.T) gen.DesktopTicket {
	t.Helper()
	var tk gen.DesktopTicket
	if c := e.do(t, "POST", "/auth/desktop-ticket", "", &tk, auth.LaunchTokenHeader, launchToken); c != 200 {
		t.Fatalf("ticket: %d", c)
	}
	return tk
}

// Without a launch token neither route exists, the bypass list works and
// any Host is answered: Umbra as it always was.
func TestDesktopRoutesNeedALaunchToken(t *testing.T) {
	e := newEnv(t)
	w := newWindow(e)
	var er map[string]any
	if c := e.do(t, "POST", "/auth/desktop-ticket", "", &er, auth.LaunchTokenHeader, launchToken); c != 404 || er["code"] != "not_found" {
		t.Errorf("ticket: %d %v", c, er)
	}
	if resp, body := w.send(t, "GET", "/desktop/start?ticket=anything"); resp.StatusCode != 404 || resp.Header.Get("Set-Cookie") != "" {
		t.Errorf("start: %d %q", resp.StatusCode, body)
	}
	if resp, _ := w.send(t, "GET", "/ping", "Host", "umbra.example.com"); resp.StatusCode != 200 {
		t.Errorf("another Host: %d", resp.StatusCode)
	}
	sec := e.settings.Security()
	if _, err := e.settings.SaveSecurity(context.Background(), settings.SecurityUpdate{
		LocalLoginEnabled: true, SessionDays: sec.SessionDays, BypassNetworks: []string{"127.0.0.1/32"},
	}); err != nil {
		t.Fatal(err)
	}
	if c := e.do(t, "GET", "/system/status", "", nil); c != 200 {
		t.Errorf("bypass list: %d", c)
	}
}

// Without a launch token, /desktop/start is whatever the web page makes
// of any other address; with one, under a URL base, the cookie and the
// redirect stay inside it.
func TestDesktopStartUnderAURLBase(t *testing.T) {
	e := newEnv(t)
	srv := httptest.NewServer(server.New(server.Options{
		URLBase:   "/umbra",
		Logger:    e.logger,
		Identify:  e.auth.Identify,
		CheckHost: e.auth.CheckHost,
		Desktop: func(next http.Handler) http.Handler {
			return DesktopStart(e.auth, "/umbra", e.logger, next)
		},
		UI: ui.Handler("/umbra"),
	}))
	t.Cleanup(srv.Close)
	w := newWindow(&env{srv: srv})

	page, want := w.send(t, "GET", "/umbra/some/page")
	if resp, body := w.send(t, "GET", "/umbra/desktop/start?ticket=x"); resp.StatusCode != page.StatusCode || body != want {
		t.Errorf("without a launch token: %d %q, want the web page", resp.StatusCode, body)
	}

	e.auth.SetLaunchToken(launchToken)
	tk, err := e.auth.NewDesktopTicket()
	if err != nil {
		t.Fatal(err)
	}
	resp, _ := w.send(t, "GET", "/umbra/desktop/start?ticket="+tk)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/umbra/" {
		t.Errorf("start: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if c := resp.Cookies(); len(c) != 1 || c[0].Path != "/umbra/" {
		t.Errorf("cookies: %+v", c)
	}
	// A POST is the web page's business, not a sign-in.
	if resp, _ := w.send(t, "POST", "/umbra/desktop/start?ticket="+tk); resp.Header.Get("Set-Cookie") != "" {
		t.Errorf("a POST signed in: %d", resp.StatusCode)
	}
}

// Only the launch token, in the header, gets a ticket: not its absence, a
// wrong one, an account's session, the API key, or the window's own
// desktop session.
func TestDesktopTicketOnlyForTheLaunchToken(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil) // e.browser is signed in
	e.auth.SetLaunchToken(launchToken)
	apiKey := e.settings.Security().APIKey

	for name, headers := range map[string][]string{
		"an account's session": nil,
		"a wrong launch token": {auth.LaunchTokenHeader, "wrong-" + launchToken},
		"the API key":          {"X-Api-Key", apiKey},
	} {
		var er map[string]any
		if c := e.do(t, "POST", "/auth/desktop-ticket", "", &er, headers...); c != 403 || er["code"] != "launch_token_required" {
			t.Errorf("%s: %d %v", name, c, er)
		}
	}
	w := newWindow(e)
	if resp, body := w.send(t, "POST", "/api/v1/auth/desktop-ticket"); resp.StatusCode != 403 {
		t.Errorf("nothing: %d %s", resp.StatusCode, body)
	}

	tk := e.ticket(t)
	if len(tk.Ticket) != 43 || tk.ExpiresInSeconds != 30 || tk.StartPath != "/desktop/start?ticket="+tk.Ticket {
		t.Errorf("ticket: %+v", tk)
	}
	if resp, _ := w.send(t, "GET", tk.StartPath); resp.StatusCode != 303 {
		t.Fatalf("start: %d", resp.StatusCode)
	}
	if resp, body := w.send(t, "POST", "/api/v1/auth/desktop-ticket"); resp.StatusCode != 403 {
		t.Errorf("the desktop session itself: %d %s", resp.StatusCode, body)
	}
}

// The whole round: a ticket works once, the window is then the launch
// owner, a used ticket gets the "open Umbra from its app" page, signing
// out ends the session, and the session is nowhere in a backup or the
// log.
func TestDesktopSignIn(t *testing.T) {
	e := newEnv(t)
	e.auth.SetLaunchToken(launchToken)
	w := newWindow(e)
	tk := e.ticket(t)

	resp, _ := w.send(t, "GET", tk.StartPath)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/" {
		t.Fatalf("start: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	cookies := resp.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies: %+v", cookies)
	}
	c := cookies[0]
	if c.Name != auth.SessionCookie || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || c.MaxAge != 0 || c.Path != "/" {
		t.Errorf("cookie: %+v", c)
	}
	if resp.Header.Get("Referrer-Policy") != "no-referrer" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers: %v", resp.Header)
	}
	session := c.Value

	var st map[string]any
	if resp, body := w.send(t, "GET", "/api/v1/auth/state"); resp.StatusCode != 200 || json.Unmarshal([]byte(body), &st) != nil ||
		st["authenticated"] != true || st["via"] != "launch" || st["setupRequired"] != false || st["user"] != nil {
		t.Errorf("state: %d %s", resp.StatusCode, body)
	}
	if resp, _ := w.send(t, "GET", "/api/v1/system/status"); resp.StatusCode != 200 {
		t.Errorf("status: %d", resp.StatusCode)
	}

	// Used once already: a page saying what to do, never the sign-in form.
	other := newWindow(e)
	resp, body := other.send(t, "GET", tk.StartPath)
	if resp.StatusCode != 403 || !strings.Contains(body, "Open Umbra from its app") ||
		!strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || resp.Header.Get("Set-Cookie") != "" {
		t.Errorf("second use: %d %q", resp.StatusCode, body)
	}
	if resp, _ := other.send(t, "GET", "/desktop/start"); resp.StatusCode != 403 {
		t.Errorf("no ticket: %d", resp.StatusCode)
	}

	// Not in a backup (made by the launch token, which may have one).
	resp, backup := w.send(t, "GET", "/api/v1/system/backup", auth.LaunchTokenHeader, launchToken)
	if resp.StatusCode != 200 {
		t.Fatalf("backup: %d", resp.StatusCode)
	}
	sum := sha256.Sum256([]byte(session))
	everything := unpack(t, []byte(backup))
	for _, secret := range []string{session, hex.EncodeToString(sum[:])} {
		if bytes.Contains(everything, []byte(secret)) {
			t.Error("the backup holds the desktop session")
		}
	}

	// Never in the log, the request lines included.
	out := e.out.String()
	if strings.Contains(out, tk.Ticket) || strings.Contains(out, session) {
		t.Errorf("the log holds the ticket or session:\n%s", out)
	}
	if !strings.Contains(out, "path=/desktop/start") {
		t.Errorf("the log has no line for /desktop/start:\n%s", out)
	}

	if resp, _ := w.send(t, "POST", "/api/v1/auth/logout"); resp.StatusCode != 204 {
		t.Errorf("logout: %d", resp.StatusCode)
	}
	// The window dropped its cookie; a copy kept elsewhere is dead too.
	st = nil
	if c := e.do(t, "GET", "/auth/state", "", &st, "Cookie", auth.SessionCookie+"="+session); c != 200 || st["authenticated"] != false {
		t.Errorf("after signing out: %d %v", c, st)
	}
}

// unpack returns every file in a backup, end to end.
func unpack(t *testing.T, backup []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(backup))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	var all bytes.Buffer
	for {
		_, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(&all, tr); err != nil {
			t.Fatal(err)
		}
	}
	if all.Len() == 0 {
		t.Fatal("an empty backup")
	}
	return all.Bytes()
}

// With a launch token set, a Host other than this computer's own gets
// 421 before anything else runs, /ping included.
func TestMisdirectedHostWithALaunchToken(t *testing.T) {
	e := newEnv(t)
	e.auth.SetLaunchToken(launchToken)
	w := newWindow(e)
	port := e.srv.URL[strings.LastIndexByte(e.srv.URL, ':')+1:]
	for _, host := range []string{"evil.example:" + port, "umbra.example.com", "127.0.0.1:1", "192.168.1.5:" + port} {
		for _, path := range []string{"/ping", "/api/v1/auth/state", "/desktop/start?ticket=x"} {
			if resp, _ := w.send(t, "GET", path, "Host", host, auth.LaunchTokenHeader, launchToken); resp.StatusCode != 421 {
				t.Errorf("%s at %s: %d, want 421", path, host, resp.StatusCode)
			}
		}
	}
	for _, host := range []string{"127.0.0.1:" + port, "localhost:" + port} {
		if resp, _ := w.send(t, "GET", "/api/v1/system/status", "Host", host, auth.LaunchTokenHeader, launchToken); resp.StatusCode != 200 {
			t.Errorf("at %s: %d", host, resp.StatusCode)
		}
	}
}

// A bypass list that includes 127.0.0.1 lets nothing in while a launch
// token is set.
func TestBypassListIgnoredWithALaunchToken(t *testing.T) {
	e := newEnv(t)
	sec := e.settings.Security()
	if _, err := e.settings.SaveSecurity(context.Background(), settings.SecurityUpdate{
		LocalLoginEnabled: true, SessionDays: sec.SessionDays, BypassNetworks: []string{"127.0.0.1/32"},
	}); err != nil {
		t.Fatal(err)
	}
	e.auth.SetLaunchToken(launchToken)
	if c := e.do(t, "GET", "/system/status", "", nil); c != 401 {
		t.Errorf("bypass list: %d, want 401", c)
	}
	var st map[string]any
	if c := e.do(t, "GET", "/auth/state", "", &st); c != 200 || st["authenticated"] != false {
		t.Errorf("state: %d %v", c, st)
	}
	if c := e.do(t, "POST", "/auth/desktop-ticket", "", nil); c != 403 {
		t.Errorf("ticket: %d", c)
	}
}
