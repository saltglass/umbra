package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
)

// umbraClient talks to Umbra's API as the demo account.
type umbraClient struct {
	base string // e.g. http://127.0.0.1:7980
	http *http.Client
}

// newUmbraClient makes a client for the server at base. A non-empty token is
// sent with every request as Umbra's launch token (see tokenTransport).
func newUmbraClient(base, token string) *umbraClient {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	if token != "" {
		hc.Transport = tokenTransport{token: token, next: http.DefaultTransport}
	}
	return &umbraClient{base: strings.TrimRight(base, "/"), http: hc}
}

// tokenEnv is the environment variable that can carry the launch token, so it
// needn't show in the process list.
const tokenEnv = "UMBRA_DEMO_TOKEN" // #nosec G101 -- a variable name, not a credential

// launchToken picks the launch token: the -token flag if it is set,
// otherwise the UMBRA_DEMO_TOKEN environment variable (looked up with
// getenv). Empty means no token.
func launchToken(flagValue string, getenv func(string) string) string {
	if flagValue != "" {
		return flagValue
	}
	return getenv(tokenEnv)
}

// tokenTransport adds the launch token header to every request that goes
// through it. Every request the demo makes to Umbra goes through the client's
// transport, so none can miss the header. The token is never printed or
// logged.
type tokenTransport struct {
	token string
	next  http.RoundTripper
}

func (t tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A RoundTripper must not change the caller's request, so work on a copy.
	req = req.Clone(req.Context())
	req.Header.Set(auth.LaunchTokenHeader, t.token)
	return t.next.RoundTrip(req)
}

// errStatus is an answer with an unexpected status.
type errStatus struct {
	code int
	body string
}

func (e errStatus) Error() string { return fmt.Sprintf("HTTP %d: %s", e.code, e.body) }

// call sends body (if any) as JSON and decodes the answer into out (if any).
func (c *umbraClient) call(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return errStatus{resp.StatusCode, strings.TrimSpace(string(b))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// waitUp waits for /ping to answer (the server may still be building).
func (c *umbraClient) waitUp(ctx context.Context) error {
	for {
		if err := c.call(ctx, http.MethodGet, "/ping", nil, nil); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// signIn creates the demo account, or signs in to it if it exists. created
// says whether it was new (a fresh demo, which then gets its settings).
func (c *umbraClient) signIn(ctx context.Context, creds gen.Credentials) (created bool, err error) {
	err = c.call(ctx, http.MethodPost, "/api/v1/auth/setup", creds, nil)
	var st errStatus
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &st) && st.code == http.StatusConflict:
		return false, c.call(ctx, http.MethodPost, "/api/v1/auth/login", creds, nil)
	default:
		return false, err
	}
}

// releaseHold chooses "Start without VPN" if Umbra is holding its torrents
// because no VPN is saved. It does so only when Umbra itself says it reaches
// nothing beyond this computer; any other Umbra stays held, whatever the demo
// was told. A saved VPN that can't be used is left alone too. released says
// whether it let the torrents go.
func (c *umbraClient) releaseHold(ctx context.Context) (released bool, err error) {
	var sys gen.SystemStatus
	if err := c.call(ctx, http.MethodGet, "/api/v1/system/status", nil, &sys); err != nil {
		return false, err
	}
	if sys.LoopbackOnly == nil || !*sys.LoopbackOnly {
		return false, nil
	}
	var vpn gen.VpnStatus
	if err := c.call(ctx, http.MethodGet, "/api/v1/vpn", nil, &vpn); err != nil {
		return false, err
	}
	if vpn.State != gen.VpnStateHeld || vpn.HeldReason == nil ||
		(*vpn.HeldReason != gen.NoVpnYet && *vpn.HeldReason != gen.VpnRemoved) {
		return false, nil
	}
	if err := c.call(ctx, http.MethodPost, "/api/v1/vpn/start-without", nil, nil); err != nil {
		return false, err
	}
	return true, nil
}
