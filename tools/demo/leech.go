package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/tools/internal/swarm"
)

// The demo's leecher: it downloads from Umbra, so Umbra has something to
// upload. The tracker and seeders are in tools/internal/swarm.

// leech downloads these torrents from Umbra (at umbra, a host:port) over
// and over, at up to download bytes a second, so Umbra has something to
// upload. Each round is a fresh client that remembers nothing, so it
// downloads everything again.
func leech(ctx context.Context, umbra string, download int64, mis []*metainfo.MetaInfo, logger *slog.Logger) {
	for ctx.Err() == nil {
		if err := leechRound(ctx, umbra, download, mis); err != nil {
			logger.Warn("leecher", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
		}
	}
}

func leechRound(ctx context.Context, umbra string, download int64, mis []*metainfo.MetaInfo) error {
	cfg := swarm.PeerConfig("127.0.0.1")
	cfg.DownloadRateLimiter = swarm.Limiter(download)
	cfg.DefaultStorage = swarm.ZeroStorage{}
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return err
	}
	defer cl.Close()
	var wg sync.WaitGroup
	for _, mi := range mis {
		t, err := cl.AddTorrent(mi)
		if err != nil {
			return err
		}
		t.AddPeers([]torrent.PeerInfo{{Addr: torrent.StringAddr(umbra), Trusted: true}})
		t.DownloadAll()
		wg.Go(func() {
			select {
			case <-t.Complete().On():
			case <-ctx.Done():
			case <-time.After(20 * time.Minute):
			}
		})
	}
	wg.Wait()
	return nil
}
