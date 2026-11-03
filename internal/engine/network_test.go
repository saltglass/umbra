package engine

import (
	"context"
	"errors"
	"testing"
)

// Development's network (UMBRA_LOOPBACK_ONLY) reaches 127.0.0.1 and
// nothing else, and looks no name up beyond localhost.
func TestLoopbackNetworkReachesOnlyThisComputer(t *testing.T) {
	ctx := context.Background()
	n := LoopbackNetwork{}
	l, err := n.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := n.Dial(ctx, "tcp", l.Addr().String())
	if err != nil {
		t.Fatalf("dialing 127.0.0.1: %v", err)
	}
	_ = c.Close()
	if ips, err := n.LookupHost(ctx, "localhost"); err != nil || len(ips) != 1 || ips[0] != "127.0.0.1" {
		t.Errorf("localhost: %v %v", ips, err)
	}
	for name, err := range map[string]error{
		"dial a public address":   func() error { _, err := n.Dial(ctx, "tcp", "1.1.1.1:443"); return err }(),
		"dial the home network":   func() error { _, err := n.Dial(ctx, "tcp", "192.168.1.10:9117"); return err }(),
		"dial a name":             func() error { _, err := n.Dial(ctx, "tcp", "example.com:80"); return err }(),
		"listen on every address": func() error { _, err := n.Listen(ctx, "tcp", "0.0.0.0:0"); return err }(),
		"a UDP socket outside":    func() error { _, err := n.ListenPacket(ctx, "udp", ":0"); return err }(),
		"look up a name":          func() error { _, err := n.LookupHost(ctx, "tracker.example.org"); return err }(),
	} {
		if !errors.Is(err, ErrNotLoopback) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
}
