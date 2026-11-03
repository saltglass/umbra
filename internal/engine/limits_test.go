package engine

import "testing"

// A torrent's own limits are kept as given, through a restart; one given
// none follows the global ones.
func TestLimitsAreKept(t *testing.T) {
	dir := t.TempDir()
	c := makeContent(t, "Kept.Limits.2024", contentOpts{})
	other := makeContent(t, "No.Limits.2024", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dir})
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Stopped: true, Limits: &Limits{Ratio: 1.5, SeedingMinutes: LimitNone, InactiveMinutes: LimitGlobal}})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := e.Add(AddRequest{Torrent: other.torrent, Stopped: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := status(t, e, plain).Limits; got != GlobalLimits() {
		t.Errorf("no limits given: %+v, want the global ones", got)
	}
	if err := e.ChangeLimits([]string{hash}, func(l *Limits) { l.Up = 50 << 10 }); err != nil {
		t.Fatal(err)
	}
	if err := e.ChangeLimits([]string{"0000000000000000000000000000000000000000"}, func(*Limits) {}); err == nil {
		t.Error("limits for an unknown torrent accepted")
	}
	closeEngine(t, e)

	e2, _ := openEngine(t, &loopbackNet{}, engineOpts{dir: dir})
	want := Limits{Ratio: 1.5, SeedingMinutes: LimitNone, InactiveMinutes: LimitGlobal, Up: 50 << 10}
	if got := status(t, e2, hash).Limits; got != want {
		t.Errorf("after a restart: %+v, want %+v", got, want)
	}
}
