// Command qbtcompare (`just qbt-compare`) asks the dev stack's
// qBittorrent and Umbra the same questions through qBittorrent's Web API
// and shows where their answers differ, for checking by eye
// (docs/m3-plan.md, step 6).
//
// Only reads are sent (the list, a torrent's details, the preferences,
// sync/maindata, ...), so nothing changes in either client. Torrents are
// compared one by one where both clients have the same one (the same info
// hash), so the stack's apps should have grabbed a few through each.
//
// What it reports, for each question:
//
//   - a different status code, a field Umbra leaves out, or a field of a
//     different JSON type: differences that matter (the apps may break),
//     and the exit code is 1;
//   - fields with different values: shown, for a person to judge (the two
//     clients have their own settings, and torrents at different points);
//     fields that only say when or how fast (added_on, dlspeed, ...) are
//     counted, not shown;
//   - fields only Umbra has are fine and only counted.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
)

func main() {
	qbtURL := flag.String("qbittorrent", "http://127.0.0.1:7990", "the stack's qBittorrent")
	umbraURL := flag.String("umbra", "http://127.0.0.1:7991", "the stack's Umbra")
	user := flag.String("user", "dev", "the dev stack's account")
	password := flag.String("password", "umbra-dev-stack", "the dev stack's password (qBittorrent's, and Umbra's account)")
	flag.Parse()

	matter, err := run(os.Stdout, *qbtURL, *umbraURL, *user, *password)
	if err != nil {
		fmt.Fprintln(os.Stderr, "qbt-compare:", err)
		os.Exit(2)
	}
	if matter > 0 {
		fmt.Printf("\n%d difference(s) that matter.\n", matter)
		os.Exit(1)
	}
	fmt.Println("\nNo differences that matter.")
}

// --- signing in -------------------------------------------------------------

// apiClient asks one client's /api/v2.
type apiClient struct {
	name, base string
	http       *http.Client
}

func newAPIClient(name, base string) *apiClient {
	jar, _ := cookiejar.New(nil)
	return &apiClient{name: name, base: strings.TrimRight(base, "/"), http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

// login signs in once. A refusal stops everything: qBittorrent bans an
// address after a few wrong passwords, and the stack's apps share it.
func (c *apiClient) login(user, password string) error {
	form := url.Values{"username": {user}, "password": {password}}.Encode()
	resp, err := send(c.http, http.MethodPost, c.base+"/api/v2/auth/login", "application/x-www-form-urlencoded", strings.NewReader(form))
	if err != nil {
		return fmt.Errorf("%s: %w (is the dev stack up? `just dev-stack`)", c.name, err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("%s refused the sign-in: HTTP %d %s", c.name, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// umbraAppPassword signs in to Umbra's own API with the account and reads
// the app password (Settings → Security), which is all /api/v2 takes.
func umbraAppPassword(base, user, password string) (string, error) {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	creds, _ := json.Marshal(map[string]string{"username": user, "password": password})
	resp, err := send(hc, http.MethodPost, base+"/api/v1/auth/login", "application/json", bytes.NewReader(creds))
	if err != nil {
		return "", fmt.Errorf("signing in to Umbra: %w (is the dev stack up? `just dev-stack`)", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("signing in to Umbra with the account: HTTP %d", resp.StatusCode)
	}
	resp, err = send(hc, http.MethodGet, base+"/api/v1/settings/security", "", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var sec struct {
		AppPassword string `json:"appPassword"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sec); err != nil {
		return "", fmt.Errorf("reading Umbra's app password: HTTP %d: %w", resp.StatusCode, err)
	}
	if sec.AppPassword == "" {
		return "", fmt.Errorf("reading Umbra's app password: HTTP %d, none in the answer", resp.StatusCode)
	}
	return sec.AppPassword, nil
}

// send makes one request; contentType is for a body.
func send(hc *http.Client, method, url, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), method, url, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return hc.Do(req)
}

// answer is one reply: its status, and its body as JSON (or text).
type answer struct {
	status int
	json   any
	text   string
}

func (c *apiClient) ask(path string) (answer, error) {
	resp, err := send(c.http, http.MethodGet, c.base+"/api/v2"+path, "", nil)
	if err != nil {
		return answer{}, fmt.Errorf("%s %s: %w", c.name, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return answer{}, err
	}
	a := answer{status: resp.StatusCode, text: strings.TrimSpace(string(body))}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(body, &a.json); err != nil {
			return answer{}, fmt.Errorf("%s %s: the answer isn't JSON: %w", c.name, path, err)
		}
	}
	return a, nil
}

// --- the questions ----------------------------------------------------------

// question is one read, and how to line up its answer's lists.
type question struct {
	path string
	// key names, for each list in the answer (by its path, "" the top),
	// the field that identifies its items, so they're compared item by
	// item, not by position. Lists not named are compared by position.
	key map[string]string
	// only keeps the parts of the answer to compare (by key at the top),
	// nil for all of it.
	only func(key string) bool
}

func run(out io.Writer, qbtURL, umbraURL, user, password string) (int, error) {
	qbt := newAPIClient("qBittorrent", qbtURL)
	if err := qbt.login(user, password); err != nil {
		return 0, err
	}
	appPassword, err := umbraAppPassword(umbraURL, user, password)
	if err != nil {
		return 0, err
	}
	umbra := newAPIClient("Umbra", umbraURL)
	if err := umbra.login(user, appPassword); err != nil {
		return 0, err
	}

	// The torrents both have.
	var lists [2]map[string]string // hash → name
	for i, c := range []*apiClient{qbt, umbra} {
		a, err := c.ask("/torrents/info")
		if err != nil {
			return 0, err
		}
		lists[i] = map[string]string{}
		items, _ := a.json.([]any)
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				h, _ := m["hash"].(string)
				n, _ := m["name"].(string)
				lists[i][h] = n
			}
		}
	}
	var both []string
	for h := range lists[0] {
		if _, ok := lists[1][h]; ok {
			both = append(both, h)
		}
	}
	sort.Slice(both, func(a, b int) bool { return lists[0][both[a]] < lists[0][both[b]] })
	inBoth := func(h string) bool { return slices.Contains(both, h) }
	names := lists[0]
	fmt.Fprintf(out, "qBittorrent has %d torrents, Umbra %d; %d are in both and compared:\n", len(lists[0]), len(lists[1]), len(both))
	for _, h := range both {
		fmt.Fprintf(out, "  %s\n", names[h])
	}
	if len(both) == 0 {
		fmt.Fprintln(out, "  (none: have an app grab the same release through each client first)")
	}

	questions := []question{
		{path: "/app/version"},
		{path: "/app/webapiVersion"},
		{path: "/app/buildInfo"},
		{path: "/app/defaultSavePath"},
		{path: "/app/preferences"},
		{path: "/transfer/info"},
		{path: "/transfer/speedLimitsMode"},
		{path: "/torrents/categories"},
		{path: "/torrents/tags"},
		{path: "/torrents/info?hashes=" + strings.Join(both, "|"), key: map[string]string{"": "hash"}},
		{path: "/sync/maindata?rid=0", only: func(k string) bool { return k != "torrents" }},
		{path: "/sync/maindata?rid=0", only: func(k string) bool { return k == "torrents" }},
	}
	for _, h := range both {
		questions = append(questions,
			question{path: "/torrents/properties?hash=" + h},
			question{path: "/torrents/trackers?hash=" + h, key: map[string]string{"": "url"}},
			question{path: "/torrents/files?hash=" + h, key: map[string]string{"": "index"}},
		)
	}

	matter := 0
	for _, q := range questions {
		qa, err := qbt.ask(q.path)
		if err != nil {
			return 0, err
		}
		ua, err := umbra.ask(q.path)
		if err != nil {
			return 0, err
		}
		d := &diff{key: q.key, names: names, inBoth: inBoth}
		if qa.status != ua.status {
			d.matter = append(d.matter, fmt.Sprintf("status: qBittorrent %d, Umbra %d", qa.status, ua.status))
		} else if qa.json == nil || ua.json == nil {
			if qa.text != ua.text {
				d.values = append(d.values, fmt.Sprintf("answer: qBittorrent %q, Umbra %q", short(qa.text), short(ua.text)))
			}
		} else {
			qj, uj := qa.json, ua.json
			if q.only != nil {
				qj, uj = keep(qj, q.only), keep(uj, q.only)
			}
			d.compare("", qj, uj)
		}
		matter += d.report(out, readable(q.path, names))
	}
	return matter, nil
}

// keep is a JSON object's keys that only allows.
func keep(v any, only func(string) bool) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := map[string]any{}
	for k, x := range m {
		if only(k) {
			out[k] = x
		}
	}
	return out
}

// readable puts names in place of hashes in a question's path.
func readable(path string, names map[string]string) string {
	if i := strings.Index(path, "hashes="); i >= 0 && len(path) > i+60 {
		return path[:i] + "hashes=(the torrents in both)"
	}
	for h, n := range names {
		path = strings.ReplaceAll(path, h, n)
	}
	return path
}

// --- comparing --------------------------------------------------------------

// timing are fields whose values say when or how fast, so they differ
// between any two clients; only their presence and type are compared.
var timing = []string{
	"added_on", "completion_on", "last_activity", "seen_complete", "time_active", "seeding_time",
	"eta", "dlspeed", "upspeed", "dl_info_speed", "up_info_speed", "reannounce", "rid",
	"addition_date", "completion_date", "last_seen", "dl_speed", "up_speed", "dl_speed_avg", "up_speed_avg",
	"next_announce", "min_announce", "popularity", "availability",
	"alltime_dl", "alltime_ul", //nolint:misspell // qBittorrent's names
	"dl_info_data", "up_info_data", "downloaded", "uploaded", "downloaded_session", "uploaded_session",
	"total_downloaded", "total_uploaded", "total_downloaded_session", "total_uploaded_session",
	"num_seeds", "num_leechs", "num_complete", "num_incomplete", "num_peers", "num_downloaded",
	"seeds", "seeds_total", "peers", "peers_total", "connections_count", "dht_nodes",
	"ratio", "share_ratio", "free_space_on_disk", "average_time_queue", "queued_io_jobs",
	"total_buffers_size", "total_peer_connections", "total_queued_size", "total_wasted_session",
	"read_cache_hits", "read_cache_overload", "write_cache_overload", "global_ratio", "time_elapsed",
	"request_latency",
}

type diff struct {
	key    map[string]string
	names  map[string]string
	inBoth func(hash string) bool

	matter []string // missing fields, other types
	values []string // other values
	timing int      // timing fields with other values
	extra  int      // fields only Umbra has
}

// compare walks qBittorrent's answer q beside Umbra's u.
func (d *diff) compare(path string, q, u any) {
	if kind(q) != kind(u) {
		if q == nil || u == nil { // null where the other has a value: still the same field
			d.values = append(d.values, fmt.Sprintf("%s: qBittorrent %s, Umbra %s", d.label(path), show(q), show(u)))
			return
		}
		d.matter = append(d.matter, fmt.Sprintf("%s: qBittorrent gives %s, Umbra %s", d.label(path), kind(q), kind(u)))
		return
	}
	switch qv := q.(type) {
	case map[string]any:
		uv := u.(map[string]any)
		for _, k := range sortedKeys(qv) {
			// A torrent only one client has, in maindata's map by hash.
			if len(k) == 40 && d.names != nil && !d.inBoth(k) && isHex(k) {
				continue
			}
			x, ok := uv[k]
			if !ok {
				d.matter = append(d.matter, fmt.Sprintf("%s: Umbra leaves it out", d.label(join(path, k))))
				continue
			}
			d.compare(join(path, k), qv[k], x)
		}
		for k := range uv {
			if _, ok := qv[k]; !ok && (len(k) != 40 || !isHex(k)) {
				d.extra++
			}
		}
	case []any:
		uv := u.([]any)
		// A list of torrents' hashes (sync/maindata's trackers): only the
		// torrents in both, in any order.
		if qh, ok := d.hashes(qv); ok {
			if uh, ok := d.hashes(uv); ok && !slices.Equal(qh, uh) {
				d.values = append(d.values, fmt.Sprintf("%s: qBittorrent %s, Umbra %s", d.label(path), d.label(strings.Join(qh, ", ")), d.label(strings.Join(uh, ", "))))
			}
			return
		}
		if field, ok := d.key[path]; ok {
			byKey := map[string]any{}
			for _, x := range uv {
				byKey[fmt.Sprint(field0(x, field))] = x
			}
			for _, x := range qv {
				k := fmt.Sprint(field0(x, field))
				y, ok := byKey[k]
				if !ok {
					d.values = append(d.values, fmt.Sprintf("%s: Umbra has none with %s %s", d.label(path), field, d.labelKey(k)))
					continue
				}
				d.compare(join(path, "["+d.labelKey(k)+"]"), x, y)
			}
			return
		}
		if len(qv) != len(uv) {
			d.values = append(d.values, fmt.Sprintf("%s: qBittorrent lists %d, Umbra %d", d.label(path), len(qv), len(uv)))
		}
		for i := range min(len(qv), len(uv)) {
			d.compare(fmt.Sprintf("%s[%d]", path, i), qv[i], uv[i])
		}
	default:
		if reflect.DeepEqual(q, u) || sameMagnet(q, u) {
			return
		}
		if slices.Contains(timing, last(path)) {
			d.timing++
			return
		}
		d.values = append(d.values, fmt.Sprintf("%s: qBittorrent %s, Umbra %s", d.label(path), show(q), show(u)))
	}
}

// hashes says whether a non-empty list is all info hashes, and gives the
// ones of torrents in both clients, sorted.
func (d *diff) hashes(list []any) ([]string, bool) {
	if len(list) == 0 || d.inBoth == nil {
		return nil, false
	}
	out := []string{}
	for _, x := range list {
		h, ok := x.(string)
		if !ok || len(h) != 40 || !isHex(h) {
			return nil, false
		}
		if d.inBoth(h) {
			out = append(out, h)
		}
	}
	sort.Strings(out)
	return out, true
}

func (d *diff) report(out io.Writer, title string) int {
	status := "same"
	switch {
	case len(d.matter) > 0:
		status = "DIFFERS"
	case len(d.values) > 0:
		status = "values differ"
	}
	fmt.Fprintf(out, "\n%s: %s\n", title, status)
	for _, m := range d.matter {
		fmt.Fprintf(out, "  ! %s\n", m)
	}
	for _, v := range d.values {
		fmt.Fprintf(out, "    %s\n", v)
	}
	var notes []string
	if d.timing > 0 {
		notes = append(notes, fmt.Sprintf("%d timing or traffic value(s) differ", d.timing))
	}
	if d.extra > 0 {
		notes = append(notes, fmt.Sprintf("%d field(s) only Umbra has", d.extra))
	}
	if len(notes) > 0 {
		fmt.Fprintf(out, "    (%s; not shown)\n", strings.Join(notes, ", "))
	}
	return len(d.matter)
}

// label puts a torrent's name in place of its hash in a path.
func (d *diff) label(path string) string {
	if path == "" {
		return "the answer"
	}
	for h, n := range d.names {
		path = strings.ReplaceAll(path, h, n)
	}
	return path
}

func (d *diff) labelKey(k string) string {
	if n, ok := d.names[k]; ok {
		return n
	}
	return k
}

// sameMagnet says two values are magnet links with the same parameters,
// in whatever order.
func sameMagnet(a, b any) bool {
	as, ok1 := a.(string)
	bs, ok2 := b.(string)
	if !ok1 || !ok2 || !strings.HasPrefix(as, "magnet:?") || !strings.HasPrefix(bs, "magnet:?") {
		return false
	}
	aq, err1 := url.ParseQuery(strings.TrimPrefix(as, "magnet:?"))
	bq, err2 := url.ParseQuery(strings.TrimPrefix(bs, "magnet:?"))
	return err1 == nil && err2 == nil && reflect.DeepEqual(aq, bq)
}

func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case float64:
		return "a number"
	case string:
		return "text"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("%T", v)
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return short(string(b))
}

func short(s string) string {
	if len(s) > 120 {
		return s[:117] + "..."
	}
	return s
}

func field0(v any, field string) any {
	if m, ok := v.(map[string]any); ok {
		return m[field]
	}
	return nil
}

func join(path, k string) string {
	if path == "" {
		return k
	}
	if strings.HasPrefix(k, "[") {
		return path + k
	}
	return path + "." + k
}

// last is a path's last field name.
func last(path string) string {
	if i := strings.LastIndexAny(path, ".]"); i >= 0 {
		return path[i+1:]
	}
	return path
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func isHex(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
