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
)

// umbraClient talks to Umbra's API as the demo account.
type umbraClient struct {
	base string // e.g. http://127.0.0.1:7980
	http *http.Client
}

func newUmbraClient(base string) *umbraClient {
	jar, _ := cookiejar.New(nil)
	return &umbraClient{base: strings.TrimRight(base, "/"), http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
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
