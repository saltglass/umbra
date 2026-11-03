package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// A recorder writes what a caller sends the download client, and what
// comes back, while a flow is set for that caller (see serveControl). Each
// flow is one file, <dir>/<caller>/<flow>.jsonl, one exchange per line:
// the contract the qBittorrent-compatible API is built and tested against
// (testdata/qbt/README.md).
//
// Nothing secret is written: passwords, API keys and session cookies are
// replaced with "REDACTED" by name, and then, in case a caller put one
// somewhere unexpected, every known secret and every session ID seen is
// replaced wherever it appears.
type recorder struct {
	dir string
	// recordsQBittorrent says the callers lead to qBittorrent; while they
	// lead to Umbra nothing is recorded.
	recordsQBittorrent bool

	mu    sync.Mutex
	flows map[string]*flow // by caller; a caller without one isn't recorded
	sids  map[string]bool  // session IDs seen, to scrub wherever they appear
}

// A flow is one recording in progress.
type flow struct {
	name string
	file *os.File
	seq  int
	// seen counts identical exchanges (same request, same answer), so a
	// caller polling with nothing changing doesn't fill the file.
	seen map[[32]byte]int
}

// keepIdentical is how many copies of an identical exchange a flow keeps.
const keepIdentical = 2

// redacted replaces every secret in a recording.
const redacted = "REDACTED"

func newRecorder(dir string) *recorder {
	return &recorder{dir: dir, recordsQBittorrent: true, flows: map[string]*flow{}, sids: map[string]bool{}}
}

// start begins recording caller's traffic as flow name, replacing an
// earlier recording of the same flow. An empty name stops recording it.
func (rec *recorder) start(caller, name string) error {
	if _, ok := callerPorts[caller]; !ok {
		return fmt.Errorf("no caller %q", caller)
	}
	if name != "" && !rec.recordsQBittorrent {
		return errors.New("the apps are using Umbra, and recordings are qBittorrent's answers: `just dev-stack-use qbittorrent` first")
	}
	if name != "" && !flowName.MatchString(name) {
		return fmt.Errorf("a flow's name is lowercase letters, digits and dashes, not %q", name)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if old := rec.flows[caller]; old != nil {
		_ = old.file.Close()
		delete(rec.flows, caller)
	}
	if name == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(rec.dir, caller), 0o755); err != nil { //nolint:gosec // testdata in the repo, meant to be read
		return err
	}
	// caller is one of callerPorts and name matches flowName (above), so
	// the file stays in its caller's folder.
	f, err := os.Create(filepath.Join(rec.dir, caller, name+".jsonl")) //nolint:gosec // see above
	if err != nil {
		return err
	}
	rec.flows[caller] = &flow{name: name, file: f, seen: map[[32]byte]int{}}
	return nil
}

var flowName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// recording reports the flow being recorded for each caller.
func (rec *recorder) recording() map[string]string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	out := map[string]string{}
	for caller, f := range rec.flows {
		out[caller] = f.name
	}
	return out
}

// An exchange is one line of a recording.
type exchange struct {
	Seq      int       `json:"seq"`
	At       time.Time `json:"at"`
	Request  message   `json:"request"`
	Response message   `json:"response"`
}

// A message is a request or an answer. A body is written in the most
// readable form that keeps it exact: form fields, multipart parts, JSON,
// text, or base64 for anything else.
type message struct {
	Method     string              `json:"method,omitempty"`
	Path       string              `json:"path,omitempty"`
	Query      url.Values          `json:"query,omitempty"`
	Status     int                 `json:"status,omitempty"`
	Headers    map[string][]string `json:"headers,omitempty"`
	Form       url.Values          `json:"form,omitempty"`
	Parts      []part              `json:"parts,omitempty"`
	JSON       json.RawMessage     `json:"json,omitempty"`
	Body       string              `json:"body,omitempty"`
	BodyBase64 string              `json:"body_base64,omitempty"`
}

// A part is one part of a multipart form (torrents/add with a file).
type part struct {
	Name        string `json:"name"`
	Filename    string `json:"filename,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Text        string `json:"text,omitempty"`
	Base64      string `json:"base64,omitempty"`
}

// save writes one exchange to caller's flow, if one is being recorded.
func (rec *recorder) save(caller string, req *http.Request, reqBody []byte, resp *http.Response, respBody []byte) error {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	f := rec.flows[caller]
	if f == nil {
		return nil
	}
	rec.learnSIDs(req.Header, resp.Header)

	var ex exchange
	ex.Request = message{Method: req.Method, Path: req.URL.Path, Headers: keepHeaders(req.Header, dropRequestHeaders)}
	// Go keeps Host apart from the other headers; qBittorrent's cross-site
	// check compares it with Origin and Referer, so it's recorded too.
	ex.Request.Headers["Host"] = []string{req.Host}
	if q := req.URL.Query(); len(q) > 0 {
		ex.Request.Query = redactValues(q)
	}
	setBody(&ex.Request, req.Header.Get("Content-Type"), reqBody)
	ex.Response = message{Status: resp.StatusCode, Headers: keepHeaders(resp.Header, dropResponseHeaders)}
	setBody(&ex.Response, resp.Header.Get("Content-Type"), respBody)

	sum, err := sameness(ex)
	if err != nil {
		return err
	}
	f.seen[sum]++
	if f.seen[sum] > keepIdentical {
		return nil
	}
	f.seq++
	ex.Seq, ex.At = f.seq, time.Now().UTC()
	line, err := json.Marshal(ex)
	if err != nil {
		return err
	}
	_, err = f.file.Write(append(rec.scrub(line), '\n'))
	return err
}

// sameness is what two exchanges have in common when they're the same
// apart from what changes every time: a session cookie's expiry and a
// request's trace ID. (Sequence and time aren't set yet.)
func sameness(ex exchange) ([32]byte, error) {
	b, err := json.Marshal(ex)
	if err != nil {
		return [32]byte{}, err
	}
	var c exchange
	if err := json.Unmarshal(b, &c); err != nil {
		return [32]byte{}, err
	}
	delete(c.Request.Headers, "Traceparent")
	if _, ok := c.Response.Headers["Set-Cookie"]; ok {
		c.Response.Headers["Set-Cookie"] = []string{"set"}
	}
	if b, err = json.Marshal(c); err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(b), nil
}

// learnSIDs remembers every session ID in a request's cookies or an
// answer's Set-Cookie, and every API key sent as a Bearer token, so scrub
// can remove them wherever they appear.
func (rec *recorder) learnSIDs(reqH, respH http.Header) {
	if key, ok := strings.CutPrefix(reqH.Get("Authorization"), "Bearer "); ok {
		rec.sids[key] = true
	}
	for _, c := range (&http.Request{Header: reqH}).Cookies() {
		rec.sids[c.Value] = true
	}
	for _, c := range (&http.Response{Header: respH}).Cookies() {
		rec.sids[c.Value] = true
	}
}

// scrub replaces the stack's password and API keys, and every session ID
// seen, wherever they appear in a line.
func (rec *recorder) scrub(line []byte) []byte {
	secrets := []string{devPassword, radarrKey, sonarrKey, prowlarrKey, crossSeedKey}
	for sid := range rec.sids {
		if len(sid) >= 8 { // short values could match ordinary text
			secrets = append(secrets, sid)
		}
	}
	for _, s := range secrets {
		line = bytes.ReplaceAll(line, []byte(s), []byte(redacted))
	}
	return line
}

// Headers that say nothing about the API (the proxy or Go's HTTP stack
// sets them), left out of recordings.
var (
	dropRequestHeaders  = []string{"Accept-Encoding", "Connection", "Content-Length", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"}
	dropResponseHeaders = []string{"Connection", "Content-Length", "Date"}
)

// keepHeaders copies h without the dropped headers, with cookies and
// credentials redacted.
func keepHeaders(h http.Header, drop []string) map[string][]string {
	out := map[string][]string{}
	for name, values := range h {
		if containsFold(drop, name) {
			continue
		}
		switch http.CanonicalHeaderKey(name) {
		case "Cookie":
			values = redactCookies(values, -1)
		case "Set-Cookie":
			values = redactCookies(values, 1)
		case "Authorization":
			// The scheme stays ("Basic REDACTED"): which one a caller uses
			// matters to the API.
			out := make([]string, len(values))
			for i, v := range values {
				scheme, _, _ := strings.Cut(v, " ")
				out[i] = scheme + " " + redacted
			}
			values = out
		case "X-Api-Key":
			values = []string{redacted}
		}
		out[name] = values
	}
	return out
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// redactCookies replaces the values of the first n cookies in each
// header (n < 0: all), keeping names and attributes. A Cookie header holds
// only cookies; in a Set-Cookie only the first name=value is the cookie
// and the rest are attributes, so "SID=abc; path=/" becomes
// "SID=REDACTED; path=/".
func redactCookies(values []string, n int) []string {
	out := make([]string, len(values))
	for i, v := range values {
		left := n
		out[i] = cookieValue.ReplaceAllStringFunc(v, func(kv string) string {
			if left == 0 {
				return kv
			}
			left--
			return kv[:strings.Index(kv, "=")+1] + redacted
		})
	}
	return out
}

var cookieValue = regexp.MustCompile(`[^=;\s]+=[^;]*`)

// secretName reports whether a field's name says it holds a secret.
func secretName(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"password", "passkey", "secret", "token", "api_key", "apikey"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// redactValues redacts query or form fields with secret names, and
// secrets inside fields holding JSON (app/setPreferences' json=).
func redactValues(v url.Values) url.Values {
	out := url.Values{}
	for name, values := range v {
		vals := make([]string, len(values))
		for i, s := range values {
			switch {
			case secretName(name) && s != "":
				vals[i] = redacted
			case strings.HasPrefix(strings.TrimSpace(s), "{"):
				vals[i] = string(redactJSON([]byte(s)))
			default:
				vals[i] = s
			}
		}
		out[name] = vals
	}
	return out
}

// redactJSON replaces the non-empty string values of secret-named keys,
// at any depth. An empty one is kept, so the field's type still shows.
// Anything that isn't JSON comes back unchanged.
func redactJSON(b []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // numbers stay exactly as qBittorrent wrote them
	var v any
	if dec.Decode(&v) != nil {
		return b
	}
	out, err := json.Marshal(redactAny(v))
	if err != nil {
		return b
	}
	return out
}

func redactAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && s != "" && secretName(k) {
				t[k] = redacted
			} else {
				t[k] = redactAny(x)
			}
		}
	case []any:
		for i, x := range t {
			t[i] = redactAny(x)
		}
	}
	return v
}

// setBody puts body into m in the most readable exact form.
func setBody(m *message, contentType string, body []byte) {
	if len(body) == 0 {
		return
	}
	mt, params, _ := mime.ParseMediaType(contentType)
	switch {
	case mt == "application/x-www-form-urlencoded":
		if v, err := url.ParseQuery(string(body)); err == nil {
			m.Form = redactValues(v)
			return
		}
	case mt == "multipart/form-data":
		if parts, err := readParts(body, params["boundary"]); err == nil {
			m.Parts = parts
			return
		}
	case mt == "application/json" || json.Valid(body) && (body[0] == '{' || body[0] == '['):
		if json.Valid(body) {
			m.JSON = redactJSON(body)
			return
		}
	}
	if utf8.Valid(body) {
		m.Body = string(body)
	} else {
		m.BodyBase64 = base64.StdEncoding.EncodeToString(body)
	}
}

// readParts splits a multipart form into its parts.
func readParts(body []byte, boundary string) ([]part, error) {
	r := multipart.NewReader(bytes.NewReader(body), boundary)
	var parts []part
	for {
		p, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(p)
		if err != nil {
			return nil, err
		}
		pt := part{Name: p.FormName(), Filename: p.FileName(), ContentType: p.Header.Get("Content-Type")}
		switch {
		case secretName(pt.Name) && len(data) > 0:
			pt.Text = redacted
		case pt.Filename == "" && utf8.Valid(data):
			pt.Text = string(data)
		default:
			pt.Base64 = base64.StdEncoding.EncodeToString(data)
		}
		parts = append(parts, pt)
	}
}

// serveControl is the proxy's control port (inside the stack only):
//
//	POST /flow?caller=radarr&flow=grab   record radarr's traffic as "grab"
//	POST /flow?caller=radarr             stop recording radarr
//	GET  /                               what is being recorded
//
// `just dev-stack-record` calls it.
func (rec *recorder) serveControl() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /flow", func(w http.ResponseWriter, r *http.Request) {
		caller, name := r.URL.Query().Get("caller"), r.URL.Query().Get("flow")
		if err := rec.start(caller, name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Plain text, and both names were checked by start.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if name == "" {
			fmt.Fprintf(w, "stopped recording %s\n", caller) //nolint:gosec // see above
			return
		}
		fmt.Fprintf(w, "recording %s as testdata/qbt/%s/%s.jsonl\n", caller, caller, name) //nolint:gosec // see above
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		now := rec.recording()
		if len(now) == 0 {
			fmt.Fprintln(w, "recording nothing")
			return
		}
		callers := make([]string, 0, len(now))
		for c := range now {
			callers = append(callers, c)
		}
		sort.Strings(callers)
		for _, c := range callers {
			fmt.Fprintf(w, "%s: %s\n", c, now[c])
		}
	})
	return mux
}
