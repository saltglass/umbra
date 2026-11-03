package engine

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
)

// What the detail panel's Trackers and Peers tabs show. Files are in
// files.go.

// TrackerState says how a tracker is doing with a torrent.
type TrackerState string

// The tracker states.
const (
	// TrackerWorking: its last announce went well.
	TrackerWorking TrackerState = "working"
	// TrackerNotContacted: not asked yet (or the torrent isn't running).
	TrackerNotContacted TrackerState = "notContacted"
	// TrackerError: its last announce failed; Message says why.
	TrackerError TrackerState = "error"
)

// TrackerStatus is one tracker of a torrent.
type TrackerStatus struct {
	URL  string
	Tier int
	// State and Message: Message is the tracker's own words when it failed,
	// such as "Unregistered torrent".
	State   TrackerState
	Message string
	// Seeds and Peers are the swarm as this tracker last counted it.
	Seeds, Peers int
	// LastAnnounce is when it was last asked; NextAnnounce when it asked to
	// be asked again (zero when unknown).
	LastAnnounce, NextAnnounce time.Time
}

// Trackers lists a torrent's trackers, in tier order.
func (e *Engine) Trackers(hash string) ([]TrackerStatus, error) {
	e.mu.Lock()
	ens, err := e.find([]string{hash})
	var tiers [][]string
	if err == nil {
		tiers = ens[0].rec.Trackers
		hash = ens[0].rec.Hash
	}
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []TrackerStatus{}
	for tier, urls := range tiers {
		for _, u := range urls {
			ts := TrackerStatus{URL: u, Tier: tier, State: TrackerNotContacted}
			if a, ok := e.trk.get(hash, u); ok {
				ts.LastAnnounce = a.at
				if a.failure != "" {
					ts.State, ts.Message = TrackerError, a.failure
				} else {
					ts.State, ts.Seeds, ts.Peers = TrackerWorking, a.seeders, a.leechers
					if a.interval > 0 {
						ts.NextAnnounce = a.at.Add(a.interval)
					}
				}
			}
			out = append(out, ts)
		}
	}
	return out, nil
}

// Private says whether a torrent is private (BEP 27): it may find peers
// only through its trackers, never the DHT or peer exchange.
func (e *Engine) Private(hash string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find([]string{hash})
	if err != nil {
		return false, err
	}
	return ens[0].rec.Private, nil
}

// PeerStatus is one connected peer of a torrent.
type PeerStatus struct {
	// Addr is the peer's address and port.
	Addr string
	// Client is the program the peer says it runs, when it says.
	Client string
	// Encrypted: the connection is encrypted (BitTorrent's own encryption).
	Encrypted bool
	// Incoming: the peer connected to us.
	Incoming bool
	// Progress is how much of the torrent the peer has, 0 to 1.
	Progress float64
	// Down is bytes per second from the peer, Up to it.
	Down, Up int64
}

// Peers lists a running torrent's connected peers. A torrent that isn't
// running has none.
func (e *Engine) Peers(hash string) ([]PeerStatus, error) {
	e.mu.Lock()
	ens, err := e.find([]string{hash})
	var t *torrent.Torrent
	var meter *peerMeter
	if err == nil {
		t = ens[0].t
		if ens[0].peerRates == nil {
			ens[0].peerRates = &peerMeter{}
		}
		meter = ens[0].peerRates
	}
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []PeerStatus{}
	if t == nil {
		return out, nil
	}
	pieces := 0
	if t.Info() != nil {
		pieces = t.NumPieces()
	}
	conns := t.PeerConns()
	now := time.Now()
	meter.mu.Lock()
	defer meter.mu.Unlock()
	meter.forgetAllBut(conns)
	for _, pc := range conns {
		st := pc.Stats()
		down, up := meter.rates(pc, st.BytesReadUsefulData.Int64(), st.BytesWrittenData.Int64(), now)
		p := PeerStatus{
			Addr:      fmt.Sprint(pc.RemoteAddr),
			Encrypted: encryptedConn(pc),
			Incoming:  pc.Discovery == torrent.PeerSourceIncoming,
			Down:      down,
			Up:        up,
		}
		if name, ok := pc.PeerClientName.Load().(string); ok {
			p.Client = name
		}
		if pieces > 0 {
			p.Progress = min(float64(st.RemotePieceCount)/float64(pieces), 1)
		}
		out = append(out, p)
	}
	return out, nil
}

// peerMeter measures connections' speeds from their byte counts, between
// one look and the next (the Peers tab looks every 2 seconds). anacrolix's
// own per-connection rates can't be shown: its download rate is an average
// over the whole connection, and its upload rate is the speed of the last
// single write (gigabytes a second on loopback).
type peerMeter struct {
	mu   sync.Mutex
	last map[*torrent.PeerConn]peerSample
}

type peerSample struct {
	at          time.Time
	read, wrote int64
	down, up    int64
}

// minPeerWindow: looks closer together than this (two browsers open) keep
// the speeds from the last proper window instead of measuring a sliver.
const minPeerWindow = 500 * time.Millisecond

// rates gives a connection's speeds in bytes a second: 0 on the first
// look, then what moved since the look before.
func (m *peerMeter) rates(pc *torrent.PeerConn, read, wrote int64, now time.Time) (down, up int64) {
	if m.last == nil {
		m.last = map[*torrent.PeerConn]peerSample{}
	}
	prev, ok := m.last[pc]
	switch {
	case !ok:
		m.last[pc] = peerSample{at: now, read: read, wrote: wrote}
		return 0, 0
	case now.Sub(prev.at) < minPeerWindow:
		return prev.down, prev.up
	}
	secs := now.Sub(prev.at).Seconds()
	s := peerSample{
		at: now, read: read, wrote: wrote,
		down: int64(float64(max(read-prev.read, 0)) / secs),
		up:   int64(float64(max(wrote-prev.wrote, 0)) / secs),
	}
	m.last[pc] = s
	return s.down, s.up
}

// forgetAllBut drops the samples of connections that have closed.
func (m *peerMeter) forgetAllBut(conns []*torrent.PeerConn) {
	if len(m.last) == 0 {
		return
	}
	open := make(map[*torrent.PeerConn]bool, len(conns))
	for _, pc := range conns {
		open[pc] = true
	}
	for pc := range m.last {
		if !open[pc] {
			delete(m.last, pc)
		}
	}
}

// encryptedConn reads whether a connection is encrypted. anacrolix keeps it
// to itself, except in the connection's description, whose flags contain
// "E" (encrypted) or "e" (encrypted handshake only). Pinned by
// TestPeerEncryptionIsRead, so an anacrolix upgrade that changes the
// description is noticed.
func encryptedConn(pc *torrent.PeerConn) bool {
	return encryptedFlags(pc.String())
}

func encryptedFlags(desc string) bool {
	_, rest, ok := strings.Cut(desc, "[flags=")
	if !ok {
		return false
	}
	flags, _, _ := strings.Cut(rest, " ")
	for f := range strings.SplitSeq(flags, ",") {
		if f == "E" || f == "e" {
			return true
		}
	}
	return false
}
