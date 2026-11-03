package qbt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/torrents"
)

// The contract: what a real qBittorrent answered the callers, recorded in
// testdata/qbt/ (and, for what no caller asked, by hand in
// testdata/qbt/reference/). Each caller's flows are replayed against
// Umbra in the order they were recorded, the .torrent files they added
// included, so the torrents are the same ones. Each answer must have the
// recorded status and every field the recording has, with the same JSON
// type, all the way down. Extra fields are fine; missing ones fail.
//
// Values depend on timing (progress, speeds), so they aren't compared,
// except the version numbers callers choose by. The end-to-end runs in the
// dev stack compare behaviour (docs/m3-plan.md, step 6).

// exchange is one recorded request and answer (tools/stack/record.go).
type exchange struct {
	file     string
	Request  recorded `json:"request"`
	Response recorded `json:"response"`
}

type recorded struct {
	Method string              `json:"method"`
	Path   string              `json:"path"`
	Query  map[string][]string `json:"query"`
	Form   map[string][]string `json:"form"`
	Parts  []recordedPart      `json:"parts"`
	Status int                 `json:"status"`
	JSON   json.RawMessage     `json:"json"`
	Body   string              `json:"body"`
}

type recordedPart struct {
	Name        string `json:"name"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Text        string `json:"text"`
	Base64      string `json:"base64"`
}

// flows are each caller's recordings in the order testdata/qbt/README.md
// runs them (later ones use torrents the earlier ones added).
var flows = map[string][]string{
	"radarr":     {"test", "grab", "import", "test-apikey", "grab-options-to-import", "remove-completed"},
	"sonarr":     {"test", "grab", "import", "remove-queued"},
	"prowlarr":   {"test", "grab"},
	"autobrr":    {"test", "push", "reannounce"},
	"cross-seed": {"startup", "search-inject"},
	"homepage":   {"widget"},
	"reference":  {"by-hand"},
}

func loadFlow(t *testing.T, caller, flow string) []exchange {
	t.Helper()
	f := filepath.Join("../../testdata/qbt", caller, flow+".jsonl")
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	var out []exchange
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var x exchange
		if err := json.Unmarshal(sc.Bytes(), &x); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		x.file = caller + "/" + flow
		out = append(out, x)
	}
	return out
}

// Every recording is listed in flows, so none is left out of the test.
func TestEveryRecordingIsReplayed(t *testing.T) {
	files, _ := filepath.Glob("../../testdata/qbt/*/*.jsonl")
	for _, f := range files {
		caller, flow := filepath.Base(filepath.Dir(f)), strings.TrimSuffix(filepath.Base(f), ".jsonl")
		if !slices.Contains(flows[caller], flow) {
			t.Errorf("%s/%s isn't in flows", caller, flow)
		}
	}
}

// exactText are plain-text answers whose words callers act on.
var exactText = map[string]bool{"/api/v2/app/version": true, "/api/v2/app/webapiVersion": true}

var hashPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

func TestRecordedFlowsMatch(t *testing.T) {
	var allRecs []exchange
	for caller := range flows {
		for _, flow := range flows[caller] {
			allRecs = append(allRecs, loadFlow(t, caller, flow)...)
		}
	}
	cats := categoriesIn(allRecs)
	for caller, names := range flows {
		t.Run(caller, func(t *testing.T) {
			e := newEnv(t)
			// The categories the stack's qBittorrent had, and a torrent
			// standing in for ones another caller added (reads only).
			sample := e.addSample(t, cats)
			for _, flow := range names {
				for _, x := range loadFlow(t, caller, flow) {
					e.check(t, x, sample)
				}
			}
		})
	}
}

// check replays one exchange and compares the answer with the recorded
// one.
func (e *env) check(t *testing.T, x exchange, sample string) {
	t.Helper()
	req := x.Request
	if x.Response.Status == http.StatusForbidden {
		return // a session that ran out; Umbra's requests here are always signed
	}
	name := fmt.Sprintf("%s %s %s", x.file, req.Method, strings.TrimPrefix(req.Path, "/api/v2"))
	code, body := e.replay(t, req, sample)
	if code != x.Response.Status {
		t.Errorf("%s: status %d, recorded %d: %s", name, code, x.Response.Status, body)
		return
	}
	if len(x.Response.JSON) == 0 {
		if exactText[req.Path] && body != x.Response.Body {
			t.Errorf("%s: %q, recorded %q", name, body, x.Response.Body)
		}
		return
	}
	var want, got any
	_ = json.Unmarshal(x.Response.JSON, &want)
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Errorf("%s: not JSON: %s", name, body)
		return
	}
	// A list can come back empty here where qBittorrent's had torrents
	// other callers added: then the whole list stands in.
	if l, isList := got.([]any); isList && len(l) == 0 {
		if w, isList := want.([]any); isList && len(w) > 0 {
			all := recorded{Method: "GET", Path: req.Path, Query: map[string][]string{}}
			for _, k := range []string{"includeFiles", "includeTrackers"} {
				if v := param2(req, k); v != "" {
					all.Query[k] = []string{v}
				}
			}
			_, body = e.replay(t, all, sample)
			_ = json.Unmarshal([]byte(body), &got)
		}
	}
	for _, p := range missingFields(want, got, rootMaps[req.Path], "") {
		t.Errorf("%s: %s", name, p)
	}
}

// replay sends a recorded request to Umbra, signed with the app password
// (and auth/login given it). In a read, a torrent Umbra doesn't have
// (another caller's) is swapped for the sample.
func (e *env) replay(t *testing.T, req recorded, sample string) (int, string) {
	t.Helper()
	app := e.settings.Security().AppPassword
	have := map[string]bool{}
	if eng, err := e.torrents.Engine(); err == nil {
		for _, s := range eng.List() {
			have[s.Hash] = true
		}
	}
	read := reads[req.Path]
	value := func(k, v string) string {
		if read && hashPattern.MatchString(v) && !have[v] {
			v = sample
		}
		if k == "password" && req.Path == "/api/v2/auth/login" {
			v = app
		}
		// The stack's download folder is this test's.
		if rest, ok := strings.CutPrefix(v, stackDownloads); ok && (rest == "" || rest[0] == '/') {
			v = e.settings.Downloads().Folder + rest
		}
		return v
	}
	swap := func(in map[string][]string) url.Values {
		out := url.Values{}
		for k, vs := range in {
			for _, v := range vs {
				out.Add(k, value(k, v))
			}
		}
		return out
	}
	path := strings.TrimPrefix(req.Path, "/api/v2")
	if q := swap(req.Query).Encode(); q != "" {
		path += "?" + q
	}
	headers := []string{"Authorization", basic("", app)}
	if req.Form != nil {
		headers = append(headers, "form", swap(req.Form).Encode())
	}
	if len(req.Parts) > 0 {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for _, p := range req.Parts {
			if p.Filename == "" {
				_ = mw.WriteField(p.Name, value(p.Name, p.Text))
				continue
			}
			b, err := base64.StdEncoding.DecodeString(p.Base64)
			if err != nil {
				t.Fatalf("a recorded file: %v", err)
			}
			fw, _ := mw.CreateFormFile(p.Name, p.Filename)
			_, _ = fw.Write(b)
		}
		_ = mw.Close()
		headers = append(headers, "body", buf.String(), "Content-Type", mw.FormDataContentType())
	}
	code, body, _ := e.call(t, req.Method, path, headers...)
	return code, body
}

// stackDownloads is the download folder in the dev stack's containers.
const stackDownloads = "/downloads"

// reads are the addresses that change nothing.
var reads = map[string]bool{
	"/api/v2/app/version": true, "/api/v2/app/webapiVersion": true, "/api/v2/app/buildInfo": true,
	"/api/v2/app/defaultSavePath": true, "/api/v2/app/preferences": true,
	"/api/v2/torrents/info": true, "/api/v2/torrents/properties": true, "/api/v2/torrents/trackers": true,
	"/api/v2/torrents/files": true, "/api/v2/torrents/categories": true, "/api/v2/torrents/tags": true,
	"/api/v2/transfer/info": true, "/api/v2/transfer/speedLimitsMode": true, "/api/v2/sync/maindata": true,
}

func param2(r recorded, k string) string {
	if v := r.Query[k]; len(v) > 0 {
		return v[0]
	}
	if v := r.Form[k]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// rootMaps names the objects whose keys are data (hashes, category
// names, tracker addresses) rather than fields: their values are
// compared with each other instead. Keyed by path, then by the field
// within the answer ("" for the answer itself).
var rootMaps = map[string]map[string]bool{
	"/api/v2/torrents/categories": {"": true},
	"/api/v2/sync/maindata":       {"torrents": true, "categories": true, "trackers": true},
}

// missingFields lists what want has that got lacks or has with another
// JSON type. For a list, the fields every recorded element has must be on
// every element of got.
func missingFields(want, got any, maps map[string]bool, at string) []string {
	if want == nil {
		return nil // null: qBittorrent's "not set"; Umbra may say more
	}
	if kind(want) != kind(got) {
		return []string{fmt.Sprintf("%s: %s, recorded %s", orRoot(at), kind(got), kind(want))}
	}
	var out []string
	switch w := want.(type) {
	case map[string]any:
		g := got.(map[string]any)
		if maps[at] {
			// Compare values to values: every recorded value's fields on
			// every one of ours.
			var ws, gs []any
			for _, v := range w {
				ws = append(ws, v)
			}
			for _, v := range g {
				gs = append(gs, v)
			}
			return missingInList(ws, gs, maps, at+"{}")
		}
		keys := make([]string, 0, len(w))
		for k := range w {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			gv, ok := g[k]
			if !ok {
				out = append(out, fmt.Sprintf("%s: missing", join(at, k)))
				continue
			}
			out = append(out, missingFields(w[k], gv, maps, join(at, k))...)
		}
	case []any:
		out = missingInList(w, got.([]any), maps, at+"[]")
	}
	return out
}

func missingInList(want, got []any, maps map[string]bool, at string) []string {
	if len(want) == 0 || len(got) == 0 {
		return nil
	}
	common, ok := want[0].(map[string]any)
	if !ok {
		return missingFields(want[0], got[0], maps, at)
	}
	// The fields (and their types) every recorded element has.
	shared := map[string]any{}
	for k, v := range common {
		shared[k] = v
	}
	for _, w := range want[1:] {
		wm, _ := w.(map[string]any)
		for k := range shared {
			if _, ok := wm[k]; !ok {
				delete(shared, k)
			}
		}
	}
	var out []string
	for i, g := range got {
		for _, p := range missingFields(shared, g, maps, at) {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
		if i > 50 {
			break
		}
	}
	return out
}

func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "list"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func join(at, k string) string {
	if at == "" {
		return k
	}
	return at + "." + k
}

func orRoot(at string) string {
	if at == "" {
		return "the answer"
	}
	return at
}

// categoriesIn is every category name in the recorded answers, so the
// callers' category filters find something.
func categoriesIn(recs []exchange) []string {
	var out []string
	for _, x := range recs {
		if x.Request.Path != "/api/v2/torrents/categories" {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(x.Response.JSON, &m)
		for name := range m {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

// addSample gives Umbra a download folder, the categories and one stopped torrent of two
// files in the first, tagged, with a tracker on a closed local port (so
// its row has one). It returns the torrent's hash.
func (e *env) addSample(t *testing.T, categories []string) string {
	t.Helper()
	d := e.settings.Downloads()
	d.Folder = t.TempDir()
	for _, c := range categories {
		d.Categories = append(d.Categories, settings.Category{Name: c})
	}
	if _, err := e.settings.SaveDownloads(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	file, hash := sampleTorrent(t)
	cat := ""
	if len(categories) > 0 {
		cat = categories[0]
	}
	if _, _, err := e.torrents.Add(torrents.AddRequest{Torrent: file, Category: cat, Tags: []string{"cross-seed"}, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	return hash
}

// sampleTorrent is a made-up season pack of two files.
func sampleTorrent(t *testing.T) ([]byte, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Made.Up.S01")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"Made.Up.S01E01.mkv", "Made.Up.S01E02.mkv"} {
		if err := os.WriteFile(filepath.Join(dir, n), bytes.Repeat([]byte(n), 9000), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(dir); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{Announce: "http://127.0.0.1:1/announce", CreatedBy: "umbra tests", Comment: "made up"}
	var err error
	if mi.InfoBytes, err = bencode.Marshal(info); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mi.HashInfoBytes().HexString()
}
