package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// The user every app runs as in the stack (linuxserver's PUID/PGID, and
// Umbra's `user:`), so they can all write the shared folders.
const stackUID, stackGID = 1000, 1000

// runPrep runs before the apps start, as root, with each app's volume
// mounted under root (root/qbittorrent, root/radarr, ...). It writes each
// app's first settings, once (an app rewrites its own file afterwards), and
// gives the stack's user every folder. Homepage's and cross-seed's settings
// are the stack's own (neither app edits them) and are written every time.
func runPrep(logger *slog.Logger, args []string) error {
	fl := flag.NewFlagSet("prep", flag.ContinueOnError)
	root := fl.String("root", "/vol", "where the volumes are mounted")
	if err := fl.Parse(args); err != nil {
		return err
	}
	v := func(parts ...string) string { return filepath.Join(append([]string{*root}, parts...)...) }

	// Umbra downloads into a folder of its own, so it never touches the
	// files qBittorrent seeds (both see the same /downloads, as Radarr does).
	for _, d := range []string{v("downloads", "umbra"), v("media", "movies"), v("media", "tv"), v("umbra")} {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // shared with the apps
			return err
		}
	}
	dc, err := readClient(v("state", "client.json"))
	if err != nil {
		return err
	}
	qbtConf, err := qbittorrentConf()
	if err != nil {
		return err
	}
	autobrrConf, err := autobrrConfig()
	if err != nil {
		return err
	}
	once := map[string]string{
		v("qbittorrent", "qBittorrent", "qBittorrent.conf"): qbtConf,
		v("radarr", "config.xml"):                           arrConfig("Radarr", 7878, radarrKey),
		v("sonarr", "config.xml"):                           arrConfig("Sonarr", 8989, sonarrKey),
		v("prowlarr", "config.xml"):                         arrConfig("Prowlarr", 9696, prowlarrKey),
		v("autobrr", "config.toml"):                         autobrrConf,
	}
	for path, content := range once {
		switch _, err := os.Stat(path); {
		case err == nil:
			continue
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
		if err := write(path, content); err != nil {
			return err
		}
		logger.Info("wrote first settings", "file", path)
	}
	for path, content := range map[string]string{
		v("homepage", "services.yaml"):  homepageServices(dc),
		v("homepage", "settings.yaml"):  "title: Umbra dev stack\n",
		v("homepage", "bookmarks.yaml"): "[]\n", // no default links to outside sites
		v("cross-seed", "config.js"):    crossSeedConfig(dc),
	} {
		if err := write(path, content); err != nil {
			return err
		}
	}
	// Everything to the stack's user, so each app can write its own
	// settings and the shared folders.
	return filepath.WalkDir(*root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, stackUID, stackGID) //nolint:gosec // the stack's own volumes, in a container nobody else uses

	})
}

func write(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // the app's own folder
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644) //nolint:gosec // settings the app reads, dev-only
}

// qbittorrentConf is qBittorrent's first settings: the dev account, saving
// to /downloads, and every way of finding peers or opening ports off (the
// DHT, peer exchange, local discovery, UPnP and NAT-PMP). Host-header
// checks are off because the apps reach it through the stack's proxy, under
// other names.
func qbittorrentConf() (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	// qBittorrent stores PBKDF2-HMAC-SHA512, 100,000 rounds, 64 bytes.
	key, err := pbkdf2.Key(sha512.New, devPassword, salt, 100_000, 64)
	if err != nil {
		return "", err
	}
	hash := base64.StdEncoding.EncodeToString(salt) + ":" + base64.StdEncoding.EncodeToString(key)
	return strings.Join([]string{
		"[BitTorrent]",
		`Session\DefaultSavePath=/downloads`,
		`Session\DHTEnabled=false`,
		`Session\PeXEnabled=false`,
		`Session\LSDEnabled=false`,
		`Session\Port=6881`,
		`Session\QueueingSystemEnabled=true`,
		"",
		"[LegalNotice]",
		"Accepted=true",
		"",
		"[Network]",
		"PortForwardingEnabled=false",
		"",
		"[Preferences]",
		`General\Locale=en`,
		`WebUI\Username=` + devUser,
		`WebUI\Password_PBKDF2="@ByteArray(` + hash + `)"`,
		`WebUI\HostHeaderValidation=false`,
		`WebUI\Port=8080`,
		"",
	}, "\n"), nil
}

// arrConfig is Radarr's, Sonarr's or Prowlarr's first config.xml: a known
// API key, no sign-in (the stack is reachable only from this computer), no
// analytics and no self-updates.
func arrConfig(name string, port int, apiKey string) string {
	return fmt.Sprintf(`<Config>
  <BindAddress>*</BindAddress>
  <Port>%d</Port>
  <EnableSsl>False</EnableSsl>
  <LaunchBrowser>False</LaunchBrowser>
  <ApiKey>%s</ApiKey>
  <AuthenticationMethod>External</AuthenticationMethod>
  <AuthenticationRequired>DisabledForLocalAddresses</AuthenticationRequired>
  <Branch>master</Branch>
  <LogLevel>info</LogLevel>
  <UrlBase></UrlBase>
  <InstanceName>%s</InstanceName>
  <AnalyticsEnabled>False</AnalyticsEnabled>
  <UpdateMechanism>Docker</UpdateMechanism>
</Config>
`, port, apiKey, name)
}

// homepageServices is Homepage's one service: its qBittorrent widget,
// which reaches the download client (qBittorrent or Umbra) through the
// proxy's port for Homepage.
func homepageServices(dc downloadClient) string {
	return fmt.Sprintf(`- Downloads:
    - %s:
        href: %s
        description: through the stack's proxy
        widget:
          type: qbittorrent
          url: http://proxy:%d
          username: %s
          password: %s
`, map[string]string{"qbittorrent": "qBittorrent", "umbra": "Umbra"}[dc.Name], dc.page(), callerPorts["homepage"], devUser, dc.password())
}

// autobrrConfig is autobrr's first config.toml. Its account and download
// client are made by setup, through its API.
func autobrrConfig() (string, error) {
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	return fmt.Sprintf(`host = "0.0.0.0"
port = 7474
logLevel = "DEBUG"
logPath = ""
checkForUpdates = false
sessionSecret = "%x"
`, secret), nil
}

// crossSeedConfig is cross-seed's settings: the fake indexer, the download
// client (qBittorrent or Umbra) through the proxy's port for cross-seed, and adding what it finds
// ("inject") only when the files match exactly ("strict"), so no linking
// folder is needed. It searches only when asked (its API, with the API
// key below), never on a timer, and considers torrents of any age.
func crossSeedConfig(dc downloadClient) string {
	return fmt.Sprintf(`// Written by the dev stack (tools/stack prep) at every start.
module.exports = {
	apiKey: %q,
	host: "0.0.0.0",
	port: 2468,
	torznab: ["http://swarm:7982/api?apikey=dev"],
	torrentClients: ["qbittorrent:http://%s:%s@proxy:%d"],
	useClientTorrents: true,
	action: "inject",
	matchMode: "strict",
	linkDirs: [],
	delay: 30,
	excludeOlder: null,
	excludeRecentSearch: null,
	rssCadence: null,
	searchCadence: null,
	sonarr: [],
	radarr: [],
	notificationWebhookUrls: [],
	includeSingleEpisodes: true,
	includeNonVideos: false,
	duplicateCategories: false,
	skipRecheck: true,
	outputDir: null,
	torrentDir: null,
	dataDirs: [],
	blockList: [],
};
`, crossSeedKey, devUser, dc.password(), callerPorts["cross-seed"])
}
