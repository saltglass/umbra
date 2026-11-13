package settings

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/validation"
)

// GroupVPN is Settings → VPN.
const GroupVPN = "vpn"

// vpnConfigField names a saved VPN's sealed config for sealedKeep.
func vpnConfigField(id string) string { return "vpn.config." + id }

// The limits of Settings → VPN (M9, Dan 2026-11-05).
const (
	MaxVPNs = 20
	// DefaultFailoverMinutes is how long the VPN in use is down before
	// switching tries the next one.
	DefaultFailoverMinutes = 5
	MinFailoverMinutes     = 1
	MaxFailoverMinutes     = 120
	maxVPNName             = 60
)

// ErrNoSuchVPN means no saved VPN has that id (removed meanwhile?).
var ErrNoSuchVPN = errors.New("there is no saved VPN with that id")

// VPNProfile is one saved WireGuard config (M9): the person's name for it,
// the file, and the port the VPN provider forwards to it.
type VPNProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Config is the whole WireGuard file. It holds the private key, so it
	// is stored encrypted and never sent to the browser or logged.
	Config string `json:"-"`
	// Unreadable: a config is stored but can't be decrypted (the secret key
	// changed). In use, the engine then stays held: an unreadable VPN is
	// never treated as "no VPN".
	Unreadable bool `json:"-"`
	// ForwardedPort is the port the VPN provider forwards to this config,
	// set up on the provider's website (AirVPN: Client Area → Ports); 0 is
	// none. Behind this VPN the engine listens on it, inside the tunnel.
	// Each config has its own (M9): providers tie a port to an account or
	// a device, and different providers give different ports.
	ForwardedPort int `json:"forwardedPort,omitempty"`
}

// Summary describes the config without its secrets, or says why it can't
// be used.
func (p VPNProfile) Summary() (summary *engine.VPNSummary, problem string) {
	if p.Unreadable {
		return nil, "The saved VPN config can't be read, probably because Umbra's secret key changed. Upload the VPN config again."
	}
	cfg, err := engine.ParseWireGuard(p.Config)
	if err != nil {
		return nil, "The saved VPN config can't be used: " + err.Error()
	}
	s := cfg.Summary()
	return &s, ""
}

// Usable reports whether the engine could run behind this config.
func (p VPNProfile) Usable() bool {
	_, problem := p.Summary()
	return problem == ""
}

// VPNSwitch is the last time switching (not the person) moved to another
// VPN, for Settings → VPN and the email. Names as they were then.
type VPNSwitch struct {
	FromID   string    `json:"fromId"`
	FromName string    `json:"fromName"`
	ToID     string    `json:"toId"`
	ToName   string    `json:"toName"`
	At       time.Time `json:"at"`
	// Minutes is how long the one left had been down.
	Minutes int `json:"minutes"`
}

// VPN holds Settings → VPN. With a VPN saved, everything the engine does
// goes through the one in use; there is no fallback to the normal network.
type VPN struct {
	// Saved are the saved VPNs, in the order switching tries them.
	Saved []VPNProfile `json:"-"`
	// Active is the id of the one in use; set whenever Saved isn't empty.
	Active string `json:"active,omitempty"`
	// Held: the last VPN was removed, and torrents stay stopped until the
	// person chooses "Start without VPN". Saved so a restart doesn't
	// release it.
	Held bool `json:"held"`
	// ChoseNoVPN: the person chose "Start without VPN" at some point, so
	// running without one is their decision. Saved so it lasts across
	// restarts. Only the Mac app's UMBRA_HOLD_UNTIL_VPN reads it: with that
	// on, an install with no VPN that has never made this choice starts
	// held (torrents/vpn.go planFor). Older installs don't have it stored,
	// which reads as "never chosen": the safe reading.
	ChoseNoVPN bool `json:"choseNoVpn,omitempty"`
	// Failover: when the one in use has been down for FailoverMinutes, try
	// the next (off by default; Dan, 2026-11-05).
	Failover        bool       `json:"failover"`
	FailoverMinutes int        `json:"failoverMinutes"`
	LastSwitch      *VPNSwitch `json:"lastSwitch,omitempty"`
}

// HasVPN reports whether a VPN is saved, readable or not.
func (v VPN) HasVPN() bool { return len(v.Saved) > 0 }

// Current is the VPN in use (false with none saved).
func (v VPN) Current() (VPNProfile, bool) {
	for _, p := range v.Saved {
		if p.ID == v.Active {
			return p, true
		}
	}
	return VPNProfile{}, false
}

// Find is the saved VPN with this id.
func (v VPN) Find(id string) (VPNProfile, bool) {
	for _, p := range v.Saved {
		if p.ID == id {
			return p, true
		}
	}
	return VPNProfile{}, false
}

// ForwardedPort is the port forwarded to the VPN in use (0: none).
func (v VPN) ForwardedPort() int {
	p, _ := v.Current()
	return p.ForwardedPort
}

// Summary describes the VPN in use without its secrets, or says why it
// can't be used. Both are empty without a VPN.
func (v VPN) Summary() (summary *engine.VPNSummary, problem string) {
	p, ok := v.Current()
	if !ok {
		return nil, ""
	}
	return p.Summary()
}

// Next is the VPN switching tries after the one in use: the next usable
// one in the list, wrapping at the end. False when there is no other.
func (v VPN) Next() (VPNProfile, bool) {
	at := slices.IndexFunc(v.Saved, func(p VPNProfile) bool { return p.ID == v.Active })
	for i := 1; i < len(v.Saved); i++ {
		p := v.Saved[(at+i)%len(v.Saved)]
		if p.Usable() {
			return p, true
		}
	}
	return VPNProfile{}, false
}

type storedProfile struct {
	VPNProfile
	ConfigSealed string `json:"configSealed,omitempty"`
}

type storedVPN struct {
	VPN
	Profiles []storedProfile `json:"profiles,omitempty"`
	// The form before M9: one config and its port. Read once to upgrade,
	// and still written, as the VPN in use, so a downgrade to 0.2.0 or
	// earlier finds its VPN. Without it, an older Umbra would see "no VPN"
	// and run every torrent on the computer's own connection.
	ConfigSealed  string `json:"configSealed,omitempty"`
	ForwardedPort int    `json:"forwardedPort,omitempty"`
}

// VPN returns Settings → VPN.
func (s *Service) VPN() VPN {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v := s.vpn
	v.Saved = slices.Clone(v.Saved)
	return v
}

// validPort checks a forwarded port (field "port"): providers don't offer
// ports below 1024.
func validPort(port int, errs *validation.Errors) {
	if port != 0 && (port < 1024 || port > 65535) {
		errs.Add("port", "A forwarded port is a number from 1024 to 65535, as your VPN provider gave it.")
	}
}

func validName(name string, errs *validation.Errors) string {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		errs.Add("name", "Give the VPN a name.")
	case len([]rune(name)) > maxVPNName:
		errs.Add("name", fmt.Sprintf("A name has at most %d characters.", maxVPNName))
	}
	return name
}

// nameFor is a new VPN's name when none is given: its server's, made
// unique ("nl.vpn.example 2").
func nameFor(cfg *engine.WireGuardConfig, saved []VPNProfile) string {
	base := cfg.Summary().Endpoint
	if h, _, err := net.SplitHostPort(base); err == nil {
		base = h
	}
	if base == "" {
		base = "VPN"
	}
	taken := func(n string) bool {
		return slices.ContainsFunc(saved, func(p VPNProfile) bool { return p.Name == n })
	}
	name := base
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s %d", base, i)
	}
	return name
}

func newVPNID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// AddVPN saves a WireGuard config with its forwarded port; an empty name
// becomes its server's. The first one saved is put in use (releasing a
// hold); later ones wait, so adding one never interrupts the VPN in use.
// The config is checked first; problems are in words for the person
// (fields "config", "name", "port").
func (s *Service) AddVPN(ctx context.Context, name, text string, port int) (VPNProfile, error) {
	var errs validation.Errors
	cfg, err := engine.ParseWireGuard(text)
	if err != nil {
		errs.Add("config", err.Error())
	}
	validPort(port, &errs)
	var added VPNProfile
	err = s.saveVPN(ctx, func(v *VPN) error {
		if len(v.Saved) >= MaxVPNs {
			errs.Add("config", fmt.Sprintf("Umbra keeps at most %d VPNs. Remove one first.", MaxVPNs))
		}
		if strings.TrimSpace(name) != "" {
			name = validName(name, &errs)
		} else if cfg != nil {
			name = nameFor(cfg, v.Saved)
		}
		if err := errs.Err(); err != nil {
			return err
		}
		added = VPNProfile{ID: newVPNID(), Name: name, Config: text, ForwardedPort: port}
		for _, dup := v.Find(added.ID); dup; _, dup = v.Find(added.ID) {
			added.ID = newVPNID()
		}
		v.Saved = append(v.Saved, added)
		if len(v.Saved) == 1 {
			v.Active, v.Held, v.LastSwitch = added.ID, false, nil
		}
		return nil
	})
	return added, err
}

// VPNChange is what EditVPN changes; nil fields stay as they are.
type VPNChange struct {
	Name          *string
	Config        *string
	ForwardedPort *int
}

// EditVPN renames a saved VPN, sets its forwarded port or replaces its
// file. On the VPN in use, a new file or port restarts the engine.
func (s *Service) EditVPN(ctx context.Context, id string, c VPNChange) error {
	var errs validation.Errors
	if c.Name != nil {
		n := validName(*c.Name, &errs)
		c.Name = &n
	}
	if c.Config != nil {
		if _, err := engine.ParseWireGuard(*c.Config); err != nil {
			errs.Add("config", err.Error())
		}
	}
	if c.ForwardedPort != nil {
		validPort(*c.ForwardedPort, &errs)
	}
	if err := errs.Err(); err != nil {
		return err
	}
	return s.saveVPN(ctx, func(v *VPN) error {
		i := slices.IndexFunc(v.Saved, func(p VPNProfile) bool { return p.ID == id })
		if i < 0 {
			return ErrNoSuchVPN
		}
		p := &v.Saved[i]
		if c.Name != nil {
			p.Name = *c.Name
		}
		if c.Config != nil {
			p.Config, p.Unreadable = *c.Config, false
		}
		if c.ForwardedPort != nil {
			p.ForwardedPort = *c.ForwardedPort
		}
		return nil
	})
}

// RemoveVPN deletes a saved VPN. Removing the one in use puts the next in
// use; removing the last holds every torrent until the person chooses to
// start without a VPN: removing it must never quietly expose their address.
func (s *Service) RemoveVPN(ctx context.Context, id string) error {
	return s.saveVPN(ctx, func(v *VPN) error {
		i := slices.IndexFunc(v.Saved, func(p VPNProfile) bool { return p.ID == id })
		if i < 0 {
			return ErrNoSuchVPN
		}
		v.Saved = slices.Delete(v.Saved, i, i+1)
		switch {
		case len(v.Saved) == 0:
			v.Active, v.Held, v.LastSwitch = "", true, nil
		case v.Active == id:
			v.Active, v.LastSwitch = v.Saved[i%len(v.Saved)].ID, nil
		}
		return nil
	})
}

// UseVPN puts a saved VPN in use, by the person's choice.
func (s *Service) UseVPN(ctx context.Context, id string) error {
	return s.saveVPN(ctx, func(v *VPN) error {
		if _, ok := v.Find(id); !ok {
			return ErrNoSuchVPN
		}
		if v.Active != id {
			v.Active, v.LastSwitch = id, nil
		}
		v.Held = false
		return nil
	})
}

// SwitchVPN is switching's move from the VPN in use, from, down for this
// long, to another, to. Nothing happens (false) if from is no longer the
// one in use or to has gone: the person got there first.
func (s *Service) SwitchVPN(ctx context.Context, from, to string, down time.Duration, now time.Time) (VPNSwitch, bool, error) {
	var sw VPNSwitch
	moved := false
	err := s.saveVPN(ctx, func(v *VPN) error {
		a, okA := v.Find(from)
		b, okB := v.Find(to)
		if v.Active != from || !okA || !okB || from == to {
			return errUnchanged
		}
		sw = VPNSwitch{FromID: a.ID, FromName: a.Name, ToID: b.ID, ToName: b.Name, At: now.UTC(), Minutes: int(down.Round(time.Minute) / time.Minute)}
		v.Active, v.LastSwitch, moved = to, &sw, true
		return nil
	})
	return sw, moved, err
}

// OrderVPNs sets the order switching tries the saved VPNs in: ids must be
// every saved one, once each (field "ids").
func (s *Service) OrderVPNs(ctx context.Context, ids []string) error {
	return s.saveVPN(ctx, func(v *VPN) error {
		bad := len(ids) != len(v.Saved)
		next := make([]VPNProfile, 0, len(ids))
		seen := map[string]bool{}
		for _, id := range ids {
			p, ok := v.Find(id)
			if !ok || seen[id] {
				bad = true
				break
			}
			seen[id] = true
			next = append(next, p)
		}
		if bad {
			var errs validation.Errors
			errs.Add("ids", "The order must name every saved VPN once (one was added or removed meanwhile?).")
			return errs
		}
		v.Saved = next
		return nil
	})
}

// SetVPNFailover turns switching on or off, and sets how many minutes the
// VPN in use is down first (field "minutes").
func (s *Service) SetVPNFailover(ctx context.Context, on bool, minutes int) error {
	if minutes < MinFailoverMinutes || minutes > MaxFailoverMinutes {
		var errs validation.Errors
		errs.Add("minutes", fmt.Sprintf("Wait from %d to %d minutes.", MinFailoverMinutes, MaxFailoverMinutes))
		return errs
	}
	return s.saveVPN(ctx, func(v *VPN) error {
		v.Failover, v.FailoverMinutes = on, minutes
		return nil
	})
}

// StartWithoutVPN releases the hold left by removing the last VPN, or
// the one a new install starts with under UMBRA_HOLD_UNTIL_VPN, and
// remembers the choice so the next start doesn't hold again.
func (s *Service) StartWithoutVPN(ctx context.Context) error {
	return s.saveVPN(ctx, func(v *VPN) error {
		v.Held, v.ChoseNoVPN = false, true
		return nil
	})
}

// errUnchanged makes saveVPN save nothing, without an error.
var errUnchanged = errors.New("unchanged")

func (s *Service) saveVPN(ctx context.Context, change func(*VPN) error) error {
	s.mu.Lock()
	next := s.vpn
	next.Saved = slices.Clone(s.vpn.Saved)
	if err := change(&next); err != nil {
		s.mu.Unlock()
		if errors.Is(err, errUnchanged) {
			return nil
		}
		return err
	}
	st, err := s.sealVPN(next)
	if err == nil {
		err = s.put(ctx, GroupVPN, st)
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

// sealVPN is the stored form: each config sealed (or its undecryptable
// copy kept), the one in use also in the old form, and the undecryptable
// copies of removed ones forgotten. The caller holds s.mu.
func (s *Service) sealVPN(v VPN) (storedVPN, error) {
	st := storedVPN{VPN: v}
	keep := map[string]bool{}
	for _, p := range v.Saved {
		field := vpnConfigField(p.ID)
		keep[field] = true
		sealed, err := s.sealOrKeep(field, p.Config)
		if err != nil {
			return st, err
		}
		st.Profiles = append(st.Profiles, storedProfile{VPNProfile: p, ConfigSealed: sealed})
		if p.ID == v.Active {
			st.ConfigSealed, st.ForwardedPort = sealed, p.ForwardedPort
		}
	}
	for field := range s.sealedKeep {
		if strings.HasPrefix(field, "vpn.config.") && !keep[field] {
			delete(s.sealedKeep, field)
		}
	}
	return st, nil
}

func (s *Service) loadVPN(ctx context.Context) error {
	st := storedVPN{VPN: VPN{FailoverMinutes: DefaultFailoverMinutes}}
	if _, err := s.load(ctx, GroupVPN, &st); err != nil {
		return err
	}
	v := st.VPN
	v.Saved = nil
	for _, sp := range st.Profiles {
		p := sp.VPNProfile
		p.Config = s.openSecret(vpnConfigField(p.ID), sp.ConfigSealed)
		p.Unreadable = sp.ConfigSealed != "" && p.Config == ""
		v.Saved = append(v.Saved, p)
	}
	upgraded := false
	if len(st.Profiles) == 0 && st.ConfigSealed != "" {
		// Stored before M9: the one config becomes the first saved VPN, in
		// use, with its port.
		p := VPNProfile{ID: newVPNID(), Name: "VPN", ForwardedPort: st.ForwardedPort}
		p.Config = s.openSecret(vpnConfigField(p.ID), st.ConfigSealed)
		p.Unreadable = p.Config == ""
		if cfg, err := engine.ParseWireGuard(p.Config); err == nil {
			p.Name = nameFor(cfg, nil)
		}
		v.Saved, v.Active, upgraded = []VPNProfile{p}, p.ID, true
	}
	if _, ok := v.Current(); !ok && len(v.Saved) > 0 {
		v.Active = v.Saved[0].ID
	}
	s.vpn = v
	if upgraded {
		// Stored in the new form now, so the id stays the same.
		stored, err := s.sealVPN(v)
		if err != nil {
			return err
		}
		if err := s.put(ctx, GroupVPN, stored); err != nil {
			return err
		}
		s.logger.Info("the VPN config is now the first saved VPN", "name", v.Saved[0].Name)
	}
	return nil
}
