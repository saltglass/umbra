package api

import (
	"archive/tar"
	"compress/gzip"
	"net/http"
	"strings"
	"testing"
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
