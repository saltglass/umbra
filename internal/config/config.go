// Package config reads Umbra's bootstrap settings from environment variables.
//
// Only what Umbra needs before it can open its database lives here. Every
// other setting is stored in the database and edited in the UI.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultPort is the web port used when UMBRA_PORT is not set.
const DefaultPort = 7979

// MinLaunchTokenLen is the shortest UMBRA_LAUNCH_TOKEN accepted.
const MinLaunchTokenLen = 32

// DBFileName is the SQLite database's file name inside the data folder.
const DBFileName = "umbra.db"

// Config holds the bootstrap settings.
type Config struct {
	// DataDir holds the database, the generated secret key and the
	// engine's own records (UMBRA_DATA_DIR). Defaults to ./data.
	DataDir string
	// Port is the web port (UMBRA_PORT). The peer port is a setting.
	Port int
	// URLBase is the path prefix when served below a sub-path, such as
	// "/umbra". It is empty when served at the root (UMBRA_URL_BASE).
	URLBase string
	// SecretKey encrypts stored credentials (UMBRA_SECRET_KEY). It may be
	// empty here; a key is then generated in DataDir.
	SecretKey string
	// ResetAuth turns password sign-in back on at startup
	// (UMBRA_RESET_AUTH=true), for when single sign-on is broken.
	ResetAuth bool
	// LoopbackOnly keeps the engine on 127.0.0.1 with the DHT and peer
	// exchange off (UMBRA_LOOPBACK_ONLY=true), so development never joins
	// real swarms. `just dev` sets it.
	LoopbackOnly bool

	// The rest is for running Umbra as an app's private helper process.
	// All are off unless set.

	// Listen is the host:port to serve on (UMBRA_LISTEN), such as
	// 127.0.0.1:0, where port 0 lets the system pick a free one. Empty:
	// every interface on Port.
	Listen string
	// AddrFile receives the address really listened on, host:port, once
	// the server is listening (UMBRA_ADDR_FILE).
	AddrFile string
	// LaunchToken lets a request sending it in X-Umbra-Launch-Token over
	// loopback in as the owner (UMBRA_LAUNCH_TOKEN). Needs Listen on a
	// loopback address.
	LaunchToken string
	// ExitWithParent shuts Umbra down when its standard input closes
	// (UMBRA_EXIT_WITH_PARENT=true), so it ends with the app that started
	// it.
	ExitWithParent bool
	// HoldUntilVPN keeps the torrent engine held, touching no network,
	// while no VPN is saved and the person has never chosen "Start without
	// VPN" (UMBRA_HOLD_UNTIL_VPN=true). For the Mac app, whose first launch
	// must not join anything before a VPN is set up. Off, a new install
	// runs on the computer's own network until a VPN is added, as always.
	HoldUntilVPN bool
	// ShareAnywhere lets the app that started Umbra (the launch token's
	// holder, and no one else) make a torrent from a file or folder
	// anywhere on the computer, not only in the download folders
	// (UMBRA_SHARE_ANYWHERE=true). For the Mac app, where the person picks
	// what to share with the system's own file chooser. It is meant for a
	// private listener only, so it needs UMBRA_LAUNCH_TOKEN (which itself
	// needs a loopback UMBRA_LISTEN). Off, as in Docker, sharing stays
	// inside the download and category folders for every caller.
	ShareAnywhere bool
}

// ListenAddr is the address to listen on: Listen, or every interface on
// Port.
func (c Config) ListenAddr() string {
	if c.Listen != "" {
		return c.Listen
	}
	return net.JoinHostPort("", strconv.Itoa(c.Port))
}

// DBPath is the SQLite database file.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, DBFileName) }

// FromEnv reads the configuration from the process environment.
func FromEnv() (Config, error) {
	return Parse(os.Getenv)
}

// Parse reads the configuration through getenv, so tests can supply a fake
// environment. It returns every problem it finds, not just the first.
func Parse(getenv func(string) string) (Config, error) {
	var errs []error

	cfg := Config{
		Port:      DefaultPort,
		DataDir:   getenv("UMBRA_DATA_DIR"),
		SecretKey: getenv("UMBRA_SECRET_KEY"),
		Listen:    strings.TrimSpace(getenv("UMBRA_LISTEN")),
		AddrFile:  getenv("UMBRA_ADDR_FILE"),
		// Not trimmed: the token is compared exactly as it is sent.
		LaunchToken: getenv("UMBRA_LAUNCH_TOKEN"),
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "data"
	}

	if p := getenv("UMBRA_PORT"); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			errs = append(errs, fmt.Errorf("UMBRA_PORT must be a number from 1 to 65535, got %q", p))
		} else {
			cfg.Port = port
		}
	}

	base, err := normalizeURLBase(getenv("UMBRA_URL_BASE"))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.URLBase = base

	if cfg.Listen != "" {
		if err := checkListen(cfg.Listen); err != nil {
			errs = append(errs, err)
		}
	}
	if cfg.LaunchToken != "" {
		// Never put the token itself in these messages.
		if len(cfg.LaunchToken) < MinLaunchTokenLen {
			errs = append(errs, fmt.Errorf("UMBRA_LAUNCH_TOKEN must be at least %d characters", MinLaunchTokenLen))
		}
		if !loopbackListen(cfg.Listen) {
			errs = append(errs, errors.New("UMBRA_LAUNCH_TOKEN needs UMBRA_LISTEN set to a loopback address, such as 127.0.0.1:0"))
		}
	}

	for name, dst := range map[string]*bool{
		"UMBRA_RESET_AUTH": &cfg.ResetAuth, "UMBRA_LOOPBACK_ONLY": &cfg.LoopbackOnly, "UMBRA_EXIT_WITH_PARENT": &cfg.ExitWithParent,
		"UMBRA_HOLD_UNTIL_VPN": &cfg.HoldUntilVPN, "UMBRA_SHARE_ANYWHERE": &cfg.ShareAnywhere,
	} {
		switch v := strings.ToLower(strings.TrimSpace(getenv(name))); v {
		case "", "0", "false", "no":
		case "1", "true", "yes":
			*dst = true
		default:
			errs = append(errs, fmt.Errorf("%s must be true or false, got %q", name, v))
		}
	}

	// Only the launch token's holder may share from anywhere, so without
	// a token the setting would do nothing: say so rather than ignore it.
	if cfg.ShareAnywhere && cfg.LaunchToken == "" {
		errs = append(errs, errors.New("UMBRA_SHARE_ANYWHERE needs UMBRA_LAUNCH_TOKEN: only the app that started Umbra may share files from anywhere"))
	}

	return cfg, errors.Join(errs...)
}

// checkListen accepts host:port, the host optional, the port 0 to 65535.
func checkListen(listen string) error {
	_, port, err := net.SplitHostPort(listen)
	if err == nil {
		var n int
		if n, err = strconv.Atoi(port); err == nil && (n < 0 || n > 65535) {
			err = errors.New("port out of range")
		}
	}
	if err != nil {
		return fmt.Errorf("UMBRA_LISTEN must be host:port, such as 127.0.0.1:0 (port 0 picks a free one), got %q", listen)
	}
	return nil
}

// loopbackListen reports whether listen is a loopback IP address and a
// port (not a host name, which could resolve elsewhere).
func loopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// normalizeURLBase turns "umbra", "/umbra" and "/umbra/" into "/umbra", and
// "" or "/" into "". It rejects values that would break routing.
func normalizeURLBase(raw string) (string, error) {
	base := strings.Trim(strings.TrimSpace(raw), "/")
	if base == "" {
		return "", nil
	}
	if strings.ContainsAny(base, "?#\\ ") || strings.Contains(base, "//") || strings.Contains(base, "..") {
		return "", fmt.Errorf("UMBRA_URL_BASE must be a plain path such as /umbra, got %q", raw)
	}
	return "/" + base, nil
}
