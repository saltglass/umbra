package api

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/settings"
)

// A backup downloads for someone signed in with their account, and not with
// the API key: it holds the accounts.
func TestDownloadBackup(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)

	resp, err := e.browser.Get(e.srv.URL + "/api/v1/system/backup")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/gzip" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), `attachment; filename="umbra-backup-`) {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	tr := tar.NewReader(gz)
	for h, err := tr.Next(); err == nil; h, err = tr.Next() {
		names[h.Name] = true
	}
	for _, n := range []string{"manifest.json", "umbra.db", "engine/records.json", "engine/pieces.json"} {
		if !names[n] {
			t.Errorf("%s isn't in the backup: %v", n, names)
		}
	}

	var er map[string]any
	anon := &http.Client{}
	e.browser = anon
	if c := e.do(t, "GET", "/system/backup", "", &er, "X-Api-Key", e.settings.Security().APIKey); c != 403 || er["code"] != "account_needed" {
		t.Errorf("with the API key: %d %v", c, er)
	}
	if c := e.do(t, "GET", "/system/backup", "", nil); c != 401 {
		t.Errorf("signed out: %d", c)
	}
}

// getBackup asks for a backup with the given headers, with no cookies, and returns
// the status, the error code (if any) and whether a gzip file came back.
func (e *env) getBackup(t *testing.T, headers ...string) (int, string, bool) {
	t.Helper()
	req, err := http.NewRequest("GET", e.srv.URL+"/api/v1/system/backup", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	code := ""
	if i := strings.Index(string(body), `"code":"`); i >= 0 {
		rest := string(body)[i+8:]
		code = rest[:strings.IndexByte(rest, '"')]
	}
	isGzip := resp.Header.Get("Content-Type") == "application/gzip" && len(body) > 2 && body[0] == 0x1f && body[1] == 0x8b
	return resp.StatusCode, code, isGzip
}

// Who may download a backup: an account's session (above) and the app
// that started Umbra, by its launch token over loopback. Everyone refused
// before is still refused: the API key, the bypass list, a wrong launch
// token, and the right launch token when the connection isn't really from
// this computer (a proxy on loopback forwarding someone from elsewhere).
func TestDownloadBackupByIdentity(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	apiKey := e.settings.Security().APIKey

	// Before a launch token is set, the header means nothing.
	if c, code, _ := e.getBackup(t, auth.LaunchTokenHeader, launchToken); c != 401 {
		t.Errorf("no token set: %d %s", c, code)
	}

	e.auth.SetLaunchToken(launchToken)
	if c, _, ok := e.getBackup(t, auth.LaunchTokenHeader, launchToken); c != 200 || !ok {
		t.Errorf("launch token: %d, gzip %v", c, ok)
	}
	if c, code, _ := e.getBackup(t, "X-Api-Key", apiKey); c != 403 || code != "account_needed" {
		t.Errorf("API key: %d %s", c, code)
	}
	if c, code, _ := e.getBackup(t, auth.LaunchTokenHeader, "wrong-"+launchToken); c != 401 {
		t.Errorf("wrong launch token: %d %s", c, code)
	}
	// The launch token beats the API key, but a wrong one lets nothing in.
	if c, _, _ := e.getBackup(t, auth.LaunchTokenHeader, "wrong", "X-Api-Key", apiKey); c != 401 {
		t.Errorf("wrong launch token with the API key: %d", c)
	}

	// The bypass list (loopback here) and a trusted proxy on loopback.
	sec := e.settings.Security()
	if _, err := e.settings.SaveSecurity(context.Background(), settings.SecurityUpdate{
		LocalLoginEnabled: true, SessionDays: sec.SessionDays,
		BypassNetworks: []string{"127.0.0.0/8"}, TrustedProxies: []string{"127.0.0.1"},
	}); err != nil {
		t.Fatal(err)
	}
	// While a launch token is set the bypass list is ignored entirely;
	// without one it lets in, but not to a backup.
	if c, code, _ := e.getBackup(t); c != 401 || code != "unauthenticated" {
		t.Errorf("bypass list with a launch token: %d %s", c, code)
	}
	e.auth.SetLaunchToken("")
	if c, code, _ := e.getBackup(t); c != 403 || code != "account_needed" {
		t.Errorf("bypass list: %d %s", c, code)
	}
	e.auth.SetLaunchToken(launchToken)
	if c, code, _ := e.getBackup(t, auth.LaunchTokenHeader, launchToken, "X-Forwarded-For", "203.0.113.9"); c != 401 {
		t.Errorf("launch token forwarded from elsewhere: %d %s", c, code)
	}
	if c, _, ok := e.getBackup(t, auth.LaunchTokenHeader, launchToken); c != 200 || !ok {
		t.Errorf("launch token with the bypass list on: %d, gzip %v", c, ok)
	}
}
