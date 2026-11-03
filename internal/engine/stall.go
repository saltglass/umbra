package engine

import (
	"time"
)

// The stall safeguard. anacrolix now and then loses a request: the
// connection stays open, the peer has the pieces, and nothing arrives ever
// again. With many peers that goes unnoticed; with one seeder (common on
// private trackers) the download hangs for good. So when a running,
// unfinished torrent is connected to peers that have pieces and has received
// nothing for ReconnectStalledAfter, its connections are closed; anacrolix
// dials the peers it knows again, and its trackers hand them out again.
//
// The torrent itself is never dropped (that would make it tracker-blind, see
// stopRunning), it is done at most once every reconnectStalledEvery per
// torrent, and there is no setting for it.

const (
	defaultReconnectStalledAfter = 2 * time.Minute
	// reconnectStalledEvery spaces out the safeguard for one torrent, so a
	// swarm that is merely slow isn't churned.
	reconnectStalledEvery = 5 * time.Minute
)

// reconnectStalledLocked applies the safeguard. Called from the heartbeat.
func (e *Engine) reconnectStalledLocked(now time.Time) {
	after := e.settings().ReconnectStalledAfter
	for _, en := range e.ents {
		// Only a running torrent with its details that still wants data;
		// paused, queued, held, checked and moved ones aren't running.
		// A magnet waiting for its files to be chosen wants nothing yet.
		if !en.running() || en.info == nil || en.done() || en.busy != "" || en.rec.Pending {
			continue
		}
		if now.Sub(latest(en.lastRecv, en.started)) < after || now.Sub(en.lastNudge) < reconnectStalledEvery {
			continue
		}
		conns := en.t.PeerConns()
		withPieces := 0
		for _, pc := range conns {
			if pc.Stats().RemotePieceCount > 0 {
				withPieces++
			}
		}
		if withPieces == 0 {
			continue // nobody to get data from: waiting for peers, not stalled
		}
		en.lastNudge = now
		for _, pc := range conns {
			_ = pc.Close()
		}
		e.logger.Info("a download had stopped receiving data from its peers; reconnected them",
			"torrent", en.rec.Name, "peers", len(conns))
	}
}
