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
// stopRunning), and there is no setting for it.
//
// How soon it may be done again depends on whether the last reconnect
// helped (Dan, 2026-11-05):
//   - Data arrived after it: it helped, and a later stall is a new one,
//     handled like the first (after ReconnectStalledAfter with nothing).
//     Waiting minutes here left a download stuck after a second lost
//     request (TestStalledDownloadIsReconnected, on a slow Intel VM).
//   - Nothing arrived since: it didn't help. Try once more after
//     stallRetrySoon, then only every reconnectStalledEvery, so a swarm that
//     really has nothing to give isn't churned.

const (
	defaultReconnectStalledAfter = 2 * time.Minute
	// stallRetrySoon is the wait before trying again after a reconnect that
	// brought nothing.
	stallRetrySoon = time.Minute
	// reconnectStalledEvery spaces out later tries while nothing arrives.
	reconnectStalledEvery = 5 * time.Minute
)

// stallTryDue reports whether a running download that wants data may have
// its connections made anew now: nothing received for after, and long
// enough since its last reconnect (see above). It looks only at the
// entry's times, so it is tested on its own.
func stallTryDue(en *entry, now time.Time, after time.Duration) bool {
	if now.Sub(latest(en.lastRecv, en.started)) < after {
		return false
	}
	switch {
	case en.lastNudge.IsZero() || en.lastRecv.After(en.lastNudge):
		return true // the first stall, or a new one after a reconnect that helped
	case en.stallRetries == 0:
		return now.Sub(en.lastNudge) >= stallRetrySoon
	}
	return now.Sub(en.lastNudge) >= reconnectStalledEvery
}

// noteStallTry records a reconnect made at now: one more in a row that
// brought nothing, or the first of a new stall.
func noteStallTry(en *entry, now time.Time) {
	if en.lastNudge.IsZero() || en.lastRecv.After(en.lastNudge) {
		en.stallRetries = 0
	} else {
		en.stallRetries++
	}
	en.lastNudge = now
}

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
		if !stallTryDue(en, now, after) {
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
		noteStallTry(en, now)
		for _, pc := range conns {
			_ = pc.Close()
		}
		e.logger.Info("a download had stopped receiving data from its peers; reconnected them",
			"torrent", en.rec.Name, "peers", len(conns), "retry", en.stallRetries)
	}
}
