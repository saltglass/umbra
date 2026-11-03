package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"

	"github.com/saltglass/umbra/tools/internal/swarm"
)

// release is one made-up release on the fake indexer: a film or episodes,
// each file a short test-pattern video, so Radarr and Sonarr can import it
// (they refuse files that aren't video, and ones too short, as samples).
type release struct {
	name     string // the release's title, as on an indexer
	category int    // Torznab: 2000 films, 5000 TV
	// episodes: the video files of a season pack, inside a folder named
	// after the release; none is one video, name.mkv.
	episodes []string
	// refused: the trackers answer this release's announces with this
	// failure, as a private tracker does for a torrent it has removed.
	refused string
}

// The films and series are real ones (Radarr and Sonarr look them up by
// name), their videos made up.
var releases = []release{
	{name: "Night.of.the.Living.Dead.1968.720p.BluRay.x264-UMBRA", category: 2000},
	{name: "The.General.1926.1080p.BluRay.x264-UMBRA", category: 2000},
	{name: "Nosferatu.1922.720p.BluRay.x264-UMBRA", category: 2000},
	{name: "His.Girl.Friday.1940.1080p.BluRay.x264-UMBRA", category: 2000},
	{name: "Plan.9.from.Outer.Space.1957.1080p.BluRay.x264-UMBRA", category: 2000},
	{name: "Detour.1945.720p.BluRay.x264-UMBRA", category: 2000},
	// Never downloads: for autobrr's reannouncing, and for how callers
	// and Umbra handle a torrent the tracker no longer knows.
	{name: "Reefer.Madness.1936.720p.BluRay.x264-UMBRA", category: 2000, refused: "Unregistered torrent"},
	{name: "The.Lucy.Show.S01E01.720p.WEB.x264-UMBRA", category: 5000},
	{name: "The.Lucy.Show.S01E02.720p.WEB.x264-UMBRA", category: 5000},
	{name: "Bonanza.S01.720p.WEB.x264-UMBRA", category: 5000, episodes: []string{
		"Bonanza.S01E01.720p.WEB.x264-UMBRA.mkv",
		"Bonanza.S01E02.720p.WEB.x264-UMBRA.mkv",
		"Bonanza.S01E03.720p.WEB.x264-UMBRA.mkv",
	}},
}

// videoSeconds is each video's length: longer than the 10 minutes under
// which Radarr and Sonarr take a file for a sample.
const videoSeconds = 660

// A release is on two made-up private trackers, as releases are: the same
// files with another "source" are another torrent, which cross-seed finds.
var trackers = []struct{ path, source string }{
	{"/a/announce", "UMBRA-A"},
	{"/b/announce", "UMBRA-B"},
}

// torrentOf is one release on one tracker.
type torrentOf struct {
	release release
	source  string
	mi      *metainfo.MetaInfo
	size    int64
	added   time.Time
}

func runSwarm(ctx context.Context, logger *slog.Logger, args []string) error {
	fl := flag.NewFlagSet("swarm", flag.ContinueOnError)
	dataDir := fl.String("data", "/data", "folder for the videos (made once, kept between runs)")
	trackerAddr := fl.String("tracker", ":7981", "where the tracker listens")
	indexerAddr := fl.String("indexer", ":7982", "where the fake Torznab indexer listens")
	name := fl.String("name", "swarm", "this container's name on the stack's network (in the .torrents and links)")
	uploadKB := fl.Int64("upload", 48, "the seeder's upload limit, KB/s, shared by every download: a film takes about 2 minutes alone, long enough to follow its progress")
	if err := fl.Parse(args); err != nil {
		return err
	}
	host, err := ownAddress(ctx)
	if err != nil {
		return err
	}
	dir := filepath.Join(*dataDir, "releases")
	for _, r := range releases {
		if err := makeVideos(ctx, dir, r, logger); err != nil {
			return err
		}
	}

	_, trackerPort, _ := net.SplitHostPort(*trackerAddr)
	_, indexerPort, _ := net.SplitHostPort(*indexerAddr)
	seeder, err := swarm.StartSeeder(swarm.SeederConfig{Host: host, Upload: *uploadKB << 10, Storage: storage.NewFile(dir)})
	if err != nil {
		return err
	}
	defer seeder.Close()
	tr := swarm.NewTracker()
	start := time.Now().UTC().Truncate(time.Hour)
	var list []torrentOf
	for i, r := range releases {
		for _, t := range trackers {
			mi, size, err := buildTorrent(dir, r, t.source, "http://"+*name+":"+trackerPort+t.path)
			if err != nil {
				return fmt.Errorf("making %s's torrent: %w", r.name, err)
			}
			if err := seeder.Add(ctx, mi); err != nil {
				return err
			}
			tr.Seed(mi.HashInfoBytes(), seeder.Addr())
			if r.refused != "" {
				tr.Refuse(mi.HashInfoBytes(), r.refused)
			}
			list = append(list, torrentOf{release: r, source: t.source, mi: mi, size: size, added: start.Add(-time.Duration(i+1) * time.Hour)})
		}
	}

	ix := &indexer{torrents: list, base: "http://" + *name + ":" + indexerPort}
	errc := make(chan error, 2)
	for addr, h := range map[string]http.Handler{*trackerAddr: tr, *indexerAddr: ix} {
		srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
		go func() { errc <- srv.ListenAndServe() }()
		defer srv.Close()
	}
	logger.Info("the swarm is up", "releases", len(releases), "torrents", len(list), "seeder", seeder.Addr())
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errc:
		return err
	}
}

// ownAddress is this container's IP on the stack's network, which the
// seeder listens on and gives the tracker.
func ownAddress(ctx context.Context) (string, error) {
	name, err := os.Hostname()
	if err != nil {
		return "", err
	}
	addrs, err := net.DefaultResolver.LookupHost(ctx, name)
	if err != nil {
		return "", fmt.Errorf("finding this container's address: %w", err)
	}
	for _, a := range addrs {
		if ip := net.ParseIP(a); ip != nil && ip.To4() != nil && !ip.IsLoopback() {
			return a, nil
		}
	}
	return "", fmt.Errorf("no IPv4 address for %s among %v", name, addrs)
}

// makeVideos makes a release's test-pattern videos with ffmpeg, once; the
// same files then give the same torrents on every start.
func makeVideos(ctx context.Context, dir string, r release, logger *slog.Logger) error {
	paths := []string{filepath.Join(dir, r.name+".mkv")}
	if len(r.episodes) > 0 {
		paths = paths[:0]
		for _, e := range r.episodes {
			paths = append(paths, filepath.Join(dir, r.name, e))
		}
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // the seeder only reads them
			return err
		}
		logger.Info("making a test-pattern video", "file", filepath.Base(p))
		// Made beside the releases, not inside a season's folder, so a
		// half-made file never ends up in a torrent.
		tmp := filepath.Join(dir, ".making-"+filepath.Base(p))
		secs := strconv.Itoa(videoSeconds)
		//nolint:gosec // fixed arguments; the paths are the stack's own
		cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-y",
			"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=4:duration="+secs,
			"-f", "lavfi", "-i", "sine=frequency=440:duration="+secs,
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "36", "-g", "120",
			"-c:a", "aac", "-b:a", "32k",
			"-fflags", "+bitexact", "-map_metadata", "-1", tmp)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(out)))
		}
		if err := os.Rename(tmp, p); err != nil {
			return err
		}
	}
	return nil
}

// buildTorrent makes a release's .torrent for one tracker, and says how
// many bytes it holds.
func buildTorrent(dir string, r release, source, announce string) (*metainfo.MetaInfo, int64, error) {
	root := filepath.Join(dir, r.name+".mkv")
	if len(r.episodes) > 0 {
		root = filepath.Join(dir, r.name)
	}
	info := metainfo.Info{PieceLength: 256 << 10, Source: source, Private: new(bool)}
	*info.Private = true
	if err := info.BuildFromFilePath(root); err != nil {
		return nil, 0, err
	}
	b, err := bencode.Marshal(info)
	if err != nil {
		return nil, 0, err
	}
	return &metainfo.MetaInfo{InfoBytes: b, Announce: announce, CreatedBy: "umbra dev stack"}, info.TotalLength(), nil
}
