package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/auth"
)

// headerRecorder is a fake Umbra that remembers the launch token header of
// each request it gets (and whether the header was there at all).
type headerRecorder struct {
	mu   sync.Mutex
	seen []http.Header
}

func (h *headerRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.seen = append(h.seen, r.Header.Clone())
	h.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

// With a token, every kind of request the demo makes carries it.
func TestClientSendsLaunchTokenOnEveryRequest(t *testing.T) {
	rec := &headerRecorder{}
	srv := httptest.NewServer(rec)
	defer srv.Close()

	um := newUmbraClient(srv.URL, "secret-token")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := um.call(ctx, http.MethodGet, "/ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := um.call(ctx, http.MethodPost, "/api/v1/auth/login", map[string]string{"a": "b"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := um.waitUp(ctx); err != nil {
		t.Fatal(err)
	}

	if len(rec.seen) != 3 {
		t.Fatalf("the server saw %d requests, want 3", len(rec.seen))
	}
	for i, h := range rec.seen {
		if got := h.Get(auth.LaunchTokenHeader); got != "secret-token" {
			t.Errorf("request %d: %s = %q, want the token", i, auth.LaunchTokenHeader, got)
		}
	}
}

// Without a token the header is left out entirely, as for the plain dev
// server.
func TestClientSendsNoLaunchTokenWhenNoneGiven(t *testing.T) {
	rec := &headerRecorder{}
	srv := httptest.NewServer(rec)
	defer srv.Close()

	um := newUmbraClient(srv.URL, "")
	if err := um.call(context.Background(), http.MethodGet, "/ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(rec.seen) != 1 {
		t.Fatalf("the server saw %d requests, want 1", len(rec.seen))
	}
	if _, there := rec.seen[0][http.CanonicalHeaderKey(auth.LaunchTokenHeader)]; there {
		t.Errorf("%s was sent with no token set", auth.LaunchTokenHeader)
	}
}

// The transport sends the token without changing the caller's own request.
func TestTokenTransportLeavesTheCallersRequestAlone(t *testing.T) {
	rec := &headerRecorder{}
	srv := httptest.NewServer(rec)
	defer srv.Close()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := tokenTransport{token: "t", next: http.DefaultTransport}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if req.Header.Get(auth.LaunchTokenHeader) != "" {
		t.Error("the transport changed the caller's request")
	}
	if rec.seen[0].Get(auth.LaunchTokenHeader) != "t" {
		t.Error("the token didn't arrive")
	}
}

// The flag wins over the environment variable; the variable is used when the
// flag is empty; with neither there is no token.
func TestLaunchTokenFlagBeatsEnvironment(t *testing.T) {
	env := func(k string) string {
		if k == tokenEnv {
			return "from-env"
		}
		return ""
	}
	none := func(string) string { return "" }
	cases := []struct {
		name, flag string
		getenv     func(string) string
		want       string
	}{
		{"flag and env", "from-flag", env, "from-flag"},
		{"env only", "", env, "from-env"},
		{"flag only", "from-flag", none, "from-flag"},
		{"neither", "", none, ""},
	}
	for _, c := range cases {
		if got := launchToken(c.flag, c.getenv); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// The demo starts Umbra without a VPN only when Umbra says it is kept on
// this computer, and only when nothing but the missing VPN holds it.
func TestReleaseHoldOnlyWhenKeptOnThisComputer(t *testing.T) {
	const local, notLocal = `{"version":"x","startedAt":"2026-01-01T00:00:00Z","loopbackOnly":true}`, `{"version":"x","startedAt":"2026-01-01T00:00:00Z"}`
	for _, tc := range []struct {
		name, status, vpn string
		want              bool
	}{
		{"no VPN yet", local, `{"state":"held","heldReason":"noVpnYet"}`, true},
		{"the VPN was removed", local, `{"state":"held","heldReason":"vpnRemoved"}`, true},
		{"the saved VPN can't be used", local, `{"state":"held","heldReason":"vpnUnusable"}`, false},
		{"held for an unknown reason", local, `{"state":"held"}`, false},
		{"not held", local, `{"state":"none"}`, false},
		{"not kept on this computer", notLocal, `{"state":"held","heldReason":"noVpnYet"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var started atomic.Int32
			mux := http.NewServeMux()
			answer := func(body string) http.HandlerFunc {
				return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
			}
			mux.HandleFunc("GET /api/v1/system/status", answer(tc.status))
			mux.HandleFunc("GET /api/v1/vpn", answer(tc.vpn))
			mux.HandleFunc("POST /api/v1/vpn/start-without", func(w http.ResponseWriter, _ *http.Request) {
				started.Add(1)
				w.WriteHeader(http.StatusNoContent)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()

			got, err := newUmbraClient(srv.URL, "").releaseHold(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want || (started.Load() == 1) != tc.want {
				t.Errorf("released = %v, start-without called %d times; want released = %v", got, started.Load(), tc.want)
			}
		})
	}
}
