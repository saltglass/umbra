// Command demo fills a development Umbra with made-up torrents that really
// download and seed, so the web UI can be built and tried against live
// data. `just demo` runs it next to the dev server.
//
// Everything stays on this computer: the torrents announce to a tracker
// this program runs on 127.0.0.1, its seeders and leecher listen on
// 127.0.0.1 and use no DHT, peer exchange or other trackers, and the dev
// server runs with UMBRA_LOOPBACK_ONLY. The torrents' contents are all
// zeros, so the seeders store nothing; only what Umbra downloads takes disk
// space (in the demo's data folder), and past -cap (10 GB) the seeders slow
// to a trickle so it stops growing.
//
// On a fresh data folder it creates the account demo / umbra-demo, sets a
// queue limit of 4 downloads and adds the categories. Run again on the same
// folder, it signs in, adds what is missing and seeds as before.
//
// It can also drive an Umbra that runs as a desktop app's private helper:
// that helper listens on 127.0.0.1 on a port of its choosing (pass it with
// -api) and only lets in requests that carry its launch token. Give the token
// with -token, or with the UMBRA_DEMO_TOKEN environment variable (the flag
// wins) so it needn't show in the process list; the demo then sends it in the
// X-Umbra-Launch-Token header of every request to Umbra. It is never printed
// or logged.
//
// Such a helper holds every torrent until a VPN is added or someone chooses
// to start without one. The demo makes that choice, but only if Umbra says
// it is kept on this computer (UMBRA_LOOPBACK_ONLY); otherwise the torrents
// stay held.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/tools/internal/swarm"
)

// The demo account.
var demoAccount = gen.Credentials{Username: "demo", Password: "umbra-demo"}

func main() {
	api := flag.String("api", "http://127.0.0.1:7980", "the dev server's address")
	token := flag.String("token", "", "launch token for an Umbra run as a desktop app's helper, sent in the "+auth.LaunchTokenHeader+" header of every request (default: the "+tokenEnv+" environment variable, if set)")
	dir := flag.String("dir", "tmp/demo", "folder for the demo's own files (the read-only folder)")
	trackerAddr := flag.String("tracker", "127.0.0.1:7981", "where the tracker listens; the torrents name it, so keep it the same between runs")
	slowKBs := flag.Int64("slow", 1024, "upload limit of the slow seeder, KB/s (shared by the downloading torrents)")
	leechKBs := flag.Int64("leech", 512, "download limit of the leecher, KB/s (what Umbra uploads)")
	capGB := flag.Int64("cap", 10, "disk the demo may fill, GB; past it the seeders slow to a trickle (0 is no cap)")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("from", "demo")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, logger, *api, launchToken(*token, os.Getenv), *dir, *trackerAddr, *slowKBs<<10, *leechKBs<<10, *capGB<<30); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("the demo stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger, api, token, dir, trackerAddr string, slowRate, leechRate, diskCap int64) error {
	if host, _, err := net.SplitHostPort(trackerAddr); err != nil || !net.ParseIP(host).IsLoopback() {
		return fmt.Errorf("the tracker must listen on a loopback address, not %q", trackerAddr)
	}
	// The unwritable torrent saves here.
	readOnly, err := filepath.Abs(filepath.Join(dir, "read-only"))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(readOnly, 0o750); err != nil {
		return err
	}
	if err := os.Chmod(readOnly, 0o500); err != nil { //nolint:gosec // a folder needs x to be entered
		return err
	}
	return runSwarm(ctx, logger, api, token, dir, readOnly, trackerAddr, slowRate, leechRate, diskCap)
}

func runSwarm(ctx context.Context, logger *slog.Logger, api, token, dir, readOnly, trackerAddr string, slowRate, leechRate, diskCap int64) error {
	tr := swarm.NewTracker()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", trackerAddr)
	if err != nil {
		return fmt.Errorf("starting the tracker: %w", err)
	}
	srv := &http.Server{Handler: tr, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	announce := "http://" + trackerAddr + "/announce"

	fastSeeder, err := swarm.StartSeeder(swarm.SeederConfig{Host: "127.0.0.1"})
	if err != nil {
		return err
	}
	defer fastSeeder.Close()
	slowSeeder, err := swarm.StartSeeder(swarm.SeederConfig{Host: "127.0.0.1", Upload: slowRate})
	if err != nil {
		return err
	}
	defer slowSeeder.Close()
	if diskCap > 0 {
		go capDisk(ctx, dir, diskCap, []*swarm.Seeder{fastSeeder, slowSeeder}, logger)
	}

	// Each torrent's .torrent, and who has it.
	mis := map[string]*metainfo.MetaInfo{}
	for _, it := range catalog {
		if it.role == magnetNoDetails {
			continue
		}
		mi := it.metaInfo(announce)
		mis[it.name] = mi
		h := mi.HashInfoBytes()
		var s *swarm.Seeder
		switch it.role {
		case fast, pauseWhenDone, paused, unwritable:
			s = fastSeeder
		case slow:
			s = slowSeeder
		case unregistered:
			tr.Refuse(h, "Unregistered torrent")
		}
		if s != nil {
			if err := s.Add(ctx, mi); err != nil {
				return err
			}
			tr.Seed(h, s.Addr())
		}
	}

	um := newUmbraClient(api, token)
	logger.Info("waiting for the dev server", "api", api)
	if err := um.waitUp(ctx); err != nil {
		return err
	}
	created, err := um.signIn(ctx, demoAccount)
	if err != nil {
		return fmt.Errorf("signing in as %s (if this data folder has another account, run `just demo-reset`): %w", demoAccount.Username, err)
	}
	if created {
		if err := firstSettings(ctx, um); err != nil {
			return err
		}
	}

	released, err := um.releaseHold(ctx)
	if err != nil {
		return fmt.Errorf("starting without a VPN: %w", err)
	}
	if released {
		logger.Info("Umbra was waiting for a VPN; started without one, since it is kept on this computer")
	}

	added := 0
	for _, it := range catalog {
		isNew, err := addItem(ctx, um, it, mis[it.name], announce, readOnly)
		if err != nil {
			logger.Warn("couldn't add a torrent", "name", it.name, "error", err)
			continue
		}
		if isNew {
			added++
			if it.role == pauseWhenDone {
				go pauseWhenFinished(ctx, um, mis[it.name].HashInfoBytes().HexString(), logger)
			}
		}
	}

	var conn gen.ConnectionSettings
	if err := um.call(ctx, http.MethodGet, "/api/v1/settings/connection", nil, &conn); err != nil {
		return err
	}
	var leeched []*metainfo.MetaInfo
	for _, name := range []string{"Kestrel.Bay.Lanterns.2021.1080p.x264.mkv", "Midnight.at.the.Glass.Observatory.2019.1080p.x264.mkv", "Harbour.Lights.Orchestra.Live.1971", "Captain.Comet.and.the.Gearbots.1958.S01"} {
		leeched = append(leeched, mis[name])
	}
	go leech(ctx, fmt.Sprintf("127.0.0.1:%d", conn.ListenPort), leechRate, leeched, logger)

	logger.Info("the demo is running; open http://localhost:7979",
		"account", demoAccount.Username, "password", demoAccount.Password,
		"torrents", len(catalog), "added now", added)
	<-ctx.Done()
	return ctx.Err()
}

// firstSettings sets up a fresh demo: a queue limit low enough that some
// torrents wait, and a folder per category.
func firstSettings(ctx context.Context, um *umbraClient) error {
	if err := um.call(ctx, http.MethodPut, "/api/v1/settings/queue", gen.QueueSettings{MaxActiveDownloads: 4, MaxActiveSeeds: 25}, nil); err != nil {
		return fmt.Errorf("setting the queue: %w", err)
	}
	var dl gen.DownloadsSettings
	if err := um.call(ctx, http.MethodGet, "/api/v1/settings/downloads", nil, &dl); err != nil {
		return err
	}
	base := dl.Folder
	if base == "" && dl.DefaultFolder != nil {
		base = *dl.DefaultFolder
	}
	dl.Categories = nil
	for _, name := range []string{"movies", "tv", "linux", "music"} {
		folder := filepath.Join(base, name)
		// Umbra only accepts folders that exist (the demo runs on the same
		// computer as the dev server, so it can make them).
		if err := os.MkdirAll(folder, 0o750); err != nil {
			return err
		}
		dl.Categories = append(dl.Categories, gen.Category{Name: name, Folder: folder})
	}
	dl.DefaultFolder = nil
	if err := um.call(ctx, http.MethodPut, "/api/v1/settings/downloads", dl, nil); err != nil {
		return fmt.Errorf("setting the categories: %w", err)
	}
	return nil
}

// addItem adds one demo torrent unless Umbra has it; isNew says it was
// added now. The odd ones are force-started so the queue doesn't hide what
// they show.
func addItem(ctx context.Context, um *umbraClient, it item, mi *metainfo.MetaInfo, announce, readOnly string) (isNew bool, err error) {
	req := gen.AddTorrent{Tags: &it.tags}
	if it.category != "" {
		req.Category = &it.category
	}
	if it.role == paused {
		t := true
		req.Paused = &t
	}
	if it.role == unwritable {
		req.SavePath = &readOnly
	}
	if mi != nil {
		b, err := bencode.Marshal(mi)
		if err != nil {
			return false, err
		}
		req.TorrentFile = &b
	} else {
		h := it.magnetHash()
		m := "magnet:?xt=urn:btih:" + hex.EncodeToString(h[:]) + "&dn=" + url.QueryEscape(it.name) + "&tr=" + url.QueryEscape(announce)
		req.Magnet = &m
	}
	var res gen.AddResult
	if err := um.call(ctx, http.MethodPost, "/api/v1/torrents", req, &res); err != nil {
		return false, err
	}
	if res.AlreadyAdded {
		return false, nil
	}
	switch it.role {
	case noPeers, unregistered, magnetNoDetails, unwritable:
		act := gen.TorrentAction{Action: gen.ForceStart, Hashes: []string{res.Hash}}
		if err := um.call(ctx, http.MethodPost, "/api/v1/torrents/actions", act, nil); err != nil {
			return true, fmt.Errorf("force-starting it: %w", err)
		}
	}
	return true, nil
}

// pauseWhenFinished pauses the torrent once it has downloaded, so the demo
// has a paused seed.
func pauseWhenFinished(ctx context.Context, um *umbraClient, hash string, logger *slog.Logger) {
	deadline := time.After(10 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline:
			logger.Warn("a torrent to pause never finished", "hash", hash)
			return
		case <-time.After(2 * time.Second):
		}
		var list gen.TorrentsSnapshot
		if err := um.call(ctx, http.MethodGet, "/api/v1/torrents", nil, &list); err != nil {
			continue
		}
		for _, t := range list.Torrents {
			if t.Hash == hash && t.Progress >= 1 {
				act := gen.TorrentAction{Action: gen.Pause, Hashes: []string{hash}}
				if err := um.call(ctx, http.MethodPost, "/api/v1/torrents/actions", act, nil); err != nil {
					logger.Warn("couldn't pause a finished torrent", "error", err)
				}
				return
			}
		}
	}
}
