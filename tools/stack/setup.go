package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/api/gen"
)

// runSetup connects the stack's apps once they're up, through their own
// APIs, and can run again: what's already there is left alone.
//
//   - Umbra: the dev account, the DHT and peer exchange off (its network has
//     no way out anyway), downloads to /downloads/umbra.
//   - Radarr and Sonarr: a root folder, the fake indexer, the download
//     client (on their proxy port; see downloadClient), no minimum release sizes
//     (the test videos are small), and the films and series the indexer
//     has, added unmonitored, so nothing is grabbed until a flow asks.
//   - Prowlarr: the fake indexer, and the download client for grabs from
//     its search.
//   - autobrr: the dev account, the download client with its rules on, the
//     fake indexer as a Torznab feed, and a filter for one release, left
//     off until a flow turns it on.
//
// The download client the apps are given is the one saved in the stack's
// state (qBittorrent at first), or the one -use names, which is then
// saved: an app's client that's already there gets that client's
// password. cross-seed's and Homepage's are in their settings files
// (prep).
func runSetup(ctx context.Context, logger *slog.Logger, args []string) error {
	fl := flag.NewFlagSet("setup", flag.ContinueOnError)
	wait := fl.Duration("wait", 5*time.Minute, "how long to wait for each app to come up")
	use := fl.String("use", "", "the download client to give the apps from now on: qbittorrent or umbra")
	apps := fl.Bool("apps", true, "set up the apps too (false: only Umbra, and save the choice)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, *wait)
	defer cancel()

	dc, err := readClient(stateFile)
	if err != nil {
		return err
	}
	if *use != "" {
		if _, ok := clientAddrs[*use]; !ok {
			return fmt.Errorf("-use takes qbittorrent or umbra, not %q", *use)
		}
		dc.Name = *use
	}
	steps := []struct {
		name string
		run  func(context.Context) error
	}{
		{"Umbra", func(ctx context.Context) error {
			pw, err := setupUmbra(ctx)
			if err != nil {
				return err
			}
			dc.AppPassword = pw
			return writeClient(stateFile, dc)
		}},
	}
	if *apps {
		steps = append(steps, []struct {
			name string
			run  func(context.Context) error
		}{
			{"Radarr", func(ctx context.Context) error { return setupArr(ctx, radarr, dc) }},
			{"Sonarr", func(ctx context.Context) error { return setupArr(ctx, sonarr, dc) }},
			{"Prowlarr", func(ctx context.Context) error { return setupProwlarr(ctx, dc) }},
			{"autobrr", func(ctx context.Context) error { return setupAutobrr(ctx, dc) }},
		}...)
	}
	for _, s := range steps {
		logger.Info("setting up", "app", s.name)
		if err := retry(ctx, logger.With("app", s.name), func() error { return s.run(ctx) }); err != nil {
			return fmt.Errorf("setting up %s: %w", s.name, err)
		}
	}
	logger.Info("the stack is set up",
		"qBittorrent", "http://127.0.0.1:7990", "Umbra", "http://127.0.0.1:7991",
		"Radarr", "http://127.0.0.1:7992", "Sonarr", "http://127.0.0.1:7993",
		"Prowlarr", "http://127.0.0.1:7994", "Homepage", "http://127.0.0.1:7996",
		"autobrr", "http://127.0.0.1:7997",
		"account", devUser, "password", devPassword, "the apps' download client", dc.Name)
	return nil
}

// retry runs f until it works or ctx ends: the apps take a while to start,
// and each step is safe to repeat. Each new error is logged, so a step
// that will never work doesn't wait in silence.
func retry(ctx context.Context, logger *slog.Logger, f func() error) error {
	var last error
	for {
		err := f()
		if err == nil {
			return nil
		}
		if last == nil || err.Error() != last.Error() {
			logger.Info("not yet, trying again", "error", err)
		}
		last = err
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w (last: %w)", ctx.Err(), last)
		case <-time.After(3 * time.Second):
		}
	}
}

// --- a small JSON client ---------------------------------------------------

type client struct {
	base   string
	apiKey string // sent as X-Api-Key, for the *arr apps
	http   *http.Client
}

func newClient(base, apiKey string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{base: base, apiKey: apiKey, http: &http.Client{Jar: jar, Timeout: time.Minute}}
}

type statusError struct {
	code int
	body string
}

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.code, e.body) }

func (c *client) call(ctx context.Context, method, path string, body, out any) error {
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
	if c.apiKey != "" {
		req.Header.Set("X-Api-Key", c.apiKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return statusError{resp.StatusCode, strings.TrimSpace(string(b))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// --- Umbra -----------------------------------------------------------------

// setupUmbra returns Umbra's app password.
func setupUmbra(ctx context.Context) (string, error) {
	c := newClient("http://umbra:7979", "")
	creds := gen.Credentials{Username: devUser, Password: devPassword}
	err := c.call(ctx, http.MethodPost, "/api/v1/auth/setup", creds, nil)
	var st statusError
	if errors.As(err, &st) && st.code == http.StatusConflict {
		err = c.call(ctx, http.MethodPost, "/api/v1/auth/login", creds, nil)
	}
	if err != nil {
		return "", err
	}
	var conn gen.ConnectionSettings
	if err := c.call(ctx, http.MethodGet, "/api/v1/settings/connection", nil, &conn); err != nil {
		return "", err
	}
	conn.Dht, conn.Pex = false, false
	if err := c.call(ctx, http.MethodPut, "/api/v1/settings/connection", conn, nil); err != nil {
		return "", err
	}
	var dl gen.DownloadsSettings
	if err := c.call(ctx, http.MethodGet, "/api/v1/settings/downloads", nil, &dl); err != nil {
		return "", err
	}
	if dl.Folder != "/downloads/umbra" {
		dl.Folder, dl.DefaultFolder = "/downloads/umbra", nil
		if err := c.call(ctx, http.MethodPut, "/api/v1/settings/downloads", dl, nil); err != nil {
			return "", err
		}
	}
	var sec gen.SecuritySettings
	if err := c.call(ctx, http.MethodGet, "/api/v1/settings/security", nil, &sec); err != nil {
		return "", err
	}
	return sec.AppPassword, nil
}

// --- Radarr and Sonarr ------------------------------------------------------

// arrApp is what differs between Radarr and Sonarr.
type arrApp struct {
	name, base, apiKey string
	root               string // the media root folder
	category           string // their category in the download client
	categoryField      string // its field name in the client's settings
	indexerCategories  []int
	caller             string // its proxy port's name
	// lookups are the titles to add, as their lookup takes them.
	lookups    []string
	lookupPath string // e.g. /api/v3/movie/lookup
	addPath    string // e.g. /api/v3/movie
	// added completes a looked-up item for adding: unmonitored, no search.
	added func(item map[string]any, profile float64, root string)
}

var radarr = arrApp{
	name: "Radarr", base: "http://radarr:7878", apiKey: radarrKey,
	root: "/media/movies", category: "radarr", categoryField: "movieCategory",
	indexerCategories: []int{2000}, caller: "radarr",
	lookups: []string{
		"Night of the Living Dead 1968", "The General 1926", "Nosferatu 1922",
		"His Girl Friday 1940", "Plan 9 from Outer Space 1957", "Detour 1945",
	},
	lookupPath: "/api/v3/movie/lookup", addPath: "/api/v3/movie",
	added: func(m map[string]any, profile float64, root string) {
		m["qualityProfileId"] = profile
		m["rootFolderPath"] = root
		m["monitored"] = false
		m["minimumAvailability"] = "released"
		m["addOptions"] = map[string]any{"searchForMovie": false}
	},
}

var sonarr = arrApp{
	name: "Sonarr", base: "http://sonarr:8989", apiKey: sonarrKey,
	root: "/media/tv", category: "tv-sonarr", categoryField: "tvCategory",
	indexerCategories: []int{5000}, caller: "sonarr",
	lookups:    []string{"The Lucy Show", "Bonanza"},
	lookupPath: "/api/v3/series/lookup", addPath: "/api/v3/series",
	added: func(m map[string]any, profile float64, root string) {
		m["qualityProfileId"] = profile
		m["rootFolderPath"] = root
		m["monitored"] = false
		m["seasonFolder"] = true
		m["addOptions"] = map[string]any{"monitor": "none", "searchForMissingEpisodes": false}
	},
}

func setupArr(ctx context.Context, a arrApp, dc downloadClient) error {
	c := newClient(a.base, a.apiKey)
	if err := c.call(ctx, http.MethodGet, "/api/v3/system/status", nil, nil); err != nil {
		return err
	}
	// The root folder.
	var roots []map[string]any
	if err := c.call(ctx, http.MethodGet, "/api/v3/rootfolder", nil, &roots); err != nil {
		return err
	}
	if !hasField(roots, "path", a.root) {
		if err := c.call(ctx, http.MethodPost, "/api/v3/rootfolder", map[string]any{"path": a.root}, nil); err != nil {
			return fmt.Errorf("adding the root folder: %w", err)
		}
	}
	// No minimum sizes: the test videos are a few MB.
	var defs []map[string]any
	if err := c.call(ctx, http.MethodGet, "/api/v3/qualitydefinition", nil, &defs); err != nil {
		return err
	}
	for _, d := range defs {
		d["minSize"] = 0
	}
	if err := c.call(ctx, http.MethodPut, "/api/v3/qualitydefinition/update", defs, nil); err != nil {
		return fmt.Errorf("setting the release sizes: %w", err)
	}
	// The indexer and the download client.
	if err := addFromSchema(ctx, c, "/api/v3/indexer", "Torznab", "Umbra dev stack", map[string]any{
		"baseUrl": "http://swarm:7982", "apiPath": "/api", "apiKey": "dev", "categories": a.indexerCategories,
	}, searches); err != nil {
		return fmt.Errorf("adding the indexer: %w", err)
	}
	if err := addOrUpdateClient(ctx, c, "/api/v3/downloadclient", map[string]any{
		"host": "proxy", "port": callerPorts[a.caller], "username": devUser, "password": dc.password(),
		"apiKey":        "", // Radarr's test-apikey flow leaves one; it can't be used with a password
		a.categoryField: a.category,
	}); err != nil {
		return fmt.Errorf("adding the download client: %w", err)
	}
	// The films or series, unmonitored.
	var profiles []map[string]any
	if err := c.call(ctx, http.MethodGet, "/api/v3/qualityprofile", nil, &profiles); err != nil {
		return err
	}
	if len(profiles) == 0 {
		return errors.New("no quality profiles")
	}
	profile, _ := profiles[0]["id"].(float64)
	var have []map[string]any
	if err := c.call(ctx, http.MethodGet, a.addPath, nil, &have); err != nil {
		return err
	}
	for _, term := range a.lookups {
		var found []map[string]any
		if err := c.call(ctx, http.MethodGet, a.lookupPath+"?term="+url.QueryEscape(term), nil, &found); err != nil {
			return fmt.Errorf("looking up %q: %w", term, err)
		}
		if len(found) == 0 {
			return fmt.Errorf("looking up %q found nothing", term)
		}
		m := found[0]
		if hasField(have, "titleSlug", m["titleSlug"]) {
			continue
		}
		a.added(m, profile, a.root)
		if err := c.call(ctx, http.MethodPost, a.addPath, m, nil); err != nil {
			return fmt.Errorf("adding %q: %w", term, err)
		}
	}
	return nil
}

// searches turns on an indexer's RSS feed and searches, which the apps'
// templates leave off.
var searches = map[string]any{"enableRss": true, "enableAutomaticSearch": true, "enableInteractiveSearch": true}

// addFromSchema adds an indexer or download client (at path) unless one
// called name exists: it takes the app's own template for implementation
// and fills in the fields given, so it doesn't depend on the full list of
// fields, which changes between versions.
func addFromSchema(ctx context.Context, c *client, path, implementation, name string, fields map[string]any, extra ...map[string]any) error {
	var have []map[string]any
	if err := c.call(ctx, http.MethodGet, path, nil, &have); err != nil {
		return err
	}
	if hasField(have, "name", name) {
		return nil
	}
	var schemas []map[string]any
	if err := c.call(ctx, http.MethodGet, path+"/schema", nil, &schemas); err != nil {
		return err
	}
	var item map[string]any
	for _, s := range schemas {
		if s["implementation"] == implementation {
			item = s
			break
		}
	}
	if item == nil {
		return fmt.Errorf("no %s template", implementation)
	}
	item["name"] = name
	item["enable"] = true
	for _, e := range extra {
		for k, v := range e {
			item[k] = v
		}
	}
	setFields(item, fields)
	// Saved without the app's test (see addOrUpdateClient).
	return c.call(ctx, http.MethodPost, path+"?forceSave=true", item, nil)
}

// addOrUpdateClient adds the *arr app's download client, "qBittorrent"
// (Umbra stands in under the same name), or, if it's there, gives it these
// fields (the password is what changes when the stack switches clients).
// It saves without the app's connection test: the proxy may still lead to
// the other client until it restarts.
func addOrUpdateClient(ctx context.Context, c *client, path string, fields map[string]any) error {
	var have []map[string]any
	if err := c.call(ctx, http.MethodGet, path, nil, &have); err != nil {
		return err
	}
	for _, item := range have {
		if item["name"] != "qBittorrent" {
			continue
		}
		setFields(item, fields)
		return c.call(ctx, http.MethodPut, fmt.Sprintf("%s/%v?forceSave=true", path, item["id"]), item, nil)
	}
	return addFromSchema(ctx, c, path, "QBittorrent", "qBittorrent", fields)
}

// setFields sets the values of an *arr app's item's fields by name.
func setFields(item map[string]any, fields map[string]any) {
	list, _ := item["fields"].([]any)
	for _, f := range list {
		fm, ok := f.(map[string]any)
		if !ok {
			continue
		}
		if v, ok := fields[fm["name"].(string)]; ok {
			fm["value"] = v
		}
	}
}

// hasField says whether a list of the app's objects has one whose key is
// value.
func hasField(list []map[string]any, key string, value any) bool {
	for _, m := range list {
		if m[key] == value {
			return true
		}
	}
	return false
}

// --- Prowlarr ----------------------------------------------------------------

func setupProwlarr(ctx context.Context, dc downloadClient) error {
	c := newClient("http://prowlarr:9696", prowlarrKey)
	if err := c.call(ctx, http.MethodGet, "/api/v1/system/status", nil, nil); err != nil {
		return err
	}
	var appProfiles []map[string]any
	if err := c.call(ctx, http.MethodGet, "/api/v1/appprofile", nil, &appProfiles); err != nil {
		return err
	}
	if len(appProfiles) == 0 {
		return errors.New("no app profiles")
	}
	if err := addFromSchema(ctx, c, "/api/v1/indexer", "Torznab", "Umbra dev stack", map[string]any{
		"baseUrl": "http://swarm:7982", "apiPath": "/api", "apiKey": "dev",
	}, map[string]any{"appProfileId": appProfiles[0]["id"]}); err != nil {
		return fmt.Errorf("adding the indexer: %w", err)
	}
	if err := addOrUpdateClient(ctx, c, "/api/v1/downloadclient", map[string]any{
		"host": "proxy", "port": callerPorts["prowlarr"], "username": devUser, "password": dc.password(), "category": "prowlarr",
	}); err != nil {
		return fmt.Errorf("adding the download client: %w", err)
	}
	return nil
}

// --- autobrr -----------------------------------------------------------------

// autobrrFilterLists are the filter's list fields. autobrr's API leaves
// them out when empty but refuses a filter without them.
var autobrrFilterLists = []string{
	"announce_types", "origins", "except_origins", "bonus", "resolutions", "codecs", "sources",
	"containers", "match_hdr", "except_hdr", "match_other", "except_other", "match_release_types",
	"formats", "quality", "media", "match_language", "except_language",
}

func setupAutobrr(ctx context.Context, dc downloadClient) error {
	c := newClient("http://autobrr:7474/api", "")
	creds := map[string]string{"username": devUser, "password": devPassword}
	// Onboarding makes the first account, and is refused once there is one.
	err := c.call(ctx, http.MethodPost, "/auth/onboard", creds, nil)
	var st statusError
	if err != nil && !errors.As(err, &st) {
		return err
	}
	if err := c.call(ctx, http.MethodPost, "/auth/login", creds, nil); err != nil {
		return err
	}

	var clients []map[string]any
	if err := c.call(ctx, http.MethodGet, "/downloaders", nil, &clients); err != nil {
		return err
	}
	if !hasField(clients, "name", "qBittorrent") {
		// The rules make autobrr check qBittorrent's active downloads and
		// speeds before each push: part of what's recorded.
		if err := c.call(ctx, http.MethodPost, "/downloaders", map[string]any{
			"name": "qBittorrent", "type": "QBITTORRENT", "enabled": true,
			"host": fmt.Sprintf("http://proxy:%d", callerPorts["autobrr"]), "username": devUser, "password": dc.password(),
			"settings": map[string]any{"rules": map[string]any{
				"enabled": true, "max_active_downloads": 2,
				"ignore_slow_torrents": true, "ignore_slow_torrents_condition": "MAX_DOWNLOADS_REACHED",
				"download_speed_threshold": 1,
			}},
		}, nil); err != nil {
			return fmt.Errorf("adding the download client: %w", err)
		}
		if err := c.call(ctx, http.MethodGet, "/downloaders", nil, &clients); err != nil {
			return err
		}
	} else {
		// The client's password, for the client the stack now uses.
		for _, dl := range clients {
			if dl["name"] != "qBittorrent" {
				continue
			}
			dl["password"] = dc.password()
			if err := c.call(ctx, http.MethodPut, "/downloaders", dl, nil); err != nil {
				return fmt.Errorf("updating the download client: %w", err)
			}
		}
	}

	var indexers []map[string]any
	if err := c.call(ctx, http.MethodGet, "/indexer", nil, &indexers); err != nil {
		return err
	}
	var indexer map[string]any
	for _, ix := range indexers {
		if ix["name"] == "Umbra dev stack" {
			indexer = ix
		}
	}
	if indexer == nil {
		// A Torznab indexer is an indexer and a feed, made one after the
		// other, as autobrr's own page does. The feed reads the fake
		// indexer every 15 minutes; items no enabled filter wants are only
		// remembered.
		if err := c.call(ctx, http.MethodPost, "/indexer", map[string]any{
			"name": "Umbra dev stack", "identifier": "torznab", "implementation": "torznab", "enabled": true, "settings": map[string]any{},
		}, &indexer); err != nil {
			return fmt.Errorf("adding the indexer: %w", err)
		}
		if err := c.call(ctx, http.MethodPost, "/feeds", map[string]any{
			"name": "Umbra dev stack", "type": "TORZNAB", "enabled": true, "indexer_id": indexer["id"],
			"url": "http://swarm:7982/api", "api_key": "dev", "interval": 15, "timeout": 60,
			"categories": []int{}, "settings": map[string]any{"download_type": "TORRENT"},
		}, nil); err != nil {
			return fmt.Errorf("adding the feed: %w", err)
		}
	}

	var filters []map[string]any
	if err := c.call(ctx, http.MethodGet, "/filters", nil, &filters); err != nil {
		return err
	}
	// Each filter takes one release, once (it's on both trackers), and
	// pushes it to qBittorrent with reannouncing on: Detour downloads,
	// Reefer Madness's trackers refuse it, so autobrr reannounces.
	for _, name := range []string{"Detour", "Reefer Madness"} {
		if hasField(filters, "name", name) {
			continue
		}
		// autobrr saves a new filter's indexers and actions only on an
		// update, so it's made, then updated.
		filter := map[string]any{
			"name": name, "enabled": false, "match_releases": strings.ReplaceAll(name, " ", ".") + "*",
			"max_downloads": 1, "max_downloads_unit": "EVER",
		}
		for _, f := range autobrrFilterLists {
			filter[f] = []string{}
		}
		var made map[string]any
		if err := c.call(ctx, http.MethodPost, "/filters", filter, &made); err != nil {
			return fmt.Errorf("adding the filter: %w", err)
		}
		filter["id"] = made["id"]
		filter["indexers"] = []map[string]any{{"id": indexer["id"], "name": indexer["name"], "identifier": indexer["identifier"]}}
		filter["actions"] = []map[string]any{{
			"name": "qBittorrent", "type": "QBITTORRENT", "enabled": true, "client_id": clients[0]["id"],
			"category": "autobrr", "tags": "autobrr", "reannounce_interval": 7, "reannounce_max_attempts": 10,
		}}
		if err := c.call(ctx, http.MethodPut, fmt.Sprintf("/filters/%v", made["id"]), filter, nil); err != nil {
			return err
		}
	}
	return nil
}
