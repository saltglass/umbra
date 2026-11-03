package engine

import (
	"net"
	"time"

	"github.com/anacrolix/torrent"
)

// What the top bar and status bar show about the engine as a whole.

// incomingWindow is how recently a peer must have connected in for
// incoming connections to count as working. Without a reachable port (no
// port forwarding behind a VPN, say) none ever do.
const incomingWindow = 30 * time.Minute

// Transfer is the engine's totals.
type Transfer struct {
	// Down and Up are bytes per second, all torrents together.
	Down, Up int64
	// SessionDown and SessionUp are bytes moved since the engine started.
	SessionDown, SessionUp int64
	// Incoming: a peer connected to us in the last half hour, so the port
	// is reachable. Umbra never asks an outside service to check it.
	Incoming bool
	// DHTNodes is how many DHT nodes the engine knows (0 with the DHT off).
	DHTNodes int
	// Port is the port peers connect to (0 while held).
	Port int
}

// Transfer returns the totals.
func (e *Engine) Transfer() Transfer {
	e.mu.Lock()
	defer e.mu.Unlock()
	tr := Transfer{SessionDown: e.sessDown, SessionUp: e.sessUp, Port: e.Port()}
	for _, en := range e.ents {
		if en.running() {
			tr.Down += int64(en.downRate)
			tr.Up += int64(en.upRate)
		}
	}
	if at := e.lastIncoming.Load(); at != 0 {
		tr.Incoming = time.Since(time.Unix(0, at)) < incomingWindow
	}
	if e.dht != nil {
		tr.DHTNodes = e.dht.NumNodes()
	}
	return tr
}

// noticeIncoming notes the time whenever a connection comes in on one of
// the engine's listening sockets: something reached the port.
type noticeIncoming struct {
	torrent.Listener
	e *Engine
}

func (n noticeIncoming) Accept() (net.Conn, error) {
	c, err := n.Listener.Accept()
	if err == nil {
		n.e.lastIncoming.Store(time.Now().UnixNano())
	}
	return c, err
}
