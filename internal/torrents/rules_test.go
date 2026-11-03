package torrents

import (
	"testing"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

// Both APIs start from StateOf, so its order matters: stopped, checking
// and moving win over everything; a torrent held by the VPN shows as
// waiting even when its trackers last refused it; only then does a
// tracker's "unregistered" count.
func TestStateOf(t *testing.T) {
	refused := []engine.TrackerStatus{{State: engine.TrackerError, Message: "Unregistered torrent"}}
	oneWorks := append([]engine.TrackerStatus{{State: engine.TrackerWorking}}, refused...)
	for _, c := range []struct {
		name   string
		status engine.Status
		trs    []engine.TrackerStatus
		want   State
		msg    string
	}{
		{"error", engine.Status{State: engine.StateError, Message: "disk full"}, nil, StateError, "Disk full"},
		{"missing files", engine.Status{State: engine.StateMissingFiles, SavePath: "/d"}, refused, StateMissingFiles, "The files aren't in /d any more: they were moved or deleted outside Umbra."},
		{"paused, refused", engine.Status{State: engine.StatePaused}, refused, StatePaused, ""},
		{"seeding paused", engine.Status{State: engine.StateSeedingPaused}, nil, StatePaused, ""},
		{"checking", engine.Status{State: engine.StateChecking}, refused, StateChecking, ""},
		{"held, refused", engine.Status{State: engine.StateDownloading, Held: true}, refused, StateWaitingForVPN, ""},
		{"refused", engine.Status{State: engine.StateDownloading}, refused, StateUnregistered, "Tracker says this torrent is no longer registered"},
		{"one tracker works", engine.Status{State: engine.StateDownloading}, oneWorks, StateDownloading, ""},
		{"metadata", engine.Status{State: engine.StateMetadata}, nil, StateFetchingDetails, ""},
		{"queued", engine.Status{State: engine.StateQueued}, nil, StateQueued, ""},
		{"no room", engine.Status{State: engine.StateQueued, Space: &engine.SpaceWait{Need: 1}}, nil, StateWaitingForSpace, ""},
		{"seeding stalled", engine.Status{State: engine.StateSeedingStalled}, nil, StateSeeding, ""},
	} {
		if got, msg := StateOf(c.status, c.trs); got != c.want || msg != c.msg {
			t.Errorf("%s: got %s %q, want %s %q", c.name, got, msg, c.want, c.msg)
		}
	}
}

// Trackers word it differently; any of these, with no tracker working,
// is "unregistered". A plain failure isn't.
func TestUnregisteredWords(t *testing.T) {
	for msg, want := range map[string]bool{
		"Unregistered torrent":   true,
		"Torrent not registered": true,
		"torrent not found":      true,
		"connection refused":     false,
		"":                       false,
	} {
		trs := []engine.TrackerStatus{{State: engine.TrackerError, Message: msg}}
		if got := Unregistered(trs); got != want {
			t.Errorf("%q: unregistered = %v, want %v", msg, got, want)
		}
	}
	if Unregistered(nil) {
		t.Error("a torrent with no trackers counts as unregistered")
	}
}

// Settings → Seeding and the categories become the engine's goals: unset
// is none globally and "follow Settings → Seeding" for a category, where a
// negative goal is none.
func TestGoalsOf(t *testing.T) {
	two, six, none := 2.0, 600, -1.0
	global, cats := goalsOf(
		settings.Seeding{Ratio: &two},
		[]settings.Category{{Name: "tv", Ratio: &none, SeedingMinutes: &six, UploadLimitKBs: 50}},
	)
	if *global != (engine.Limits{Ratio: 2, SeedingMinutes: engine.LimitNone, InactiveMinutes: engine.LimitNone}) {
		t.Errorf("global %+v", *global)
	}
	want := engine.Limits{Ratio: engine.LimitNone, SeedingMinutes: 600, InactiveMinutes: engine.LimitGlobal, Up: 50 << 10}
	if cats["tv"] != want {
		t.Errorf("tv: %+v, want %+v", cats["tv"], want)
	}
}

// A torrent stopped at a goal says which, in plain words.
func TestGoalMessages(t *testing.T) {
	in := engine.InForce{Limits: engine.Limits{Ratio: 1.5, SeedingMinutes: 90, InactiveMinutes: 2 * 24 * 60}}
	for goal, want := range map[engine.Goal]string{
		engine.GoalRatio:       "Stopped at its seed ratio of 1.5",
		engine.GoalSeedingTime: "Stopped after seeding for 1 h 30 min",
		engine.GoalInactive:    "Stopped after 2 days with nothing uploaded",
	} {
		_, got := StateOf(engine.Status{State: engine.StateSeedingPaused, AtGoal: goal, InForce: in}, nil)
		if got != want {
			t.Errorf("%s: %q, want %q", goal, got, want)
		}
	}
	if _, got := StateOf(engine.Status{State: engine.StatePaused}, nil); got != "" {
		t.Errorf("paused by hand: %q", got)
	}
}
