package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Magnet links that fetch their details and then wait, for the Add
// dialog: it shows the file list as soon as the details arrive, and
// nothing is downloaded until the person has chosen files and pressed Add
// (Confirm), or pressed "Add now" without waiting (Confirm too, before the
// details are in).
//
// A waiting magnet is a torrent like any other, in the client and
// connected to peers, so that confirming it never drops it (a dropped
// torrent needs the client rebuilt, see stopRunning). But it isn't listed
// (List leaves it out, so neither the list nor apps see it), it takes no
// queue slot, it downloads no data, and it is forgotten if nobody
// confirms it within pendingFor, or when Umbra restarts.

// pendingFor is how long a waiting magnet waits before it is dropped.
const pendingFor = time.Hour

// ErrNotPending is for a hash no waiting magnet has.
var ErrNotPending = errors.New("no magnet link is waiting with that hash")

// ConfirmRequest is the person's choice for a waiting magnet: the same
// fields as AddRequest's.
type ConfirmRequest struct {
	Category   string
	Tags       []string
	SavePath   string
	Stopped    bool
	Priorities []Priority
}

// Pending gives a waiting magnet's status (its State is StateMetadata
// until the details arrive; Peers counts its connections) and, once the
// details are in, its files.
func (e *Engine) Pending(hash string) (Status, Layout, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, err := e.pendingLocked(hash)
	if err != nil {
		return Status{}, Layout{}, err
	}
	l := Layout{Folder: en.rec.SavePath}
	if en.info != nil {
		for _, f := range fileList(en.info) {
			l.Files = append(l.Files, FileEntry(f))
		}
	}
	st := e.statusLocked(en, time.Now())
	if en.t != nil {
		st.Peers = len(en.t.PeerConns())
	}
	return st, l, nil
}

// Confirm adds a waiting magnet for real, with the person's choices. It
// stays in the client; its files move if the folder chosen isn't the one
// it was waiting in (there are no data in them yet).
func (e *Engine) Confirm(hash string, req ConfirmRequest) error {
	e.mu.Lock()
	en, err := e.pendingLocked(hash)
	if err != nil {
		e.mu.Unlock()
		return err
	}
	if len(req.Priorities) > 0 {
		if err := e.checkPrioritiesLocked(en, req.Priorities); err != nil {
			e.mu.Unlock()
			return err
		}
	}
	target := req.SavePath
	if target == "" {
		target = e.settings().Folder
	}
	if !filepath.IsAbs(target) {
		e.mu.Unlock()
		return fmt.Errorf("%q isn't a full path", target)
	}
	folder, final := filepath.Clean(target), ""
	if inc := e.settings().IncompleteFolder; inc != "" && filepath.IsAbs(inc) && filepath.Clean(inc) != folder {
		folder, final = filepath.Clean(inc), folder
	}
	if err := os.MkdirAll(folder, 0o755); err != nil { //nolint:gosec // a download folder other apps may read, as in Add
		e.mu.Unlock()
		return fmt.Errorf("can't create the download folder %s: %w", folder, err)
	}
	r := &en.rec
	r.Pending = false
	r.Category, r.Tags, r.Stopped = req.Category, slices.Clone(req.Tags), req.Stopped
	r.Added, r.Position, r.FinalPath = time.Now().UTC(), e.lastPosition()+1, final
	r.Priorities = nil
	if slices.ContainsFunc(req.Priorities, func(p Priority) bool { return p != PriorityNormal }) {
		r.Priorities = slices.Clone(req.Priorities)
	}
	en.dirty = true
	e.applyPriorities(en)
	e.measure(en)
	e.logAdded(en, folder)
	move := folder != r.SavePath
	if !move {
		e.reconcile(time.Now())
	}
	err = e.saveDirtyLocked()
	e.mu.Unlock()
	if err != nil || !move {
		return err
	}
	return e.setFolder(hash, folder, false)
}

// checkPrioritiesLocked checks one priority per file, once the files are
// known.
func (e *Engine) checkPrioritiesLocked(en *entry, prios []Priority) error {
	if en.info == nil {
		return ErrNoDetails
	}
	if n := len(en.info.UpvertedFiles()); len(prios) != n {
		return fmt.Errorf("%d file priorities given for a torrent of %d files", len(prios), n)
	}
	if slices.ContainsFunc(prios, func(p Priority) bool { return !p.valid() }) {
		return errors.New("unknown file priority")
	}
	return nil
}

func (e *Engine) pendingLocked(hash string) (*entry, error) {
	ens, err := e.find([]string{hash})
	if err != nil || !ens[0].rec.Pending {
		return nil, ErrNotPending
	}
	return ens[0], nil
}

// isPending says whether a waiting magnet has this hash.
func (e *Engine) isPending(hash string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, err := e.pendingLocked(hash)
	return err == nil
}

// CancelPending drops a waiting magnet (the Add dialog closed). Its folder
// is left alone: nothing was downloaded, and a file already there by that
// name may be someone's.
func (e *Engine) CancelPending(hash string) error {
	if !e.isPending(hash) {
		return ErrNotPending
	}
	return e.Remove([]string{hash}, false)
}

// expirePendingLocked drops waiting magnets nobody confirmed in time.
func (e *Engine) expirePendingLocked(now time.Time) {
	for _, en := range e.ents {
		if en.rec.Pending && now.Sub(en.rec.Added) > pendingFor {
			e.logger.Info("a magnet link waited too long for its files to be chosen; dropped", "hash", en.rec.Hash)
			if err := e.dropLocked(en); err != nil {
				e.logger.Warn("couldn't forget a magnet link that waited too long", "hash", en.rec.Hash, "error", err)
			}
		}
	}
}
