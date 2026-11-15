package torrents

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

// Service is the engine as the rest of the server sees it: the Host, kept
// in step with the settings, plus the slow-mode schedule, the watch folder
// (watch.go) and the totals for the top bar and status bar.
type Service struct {
	*Host
	settings *settings.Service
	logger   *slog.Logger
	now      func() time.Time
	// categoryMu keeps apps creating categories at the same moment from
	// losing one (each saves the whole list).
	categoryMu sync.Mutex
	// creator makes torrents (create.go).
	creator creator
	// uploads are files being sent from the browser to make a torrent of
	// (upload.go).
	uploads uploads
	// shareAnywhere is UMBRA_SHARE_ANYWHERE (create.go): the app that
	// started Umbra may share from anywhere on the computer.
	shareAnywhere atomic.Bool
	// started closes once Run has made its first attempt to start the
	// engine, whether the engine came up or not (see Started).
	started chan struct{}
}

// Started is closed once Run has made its first attempt to start the
// engine: the engine is then running, or Problem says why it isn't. The
// server waits for it before it answers anyone, so an early request finds
// the engine there rather than "the torrent engine isn't running".
func (s *Service) Started() <-chan struct{} { return s.started }

// Close stops any torrent being made, then closes the engine.
func (s *Service) Close() {
	s.closeCreations()
	s.Host.Close()
}

// NewService makes a Service. Nothing runs until Run.
func NewService(dataDir string, s *settings.Service, logger *slog.Logger) *Service {
	return &Service{Host: NewHost(dataDir, logger), settings: s, logger: logger, now: time.Now, started: make(chan struct{})}
}

// Run starts the engine and keeps it in step with the settings until ctx
// ends; then it closes the engine.
func (s *Service) Run(ctx context.Context) {
	s.Apply(WantedFrom(s.settings))
	close(s.started)
	changed := make(chan struct{}, 1)
	s.settings.OnChange(func(group string) {
		switch group {
		case settings.GroupDownloads, settings.GroupSpeed, settings.GroupQueue, settings.GroupConnection, settings.GroupVPN, settings.GroupSeeding:
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	})
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	defer s.Close()
	// The watch folder stops, and finishes any file it's adding, before the
	// engine closes (a file added as it closes would be marked failed).
	watchCtx, stopWatching := context.WithCancel(ctx)
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		s.watch(watchCtx)
	}()
	defer func() {
		stopWatching()
		<-watching
	}()
	var lastScheduled *bool
	s.followSchedule(&lastScheduled)
	failover := time.NewTicker(failoverEvery)
	defer failover.Stop()
	// Uploads left with nothing new for a day are deleted, then hourly.
	s.expireUploads()
	expire := time.NewTicker(time.Hour)
	defer expire.Stop()
	var watch failoverWatch
	for {
		select {
		case <-ctx.Done():
			return
		case <-failover.C:
			s.checkFailover(ctx, &watch)
		case <-expire.C:
			s.expireUploads()
		case <-changed:
			s.Apply(WantedFrom(s.settings))
		case <-tick.C:
			s.followSchedule(&lastScheduled)
			// Looks up the addresses the world sees when they are due (every
			// few minutes, behind a VPN only), so the top bar can show them
			// without waiting.
			if s.State() == VPNConnected || s.State() == VPNDown {
				lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
				_, _ = s.Status(lctx, false)
				cancel()
			}
		}
	}
}

// followSchedule switches slow mode on and off at the schedule's edges, as
// qBittorrent does: between edges the turtle in the top bar can still turn
// it either way by hand.
func (s *Service) followSchedule(last **bool) {
	sp := s.settings.Speed()
	if !sp.SlowModeSchedule.Enabled {
		*last = nil
		return
	}
	on := ScheduleActive(sp.SlowModeSchedule, s.now())
	if *last != nil && **last == on {
		return
	}
	*last = &on
	if sp.SlowMode == on {
		return
	}
	sp.SlowMode = on
	if _, err := s.settings.SaveSpeed(context.Background(), sp); err != nil {
		s.logger.Warn("can't switch slow mode on its schedule", "error", err)
		return
	}
	s.logger.Info("slow mode switched by its schedule", "on", on)
}

// ScheduleActive reports whether the slow-mode schedule covers t (local
// time). A window whose end is earlier than its start runs past midnight
// and belongs to the day it starts on.
func ScheduleActive(sc settings.SlowSchedule, t time.Time) bool {
	from, to := minutes(sc.From), minutes(sc.To)
	now := t.Hour()*60 + t.Minute()
	day := int(t.Weekday())
	has := func(d int) bool {
		for _, x := range sc.Days {
			if x == (d+7)%7 {
				return true
			}
		}
		return false
	}
	switch {
	case from == to:
		return has(day) // all day
	case from < to:
		return has(day) && now >= from && now < to
	default: // over midnight
		return (has(day) && now >= from) || (has(day-1) && now < to)
	}
}

func minutes(hhmm string) int {
	h, m, _ := strings.Cut(hhmm, ":")
	hi, _ := strconv.Atoi(h)
	mi, _ := strconv.Atoi(m)
	return hi*60 + mi
}

// Transfer is what the top bar and status bar show about the engine.
type Transfer struct {
	engine.Transfer
	// DownLimit and UpLimit are bytes per second in force now (slow mode
	// included); 0 is no limit.
	DownLimit, UpLimit int64
	SlowMode           bool
	// FreeSpace is free bytes on the default download folder's disk (-1
	// when it can't be read).
	FreeSpace int64
	// LowSpace is the free bytes below which the disk banner warns (0:
	// never), from Settings → Downloads (a GB being 1024³ bytes, as the
	// UI counts).
	LowSpace int64
	// VPN is the VPN state (VPNNone, VPNConnected, ...), VPNIP the address
	// peers see when it is connected and has been looked up.
	VPN   string
	VPNIP string
	// VPNHeldReason says why, while VPN is VPNHeld (HeldVPNRemoved, ...).
	VPNHeldReason string
	// Problem says why the engine can't run ("" while it runs); PortBusy:
	// because another program has the peer port.
	Problem  string
	PortBusy bool
}

// Transfer gathers the totals. It never reaches the network.
func (s *Service) Transfer() Transfer {
	sp := s.settings.Speed()
	tr := Transfer{SlowMode: sp.SlowMode, FreeSpace: -1, LowSpace: int64(s.settings.Downloads().LowSpaceWarningGB) << 30}
	down, up := sp.DownloadLimitKBs, sp.UploadLimitKBs
	if sp.SlowMode {
		down, up = sp.SlowDownloadKBs, sp.SlowUploadKBs
	}
	tr.DownLimit, tr.UpLimit = int64(down)<<10, int64(up)<<10
	if e, err := s.Engine(); err == nil {
		tr.Transfer = e.Transfer()
	}
	if f := s.Folder(); f != "" {
		if n, err := engine.FreeSpace(f); err == nil {
			tr.FreeSpace = n
		}
	}
	tr.Problem, tr.PortBusy = s.Problem()
	st := s.Cached()
	tr.VPN, tr.VPNHeldReason = st.State, st.HeldReason
	if tr.VPN == "" {
		tr.VPN = VPNDown // asked for and not running
	}
	if st.State == VPNConnected && st.VPNIP != nil {
		tr.VPNIP = st.VPNIP.IP
	}
	return tr
}
