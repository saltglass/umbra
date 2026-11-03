package api

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

type logPage struct {
	Entries []struct {
		Seq     int64  `json:"seq"`
		Level   string `json:"level"`
		Source  string `json:"source"`
		Message string `json:"message"`
		Attrs   []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"attrs"`
	} `json:"entries"`
	More     bool           `json:"more"`
	Counts   map[string]int `json:"counts"`
	Torrents []string       `json:"torrents"`
}

func (p logPage) messages() string {
	var out []string
	for _, e := range p.Entries {
		out = append(out, e.Message)
	}
	return strings.Join(out, "|")
}

func TestLogs(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	e.logger.Info("umbra did a thing")
	e.logger.Warn("a tracker failed", "torrent", "Some.Linux.ISO", "error", "timeout")
	e.logger.Error("its files can't be written", "torrent", "Other.Thing")

	var p logPage
	if c := e.do(t, "GET", "/logs?levels=warning,error", "", &p); c != 200 || p.messages() != "a tracker failed|its files can't be written" {
		t.Fatalf("warnings and errors: %d %q", c, p.messages())
	}
	if p.Entries[0].Source != "Some.Linux.ISO" || p.Entries[0].Level != "warning" || p.Entries[0].Attrs[0].Key != "error" {
		t.Errorf("entry = %+v", p.Entries[0])
	}
	if p.Counts["warning"] != 1 || p.Counts["error"] != 1 || p.Counts["info"] < 1 {
		t.Errorf("counts = %v", p.Counts)
	}
	if strings.Join(p.Torrents, ",") != "Other.Thing,Some.Linux.ISO" {
		t.Errorf("torrents = %q", p.Torrents)
	}
	p = logPage{}
	if e.do(t, "GET", "/logs?torrent=other.thing", "", &p); p.messages() != "its files can't be written" {
		t.Errorf("one torrent: %q", p.messages())
	}
	p = logPage{}
	if e.do(t, "GET", "/logs?q=TIMEOUT", "", &p); p.messages() != "a tracker failed" {
		t.Errorf("search: %q", p.messages())
	}
	p = logPage{}
	if e.do(t, "GET", "/logs?limit=1", "", &p); p.messages() != "its files can't be written" || !p.More {
		t.Errorf("the newest: %q more %v", p.messages(), p.More)
	}
	if c := e.do(t, "GET", "/logs?levels=loud", "", nil); c != 422 {
		t.Errorf("an unknown level: %d", c)
	}
	// Successful web requests (all of the above) aren't kept.
	p = logPage{}
	if e.do(t, "GET", "/logs?q=http+request", "", &p); len(p.Entries) != 0 {
		t.Errorf("web requests kept: %q", p.messages())
	}

	resp, err := e.browser.Get(e.srv.URL + "/api/v1/logs/download?levels=error")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "umbra-log-") || !strings.Contains(string(body), "ERROR   [Other.Thing] its files can't be written") || strings.Contains(string(body), "tracker failed") {
		t.Errorf("download: %v\n%s", resp.Header, body)
	}
}

// The live feed: the kept lines after `after` first, then new ones, each
// once.
func TestLogStream(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	e.logger.Info("before")
	var p logPage
	e.do(t, "GET", "/logs", "", &p)
	last := p.Entries[len(p.Entries)-1].Seq
	e.logger.Info("missed between the page and the stream")

	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/logs/stream?after="+strconv.FormatInt(last, 10), nil)
	resp, err := e.browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 10)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var le struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal([]byte(v), &le)
				lines <- le.Message
			}
		}
		close(lines)
	}()
	next := func() string {
		select {
		case m := <-lines:
			return m
		case <-time.After(5 * time.Second):
			t.Fatal("no line came")
			return ""
		}
	}
	if m := next(); m != "missed between the page and the stream" {
		t.Errorf("first: %q", m)
	}
	e.logger.Info("live")
	if m := next(); m != "live" {
		t.Errorf("then: %q", m)
	}
}
