package logs

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// newLogger is a logger into a fresh buffer, also writing text to out.
func newLogger(out *bytes.Buffer) (*slog.Logger, *Buffer) {
	b := NewBuffer()
	return slog.New(b.Handler(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug}))), b
}

func TestTheBufferKeepsTheRightLines(t *testing.T) {
	var out bytes.Buffer
	log, b := newLogger(&out)
	log.Debug("chatter")
	log.Info("umbra started", "port", 7979)
	eng := log.With("component", "engine")
	eng.Warn("a tracker failed", "torrent", "Some.Linux.ISO", "hash", "abc")
	eng.Error("its files can't be written", "torrent", "Other.Thing")
	web := log.With("component", "http")
	web.Info("http request", "path", "/api/v1/torrents", "status", 200)
	web.Warn("http request", "path", "/api/v1/boom", "status", 500)

	p := b.Find(Query{})
	var msgs []string
	for _, e := range p.Entries {
		msgs = append(msgs, e.Message)
	}
	if got := strings.Join(msgs, "|"); got != "umbra started|a tracker failed|its files can't be written|http request" {
		t.Errorf("kept %q", got)
	}
	if p.Entries[1].Torrent != "Some.Linux.ISO" || p.Entries[0].Torrent != "" {
		t.Errorf("torrents %q %q", p.Entries[1].Torrent, p.Entries[0].Torrent)
	}
	if p.Entries[0].Seq != 1 || p.Entries[3].Seq != 4 {
		t.Errorf("seqs %d %d", p.Entries[0].Seq, p.Entries[3].Seq)
	}
	if got := p.Counts; got[slog.LevelInfo] != 1 || got[slog.LevelWarn] != 2 || got[slog.LevelError] != 1 {
		t.Errorf("counts %v", got)
	}
	if strings.Join(p.Torrents, ",") != "Other.Thing,Some.Linux.ISO" {
		t.Errorf("torrents %q", p.Torrents)
	}
	// The normal output still gets everything it would have.
	if !strings.Contains(out.String(), "chatter") || !strings.Contains(out.String(), "/api/v1/torrents") {
		t.Errorf("output: %s", out.String())
	}
}

func TestQueries(t *testing.T) {
	_, b := newLogger(&bytes.Buffer{})
	log := slog.New(b.Handler(slog.DiscardHandler))
	for i := range 10 {
		log.Info(fmt.Sprintf("line %d", i), "torrent", []string{"A", "B"}[i%2])
	}
	log.Warn("a WARNING about B", "torrent", "B", "hash", "bbbb")
	log.Error("trouble", "error", errors.New("disk full"))

	messages := func(p Page) string {
		var out []string
		for _, e := range p.Entries {
			out = append(out, e.Message)
		}
		return strings.Join(out, "|")
	}
	if got := messages(b.Find(Query{Levels: []slog.Level{slog.LevelWarn, slog.LevelError}})); got != "a WARNING about B|trouble" {
		t.Errorf("warnings and errors: %q", got)
	}
	if got := messages(b.Find(Query{Torrent: "bbbb", Levels: []slog.Level{slog.LevelWarn}})); got != "a WARNING about B" {
		t.Errorf("by hash: %q", got)
	}
	p := b.Find(Query{Torrent: "a"})
	if len(p.Entries) != 5 || p.Counts[slog.LevelWarn] != 0 {
		t.Errorf("by name, any case: %d lines, counts %v", len(p.Entries), p.Counts)
	}
	if got := messages(b.Find(Query{Text: "DISK"})); got != "trouble" {
		t.Errorf("text in an attribute: %q", got)
	}
	// Paging back from the newest.
	p = b.Find(Query{Limit: 3})
	if messages(p) != "line 9|a WARNING about B|trouble" || !p.More {
		t.Errorf("newest 3: %q more %v", messages(p), p.More)
	}
	p = b.Find(Query{Limit: 3, Before: p.Entries[0].Seq})
	if messages(p) != "line 6|line 7|line 8" || !p.More {
		t.Errorf("3 before: %q", messages(p))
	}
	if got := messages(b.Find(Query{After: 11})); got != "trouble" {
		t.Errorf("after 11: %q", got)
	}
}

func TestTheBufferHoldsTheLastSizeLines(t *testing.T) {
	_, b := newLogger(&bytes.Buffer{})
	log := slog.New(b.Handler(slog.DiscardHandler))
	for i := range Size + 10 {
		log.Info("line", "n", i)
	}
	p := b.Find(Query{})
	if len(p.Entries) != Size || p.Entries[0].Seq != 11 || p.Entries[Size-1].Seq != Size+10 {
		t.Errorf("%d lines, from %d to %d", len(p.Entries), p.Entries[0].Seq, p.Entries[len(p.Entries)-1].Seq)
	}
}

func TestTheLiveFeed(t *testing.T) {
	_, b := newLogger(&bytes.Buffer{})
	log := slog.New(b.Handler(slog.DiscardHandler))
	ch, stop := b.Subscribe()
	log.Info("one")
	if e := <-ch; e.Message != "one" || e.Seq != 1 {
		t.Errorf("got %+v", e)
	}
	// A reader that falls far behind is let go.
	for range subscriberBuffer + 5 {
		log.Info("flood")
	}
	n := 0
	for range ch {
		n++
	}
	if n != subscriberBuffer {
		t.Errorf("%d lines before the feed closed", n)
	}
	stop() // after the close: still fine
}

// Secrets never reach the buffer or the normal output.
func TestSecretsAreHidden(t *testing.T) {
	var out bytes.Buffer
	log, b := newLogger(&out)
	log.Info("signing in", "password", "hunter2-hunter2", "username", "dan")
	log.With("api_key", "k-123456").Info("with a key")
	log.Info("fetch failed", "error", errors.New(`Get "https://indexer.example/dl/1?apikey=SECRETAPIKEY&id=7": timeout`))
	log.Warn("tracker", "tracker", "https://tracker.example/announce/a1b2c3d4e5f6a7b8c9d0e1f2")
	log.Warn("tracker", "tracker", "http://u:SECRETPASSWORD@tracker.example/announce?passkey=SECRETPASSKEY")
	log.Info("added", "magnet", "magnet:?xt=urn:btih:"+strings.Repeat("ab", 20)+"&tr=https%3A%2F%2Ft.example%2Fannounce%3Fpasskey%3DSECRETMAGNETKEY")
	log.Error("vpn config rejected: PrivateKey = SECRETWGKEY0000000000000000000000000000000=")
	log.Info("call", "header", "Bearer SECRETBEARERTOKEN123")
	log.Info("grouped", slog.Group("vpn", slog.String("private_key", "SECRETGROUPKEY")))

	var kept strings.Builder
	for _, e := range b.Find(Query{}).Entries {
		kept.WriteString(e.Message)
		for _, a := range e.Attrs {
			kept.WriteString(" " + a.Key + "=" + a.Value)
		}
		kept.WriteString("\n")
	}
	for name, text := range map[string]string{"the buffer": kept.String(), "the output": out.String()} {
		for _, secret := range []string{"hunter2", "k-123456", "SECRETAPIKEY", "a1b2c3d4e5f6a7b8c9d0e1f2", "SECRETPASSWORD", "SECRETPASSKEY", "SECRETMAGNETKEY", "SECRETWGKEY", "SECRETBEARERTOKEN", "SECRETGROUPKEY"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s has %s:\n%s", name, secret, text)
			}
		}
		// What isn't secret stays readable.
		for _, keep := range []string{"username=dan", "indexer.example", "id=7", "tracker.example", "urn:btih:abab"} {
			if !strings.Contains(text, keep) {
				t.Errorf("%s lost %q:\n%s", name, keep, text)
			}
		}
	}
}

// A value registered with HideValue is hidden wherever it turns up.
func TestHideValue(t *testing.T) {
	const token = "launch-token-0123456789abcdef0123456789"
	HideValue(token)
	HideValue("short") // too short to hide: ordinary words stay
	var out bytes.Buffer
	log, b := newLogger(&out)
	log.Info("request for /api/v1/" + token)
	log.Warn("http request", "path", "/api/v1/x"+token+"y", "client", "127.0.0.1")
	log.With("header", token).Error("failed", "error", fmt.Errorf("bad header %q", token))

	var kept strings.Builder
	for _, e := range b.Find(Query{}).Entries {
		kept.WriteString(e.Message)
		for _, a := range e.Attrs {
			kept.WriteString(" " + a.Key + "=" + a.Value)
		}
	}
	for name, text := range map[string]string{"the buffer": kept.String(), "the output": out.String()} {
		if strings.Contains(text, token) || strings.Contains(text, "0123456789abcdef0123456789") {
			t.Errorf("%s has the token:\n%s", name, text)
		}
		if !strings.Contains(text, Hidden) || !strings.Contains(text, "client=127.0.0.1") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
	if got := redactText("a short note"); got != "a short note" {
		t.Errorf("short values were hidden: %q", got)
	}
}

// A desktop app window's sign-in ticket is hidden wherever it turns up: in
// a full address, a bare path, a message or an attribute named for it.
func TestDesktopTicketsAreHidden(t *testing.T) {
	const ticket = "TICKETabcdefghijklmnopqrstuvwxyz0123456789_-"
	var out bytes.Buffer
	log, b := newLogger(&out)
	log.Info("opened http://127.0.0.1:7979/desktop/start?ticket=" + ticket)
	log.Warn("http request", "path", "/desktop/start?ticket="+ticket+"&x=1", "client", "127.0.0.1")
	log.Info("issued", "ticket", ticket)
	log.Error("failed", "error", fmt.Errorf("GET /umbra/desktop/start?TICKET=%s: refused", ticket))

	var kept strings.Builder
	for _, e := range b.Find(Query{}).Entries {
		kept.WriteString(e.Message)
		for _, a := range e.Attrs {
			kept.WriteString(" " + a.Key + "=" + a.Value)
		}
		kept.WriteString("\n")
	}
	for name, text := range map[string]string{"the buffer": kept.String(), "the output": out.String()} {
		if strings.Contains(text, "TICKETabc") || strings.Contains(text, "0123456789_-") {
			t.Errorf("%s has the ticket:\n%s", name, text)
		}
		for _, keep := range []string{"/desktop/start?ticket=" + Hidden, "x=1", "client=127.0.0.1"} {
			if !strings.Contains(text, keep) {
				t.Errorf("%s lost %q:\n%s", name, keep, text)
			}
		}
	}
}
