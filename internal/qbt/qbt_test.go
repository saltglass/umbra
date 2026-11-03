package qbt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/server"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store/storetest"
	"github.com/saltglass/umbra/internal/torrents"
)

// env is Umbra with the qBittorrent API, a real engine on loopback, and
// an account (dan / a-good-password).
type env struct {
	srv      *httptest.Server
	settings *settings.Service
	auth     *auth.Service
	torrents *torrents.Service
	h        *handlers
	router   http.Handler
	// webSession is the account's web UI session token.
	webSession string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := storetest.New(t)
	box, err := secrets.New("test-secret-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	st, err := settings.New(context.Background(), db, box, logger)
	if err != nil {
		t.Fatal(err)
	}
	a := auth.New(db, st, logger)
	token, _, err := a.Setup(context.Background(), "dan", "a-good-password", auth.Client{IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	svc := torrents.NewService(t.TempDir(), st, logger)
	svc.SetTune(func(c *engine.Config) {
		c.ListenPort, c.ListenHost = 0, "127.0.0.1"
		c.DHT, c.PEX = false, false
		// The recorded torrents name the dev stack's tracker ("swarm"):
		// never look it up on this computer's network, nor go anywhere
		// but loopback.
		c.Network = loopbackOnly{}
	})
	svc.Apply(torrents.WantedFrom(st))
	t.Cleanup(svc.Close)
	h, router := newRouter(Deps{Auth: a, Settings: st, Torrents: svc, Logger: logger})
	srv := httptest.NewServer(server.New(server.Options{Logger: logger, Identify: a.Identify, QBT: router}))
	t.Cleanup(srv.Close)
	return &env{srv: srv, settings: st, auth: a, torrents: svc, h: h, router: router, webSession: token}
}

// call sends a request to /api/v2 and returns the status and body. Pairs
// of headers follow; a "form" pseudo-header sends a form body, "body" a
// body of the Content-Type given.
func (e *env) call(t *testing.T, method, path string, headers ...string) (int, string, http.Header) {
	t.Helper()
	var body io.Reader
	var form, raw string
	for i := 0; i+1 < len(headers); i += 2 {
		switch headers[i] {
		case "form":
			form = headers[i+1]
		case "body":
			raw = headers[i+1]
		}
	}
	switch {
	case form != "":
		body = strings.NewReader(form)
	case raw != "":
		body = strings.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.srv.URL+"/api/v2"+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] != "form" && headers[i] != "body" {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func basic(user, password string) string {
	req, _ := http.NewRequest("GET", "/", nil)
	req.SetBasicAuth(user, password)
	return req.Header.Get("Authorization")
}

// sid signs in with auth/login and returns the session cookie's value.
func (e *env) sid(t *testing.T, password string) string {
	t.Helper()
	code, _, h := e.call(t, "POST", "/auth/login", "form", url.Values{"username": {"radarr"}, "password": {password}}.Encode())
	if code != http.StatusNoContent {
		t.Fatalf("login: %d", code)
	}
	for _, c := range (&http.Response{Header: h}).Cookies() {
		if c.Name == SessionCookie {
			return c.Value
		}
	}
	t.Fatal("login set no SID cookie")
	return ""
}

func decodeJSON(t *testing.T, body string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), out); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, body)
	}
}

// loopbackOnly is the computer's network limited to loopback: no name is
// looked up, nothing outside this computer is dialled.
type loopbackOnly struct{ engine.OSNetwork }

var errNotLoopback = errors.New("tests reach nothing but loopback")

func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func (n loopbackOnly) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if !loopbackAddr(addr) {
		return nil, errNotLoopback
	}
	return n.OSNetwork.Dial(ctx, network, addr)
}

func (n loopbackOnly) LookupHost(_ context.Context, host string) ([]string, error) {
	if loopbackAddr(host) {
		return []string{host}, nil
	}
	return nil, errNotLoopback
}
