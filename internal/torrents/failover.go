package torrents

import (
	"context"
	"time"

	"github.com/saltglass/umbra/internal/engine"
)

// Switching to the next saved VPN when the one in use has been down for a
// while (M9; Settings → VPN → "Switch when down", off by default).
//
// It only ever picks another saved VPN: the switch is a change to the
// settings, like choosing one by hand, and the host starts the engine
// behind it as it does for any VPN. Nothing here can give the engine the
// computer's own network.
//
// Down is the kill switch's own verdict (down or still connecting, or a
// tunnel that can't start), counted from when it began. Each switch starts
// the count again for the new VPN, so with every saved VPN failing it goes
// round the list for ever, one wait each (Dan, 2026-11-05). It never
// switches back by itself: finding out whether an earlier one works again
// would mean leaving the one that does.

// failoverEvery is how often switching looks at the VPN.
const failoverEvery = 5 * time.Second

// failoverWatch is what switching remembers between looks.
type failoverWatch struct {
	// id is the VPN in use that has been down since since (zero: it isn't).
	id    string
	since time.Time
}

// vpnTrouble reports whether the engine runs behind the saved VPN id and
// that VPN isn't carrying traffic. known is false while the engine hasn't
// caught up with the settings yet (another VPN was just put in use).
func (h *Host) vpnTrouble(id string) (trouble, known bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.want.VPN.Active != id {
		return false, false
	}
	if h.eng == nil {
		// The tunnel couldn't even start (its server's name, say). Any other
		// reason the engine can't run isn't the VPN's.
		return h.vpnFailed, true
	}
	if h.plan.mode != modeVPN || h.vpn == nil {
		return false, true // held, or no VPN
	}
	st := h.vpn.Status()
	return st.State != engine.VPNConnected || st.Leak, true
}

// checkFailover looks at the VPN in use and switches to the next saved one
// when it has been down for the time set.
func (s *Service) checkFailover(ctx context.Context, f *failoverWatch) {
	v := s.settings.VPN()
	cur, ok := v.Current()
	if !ok {
		*f = failoverWatch{}
		return
	}
	trouble, known := s.vpnTrouble(cur.ID)
	if !known {
		return
	}
	now := s.now()
	if !trouble {
		*f = failoverWatch{}
		return
	}
	if f.id != cur.ID || f.since.IsZero() {
		*f = failoverWatch{id: cur.ID, since: now}
	}
	down := now.Sub(f.since)
	if !v.Failover || down < time.Duration(v.FailoverMinutes)*time.Minute {
		return
	}
	next, ok := v.Next()
	if !ok {
		return // the only usable one
	}
	sw, moved, err := s.settings.SwitchVPN(ctx, cur.ID, next.ID, down, now)
	if err != nil {
		s.logger.Error("can't switch to the next VPN", "from", cur.Name, "to", next.Name, "error", err)
		return
	}
	if moved {
		s.logger.Warn("switched VPN: the one in use was down", "from", sw.FromName, "to", sw.ToName, "down", down.Round(time.Second).String())
		*f = failoverWatch{id: next.ID, since: now}
	}
}
