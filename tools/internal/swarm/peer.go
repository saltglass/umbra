package swarm

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync/atomic"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

// PeerConfig is a plain anacrolix client listening on host (an IP) that
// talks only to the peers it is given: no DHT, peer exchange, trackers,
// port mapping, IPv6, WebTorrent or web seeds.
func PeerConfig(host string) *torrent.ClientConfig {
	cfg := torrent.NewDefaultClientConfig()
	cfg.ListenHost = func(string) string { return host }
	cfg.ListenPort = 0
	cfg.NoDHT = true
	cfg.DisablePEX = true
	cfg.DisableTrackers = true
	cfg.NoDefaultPortForwarding = true
	cfg.DisableIPv6 = true
	cfg.DisableWebtorrent = true
	cfg.DisableWebseeds = true
	cfg.Slogger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return cfg
}

// Limiter allows bytesPerSecond, in bursts big enough for a whole request.
func Limiter(bytesPerSecond int64) *rate.Limiter {
	return rate.NewLimiter(rate.Limit(bytesPerSecond), 256<<10)
}

// Trickle is what a throttled seeder sends, in bytes a second: enough that
// its torrents still show as downloading, little enough that the client's
// folder barely grows.
const Trickle = rate.Limit(8 << 10)

// Seeder has every piece of its torrents and uploads up to its limit, or a
// trickle while throttled.
type Seeder struct {
	cl   *torrent.Client
	host string
	lim  *rate.Limiter
	full rate.Limit
	// real: its data is in files, which are checked when added.
	real bool
}

// SeederConfig says how a seeder runs.
type SeederConfig struct {
	// Host is the IP it listens on and gives the tracker.
	Host string
	// Upload is its limit in bytes a second; 0 is none.
	Upload int64
	// Storage holds its torrents' data; nil is ZeroStorage (all zeros,
	// nothing stored).
	Storage storage.ClientImpl
}

// StartSeeder starts a seeder.
func StartSeeder(c SeederConfig) (*Seeder, error) {
	cfg := PeerConfig(c.Host)
	cfg.Seed = true
	full := rate.Inf
	if c.Upload > 0 {
		full = rate.Limit(c.Upload)
	}
	lim := rate.NewLimiter(full, 256<<10)
	cfg.UploadRateLimiter = lim
	cfg.DefaultStorage = c.Storage
	if cfg.DefaultStorage == nil {
		cfg.DefaultStorage = ZeroStorage{Complete: true}
	}
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return &Seeder{cl: cl, host: c.Host, lim: lim, full: full, real: c.Storage != nil}, nil
}

// Addr is where peers reach it (host:port).
func (s *Seeder) Addr() string {
	return net.JoinHostPort(s.host, strconv.Itoa(s.cl.LocalPort()))
}

// Add gives the seeder a torrent. With real files (not ZeroStorage) it
// checks them first, so it seeds only what's really there; zeros need no
// check (hashing gigabytes of them would only slow the start).
func (s *Seeder) Add(ctx context.Context, mi *metainfo.MetaInfo) error {
	t, err := s.cl.AddTorrent(mi)
	if err != nil || !s.real {
		return err
	}
	return t.VerifyDataContext(ctx)
}

// Throttle slows the seeder to a Trickle (on) or back to its limit.
func (s *Seeder) Throttle(on bool) {
	if on {
		s.lim.SetLimit(Trickle)
	} else {
		s.lim.SetLimit(s.full)
	}
}

// Close stops it.
func (s *Seeder) Close() { s.cl.Close() }

// ZeroStorage stores nothing: every piece reads as zeros, which is what
// the made-up torrents hold. With Complete set every piece is there from
// the start (a seeder); otherwise it only remembers which pieces are done.
type ZeroStorage struct{ Complete bool }

// OpenTorrent implements storage.ClientImpl.
func (s ZeroStorage) OpenTorrent(_ context.Context, info *metainfo.Info, _ metainfo.Hash) (storage.TorrentImpl, error) {
	done := make([]atomic.Bool, info.NumPieces())
	if s.Complete {
		for i := range done {
			done[i].Store(true)
		}
	}
	return storage.TorrentImpl{
		Piece: func(p metainfo.Piece) storage.PieceImpl { return zeroPiece{&done[p.Index()]} },
		Close: func() error { return nil },
	}, nil
}

type zeroPiece struct{ done *atomic.Bool }

func (zeroPiece) ReadAt(b []byte, _ int64) (int, error)  { clear(b); return len(b), nil }
func (zeroPiece) WriteAt(b []byte, _ int64) (int, error) { return len(b), nil }
func (p zeroPiece) MarkComplete() error                  { p.done.Store(true); return nil }
func (p zeroPiece) MarkNotComplete() error               { p.done.Store(false); return nil }
func (p zeroPiece) Completion() storage.Completion {
	return storage.Completion{Ok: true, Complete: p.done.Load()}
}
