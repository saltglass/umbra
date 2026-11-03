// Command stack runs the parts of the dev stack (`just dev-stack`,
// dev/stack/compose.yaml) that aren't someone else's app:
//
//   - swarm: a tracker, a seeder and a fake Torznab indexer serving a few
//     made-up releases (short test-pattern videos), for qBittorrent, Umbra
//     and the *arr apps to grab and download;
//   - prep: before the apps start, writes their first settings (dev
//     passwords and API keys, the DHT, peer exchange and UPnP off, analytics
//     off) and makes the shared folders writable;
//   - setup: once they're up, connects them: indexers, download clients,
//     root folders, the films and series to grab;
//   - proxy: the stack's front door from this computer, and the door each
//     app uses to reach qBittorrent, so its traffic can be recorded (M3).
//
// Everything torrent-related runs on a Docker network with no route to
// the internet (see compose.yaml), so nothing here can reach a real swarm.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

// The dev stack's account on every app. Dev-only, on a stack reachable
// only from this computer, so they can be public.
const (
	devUser     = "dev"
	devPassword = "umbra-dev-stack" //nolint:gosec // a public dev-only password, see above
)

// The apps' API keys (dev-only too).
const (
	radarrKey    = "umbradevstackradarr0000000000001"
	sonarrKey    = "umbradevstacksonarr0000000000002"
	prowlarrKey  = "umbradevstackprowlarr00000000003"
	crossSeedKey = "umbradevstackcrossseed0000000005"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: stack swarm|prep|setup|proxy [flags]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "swarm":
		err = runSwarm(ctx, logger.With("from", "swarm"), args)
	case "prep":
		err = runPrep(logger.With("from", "prep"), args)
	case "setup":
		err = runSetup(ctx, logger.With("from", "setup"), args)
	case "proxy":
		err = runProxy(ctx, logger.With("from", "proxy"), args)
	default:
		err = fmt.Errorf("no command %q (swarm, prep, setup or proxy)", cmd)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("stopped", "error", err)
		os.Exit(1)
	}
}
