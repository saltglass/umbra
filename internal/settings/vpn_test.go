package settings

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/validation"
)

// A second config, for another server.
var wgConfig2 = strings.Replace(wgConfig, "203.0.113.1:51820", "vpn2.example.net:1637", 1)

func mustAdd(t *testing.T, s *Service, name, text string, port int) VPNProfile {
	t.Helper()
	p, err := s.AddVPN(context.Background(), name, text, port)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Several configs are stored sealed, each with its own port; the first is
// put in use, later ones wait; everything survives a restart.
func TestSavedVPNs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	ctx := context.Background()

	if _, err := s.AddVPN(ctx, "", "not a config", 0); err == nil {
		t.Fatal("garbage accepted")
	}
	for _, bad := range []int{80, 1023, 65536, -1} {
		_, err := s.AddVPN(ctx, "", wgConfig, bad)
		if errs, _ := validation.As(err); errs["port"] == "" {
			t.Errorf("port %d accepted: %v", bad, err)
		}
	}
	if s.VPN().HasVPN() {
		t.Fatal("a refused config was saved")
	}

	a := mustAdd(t, s, "", wgConfig, 41234)
	if a.Name != "203.0.113.1" {
		t.Errorf("default name = %q, want the server's", a.Name)
	}
	if v := s.VPN(); v.Active != a.ID || v.ForwardedPort() != 41234 {
		t.Errorf("the first VPN isn't in use with its port: %+v", v)
	}
	b := mustAdd(t, s, "  Backup  ", wgConfig2, 0)
	if b.Name != "Backup" {
		t.Errorf("name = %q", b.Name)
	}
	if v := s.VPN(); v.Active != a.ID {
		t.Error("adding a second VPN changed the one in use")
	}
	c := mustAdd(t, s, "", wgConfig, 0)
	if c.Name != "203.0.113.1 2" {
		t.Errorf("a second VPN on the same server = %q", c.Name)
	}
	if sum, problem := s.VPN().Summary(); sum == nil || problem != "" || sum.Endpoint != "203.0.113.1:51820" {
		t.Errorf("summary %v %q", sum, problem)
	}

	var raw string
	_ = db.DB.NewRaw("SELECT value FROM settings WHERE key = 'vpn'").Scan(ctx, &raw)
	if strings.Contains(raw, "PrivateKey") || strings.Contains(raw, "yAnz5TF") {
		t.Error("a VPN config is stored in plain text")
	}
	_ = db.Close()

	s, db = open(t, path, key)
	v := s.VPN()
	if len(v.Saved) != 3 || v.Active != a.ID || v.Saved[1].Name != "Backup" || v.Saved[1].Config != wgConfig2 || v.ForwardedPort() != 41234 {
		t.Errorf("after a restart: %+v", v)
	}
	_ = db.Close()

	// With the wrong secret key every config is unreadable, never "no VPN".
	wrong, db2 := open(t, path, "another-key-entirely-123")
	if v := wrong.VPN(); !v.HasVPN() || !v.Saved[0].Unreadable || v.Saved[0].Usable() {
		t.Errorf("unreadable VPN = %+v", v)
	}
	if _, problem := wrong.VPN().Summary(); problem == "" {
		t.Error("an unreadable VPN in use has no problem to show")
	}
	// Renaming one keeps its undecryptable copy (the right key may come back).
	if err := wrong.EditVPN(ctx, b.ID, VPNChange{Name: new("Spare")}); err != nil {
		t.Fatal(err)
	}
	_ = db2.Close()
	s, db = open(t, path, key)
	defer db.Close()
	if p, _ := s.VPN().Find(b.ID); p.Config != wgConfig2 || p.Name != "Spare" {
		t.Errorf("the config was lost while unreadable: %+v", p)
	}
}

func TestEditingASavedVPN(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()
	a := mustAdd(t, s, "A", wgConfig, 0)

	err := s.EditVPN(ctx, a.ID, VPNChange{Name: new(" "), Config: new("nope"), ForwardedPort: new(5)})
	errs, _ := validation.As(err)
	for _, f := range []string{"name", "config", "port"} {
		if errs[f] == "" {
			t.Errorf("no error for %s: %v", f, err)
		}
	}
	if err := s.EditVPN(ctx, "nothere", VPNChange{Name: new("x")}); !errors.Is(err, ErrNoSuchVPN) {
		t.Errorf("unknown id: %v", err)
	}
	var heard string
	s.OnChange(func(g string) { heard = g })
	if err := s.EditVPN(ctx, a.ID, VPNChange{Config: new(wgConfig2), ForwardedPort: new(50000)}); err != nil || heard != GroupVPN {
		t.Fatalf("edit: %v, heard %q", err, heard)
	}
	if p, _ := s.VPN().Current(); p.Name != "A" || p.Config != wgConfig2 || p.ForwardedPort != 50000 {
		t.Errorf("after editing: %+v", p)
	}
	if err := s.EditVPN(ctx, a.ID, VPNChange{ForwardedPort: new(0)}); err != nil || s.VPN().ForwardedPort() != 0 {
		t.Errorf("turning the port off: %v", err)
	}
	if err := s.EditVPN(ctx, a.ID, VPNChange{Name: new(strings.Repeat("x", 61))}); err == nil {
		t.Error("a 61-character name accepted")
	}
}

// Removing the VPN in use puts the next in use; removing the last holds.
// "Start without VPN" is remembered across restarts, whether or not a VPN
// was ever saved: it is what UMBRA_HOLD_UNTIL_VPN reads to know the person
// chose to run without one. A new install, and one stored before the
// record existed, has made no such choice.
func TestTheChoiceToRunWithoutAVPNIsRemembered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	ctx := context.Background()
	if v := s.VPN(); v.ChoseNoVPN || v.Held || v.HasVPN() {
		t.Fatalf("a new install: %+v", v)
	}
	// A setting saved by an older Umbra (no record of the choice) reads as
	// "never chosen".
	if _, err := db.DB.NewRaw(`INSERT INTO settings (key, value, updated_at) VALUES ('vpn', '{"held":false,"failover":false,"failoverMinutes":5}', CURRENT_TIMESTAMP)`).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, db = open(t, path, key)
	if v := s.VPN(); v.ChoseNoVPN || v.Held {
		t.Errorf("stored by an older Umbra: %+v", v)
	}
	if err := s.StartWithoutVPN(ctx); err != nil {
		t.Fatal(err)
	}
	if v := s.VPN(); !v.ChoseNoVPN || v.Held {
		t.Errorf("after start without: %+v", v)
	}
	db.Close()
	s, db = open(t, path, key)
	defer db.Close()
	if v := s.VPN(); !v.ChoseNoVPN || v.Held {
		t.Errorf("after a restart: %+v", v)
	}
	// Adding and removing a VPN later holds again (Held), as it always has.
	_ = s.RemoveVPN(ctx, mustAdd(t, s, "A", wgConfig, 0).ID)
	if v := s.VPN(); !v.Held {
		t.Errorf("removing the last VPN must hold: %+v", v)
	}
}

func TestRemovingSavedVPNs(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()
	a := mustAdd(t, s, "A", wgConfig, 0)
	b := mustAdd(t, s, "B", wgConfig, 0)
	c := mustAdd(t, s, "C", wgConfig, 0)

	if err := s.RemoveVPN(ctx, "nothere"); !errors.Is(err, ErrNoSuchVPN) {
		t.Errorf("unknown id: %v", err)
	}
	if err := s.UseVPN(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveVPN(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if v := s.VPN(); v.Active != c.ID || v.Held {
		t.Errorf("after removing the one in use, %q is in use (want C's)", v.Active)
	}
	if err := s.RemoveVPN(ctx, c.ID); err != nil { // the last in the list: wraps to the first
		t.Fatal(err)
	}
	if v := s.VPN(); v.Active != a.ID || v.Held {
		t.Errorf("after removing the last in the list, %q is in use (want A's)", v.Active)
	}
	if err := s.RemoveVPN(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if v := s.VPN(); v.HasVPN() || !v.Held || v.Active != "" {
		t.Errorf("removing the last VPN must hold torrents: %+v", v)
	}
	if err := s.StartWithoutVPN(ctx); err != nil || s.VPN().Held {
		t.Errorf("start without VPN: %v %+v", err, s.VPN())
	}
	// A VPN added after the hold is used, and releases it.
	_ = s.RemoveVPN(ctx, mustAdd(t, s, "D", wgConfig, 0).ID)
	d := mustAdd(t, s, "E", wgConfig, 0)
	if v := s.VPN(); v.Held || v.Active != d.ID {
		t.Errorf("a new VPN after the hold: %+v", v)
	}
	if _, ok := s.sealedKeep[vpnConfigField(a.ID)]; ok {
		t.Error("a removed VPN's sealed copy is kept")
	}
}

func TestOrderingSwitchingAndNext(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()
	a := mustAdd(t, s, "A", wgConfig, 0)
	b := mustAdd(t, s, "B", wgConfig, 0)
	c := mustAdd(t, s, "C", wgConfig, 0)

	if v := s.VPN(); v.FailoverMinutes != DefaultFailoverMinutes || v.Failover {
		t.Errorf("switching should start off, at %d minutes: %+v", DefaultFailoverMinutes, v)
	}
	for _, bad := range []int{0, 121} {
		if err := s.SetVPNFailover(ctx, true, bad); err == nil {
			t.Errorf("%d minutes accepted", bad)
		}
	}
	if err := s.SetVPNFailover(ctx, true, 3); err != nil {
		t.Fatal(err)
	}
	if v := s.VPN(); !v.Failover || v.FailoverMinutes != 3 {
		t.Errorf("switching = %+v", v)
	}

	for _, bad := range [][]string{{a.ID, b.ID}, {a.ID, b.ID, b.ID}, {a.ID, b.ID, "x"}} {
		if err := s.OrderVPNs(ctx, bad); err == nil {
			t.Errorf("order %v accepted", bad)
		}
	}
	if err := s.OrderVPNs(ctx, []string{c.ID, a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	// In use: A, the middle one. Next is B, then round to C.
	if n, _ := s.VPN().Next(); n.ID != b.ID {
		t.Errorf("next after A = %s", n.Name)
	}
	now := time.Date(2026, 11, 5, 14, 2, 0, 0, time.UTC)
	sw, moved, err := s.SwitchVPN(ctx, a.ID, b.ID, 3*time.Minute+10*time.Second, now)
	if err != nil || !moved || sw.FromName != "A" || sw.ToName != "B" || sw.Minutes != 3 {
		t.Fatalf("switch: %+v %v %v", sw, moved, err)
	}
	if v := s.VPN(); v.Active != b.ID || v.LastSwitch == nil || !v.LastSwitch.At.Equal(now) {
		t.Errorf("after the switch: %+v", v)
	}
	if n, _ := s.VPN().Next(); n.ID != c.ID {
		t.Errorf("next after B (the end of the list) = %s, want C", n.Name)
	}
	// The person got there first: switching from A does nothing now.
	if _, moved, err := s.SwitchVPN(ctx, a.ID, c.ID, time.Minute, now); moved || err != nil {
		t.Errorf("switched from a VPN no longer in use: %v %v", moved, err)
	}
	// Choosing one by hand forgets the automatic switch.
	if err := s.UseVPN(ctx, c.ID); err != nil || s.VPN().LastSwitch != nil {
		t.Errorf("use by hand: %v %+v", err, s.VPN().LastSwitch)
	}
	if err := s.UseVPN(ctx, "nothere"); !errors.Is(err, ErrNoSuchVPN) {
		t.Errorf("unknown id: %v", err)
	}

	// Next skips one that can't be used, and there is none with one VPN.
	v := s.VPN()
	v.Active = c.ID
	v.Saved[1].Unreadable = true // A
	if n, _ := v.Next(); n.ID != b.ID {
		t.Errorf("next after C, A unreadable = %s, want B", n.Name)
	}
	v.Saved = v.Saved[:1]
	if _, ok := v.Next(); ok {
		t.Error("a next VPN with only one saved")
	}
}

// The one config stored before M9 becomes the first saved VPN, in use,
// with its port, and keeps its id from then on.
func TestTheOldVPNConfigIsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	ctx := context.Background()
	sealed, err := s.box.Seal(wgConfig)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := json.Marshal(map[string]any{"held": false, "configSealed": sealed, "forwardedPort": 41234})
	if err := s.put(ctx, GroupVPN, json.RawMessage(old)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, db = open(t, path, key)
	v := s.VPN()
	p, ok := v.Current()
	if len(v.Saved) != 1 || !ok || p.Config != wgConfig || p.ForwardedPort != 41234 || p.Name != "203.0.113.1" {
		t.Fatalf("upgraded = %+v", v)
	}
	_ = db.Close()
	s, db = open(t, path, key)
	defer db.Close()
	if again, _ := s.VPN().Current(); again.ID != p.ID {
		t.Error("the upgraded VPN's id changed on the next start")
	}

	// Unreadable, it is still a VPN (held), never "no VPN".
	path2 := filepath.Join(t.TempDir(), "umbra.db")
	s2, db2 := open(t, path2, key)
	sealed2, _ := s2.box.Seal(wgConfig)
	old2, _ := json.Marshal(map[string]any{"configSealed": sealed2})
	_ = s2.put(ctx, GroupVPN, json.RawMessage(old2))
	_ = db2.Close()
	wrong, db3 := open(t, path2, "another-key-entirely-123")
	if v := wrong.VPN(); !v.HasVPN() || !v.Saved[0].Unreadable {
		t.Errorf("unreadable old VPN = %+v", v)
	}
	_ = db3.Close()
	s2, db2 = open(t, path2, key)
	defer db2.Close()
	if p, _ := s2.VPN().Current(); p.Config != wgConfig {
		t.Error("the old config was lost while the key was wrong")
	}
}

// An older Umbra (0.2.0 and before) reads only the one config and its port.
// The VPN in use is always stored that way too, so going back to an older
// version keeps torrents behind the VPN; with none saved it finds none, and
// the hold.
func TestAnOlderUmbraStillFindsTheVPNInUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "umbra.db")
	s, db := open(t, path, key)
	defer db.Close()
	ctx := context.Background()
	// What 0.2.0 reads from the "vpn" row, field for field.
	type old struct {
		Held          bool   `json:"held"`
		ForwardedPort int    `json:"forwardedPort"`
		ConfigSealed  string `json:"configSealed"`
	}
	read := func() (o old, config string) {
		t.Helper()
		var raw string
		if err := db.DB.NewRaw("SELECT value FROM settings WHERE key = 'vpn'").Scan(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(raw), &o); err != nil {
			t.Fatal(err)
		}
		if o.ConfigSealed != "" {
			var err error
			if config, err = s.box.Open(o.ConfigSealed); err != nil {
				t.Fatal(err)
			}
		}
		return o, config
	}

	a := mustAdd(t, s, "A", wgConfig, 41234)
	b := mustAdd(t, s, "B", wgConfig2, 52000)
	if o, conf := read(); conf != wgConfig || o.ForwardedPort != 41234 || o.Held {
		t.Errorf("with A in use, an older Umbra reads %+v, config A: %v", o, conf == wgConfig)
	}
	if err := s.UseVPN(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if o, conf := read(); conf != wgConfig2 || o.ForwardedPort != 52000 {
		t.Errorf("with B in use, an older Umbra reads port %d, config B: %v", o.ForwardedPort, conf == wgConfig2)
	}
	_ = s.RemoveVPN(ctx, a.ID)
	_ = s.RemoveVPN(ctx, b.ID)
	if o, conf := read(); conf != "" || !o.Held {
		t.Errorf("with none saved, an older Umbra reads %+v (want no config, held)", o)
	}
}
