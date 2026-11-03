package torrents

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/secrets"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/store/storetest"
)

func at(day time.Weekday, hhmm string) time.Time {
	// 2026-11-01 is a Sunday.
	t, _ := time.ParseInLocation("2006-01-02 15:04", "2026-11-01 "+hhmm, time.Local)
	return t.AddDate(0, 0, int(day))
}

func TestScheduleActive(t *testing.T) {
	weekdays := settings.SlowSchedule{Enabled: true, Days: []int{1, 2, 3, 4, 5}, From: "08:00", To: "23:00"}
	night := settings.SlowSchedule{Enabled: true, Days: []int{5}, From: "22:00", To: "06:00"} // Friday night
	allDay := settings.SlowSchedule{Enabled: true, Days: []int{0}, From: "00:00", To: "00:00"}
	cases := []struct {
		name string
		sc   settings.SlowSchedule
		t    time.Time
		want bool
	}{
		{"weekday inside", weekdays, at(time.Monday, "12:00"), true},
		{"weekday at the start", weekdays, at(time.Monday, "08:00"), true},
		{"weekday at the end", weekdays, at(time.Monday, "23:00"), false},
		{"weekday before", weekdays, at(time.Monday, "07:59"), false},
		{"weekend", weekdays, at(time.Saturday, "12:00"), false},
		{"over midnight, the evening", night, at(time.Friday, "23:30"), true},
		{"over midnight, the next morning", night, at(time.Saturday, "05:00"), true},
		{"over midnight, after it ends", night, at(time.Saturday, "06:30"), false},
		{"over midnight, the morning before", night, at(time.Friday, "05:00"), false},
		{"all day", allDay, at(time.Sunday, "15:00"), true},
		{"all day, another day", allDay, at(time.Monday, "15:00"), false},
	}
	for _, c := range cases {
		if got := ScheduleActive(c.sc, c.t); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The schedule switches slow mode at its edges only, so a person can still
// turn it either way in between.
func TestScheduleSwitchesAtItsEdges(t *testing.T) {
	ctx := context.Background()
	box, _ := secrets.New("test-secret-key-0123456789")
	st, err := settings.New(ctx, storetest.New(t), box, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	sp := st.Speed()
	sp.SlowModeSchedule = settings.SlowSchedule{Enabled: true, Days: []int{1}, From: "08:00", To: "09:00"}
	if _, err := st.SaveSpeed(ctx, sp); err != nil {
		t.Fatal(err)
	}
	s := NewService(t.TempDir(), st, slog.New(slog.DiscardHandler))
	now := at(time.Monday, "08:30")
	s.now = func() time.Time { return now }
	var last *bool

	s.followSchedule(&last)
	if !st.Speed().SlowMode {
		t.Fatal("inside the window, slow mode should be on")
	}
	// Turned off by hand: the schedule leaves it off until its next edge.
	sp = st.Speed()
	sp.SlowMode = false
	_, _ = st.SaveSpeed(ctx, sp)
	now = at(time.Monday, "08:45")
	s.followSchedule(&last)
	if st.Speed().SlowMode {
		t.Error("the schedule overrode the person's choice mid-window")
	}
	// Turned on by hand after the window: left on until the next edge.
	now = at(time.Monday, "09:30")
	s.followSchedule(&last)
	sp = st.Speed()
	sp.SlowMode = true
	_, _ = st.SaveSpeed(ctx, sp)
	now = at(time.Monday, "10:00")
	s.followSchedule(&last)
	if !st.Speed().SlowMode {
		t.Error("the schedule overrode the person's choice outside the window")
	}
	// Next Monday's start switches it (it is already on); its end switches it off.
	now = at(time.Monday, "08:00").AddDate(0, 0, 7)
	s.followSchedule(&last)
	now = now.Add(time.Hour)
	s.followSchedule(&last)
	if st.Speed().SlowMode {
		t.Error("the window's end didn't switch slow mode off")
	}
}
