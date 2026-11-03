package main

import (
	"crypto/sha1" //nolint:gosec // a made-up info hash, as BitTorrent v1 hashes are SHA-1
	"fmt"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/tools/internal/swarm"
)

// The demo's torrents. Their names are films, recordings and Linux images
// that are free to share; their contents are all zeros, so the same name
// always gives the same torrent (and info hash) and nothing has to be stored
// to seed them.

// role is how a demo torrent behaves, which decides the state it shows.
type role int

const (
	// fast: a seeder with no speed limit has it, so Umbra finishes it in
	// seconds and then seeds it (the leecher downloads some from Umbra).
	fast role = iota
	// slow: a speed-limited seeder has it, so it downloads for hours; the
	// ones past the queue limit wait as Queued.
	slow
	// paused: added paused; a fast seeder has it, for when it's resumed.
	paused
	// pauseWhenDone: like fast, then paused once finished (Seeding, paused).
	pauseWhenDone
	// noPeers: nobody has it; force-started, it shows Stalled.
	noPeers
	// unregistered: the tracker refuses it with "Unregistered torrent".
	unregistered
	// magnetNoDetails: a magnet link nobody can answer, so it stays at
	// "Fetching details".
	magnetNoDetails
	// unwritable: saved to a read-only folder, so it shows an error.
	unwritable
)

const (
	kb = swarm.KB
	mb = swarm.MB
	gb = swarm.GB
)

type file struct {
	path string
	size int64
}

type item struct {
	name     string
	role     role
	category string
	tags     []string
	private  bool
	// files: one entry with an empty path is a single-file torrent named
	// after the item.
	files []file
}

func single(size int64) []file { return []file{{"", size}} }

// episodes is a season folder: n episodes of about size each, and an .nfo.
func episodes(prefix string, n int, size int64) []file {
	fs := make([]file, 0, n+1)
	for i := range n {
		fs = append(fs, file{fmt.Sprintf("%s.E%02d.mkv", prefix, i+1), size + int64(i%5)*7*mb})
	}
	return append(fs, file{prefix + ".nfo", 3 * kb})
}

// catalog is the list in the order it is added: the fast ones first, so
// they finish and leave their queue slots to the slow ones.
var catalog = []item{
	{name: "Big.Buck.Bunny.2008.1080p.x264.mkv", role: fast, category: "movies", tags: []string{"blender"}, files: single(276 * mb)},
	{name: "Sintel.2010.1080p.x264.mkv", role: fast, category: "movies", tags: []string{"blender"}, files: single(412 * mb)},
	{name: "Tears.of.Steel.2012.1080p.mkv", role: fast, category: "movies", tags: []string{"blender"}, files: single(358 * mb)},
	{name: "Elephants.Dream.2006.1080p.mkv", role: fast, category: "movies", tags: []string{"blender"}, files: single(214 * mb)},
	{name: "Cosmos.Laundromat.2015.1080p.mkv", role: fast, category: "movies", tags: []string{"blender"}, files: single(187 * mb)},
	{name: "Night.of.the.Living.Dead.1968.720p", role: fast, category: "movies", tags: []string{"public-domain"}, private: true, files: []file{{"Night.of.the.Living.Dead.1968.720p.mkv", 298 * mb}, {"Night.of.the.Living.Dead.1968.720p.en.srt", 92 * kb}}},
	{name: "Nosferatu.1922.Restored.720p.mkv", role: fast, category: "movies", tags: []string{"public-domain", "restored"}, private: true, files: single(231 * mb)},
	{name: "Metropolis.1927.Restored.720p.mkv", role: fast, category: "movies", tags: []string{"public-domain", "restored"}, private: true, files: single(344 * mb)},
	{name: "The.General.1926.720p.mkv", role: fast, category: "movies", tags: []string{"public-domain"}, private: true, files: single(166 * mb)},
	{name: "debian-13.1.0-amd64-netinst.iso", role: fast, category: "linux", tags: []string{"iso"}, files: single(754 * mb)},
	{name: "archlinux-2026.10.01-x86_64.iso", role: fast, category: "linux", tags: []string{"iso"}, files: single(1186 * mb)},
	{name: "ubuntu-26.04-live-server-amd64.iso", role: fast, category: "linux", tags: []string{"iso"}, files: single(2 * gb)},
	{name: "Apollo.11.Mission.Audio.1969", role: fast, category: "music", tags: []string{"public-domain"}, files: []file{{"01.Launch.flac", 48 * mb}, {"02.Translunar.Injection.flac", 61 * mb}, {"03.Lunar.Descent.flac", 77 * mb}, {"04.One.Small.Step.flac", 22 * mb}, {"05.Splashdown.flac", 39 * mb}, {"cover.jpg", 412 * kb}}},
	{name: "78rpm.Collection.Vol.12", role: fast, category: "music", tags: []string{"public-domain", "keep"}, private: true, files: []file{{"Side.A/01.St.Louis.Blues.flac", 31 * mb}, {"Side.A/02.West.End.Blues.flac", 28 * mb}, {"Side.B/01.Tiger.Rag.flac", 26 * mb}, {"Side.B/02.Black.Bottom.Stomp.flac", 30 * mb}, {"notes.txt", 6 * kb}}},
	{name: "Popeye.the.Sailor.1936.S01", role: fast, category: "tv", tags: []string{"public-domain"}, private: true, files: episodes("Popeye.the.Sailor.1936.S01", 8, 41*mb)},
	{name: "The.Kid.1921.720p.mkv", role: pauseWhenDone, category: "movies", tags: []string{"public-domain"}, private: true, files: single(189 * mb)},

	{name: "Blender.Open.Movies.Collection.2160p", role: slow, category: "movies", tags: []string{"blender", "4k"}, files: []file{{"Spring.2019.2160p.mkv", 1210 * mb}, {"Agent.327.2017.2160p.mkv", 980 * mb}, {"Hero.2018.2160p.mkv", 860 * mb}, {"Caminandes.Llamigos.2016.2160p.mkv", 640 * mb}, {"README.txt", 2 * kb}}},
	{name: "Charade.1963.1080p.Remux.mkv", role: slow, category: "movies", tags: []string{"public-domain"}, private: true, files: single(9 * gb)},
	{name: "His.Girl.Friday.1940.1080p.mkv", role: slow, category: "movies", tags: []string{"public-domain"}, private: true, files: single(5 * gb)},
	{name: "Bonanza.S01.720p", role: slow, category: "tv", tags: []string{"public-domain"}, private: true, files: episodes("Bonanza.S01", 12, 540*mb)},
	{name: "The.Cabinet.of.Dr.Caligari.1920.1080p.mkv", role: slow, category: "movies", tags: []string{"public-domain", "restored"}, private: true, files: single(4 * gb)},
	{name: "linuxmint-22.3-cinnamon-64bit.iso", role: slow, category: "linux", tags: []string{"iso"}, files: single(3 * gb)},
	{name: "Plan.9.from.Outer.Space.1957.1080p.mkv", role: slow, category: "movies", tags: []string{"public-domain"}, private: true, files: single(6 * gb)},
	{name: "openSUSE-Tumbleweed-DVD-x86_64-Current.iso", role: slow, category: "linux", tags: []string{"iso"}, files: single(4 * gb)},
	{name: "The.Lucy.Show.S01.720p", role: slow, category: "tv", tags: []string{"public-domain"}, private: true, files: episodes("The.Lucy.Show.S01", 10, 380*mb)},
	{name: "Fedora-Workstation-Live-x86_64-43.iso", role: slow, category: "linux", tags: []string{"iso"}, files: single(2400 * mb)},

	{name: "Detour.1945.1080p.mkv", role: paused, category: "movies", tags: []string{"public-domain"}, private: true, files: single(3 * gb)},
	{name: "debian-13.1.0-amd64-DVD-1.iso", role: paused, category: "linux", tags: []string{"iso", "keep"}, files: single(4 * gb)},

	{name: "The.Last.Man.on.Earth.1964.1080p.mkv", role: noPeers, category: "movies", tags: []string{"public-domain"}, private: true, files: single(7 * gb)},
	{name: "Carnival.of.Souls.1962.1080p.mkv", role: unregistered, category: "movies", private: true, files: single(5 * gb)},
	{name: "Dementia.13.1963.1080p", role: magnetNoDetails, category: "movies"},
	{name: "Reefer.Madness.1936.720p.mkv", role: unwritable, files: single(700 * mb)},
}

// metaInfo builds the item's .torrent, announcing to the demo tracker.
func (it item) metaInfo(announce string) *metainfo.MetaInfo {
	files := make([]swarm.File, 0, len(it.files))
	for _, f := range it.files {
		files = append(files, swarm.File{Path: f.path, Size: f.size})
	}
	return swarm.Zero{Name: it.name, Files: files, Private: it.private}.MetaInfo(announce)
}

// magnetHash is the made-up info hash of a magnetNoDetails item.
func (it item) magnetHash() metainfo.Hash {
	return metainfo.Hash(sha1.Sum([]byte("umbra demo: " + it.name))) //nolint:gosec // see import
}
