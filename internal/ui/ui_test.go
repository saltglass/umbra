package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInjectBase(t *testing.T) {
	in := []byte(`<head><!--umbra:base--><title>x</title>`)
	if got := string(injectBase(in, "")); !strings.Contains(got, `<base href="/">`) {
		t.Errorf("root: %s", got)
	}
	if got := string(injectBase(in, "/umbra")); !strings.Contains(got, `<base href="/umbra/">`) {
		t.Errorf("url base: %s", got)
	}
	if got := string(injectBase(in, `/"><script>`)); strings.Contains(got, "<script>") {
		t.Errorf("URL base must be escaped: %s", got)
	}
}

// Unknown API addresses must not get the web page (an app testing a
// qBittorrent connection reads the page as a broken answer).
func TestAPIAddressesAreNotPages(t *testing.T) {
	h := Handler("/umbra")
	for path, want := range map[string]int{
		"/umbra/api/v2/app/version": http.StatusNotFound,
		"/umbra/api":                http.StatusNotFound,
		"/umbra/settings/speed":     http.StatusOK,
		"/umbra/apiary":             http.StatusOK, // a page whose name starts with "api"
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
		if want == http.StatusNotFound && !strings.Contains(rec.Body.String(), "Not Found") {
			t.Errorf("%s: body %q", path, rec.Body.String())
		}
	}
}
