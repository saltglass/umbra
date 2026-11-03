package engine

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

// Network is where every socket of the engine comes from. The engine never
// opens a connection, a listener or a name lookup any other way (a test reads
// the source to make sure), so a later version can hand it a network that
// leads somewhere else, such as a VPN tunnel with a kill switch, and
// nothing in the engine needs to change.
//
// Names are only ever resolved through LookupHost: the engine turns a tracker's
// or a DHT bootstrap node's name into addresses itself, before it dials, so
// that DNS can't leave by another road than the connections do.
type Network interface {
	// Dial opens an outgoing connection: to peers, trackers and web
	// requests. addr is always an IP address and a port; "tcp" is the only
	// network the engine dials with.
	Dial(ctx context.Context, network, addr string) (net.Conn, error)
	// Listen accepts incoming peer connections ("tcp").
	Listen(ctx context.Context, network, addr string) (net.Listener, error)
	// ListenPacket opens a UDP socket ("udp"): the one uTP peers and the
	// DHT share, and the ones UDP trackers are talked to with.
	ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error)
	// LookupHost resolves a name to its IP addresses.
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// OSNetwork is the computer's own network, which is what Umbra uses until
// there is a VPN to send the traffic through. It is the only place in this
// package that touches the net package's dialing, listening and name lookup
// directly.
type OSNetwork struct{}

var (
	osDialer   = &net.Dialer{}
	osListener = &net.ListenConfig{}
	osResolver = &net.Resolver{}
)

// Dial implements Network.
func (OSNetwork) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	return osDialer.DialContext(ctx, network, addr)
}

// Listen implements Network.
func (OSNetwork) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	return osListener.Listen(ctx, network, addr)
}

// ListenPacket implements Network.
func (OSNetwork) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	return osListener.ListenPacket(ctx, network, addr)
}

// LookupHost implements Network.
func (OSNetwork) LookupHost(ctx context.Context, host string) ([]string, error) {
	return osResolver.LookupHost(ctx, host)
}

var _ Network = OSNetwork{}

// ErrNotLoopback is what LoopbackNetwork answers for anything beyond this
// computer.
var ErrNotLoopback = errors.New("development keeps Umbra on this computer (UMBRA_LOOPBACK_ONLY): only 127.0.0.1 can be reached")

// LoopbackNetwork is the computer's own network cut down to 127.0.0.1,
// for development (UMBRA_LOOPBACK_ONLY): every dial, listen and lookup
// beyond this computer is refused, so a development run can never reach a
// real swarm, tracker or service (the "what IP do peers see" check, a
// .torrent's web address), whatever its settings say.
type LoopbackNetwork struct{}

// Dial implements Network.
func (LoopbackNetwork) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if !isLoopbackAddr(addr) {
		return nil, ErrNotLoopback
	}
	return OSNetwork{}.Dial(ctx, network, addr)
}

// Listen implements Network.
func (LoopbackNetwork) Listen(ctx context.Context, network, addr string) (net.Listener, error) {
	if !isLoopbackAddr(addr) {
		return nil, ErrNotLoopback
	}
	return OSNetwork{}.Listen(ctx, network, addr)
}

// ListenPacket implements Network. A UDP socket on 127.0.0.1 can only
// reach 127.0.0.1.
func (LoopbackNetwork) ListenPacket(ctx context.Context, network, addr string) (net.PacketConn, error) {
	if !isLoopbackAddr(addr) {
		return nil, ErrNotLoopback
	}
	return OSNetwork{}.ListenPacket(ctx, network, addr)
}

// LookupHost implements Network: only "localhost" and addresses on this
// computer, without asking any DNS server.
func (LoopbackNetwork) LookupHost(_ context.Context, host string) ([]string, error) {
	if host == "localhost" {
		return []string{"127.0.0.1"}, nil
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsLoopback() {
		return []string{host}, nil
	}
	return nil, ErrNotLoopback
}

// isLoopbackAddr says host:port names this computer.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

var _ Network = LoopbackNetwork{}
