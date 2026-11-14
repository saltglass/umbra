package torrents

import (
	"context"
	"net/netip"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

// The VPN, from the host's side: which network the engine gets, and what the
// top bar and Settings → VPN show.
//
// THE KILL SWITCH lives in engine/vpn.go and engine/run.go. What matters
// here is that there is no road from a VPN setup to the computer's own network:
//
//   - With a VPN config the engine is given the VPN as its network, and nothing
//     else. If the VPN can't even start, there is no engine at all.
//   - A config that can't be read or used makes the engine start held (no
//     sockets, no torrents), never "unprotected".
//   - The only engine that ever gets the computer's network has no VPN config,
//     and either runs because the person said so ("Start without VPN") or has
//     never had a VPN.
//   - With UMBRA_HOLD_UNTIL_VPN (the Mac app), even that last case is held:
//     an install with no VPN runs on the computer's network only once the
//     person has said so.

type engineMode int

const (
	// modeOwn: the computer's own network; no VPN has been set up.
	modeOwn engineMode = iota
	// modeVPN: everything goes through the VPN.
	modeVPN
	// modeBlocked: a VPN is set up but can't be used (its config can't be read
	// or understood). The engine is held and has no network at all.
	modeBlocked
)

// enginePlan is how an engine is set up. A different plan means a new engine.
type enginePlan struct {
	mode    engineMode
	vpnText string
	// hold: no torrent runs (the VPN was removed and the person hasn't said
	// to go on without it, none is set up yet under UMBRA_HOLD_UNTIL_VPN, or
	// the VPN can't be used). reason says which (HeldVPNRemoved, ...).
	hold   bool
	reason string
	// problem says why, for the status page.
	problem string
}

// planFor works out how to run the engine for these settings: behind the
// saved VPN in use, if there is one (M9). untilVPN is UMBRA_HOLD_UNTIL_VPN:
// with no VPN saved and no recorded choice to run without one, the engine
// is held. The second result is the parsed VPN config, for modeVPN.
func planFor(v settings.VPN, untilVPN bool) (enginePlan, *engine.WireGuardConfig) {
	if !v.HasVPN() {
		switch {
		case v.Held:
			// Checked first, so behaviour without UMBRA_HOLD_UNTIL_VPN is
			// exactly what it always was.
			return enginePlan{mode: modeOwn, hold: true, reason: HeldVPNRemoved}, nil
		case untilVPN && !v.ChoseNoVPN:
			return enginePlan{mode: modeOwn, hold: true, reason: HeldNoVPNYet}, nil
		}
		return enginePlan{mode: modeOwn}, nil
	}
	if _, problem := v.Summary(); problem != "" {
		return enginePlan{mode: modeBlocked, hold: true, reason: HeldVPNUnusable, problem: problem}, nil
	}
	cur, _ := v.Current()
	cfg, err := engine.ParseWireGuard(cur.Config)
	if err != nil {
		return enginePlan{mode: modeBlocked, hold: true, reason: HeldVPNUnusable, problem: err.Error()}, nil
	}
	return enginePlan{mode: modeVPN, vpnText: cur.Config}, cfg
}

// startVPNLocked starts the tunnel and the watch that tells people when it is
// down. The caller holds h.mu.
func (h *Host) startVPNLocked(cfg *engine.WireGuardConfig) (*engine.VPNNetwork, error) {
	if h.loopbackOnly {
		// A name is looked up through the loopback network, which only
		// knows localhost; an address must be on this computer.
		if ip, err := netip.ParseAddr(cfg.EndpointHost); err == nil && !ip.IsLoopback() {
			return nil, engine.ErrNotLoopback
		}
	}
	opts := engine.VPNOptions{
		Logger: h.logger,
		// The one lookup outside the tunnel: the VPN server's own name.
		ResolveEndpoint: h.network.LookupHost,
	}
	if h.tuneVPN != nil {
		h.tuneVPN(&opts)
	}
	vpn, err := engine.NewVPN(cfg, opts)
	if err != nil {
		return nil, err
	}
	sum := cfg.Summary()
	h.vpn, h.sum, h.ips = vpn, &sum, &ipState{now: h.ipClock}
	return vpn, nil
}

func (h *Host) stopVPNLocked() {
	if h.vpn != nil {
		_ = h.vpn.Close()
		h.vpn = nil
	}
	h.sum, h.ips = nil, nil
	h.plan = enginePlan{}
}

// ---- state and status

// The VPN states the top bar shows (Status.State; api/openapi.yaml
// VpnState).
const (
	// VPNNone: no VPN is set up; peers see the real address.
	VPNNone = "none"
	// VPNConnecting: the VPN is coming up; nothing runs yet.
	VPNConnecting = "connecting"
	// VPNConnected: the VPN is up.
	VPNConnected = "connected"
	// VPNDown: the VPN has dropped, leaks or can't start (or is stopped
	// because the engine can't run); everything is stopped.
	VPNDown = "down"
	// VPNHeld: downloads are stopped until the person starts them without
	// the VPN, or fixes the VPN config (Status.HeldReason says which).
	VPNHeld = "held"
)

// Why the engine is held (Status.HeldReason; api/openapi.yaml
// VpnHeldReason), so the page can word it truthfully.
const (
	// HeldVPNRemoved: the last saved VPN was removed.
	HeldVPNRemoved = "vpnRemoved"
	// HeldNoVPNYet: no VPN has been set up yet and the person hasn't chosen
	// to start without one (UMBRA_HOLD_UNTIL_VPN, the Mac app).
	HeldNoVPNYet = "noVpnYet"
	// HeldVPNUnusable: a VPN is saved but its config can't be read or used.
	HeldVPNUnusable = "vpnUnusable"
)

// Messages for the held states that have no problem of their own.
const (
	heldRemovedMessage  = "Downloads are stopped until you start them without the VPN."
	heldNoVPNYetMessage = "No VPN is set up yet, so nothing runs until you add one or choose to start without one."
)

// heldMessage is what a hold with this reason says (the unusable VPN's
// own problem otherwise).
func heldMessage(p enginePlan) string {
	switch p.reason {
	case HeldNoVPNYet:
		return heldNoVPNYetMessage
	case HeldVPNRemoved:
		return heldRemovedMessage
	}
	return p.problem
}

// State is the engine's protection state, cheap enough to ask every second
// (no lookups). It is "" while no engine has been asked for.
func (h *Host) State() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	st, _, _ := h.stateLocked()
	return st
}

// stateLocked is the state and, for the held ones, the message and the
// reason (HeldVPNRemoved, ...; "" unless held).
func (h *Host) stateLocked() (state, message, reason string) {
	if h.eng == nil {
		if h.err == nil {
			return "", "", ""
		}
		// The engine can't run (Problem says why, in its own banner). The VPN
		// state still tells the truth about the VPN: a port another program
		// holds is not "VPN down".
		plan, _ := planFor(h.want.VPN, h.holdUntilVPN)
		switch {
		case h.vpnFailed:
			return VPNDown, "The VPN can't start: " + h.err.Error() + ".", ""
		case plan.mode == modeVPN:
			return VPNDown, "The VPN is stopped because the engine can't run: " + h.err.Error() + ".", ""
		case plan.hold:
			return VPNHeld, heldMessage(plan), plan.reason
		}
		return VPNNone, "", ""
	}
	switch h.plan.mode {
	case modeVPN:
		st := h.vpn.Status()
		switch st.State {
		case engine.VPNConnected:
			return VPNConnected, "", ""
		case engine.VPNConnecting:
			return VPNConnecting, "The VPN is connecting. Downloads start when it is.", ""
		}
		if st.Leak {
			return VPNDown, leakMessage, ""
		}
		if st.Problem != "" {
			return VPNDown, "The VPN stopped working: " + st.Problem + ".", ""
		}
		return VPNDown, "The VPN isn't connected, so downloads are stopped until it is.", ""
	}
	if h.plan.hold {
		return VPNHeld, heldMessage(h.plan), h.plan.reason
	}
	return VPNNone, "", ""
}

const leakMessage = "Peers would see your real IP: the VPN isn't hiding it."

// Status is what Settings → VPN and the top bar's VPN details show.
type Status struct {
	State   string
	Message string
	// HeldReason says why, while held (HeldVPNRemoved, HeldNoVPNYet,
	// HeldVPNUnusable); "" otherwise.
	HeldReason string
	// Since is when it got into this state (zero when not known).
	Since         time.Time
	LastHandshake time.Time
	// Endpoint, TunnelAddresses and DNS describe the VPN (empty without one).
	Endpoint        string
	TunnelAddresses []string
	DNS             []string
	DNSDefault      bool
	RxBytes         int64
	TxBytes         int64
	// PublicIP is the address the computer's own network shows the world;
	// VPNIP the one the VPN shows (only looked up while the VPN is connected).
	PublicIP      *IPInfo
	PublicIPError string
	VPNIP         *IPInfo
	VPNIPError    string
	// Leak: the VPN shows the same address as the computer.
	Leak      bool
	CheckedAt time.Time
}

// Status describes the engine's protection. With a VPN it looks up the
// addresses the world sees when they are due (see ipState); refresh looks at
// the tunnel now and asks for new lookups now (at most once in 30 seconds). Without a VPN nothing is
// looked up: there is no tunnel to check, and the top bar just says "No VPN".
func (h *Host) Status(ctx context.Context, refresh bool) (Status, error) {
	h.mu.Lock()
	state, msg, reason := h.stateLocked()
	if state == "" {
		h.mu.Unlock()
		return Status{}, ErrNotRunning
	}
	st := Status{State: state, Message: msg, HeldReason: reason}
	vpn, ips, sum := h.vpn, h.ips, h.sum
	direct, tunnel := h.traceDirect, h.traceTunnel
	network := h.network
	h.mu.Unlock()

	if sum != nil {
		st.Endpoint, st.TunnelAddresses, st.DNS, st.DNSDefault = sum.Endpoint, sum.TunnelAddresses, sum.DNS, sum.DNSDefault
	}
	if vpn == nil {
		return st, nil
	}
	if refresh {
		// "Check again" (and the Mac app, on waking from sleep) looks at the
		// tunnel itself now too, not only at what the last look saw (up to 5
		// seconds ago, or from before the computer slept).
		vpn.Refresh()
	}
	ips.look(ctx, refresh, ipLookups{network: network, vpn: vpn, direct: direct, tunnel: tunnel})
	ips.fill(&st)
	// What the lookups found out can close the gate (the VPN shows the same
	// address as the computer) or open it again.
	if leak, decided := ips.leak(); decided {
		vpn.SetLeak(leak)
	}
	h.mu.Lock()
	st.State, st.Message, st.HeldReason = h.stateLocked()
	h.mu.Unlock()
	v := vpn.Status()
	st.Since, st.LastHandshake, st.RxBytes, st.TxBytes, st.Leak = v.Since, v.LastHandshake, v.RxBytes, v.TxBytes, v.Leak
	return st, nil
}

// Cached is the VPN status from the last lookups, without making any: what
// the top bar shows every second.
func (h *Host) Cached() Status {
	h.mu.Lock()
	state, msg, reason := h.stateLocked()
	st := Status{State: state, Message: msg, HeldReason: reason}
	vpn, ips := h.vpn, h.ips
	h.mu.Unlock()
	if vpn != nil && ips != nil {
		ips.fill(&st)
		v := vpn.Status()
		st.Since, st.LastHandshake, st.Leak = v.Since, v.LastHandshake, v.Leak
	}
	return st
}
