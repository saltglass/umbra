package main

import (
	"bytes"
	"encoding/base64"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A recording goes into the repo, so it must hold no password, API key or
// session ID, wherever the caller or qBittorrent put one. It must still
// show which fields were sent, and be exact about everything else.
func TestRecordingsHoldNoSecrets(t *testing.T) {
	const sid = "k3J9zQpW0aXvT2bN7yLcR5mE"
	client := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: sid, Path: "/", HttpOnly: true})
			_, _ = io.WriteString(w, "Ok.")
		case "/api/v2/app/preferences":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"web_ui_username":"dev","web_ui_password":"`+devPassword+`","proxy_password":"","save_path":"/downloads","max_ratio":-1,"rss_refresh_interval":30.0}`)
		default:
			_, _ = io.WriteString(w, "session "+sid)
		}
	}))
	defer client.Close()
	target, _ := url.Parse(client.URL)

	dir := t.TempDir()
	rec := newRecorder(dir)
	if err := rec.start("radarr", "test"); err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(recordingForward(target, rec, "radarr", slog.Default()))
	defer proxy.Close()

	send := func(path, contentType string, body []byte, cookie string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, proxy.URL+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		} else {
			req.SetBasicAuth(devUser, devPassword)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	form := "application/x-www-form-urlencoded"
	send("/api/v2/auth/login", form, []byte("username=dev&password="+url.QueryEscape(devPassword)), "")
	send("/api/v2/app/preferences", form, nil, "SID="+sid)
	send("/api/v2/app/setPreferences", form, []byte("json="+url.QueryEscape(`{"web_ui_password":"new-one","save_path":"/x"}`)), "SID="+sid)
	send("/api/v2/sync/maindata?rid=3&apikey="+radarrKey, form, nil, "SID="+sid)
	// An API key as a Bearer token, then echoed somewhere unexpected.
	const bearer = "qbt_dhDSP4DmQHdL7Ev9yYhyVPPVpt7c"
	breq, _ := http.NewRequest(http.MethodGet, proxy.URL+"/api/v2/app/version", nil)
	breq.Header.Set("Authorization", "Bearer "+bearer)
	if resp, err := http.DefaultClient.Do(breq); err == nil {
		resp.Body.Close()
	}
	send("/api/v2/torrents/info?note="+bearer, form, nil, "SID="+sid)

	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("category", "radarr")
	fw, _ := mw.CreateFormFile("torrents", "a.torrent")
	_, _ = fw.Write([]byte("d4:infod4:name1:a\xffee"))
	_ = mw.Close()
	send("/api/v2/torrents/add", mw.FormDataContentType(), mp.Bytes(), "SID="+sid)

	if err := rec.start("radarr", ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "radarr", "test.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	basicCreds := base64.StdEncoding.EncodeToString([]byte(devUser + ":" + devPassword))
	for _, secret := range []string{devPassword, sid, radarrKey, "new-one", basicCreds, bearer} {
		if strings.Contains(got, secret) {
			t.Errorf("the recording holds %q:\n%s", secret, got)
		}
	}
	for _, want := range []string{
		`"form":{"password":["REDACTED"],"username":["dev"]}`, // the field is still there
		`"Set-Cookie":["SID=REDACTED; Path=/; HttpOnly"]`,     // attributes kept
		`"Cookie":["SID=REDACTED"]`,
		`"Host":["127.0.0.1:`,
		`"Authorization":["Basic REDACTED"]`,                                          // the scheme, not the credentials                         //
		`"proxy_password":""`,                                                         // empty stays empty, for its type
		`"rss_refresh_interval":30.0`,                                                 // numbers exact
		`"query":{"apikey":["REDACTED"],"rid":["3"]}`,                                 //
		`\"save_path\":\"/x\"`,                                                        // JSON inside a form field
		`{"name":"category","text":"radarr"}`,                                         // multipart text
		`"filename":"a.torrent","content_type":"application/octet-stream","base64":"`, // and file
		`"body":"session REDACTED"`,                                                   // a SID where nobody expects one
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the recording lacks %s:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n"); n != 7 {
		t.Errorf("%d exchanges recorded, want 7", n)
	}
}

// A caller polling with nothing changing is recorded twice, not every
// time; a caller with no flow set isn't recorded at all.
func TestRecordingsSkipRepeatsAndUnrecordedCallers(t *testing.T) {
	var answers atomic.Int64
	client := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// qBittorrent renews the session's expiry in every answer.
		later := time.Now().Add(time.Duration(answers.Add(1)) * time.Hour)
		http.SetCookie(w, &http.Cookie{Name: "QBT_SID_8080", Value: "k3J9zQpW0aXvT2bN", Expires: later})
		_, _ = io.WriteString(w, "[]")
	}))
	defer client.Close()
	target, _ := url.Parse(client.URL)
	dir := t.TempDir()
	rec := newRecorder(dir)
	if err := rec.start("sonarr", "poll"); err != nil {
		t.Fatal(err)
	}
	sonarr := httptest.NewServer(recordingForward(target, rec, "sonarr", slog.Default()))
	defer sonarr.Close()
	homepage := httptest.NewServer(recordingForward(target, rec, "homepage", slog.Default()))
	defer homepage.Close()
	for range 5 {
		for _, srv := range []*httptest.Server{sonarr, homepage} {
			req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v2/torrents/info", nil)
			req.Header.Set("Traceparent", time.Now().String()) // Radarr's, new every time
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "sonarr", "poll.jsonl"))
	if n := strings.Count(string(b), "\n"); n != keepIdentical {
		t.Errorf("%d copies of the same exchange, want %d", n, keepIdentical)
	}
	if _, err := os.Stat(filepath.Join(dir, "homepage")); !os.IsNotExist(err) {
		t.Errorf("homepage was recorded without a flow set (%v)", err)
	}
}
