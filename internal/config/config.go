// Package config reads Umbra's bootstrap settings from environment variables.
//
// Only what Umbra needs before it can open its database lives here. Every
// other setting is stored in the database and edited in the UI.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultPort is the web port used when UMBRA_PORT is not set.
const DefaultPort = 7979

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

	for name, dst := range map[string]*bool{"UMBRA_RESET_AUTH": &cfg.ResetAuth, "UMBRA_LOOPBACK_ONLY": &cfg.LoopbackOnly} {
		switch v := strings.ToLower(strings.TrimSpace(getenv(name))); v {
		case "", "0", "false", "no":
		case "1", "true", "yes":
			*dst = true
		default:
			errs = append(errs, fmt.Errorf("%s must be true or false, got %q", name, v))
		}
	}

	return cfg, errors.Join(errs...)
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
