// Package torrents runs Umbra's torrent engine for the rest of the server:
// it turns the settings into the engine's configuration, starts the engine
// (behind the VPN when one is set up), keeps it in step as settings change,
// switches slow mode on its schedule, and answers what the top bar and
// status bar show about the engine as a whole.
//
// The API talks to the engine through Host.Engine; this package adds no
// rules of its own about individual torrents.
package torrents

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

// engineCloseTimeout is how long shutting the engine down may take.
const engineCloseTimeout = 10 * time.Second

// Wanted is what the settings ask of the engine.
type Wanted struct {
	Downloads  settings.Downloads
	Speed      settings.Speed
	Queue      settings.Queue
	Connection settings.Connection
	VPN        settings.VPN
	Seeding    settings.Seeding
}

// WantedFrom reads the settings that concern the engine.
func WantedFrom(s *settings.Service) Wanted {
	return Wanted{Downloads: s.Downloads(), Speed: s.Speed(), Queue: s.Queue(), Connection: s.Connection(), VPN: s.VPN(), Seeding: s.Seeding()}
}

// Host starts, changes and stops the engine to match the settings. With a
// VPN configured it also runs the VPN and gives the engine that and nothing
// else as its network (see vpn.go).
type Host struct {
	dataDir string
	// network is the computer's own network. The engine only ever gets it
	// when no VPN is set up; with a VPN it is used for nothing but the
	// direct "what is my IP" lookup and the VPN server's own name.
	network engine.Network
	logger  *slog.Logger
	// tune lets tests change the engine's configuration (a loopback
	// address, no DHT, faster timing).
	tune func(*engine.Config)
	// tuneVPN does the same for the VPN's timing and socket.
	tuneVPN func(*engine.VPNOptions)
	// loopbackOnly: development (UMBRA_LOOPBACK_ONLY); see KeepToLoopback.
	loopbackOnly bool
	// holdUntilVPN: UMBRA_HOLD_UNTIL_VPN (the Mac app); see HoldUntilVPN.
	holdUntilVPN bool

	mu  sync.Mutex
	eng *engine.Engine
	// want is what the engine was last asked to be; folder the resolved
	// default download folder.
	want   Wanted
	folder string
	// err is why the engine isn't running when it should be; vpnFailed says
	// it was the VPN that couldn't start.
	err       error
	vpnFailed bool
	// plan is how the running engine was set up; vpn is its VPN, if any.
	plan enginePlan
	vpn  *engine.VPNNetwork
	sum  *engine.VPNSummary
	ips  *ipState
	// The addresses the IP check asks (tests point them at stubs), and its
	// clock (tests move it).
	traceDirect, traceTunnel string
	ipClock                  func() time.Time
}

// SetTune changes the engine's configuration before each start. For tests
// in other packages (a loopback address, no DHT); nothing else calls it.
func (h *Host) SetTune(fn func(*engine.Config)) {
	h.mu.Lock()
	h.tune = fn
	h.mu.Unlock()
}

// KeepToLoopback keeps everything on this computer, for development
// (UMBRA_LOOPBACK_ONLY): the computer's own network becomes one that only
// reaches 127.0.0.1 (the engine, the "what IP do peers see" check, a
// .torrent's web address), and a VPN server anywhere else is refused,
// since WireGuard's own socket doesn't go through that network. Call it
// before the engine first starts.
func (h *Host) KeepToLoopback() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.network, h.loopbackOnly = engine.LoopbackNetwork{}, true
}

// HoldUntilVPN keeps the engine held while no VPN is saved and the person
// has never chosen "Start without VPN" (UMBRA_HOLD_UNTIL_VPN, for the Mac
// app): a new install then touches no network until a VPN is set up or the
// person says to go on without one. Call it before the engine first
// starts, so its very first start is already held.
func (h *Host) HoldUntilVPN() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holdUntilVPN = true
}

// heldReason says why the engine is held (HeldVPNRemoved, ...), or "" when
// it isn't, from what the settings last asked, so it answers even before
// the engine has started.
func (h *Host) heldReason() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	plan, _ := planFor(h.want.VPN, h.holdUntilVPN)
	if !plan.hold {
		return ""
	}
	return plan.reason
}

// NewHost makes a host that keeps the engine's records in dataDir/engine.
// Nothing runs until Apply.
func NewHost(dataDir string, logger *slog.Logger) *Host {
	return &Host{dataDir: dataDir, network: engine.OSNetwork{}, logger: logger}
}

// DefaultFolder is where downloads go when Settings → Downloads names no
// folder: "downloads" in the data folder.
func (h *Host) DefaultFolder(d settings.Downloads) string {
	if d.Folder != "" {
		return d.Folder
	}
	return filepath.Join(h.dataDir, "downloads")
}

// config turns the settings into the engine's configuration. Slow mode
// swaps in its own limits. Behind a VPN the port peers connect to is the
// one the provider forwards (Settings → VPN), or none: the engine then
// only connects out.
func (h *Host) config(w Wanted, p enginePlan) engine.Config {
	down, up := w.Speed.DownloadLimitKBs, w.Speed.UploadLimitKBs
	if w.Speed.SlowMode {
		down, up = w.Speed.SlowDownloadKBs, w.Speed.SlowUploadKBs
	}
	cfg := engine.Config{
		DataDir: h.dataDir, Folder: h.DefaultFolder(w.Downloads), IncompleteFolder: w.Downloads.IncompleteFolder,
		ListenPort:         w.Connection.ListenPort,
		MaxActiveDownloads: w.Queue.MaxActiveDownloads, MaxActiveSeeds: w.Queue.MaxActiveSeeds,
		DownloadLimitKBs: down, UploadLimitKBs: up,
		DHT: w.Connection.DHT, PEX: w.Connection.PEX,
		Network: h.network, Logger: h.logger, Hold: p.hold,
		// One level (Dan, 2026-10-30): below it the disk banner warns, and
		// downloads that would go below it wait.
		KeepFree: int64(w.Downloads.LowSpaceWarningGB) << 30,
	}
	cfg.Goals, cfg.Categories = goalsOf(w.Seeding, w.Downloads.Categories)
	if h.tune != nil {
		h.tune(&cfg)
	}
	if p.mode == modeVPN {
		// The tunnel's own address, and the port the provider forwards to
		// the VPN in use (or none), whatever else asked for (tests listen on loopback).
		cfg.ListenPort, cfg.ListenHost = w.VPN.ForwardedPort(), ""
	}
	return cfg
}

// goalsOf turns Settings → Seeding and the categories' limits into the
// engine's: an unset goal is LimitNone globally and LimitGlobal (follow
// Settings → Seeding) for a category, where a negative one is none.
func goalsOf(s settings.Seeding, cats []settings.Category) (*engine.Limits, map[string]engine.Limits) {
	global := &engine.Limits{
		Ratio:           ratioGoal(s.Ratio, engine.LimitNone),
		SeedingMinutes:  minutesGoal(s.SeedingMinutes, engine.LimitNone),
		InactiveMinutes: minutesGoal(s.InactiveMinutes, engine.LimitNone),
	}
	byName := map[string]engine.Limits{}
	for _, c := range cats {
		byName[c.Name] = engine.Limits{
			Ratio:           ratioGoal(c.Ratio, engine.LimitGlobal),
			SeedingMinutes:  minutesGoal(c.SeedingMinutes, engine.LimitGlobal),
			InactiveMinutes: minutesGoal(c.InactiveMinutes, engine.LimitGlobal),
			Down:            int64(c.DownloadLimitKBs) << 10, Up: int64(c.UploadLimitKBs) << 10,
		}
	}
	return global, byName
}

func ratioGoal(v *float64, unset float64) float64 {
	switch {
	case v == nil:
		return unset
	case *v < 0:
		return engine.LimitNone
	}
	return *v
}

func minutesGoal(v *int, unset int64) int64 {
	switch {
	case v == nil:
		return unset
	case *v < 0:
		return engine.LimitNone
	}
	return int64(*v)
}

// Apply makes the engine match the settings. Limits, queue sizes and
// folders change on the running engine; a new port, DHT/PEX switch or VPN
// makes a new one.
func (h *Host) Apply(w Wanted) {
	h.mu.Lock()
	defer h.mu.Unlock()
	plan, cfgVPN := planFor(w.VPN, h.holdUntilVPN)
	cfg := h.config(w, plan)
	h.want, h.folder = w, cfg.Folder
	if h.eng != nil {
		if plan == h.plan && !h.eng.RestartNeeded(cfg) {
			h.eng.Configure(cfg)
			// Starting without a VPN after the hold, or the hold coming back.
			h.eng.SetHold(plan.hold)
			return
		}
		h.logger.Info("restarting the engine", "vpn", plan.mode == modeVPN)
		h.stopLocked()
	}
	var vpn *engine.VPNNetwork
	if plan.mode == modeVPN {
		var err error
		if vpn, err = h.startVPNLocked(cfgVPN); err != nil {
			// No VPN, no engine: it never falls back to the computer's network.
			h.err, h.vpnFailed = err, true
			h.logger.Error("the VPN can't start, so the engine isn't running", "error", err)
			return
		}
		cfg.Network = vpn
	}
	eng, err := engine.Open(cfg)
	if err != nil {
		if vpn != nil {
			h.stopVPNLocked()
		}
		h.err, h.vpnFailed = err, false
		h.logger.Error("the engine can't start", "error", err)
		return
	}
	h.eng, h.err, h.vpnFailed, h.plan = eng, nil, false, plan
	if plan.mode == modeVPN {
		h.logger.Info("the engine is running behind the VPN", "folder", cfg.Folder)
	} else {
		attrs := []any{"port", eng.Port(), "folder", cfg.Folder, "held", plan.hold}
		if plan.reason == HeldNoVPNYet {
			attrs = append(attrs, "why", "no VPN set up yet (UMBRA_HOLD_UNTIL_VPN)")
		}
		h.logger.Info("the engine is running", attrs...)
	}
}

func (h *Host) stopLocked() {
	if h.eng == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), engineCloseTimeout)
	defer cancel()
	if err := h.eng.Close(ctx); err != nil {
		h.logger.Warn("the engine didn't close cleanly", "error", err)
	}
	h.eng = nil
	h.stopVPNLocked()
}

// Close stops the engine, saving what it knows (the server's shutdown).
func (h *Host) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.err = nil
	h.stopLocked()
}

// ErrNotRunning means the engine isn't running; its message says why.
var ErrNotRunning = errors.New("the torrent engine isn't running")

// Engine is the running engine, or ErrNotRunning (wrapped with why).
func (h *Host) Engine() (*engine.Engine, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.eng != nil {
		return h.eng, nil
	}
	if h.err != nil {
		return nil, errors.Join(ErrNotRunning, h.err)
	}
	return nil, ErrNotRunning
}

// Problem says why the engine can't run ("" while it runs, or before it
// was first asked to), and whether the peer port is the cause (another
// program has it: Settings → Connection is the fix).
func (h *Host) Problem() (problem string, port bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.eng != nil || h.err == nil {
		return "", false
	}
	var pe *engine.PortError
	return h.err.Error(), errors.As(h.err, &pe)
}

// Folder is the default download folder the engine was last given.
func (h *Host) Folder() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.folder
}
