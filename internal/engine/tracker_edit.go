package engine

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/anacrolix/torrent"
)

// Editing a torrent's trackers, and asking them again now, from the Trackers
// tab. Both work in place on a loaded torrent: anacrolix's ModifyTrackers
// stops the removed trackers and starts the new ones, and Reannounce asks
// them all (both since v1.64.0; Umbra carried them as patches until then).

// ErrBadTracker is for an address that isn't an http://, https:// or udp://
// tracker.
var ErrBadTracker = errors.New("not a tracker address")

// SetTrackers replaces a torrent's trackers with these tiers (trackers in a
// lower tier are asked first). Empty tiers and repeated addresses are
// dropped. A loaded torrent switches over in place: trackers it keeps carry
// on, removed ones are told "stopped", new ones are asked at once. UDP
// trackers given by name are looked up through the Network first, as when
// a torrent starts.
func (e *Engine) SetTrackers(hash string, tiers [][]string) error {
	tiers, err := cleanTiers(tiers)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find([]string{hash})
	if err != nil {
		return err
	}
	en := ens[0]
	en.rec.Trackers = tiers
	en.dirty = true
	en.trackerEdits++
	e.trk.keepOnly(en.rec.Hash, tiers)
	if t := en.loaded(); t != nil {
		known, names := splitTrackers(tiers)
		if len(names) == 0 {
			t.ModifyTrackers(known)
		} else {
			go e.applyTrackers(en, en.trackerEdits, t, en.gone, known, names)
		}
	}
	return e.saveDirtyLocked()
}

// AddTrackers adds trackers a torrent doesn't have yet, each in a tier of
// its own after the others (as qBittorrent does).
func (e *Engine) AddTrackers(hash string, urls []string) error {
	e.mu.Lock()
	ens, err := e.find([]string{hash})
	var tiers [][]string
	if err == nil {
		for _, tier := range ens[0].rec.Trackers {
			tiers = append(tiers, slices.Clone(tier))
		}
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	for _, u := range urls {
		tiers = append(tiers, []string{u})
	}
	return e.SetTrackers(hash, tiers)
}

// applyTrackers gives a loaded torrent its new trackers once the UDP
// trackers' names are looked up, unless the torrent was unloaded or its
// trackers edited again meanwhile.
func (e *Engine) applyTrackers(en *entry, edit int, t *torrent.Torrent, gone <-chan struct{}, known [][]string, names []string) {
	if tier := e.lookupTrackers(gone, names); len(tier) > 0 {
		known = append(known, tier)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if en.trackerEdits != edit || en.loaded() != t {
		return
	}
	t.ModifyTrackers(known)
}

// Reannounce asks every tracker of these torrents for peers now, whatever
// the interval they asked for. Torrents that aren't running are skipped:
// they announce when they start.
func (e *Engine) Reannounce(hashes []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	for _, en := range ens {
		if en.t != nil {
			en.t.Reannounce()
		}
	}
	return nil
}

// loaded is the torrent's handle in the client, running or parked.
func (en *entry) loaded() *torrent.Torrent {
	if en.t != nil {
		return en.t
	}
	return en.parked
}

// cleanTiers checks the addresses and drops empty tiers and repeats.
func cleanTiers(tiers [][]string) ([][]string, error) {
	seen := map[string]bool{}
	out := [][]string{}
	for _, tier := range tiers {
		var keep []string
		for _, raw := range tier {
			s := strings.TrimSpace(raw)
			if s == "" || seen[trackerKey(s)] {
				continue
			}
			u, err := url.Parse(s)
			if err != nil || u.Host == "" || !slices.Contains([]string{"http", "https", "udp"}, u.Scheme) {
				return nil, fmt.Errorf("%w: %q (use http://, https:// or udp://)", ErrBadTracker, s)
			}
			seen[trackerKey(s)] = true
			keep = append(keep, s)
		}
		if len(keep) > 0 {
			out = append(out, keep)
		}
	}
	return out, nil
}
