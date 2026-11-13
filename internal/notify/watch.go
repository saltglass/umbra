package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
	"github.com/saltglass/umbra/internal/torrents"
)

// Source is what the Watcher looks at: the torrent list (nil while the
// engine isn't running) and the engine as a whole.
type Source interface {
	Torrents() []engine.Status
	Transfer() torrents.Transfer
}

// Watcher looks at the torrents, the VPN and the disk every few seconds and
// emails what Settings → Notifications asks for. Each thing is told once:
// a torrent's error when it starts (not again until it has cleared), the VPN
// once it has been down for a while and again when it's back, the disk
// when it drops below the warning level. What is already so when Umbra
// starts isn't told: a restart doesn't send a pile of emails.
type Watcher struct {
	settings *settings.Service
	source   Source
	mailer   *Mailer
	logger   *slog.Logger

	// Timing; tests shorten it.
	every    time.Duration   // how often to look
	vpnGrace time.Duration   // how long the VPN is down before an email
	retries  []time.Duration // the waits before trying a failed email again
	now      func() time.Time

	queue chan email

	// What was seen last time.
	started  bool
	torrents map[string]seen
	vpnDown  time.Time // since when the VPN has been down; zero while it isn't
	vpnTold  bool
	switched time.Time // the last automatic VPN switch seen (M9)
	stopped  time.Time // since when every torrent has been stopped by a problem
	stopTold bool
	diskTold bool
}

type seen struct {
	done    bool
	trouble bool
}

type email struct {
	subject, body string
}

// NewWatcher makes a Watcher. Nothing runs until Run.
func NewWatcher(s *settings.Service, src Source, m *Mailer, logger *slog.Logger) *Watcher {
	return &Watcher{
		settings: s, source: src, mailer: m, logger: logger,
		every: 5 * time.Second, vpnGrace: 5 * time.Minute,
		retries: []time.Duration{time.Minute, 5 * time.Minute},
		now:     time.Now, queue: make(chan email, 50),
		torrents: map[string]seen{},
	}
}

// Run looks and sends until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	go w.send(ctx)
	t := time.NewTicker(w.every)
	defer t.Stop()
	for {
		w.look()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// look compares what is so now with last time and queues the emails.
func (w *Watcher) look() {
	n := w.settings.Notifications()
	now := w.now()
	tr := w.source.Transfer()
	list := w.source.Torrents()
	first := !w.started
	w.started = true

	// The torrents: finished, and in trouble.
	var finished, trouble []engine.Status
	if list != nil {
		next := make(map[string]seen, len(list))
		for _, s := range list {
			cur := seen{
				done:    s.Size > 0 && s.Left == 0 && s.State != engine.StateChecking,
				trouble: s.State == engine.StateError || s.State == engine.StateMissingFiles,
			}
			was, known := w.torrents[s.Hash]
			if !first && known {
				// Finished by downloading: one whose files were simply found
				// on disk (added over them, or checked) downloaded nothing.
				if cur.done && !was.done && s.Downloaded > 0 {
					finished = append(finished, s)
				}
				if cur.trouble && !was.trouble {
					trouble = append(trouble, s)
				}
			}
			if !known && !first && cur.trouble {
				trouble = append(trouble, s) // added in trouble (its folder can't be written)
			}
			next[s.Hash] = cur
		}
		w.torrents = next
	}
	if n.OnFinished {
		w.finished(finished)
	}
	if n.OnError {
		w.trouble(trouble)
	}

	// The VPN: down for a while, and back. (Held is never emailed: the
	// person removed the VPN, or hasn't set one up yet.)
	down := tr.VPN == torrents.VPNDown || tr.VPN == torrents.VPNConnecting
	switch {
	case down && w.vpnDown.IsZero():
		w.vpnDown = now
	case down && !w.vpnTold && now.Sub(w.vpnDown) >= w.vpnGrace:
		w.vpnTold = true
		if n.OnVPN {
			w.queueEmail("Umbra: the VPN is down",
				fmt.Sprintf("The VPN has been down for %s, so every torrent is stopped. Umbra keeps trying to reconnect; nothing goes out without it.\n\nSettings → VPN shows what's happening.",
					minutes(now.Sub(w.vpnDown))))
		}
	case !down && !w.vpnDown.IsZero():
		if w.vpnTold && tr.VPN == torrents.VPNConnected && n.OnVPN {
			w.queueEmail("Umbra: the VPN is back",
				fmt.Sprintf("The VPN is connected again after %s, and torrents are running.", minutes(now.Sub(w.vpnDown))))
		}
		w.vpnDown, w.vpnTold = time.Time{}, false
	}

	// Switching moved to another saved VPN (M9). Told once each; one made
	// before Umbra started isn't.
	if sw := w.settings.VPN().LastSwitch; sw != nil && sw.At.After(w.switched) {
		w.switched = sw.At
		if !first && n.OnVPN {
			w.queueEmail("Umbra: switched VPN",
				fmt.Sprintf("%s was down for %s, so torrents now go through %s.\n\nSettings → VPN shows what's happening, and can switch back.",
					sw.FromName, minutes(time.Duration(sw.Minutes)*time.Minute), sw.ToName))
		}
	}

	// Every torrent stopped by a problem other than the VPN (another program
	// has the peer port, the data folder can't be written), for a minute.
	switch {
	case tr.Problem != "" && !down && w.stopped.IsZero():
		w.stopped = now
	case tr.Problem != "" && !down && !w.stopTold && now.Sub(w.stopped) >= time.Minute:
		w.stopTold = true
		if n.OnError {
			w.queueEmail("Umbra: every torrent is stopped", "Every torrent is stopped: "+tr.Problem+"\n\nThe Logs page has more.")
		}
	case tr.Problem == "" || down:
		w.stopped, w.stopTold = time.Time{}, false
	}

	// The disk. Told when it drops below the warning level; told again only
	// once it has been comfortably above it (a tenth more), so free space
	// going up and down around the level doesn't send email after email.
	if tr.LowSpace > 0 && tr.FreeSpace >= 0 {
		switch {
		case tr.FreeSpace < tr.LowSpace && !w.diskTold:
			w.diskTold = true
			if n.OnLowDisk && !first {
				w.queueEmail("Umbra: the disk is nearly full",
					fmt.Sprintf("Only %s is free on the download folder's disk, below the %s Settings → Downloads keeps free. New downloads wait until there's room.",
						size(tr.FreeSpace), size(tr.LowSpace)))
			}
		case tr.FreeSpace > tr.LowSpace+tr.LowSpace/10:
			w.diskTold = false
		}
	}
}

func (w *Watcher) finished(list []engine.Status) {
	switch len(list) {
	case 0:
	case 1:
		s := list[0]
		w.queueEmail("Umbra: "+s.Name+" finished", fmt.Sprintf("%s finished downloading.\n\n%s", s.Name, facts(s)))
	default:
		var b strings.Builder
		for _, s := range list {
			fmt.Fprintf(&b, "%s\n%s\n", s.Name, facts(s))
		}
		w.queueEmail(fmt.Sprintf("Umbra: %d downloads finished", len(list)), fmt.Sprintf("These finished downloading:\n\n%s", b.String()))
	}
}

func (w *Watcher) trouble(list []engine.Status) {
	what := func(s engine.Status) string {
		if s.Message == "" {
			return "It stopped with an error."
		}
		return capital(s.Message)
	}
	switch len(list) {
	case 0:
	case 1:
		s := list[0]
		w.queueEmail("Umbra: a problem with "+s.Name, fmt.Sprintf("%s\n\n%s\n%s", s.Name, what(s), facts(s)))
	default:
		var b strings.Builder
		for _, s := range list {
			fmt.Fprintf(&b, "%s\n%s\n%s\n", s.Name, what(s), facts(s))
		}
		w.queueEmail(fmt.Sprintf("Umbra: a problem with %d torrents", len(list)), b.String())
	}
}

// facts are a torrent's size, folder and category, a line each.
func facts(s engine.Status) string {
	out := fmt.Sprintf("Size: %s\nFolder: %s\n", size(s.Size), s.SavePath)
	if s.Category != "" {
		out += "Category: " + s.Category + "\n"
	}
	return out
}

// queueEmail hands an email to the sender, never waiting: if the mail
// server has been failing long enough to fill the queue, the email is
// dropped (and logged) rather than holding anything up.
func (w *Watcher) queueEmail(subject, body string) {
	select {
	case w.queue <- email{subject, body + "\n\n— Umbra\n"}:
	default:
		w.logger.Warn("too many emails waiting to be sent; this one is dropped", "subject", subject)
	}
}

// send sends queued emails one at a time, trying a failed one again after
// each of the retry waits. It reads the settings when it sends, so an email
// queued just before email was turned off isn't sent.
func (w *Watcher) send(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-w.queue:
			for attempt := 0; ; attempt++ {
				n := w.settings.Notifications()
				if !n.Ready() {
					break
				}
				err := w.mailer.Send(ctx, n, e.subject, e.body)
				if err == nil {
					w.logger.Info("email sent", "subject", e.subject)
					break
				}
				if attempt >= len(w.retries) {
					w.logger.Warn("couldn't send an email; giving up on it", "subject", e.subject, "error", err)
					break
				}
				w.logger.Warn("couldn't send an email; trying again later", "subject", e.subject, "error", err, "in", w.retries[attempt])
				select {
				case <-ctx.Done():
					return
				case <-time.After(w.retries[attempt]):
				}
			}
		}
	}
}

// size is bytes as the UI writes them (counting in 1024s).
func size(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	v, i := float64(b)/unit, 0
	for v >= unit && i < 4 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %cB", v, "KMGTP"[i])
}

// minutes is a duration as "6 minutes" or "1 hour 5 minutes".
func minutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	plural := func(n int, word string) string {
		if n == 1 {
			return "1 " + word
		}
		return fmt.Sprintf("%d %ss", n, word)
	}
	if m < 60 {
		return plural(max(m, 1), "minute")
	}
	if m%60 == 0 {
		return plural(m/60, "hour")
	}
	return plural(m/60, "hour") + " " + plural(m%60, "minute")
}

func capital(s string) string {
	if s == "" {
		return s
	}
	out := strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(out, ".") {
		out += "."
	}
	return out
}
