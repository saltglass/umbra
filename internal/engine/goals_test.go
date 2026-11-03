package engine

import (
	"testing"
	"time"
)

// own is a torrent's own limits with the given goals, its speeds none.
func own(ratio float64, seeding, inactive int64) *Limits {
	return &Limits{Ratio: ratio, SeedingMinutes: seeding, InactiveMinutes: inactive}
}

// A torrent's limits resolve its own first, then its category's, then the
// global ones, and say where each came from.
func TestLimitsInForce(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) {
		c.Goals = &Limits{Ratio: 2, SeedingMinutes: LimitNone, InactiveMinutes: 60}
		c.Categories = map[string]Limits{
			"tv": {Ratio: 1, SeedingMinutes: 600, InactiveMinutes: LimitNone, Down: 100 << 10},
		}
	}})
	add := func(name, category string, l *Limits) string {
		t.Helper()
		hash, err := e.Add(AddRequest{Torrent: makeContent(t, name, contentOpts{}).torrent, Category: category, Stopped: true, Limits: l})
		if err != nil {
			t.Fatal(err)
		}
		return hash
	}
	plain := add("Plain.2020", "", nil)
	inTV := add("In.TV.2020", "tv", nil)
	ownGoals := add("Own.2020", "tv", &Limits{Ratio: 0.5, SeedingMinutes: LimitGlobal, InactiveMinutes: LimitGlobal, Up: 50 << 10})
	noRatio := add("No.Ratio.2020", "", own(LimitNone, LimitGlobal, LimitGlobal))

	for _, c := range []struct {
		name string
		hash string
		want InForce
	}{
		{"global only", plain, InForce{
			Limits:    Limits{Ratio: 2, SeedingMinutes: LimitNone, InactiveMinutes: 60},
			RatioFrom: FromGlobal, InactiveFrom: FromGlobal,
		}},
		{"its category's", inTV, InForce{
			Limits:    Limits{Ratio: 1, SeedingMinutes: 600, InactiveMinutes: LimitNone, Down: 100 << 10},
			RatioFrom: FromCategory, SeedingFrom: FromCategory, DownFrom: FromCategory,
		}},
		{"its own", ownGoals, InForce{
			Limits:    Limits{Ratio: 0.5, SeedingMinutes: 600, InactiveMinutes: LimitNone, Down: 100 << 10, Up: 50 << 10},
			RatioFrom: FromTorrent, SeedingFrom: FromCategory, DownFrom: FromCategory, UpFrom: FromTorrent,
		}},
		{"its own \"none\" beats the global goal", noRatio, InForce{
			Limits:       Limits{Ratio: LimitNone, SeedingMinutes: LimitNone, InactiveMinutes: 60},
			InactiveFrom: FromGlobal,
		}},
	} {
		if got := status(t, e, c.hash).InForce; got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

// A finished torrent stops at its seed ratio and says why. Started again
// by hand it seeds on; new goals apply again.
func TestStopAtTheSeedRatio(t *testing.T) {
	c := makeContent(t, "Ratio.Zero.2020", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	// Ratio 0: stop as soon as it's finished (Radarr sends this).
	hash, err := e.Add(AddRequest{Torrent: c.torrent, Category: cat, SavePath: c.parent, Limits: own(0, LimitGlobal, LimitGlobal)})
	if err != nil {
		t.Fatal(err)
	}
	st := waitFor(t, e, hash, "stopped at its goal", 20*time.Second, func(s Status) bool { return s.AtGoal != "" })
	if st.AtGoal != GoalRatio || st.State != StateSeedingPaused || st.Progress < 1 {
		t.Errorf("at its goal: %+v", st)
	}
	if err := e.Start([]string{hash}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it to seed again", func() bool { return isRunning(e, hash) })
	time.Sleep(1500 * time.Millisecond) // a beat or more: its goal isn't acted on again
	if st := status(t, e, hash); st.State == StateSeedingPaused || st.AtGoal != "" {
		t.Errorf("started by hand, it stopped again: %+v", st)
	}
	// New limits: their goals apply.
	if err := e.ChangeLimits([]string{hash}, func(l *Limits) { l.SeedingMinutes = 0 }); err != nil {
		t.Fatal(err)
	}
	st = waitFor(t, e, hash, "stopped at its new goal", 10*time.Second, func(s Status) bool { return s.AtGoal != "" })
	if st.AtGoal != GoalRatio && st.AtGoal != GoalSeedingTime {
		t.Errorf("at its new goal: %+v", st)
	}
}

// A torrent still downloading isn't stopped at a goal: only once it's
// finished.
func TestNoGoalBeforeItsFinished(t *testing.T) {
	c := makeContent(t, "Goal.After.2020", contentOpts{big: 2 << 20})
	s := startSeeder(t, seederOpts{}, c)
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) {
		c.Goals = &Limits{Ratio: 0, SeedingMinutes: 0, InactiveMinutes: 0}
		c.DownloadLimitKBs = 500 // a few seconds of downloading
	}})
	hash, _ := e.Add(AddRequest{Torrent: c.torrent, Category: cat})
	feed(t, e, hash, s)
	for {
		st := status(t, e, hash)
		if st.Progress >= 1 {
			break
		}
		if st.AtGoal != "" || st.State == StateSeedingPaused || st.State == StatePaused {
			t.Fatalf("stopped before it finished: %+v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
	waitFor(t, e, hash, "stopped once finished", 10*time.Second, func(s Status) bool { return s.AtGoal != "" })
}

// A category's goal applies to its torrents, and a torrent's own "none"
// overrides it.
func TestACategorysGoal(t *testing.T) {
	a, b := makeContent(t, "Cat.Goal.A.2020", contentOpts{}), makeContent(t, "Cat.Goal.B.2020", contentOpts{})
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{cfg: func(c *Config) {
		c.Categories = map[string]Limits{"tv": {Ratio: 0, SeedingMinutes: LimitGlobal, InactiveMinutes: LimitGlobal}}
	}})
	stops, _ := e.Add(AddRequest{Torrent: a.torrent, Category: "tv", SavePath: a.parent})
	seeds, _ := e.Add(AddRequest{Torrent: b.torrent, Category: "tv", SavePath: b.parent, Limits: own(LimitNone, LimitGlobal, LimitGlobal)})
	waitFor(t, e, stops, "the category's goal", 20*time.Second, func(s Status) bool { return s.AtGoal == GoalRatio })
	waitFor(t, e, seeds, "the other to seed", 20*time.Second, func(s Status) bool { return s.Progress >= 1 && s.State == StateSeeding })
	time.Sleep(1500 * time.Millisecond)
	if st := status(t, e, seeds); st.AtGoal != "" {
		t.Errorf("its own \"no ratio\" was ignored: %+v", st)
	}
}
