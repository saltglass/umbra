package settings

import (
	"context"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/validation"
)

// GroupVPN is Settings → VPN.
const GroupVPN = "vpn"

// vpnConfigField names the sealed config for sealedKeep.
const vpnConfigField = "vpn.config"

// VPN holds Settings → VPN. With a config, everything the engine does goes
// through the WireGuard tunnel; there is no fallback to the normal network.
type VPN struct {
	// Config is the whole WireGuard file. It holds the private key, so it
	// is stored encrypted and never sent to the browser or logged.
	Config string `json:"-"`
	// Unreadable: a config is stored but can't be decrypted (the secret key
	// changed). The engine then stays held: an unreadable VPN is never
	// treated as "no VPN".
	Unreadable bool `json:"-"`
	// Held: the VPN was removed, and torrents stay stopped until the person
	// chooses "Start without VPN". Saved so a restart doesn't release it.
	Held bool `json:"held"`
	// ForwardedPort is the port the VPN provider forwards to Umbra, set up
	// on the provider's website (AirVPN: Client Area → Ports); 0 is none.
	// Behind the VPN the engine listens on it, inside the tunnel. It
	// belongs to the person's VPN account, not to one config, so it stays
	// when the config is replaced.
	ForwardedPort int `json:"forwardedPort,omitempty"`
}

// HasVPN reports whether a VPN is set up, readable or not.
func (v VPN) HasVPN() bool { return v.Config != "" || v.Unreadable }

// Summary describes the stored config without its secrets, or says why it
// can't be used. Both are empty without a VPN.
func (v VPN) Summary() (summary *engine.VPNSummary, problem string) {
	switch {
	case v.Unreadable:
		return nil, "The saved VPN config can't be read, probably because Umbra's secret key changed. Upload the VPN config again."
	case v.Config == "":
		return nil, ""
	}
	cfg, err := engine.ParseWireGuard(v.Config)
	if err != nil {
		return nil, "The saved VPN config can't be used: " + err.Error()
	}
	s := cfg.Summary()
	return &s, ""
}

type storedVPN struct {
	VPN
	ConfigSealed string `json:"configSealed,omitempty"`
}

// VPN returns Settings → VPN.
func (s *Service) VPN() VPN {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.vpn
}

// SetVPNConfig stores a new WireGuard config, replacing any other, and
// releases a hold. The config is checked first; problems are in words for
// the person (field "config").
func (s *Service) SetVPNConfig(ctx context.Context, text string) error {
	if _, err := engine.ParseWireGuard(text); err != nil {
		var errs validation.Errors
		errs.Add("config", err.Error())
		return errs
	}
	return s.saveVPN(ctx, func(v *VPN) { v.Config, v.Unreadable, v.Held = text, false, false })
}

// RemoveVPN deletes the config and holds every torrent until the person
// chooses to start without a VPN: removing it must never quietly expose
// their address.
func (s *Service) RemoveVPN(ctx context.Context) error {
	return s.saveVPN(ctx, func(v *VPN) {
		had := v.HasVPN()
		v.Config, v.Unreadable = "", false
		if had {
			v.Held = true
		}
	})
}

// SetVPNForwardedPort sets the port the VPN provider forwards (0: none).
// Ports below 1024 aren't offered by providers (field "port").
func (s *Service) SetVPNForwardedPort(ctx context.Context, port int) error {
	if port != 0 && (port < 1024 || port > 65535) {
		var errs validation.Errors
		errs.Add("port", "A forwarded port is a number from 1024 to 65535, as your VPN provider gave it.")
		return errs
	}
	return s.saveVPN(ctx, func(v *VPN) { v.ForwardedPort = port })
}

// StartWithoutVPN releases the hold left by RemoveVPN.
func (s *Service) StartWithoutVPN(ctx context.Context) error {
	return s.saveVPN(ctx, func(v *VPN) { v.Held = false })
}

func (s *Service) saveVPN(ctx context.Context, change func(*VPN)) error {
	s.mu.Lock()
	next := s.vpn
	change(&next)
	sealed, err := s.sealOrKeep(vpnConfigField, next.Config)
	if err == nil && next.Config == "" && !next.Unreadable {
		// Removed on purpose: forget an undecryptable copy too.
		delete(s.sealedKeep, vpnConfigField)
		sealed = ""
	}
	if err == nil {
		err = s.put(ctx, GroupVPN, storedVPN{VPN: next, ConfigSealed: sealed})
	}
	if err == nil {
		s.vpn = next
	}
	s.mu.Unlock()
	if err == nil {
		s.notify(GroupVPN)
	}
	return err
}

func (s *Service) loadVPN(ctx context.Context) error {
	var st storedVPN
	if _, err := s.load(ctx, GroupVPN, &st); err != nil {
		return err
	}
	v := st.VPN
	v.Config = s.openSecret(vpnConfigField, st.ConfigSealed)
	v.Unreadable = st.ConfigSealed != "" && v.Config == ""
	s.vpn = v
	return nil
}
