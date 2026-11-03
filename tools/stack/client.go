package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The download client the apps use: the stack's qBittorrent, or Umbra in
// its place (M3 step 6). `just dev-stack-use umbra|qbittorrent` switches
// them: setup saves the choice in the stack's state volume and gives every
// app the matching password, prep writes cross-seed's and Homepage's
// settings for it, and the proxy leads the apps' ports to it.
type downloadClient struct {
	// Name is "qbittorrent" or "umbra".
	Name string `json:"name"`
	// AppPassword is Umbra's app password (Settings → Security), what the
	// apps sign in with when they talk to Umbra. Dev-only, like the rest.
	AppPassword string `json:"appPassword,omitempty"`
}

// stateFile is where the choice is kept, in the stack's state volume.
const stateFile = "/state/client.json"

// The clients' addresses inside the stack, and their web pages from this
// computer.
var clientAddrs = map[string]struct{ addr, page string }{
	"qbittorrent": {"qbittorrent:8080", "http://127.0.0.1:7990"},
	"umbra":       {"umbra:7979", "http://127.0.0.1:7991"},
}

// readClient is the saved choice; qBittorrent when there is none yet.
func readClient(path string) (downloadClient, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the stack's own state file
	if errors.Is(err, fs.ErrNotExist) {
		return downloadClient{Name: "qbittorrent"}, nil
	}
	if err != nil {
		return downloadClient{}, err
	}
	var c downloadClient
	if err := json.Unmarshal(b, &c); err != nil {
		return downloadClient{}, fmt.Errorf("reading %s: %w", path, err)
	}
	if _, ok := clientAddrs[c.Name]; !ok {
		return downloadClient{}, fmt.Errorf("%s names no client the stack has: %q", path, c.Name)
	}
	return c, nil
}

func writeClient(path string, c downloadClient) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // the stack's own folder
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644) //nolint:gosec // dev-only, read by the stack's other parts
}

// password is what the apps sign in with: the dev account's for
// qBittorrent, the app password for Umbra (which takes nothing else).
func (c downloadClient) password() string {
	if c.Name == "umbra" {
		return c.AppPassword
	}
	return devPassword
}

func (c downloadClient) addr() string { return clientAddrs[c.Name].addr }
func (c downloadClient) page() string { return clientAddrs[c.Name].page }
