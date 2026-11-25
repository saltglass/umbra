package engine

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
)

// AddRequest is a torrent to add.
type AddRequest struct {
	// Magnet or Torrent (the .torrent file's bytes) says which torrent.
	Magnet  string
	Torrent []byte
	// Category is a label for grouping torrents; empty for none. The engine
	// only stores it: the category's folder is decided by the caller and
	// given as SavePath.
	Category string
	// Tags are extra labels.
	Tags []string
	// SavePath is the folder for its files; empty means the engine's folder.
	SavePath string
	// Stopped adds it without starting it.
	Stopped bool
	// Priorities are its files' priorities, in file order; .torrent files
	// only (a magnet's files aren't known yet). Empty wants everything.
	Priorities []Priority
	// Limits are its own limits (limits.go); nil for GlobalLimits.
	Limits *Limits
	// WaitForFiles (magnet links only) fetches the details and then waits,
	// unlisted and downloading nothing, for Confirm (see pending.go).
	WaitForFiles bool
	// Built is set for a torrent Umbra has just made from files in
	// SavePath (torrents/create.go): each file as it was when its pieces
	// were worked out. When every file is still the same (see FileStamp),
	// its pieces are recorded as good and it seeds at once, rather than
	// reading every file a second time; otherwise it's checked as usual.
	// Either way the torrent is marked as made from the person's own
	// files (record.OwnFiles).
	Built []FileStamp
}

// FileStamp is one file of a torrent being made, as it was when its pieces
// were worked out. Name is as the torrent names it (its own name first,
// "/"-separated). A file with the same size and modified time is taken as
// unchanged: reading it again is what this saves.
type FileStamp struct {
	Name    string
	Size    int64
	ModTime time.Time
}

// unchanged says every one of the torrent's files in folder is as stamps
// say it was, and that stamps are its files.
func unchanged(info *metainfo.Info, folder string, stamps []FileStamp) bool {
	files := fileList(info)
	if len(files) != len(stamps) {
		return false
	}
	byName := make(map[string]FileStamp, len(stamps))
	for _, s := range stamps {
		byName[s.Name] = s
	}
	for _, f := range files {
		s, ok := byName[f.Name]
		p, in := inside(folder, f.Name)
		if !ok || !in || s.Size != f.Size {
			return false
		}
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() != s.Size || !st.ModTime().Equal(s.ModTime) {
			return false
		}
	}
	return true
}

// ErrAlreadyAdded means the engine already has the torrent; Add returns its
// hash with it.
var ErrAlreadyAdded = errors.New("this torrent is already added")

// Add adds a torrent and returns its info hash in lower-case hex. A torrent
// the engine already has is left as it is, and ErrAlreadyAdded is returned
// with its hash.
func (e *Engine) Add(req AddRequest) (string, error) {
	r := record{Category: req.Category, Tags: slices.Clone(req.Tags), Added: time.Now().UTC(), Stopped: req.Stopped}
	// A torrent Umbra has just made seeds from the files it was made
	// from: the person's own, not a download (see record.OwnFiles).
	r.OwnFiles = len(req.Built) > 0 && len(req.Torrent) > 0
	if req.Limits != nil && *req.Limits != GlobalLimits() {
		l := *req.Limits
		r.Limits = &l
	}
	var mi *metainfo.MetaInfo
	var info *metainfo.Info
	switch {
	case len(req.Torrent) > 0:
		var err error
		if mi, err = metainfo.Load(bytes.NewReader(req.Torrent)); err != nil {
			return "", fmt.Errorf("that isn't a torrent file: %w", err)
		}
		i, err := mi.UnmarshalInfo()
		if err != nil {
			return "", fmt.Errorf("the torrent file is damaged: %w", err)
		}
		if !i.HasV1() {
			return "", errors.New("the engine can't use a BitTorrent v2-only torrent")
		}
		info = &i
		r.Hash = mi.HashInfoBytes().HexString()
		r.HaveInfo, r.Name, r.Size = true, i.BestName(), i.TotalLength()
		r.Private = i.Private != nil && *i.Private
		r.Trackers = mi.UpvertedAnnounceList()
		if len(req.Priorities) > 0 {
			if len(req.Priorities) != len(i.UpvertedFiles()) {
				return "", fmt.Errorf("%d file priorities given for a torrent of %d files", len(req.Priorities), len(i.UpvertedFiles()))
			}
			if slices.ContainsFunc(req.Priorities, func(p Priority) bool { return !p.valid() }) {
				return "", errors.New("unknown file priority")
			}
			if slices.ContainsFunc(req.Priorities, func(p Priority) bool { return p != PriorityNormal }) {
				r.Priorities = slices.Clone(req.Priorities)
			}
		}
	case req.Magnet != "":
		m, err := metainfo.ParseMagnetV2Uri(req.Magnet)
		if err != nil || !m.InfoHash.Ok {
			return "", errors.New("the magnet link has no BitTorrent info hash")
		}
		r.Hash, r.Name, r.Magnet = m.InfoHash.Value.HexString(), m.DisplayName, req.Magnet
		if len(m.Trackers) > 0 {
			r.Trackers = [][]string{m.Trackers}
		}
	default:
		return "", errors.New("nothing to add: no magnet link or torrent file")
	}
	if req.WaitForFiles {
		if req.Magnet == "" {
			return "", errors.New("only a magnet link can wait for its files to be chosen")
		}
		r.Pending = true
	} else if e.isPending(r.Hash) {
		// The Add dialog's Add (or "Add now") for a magnet that is waiting.
		return r.Hash, e.Confirm(r.Hash, ConfirmRequest{
			Category: req.Category, Tags: req.Tags, SavePath: req.SavePath, Stopped: req.Stopped, Priorities: req.Priorities,
		})
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.shut {
		return "", errClosed
	}
	if e.deleting[r.Hash] {
		// Its old files are still being deleted, from the same folder.
		return "", errors.New("the engine is still deleting this torrent's old files; try again in a moment")
	}
	if _, ok := e.ents[r.Hash]; ok {
		return r.Hash, ErrAlreadyAdded
	}
	r.SavePath = req.SavePath
	if r.SavePath == "" {
		r.SavePath = e.settings().Folder
	}
	if !filepath.IsAbs(r.SavePath) {
		return "", fmt.Errorf("%q isn't a full path", r.SavePath)
	}
	// A torrent just made from these very files has every piece good.
	if info != nil && len(req.Built) > 0 && unchanged(info, r.SavePath, req.Built) {
		ih := metainfo.NewHashFromHex(r.Hash)
		for i := range info.NumPieces() {
			if err := e.pc.Set(metainfo.PieceKey{InfoHash: ih, Index: i}, g.Some(true)); err != nil {
				return "", fmt.Errorf("can't record the torrent's pieces: %w", err)
			}
		}
	}
	// Files already there (another client's, or this torrent's from before it
	// was removed) are checked before anything downloads, where they are;
	// unless the piece records already say every piece is good (removing a
	// torrent forgets its pieces, so that's only so when they were kept on
	// purpose, as the load test does, or for a torrent just made).
	good := info != nil && e.allPiecesGood(r.Hash, info)
	onDisk := info != nil && hasFilesIn(info, r.SavePath) && !good
	// A torrent with nothing to download stays where its files are: only
	// downloads wait in the incomplete folder.
	if inc := e.settings().IncompleteFolder; !onDisk && !good && inc != "" && filepath.IsAbs(inc) && filepath.Clean(inc) != filepath.Clean(r.SavePath) {
		// Kept in the incomplete folder until it finishes (see finishMoves).
		r.FinalPath, r.SavePath = r.SavePath, filepath.Clean(inc)
	}
	if err := os.MkdirAll(r.SavePath, 0o755); err != nil { //nolint:gosec // a download folder other apps (Emby, a NAS user) may read
		return "", fmt.Errorf("can't create the download folder %s: %w", r.SavePath, err)
	}
	r.Position = e.lastPosition() + 1
	if mi != nil {
		if err := writeFileAtomic(e.torrentPath(r.Hash), req.Torrent); err != nil {
			return "", fmt.Errorf("can't keep a copy of the torrent: %w", err)
		}
	}
	en := &entry{rec: r, info: info}
	if info != nil {
		en.have = e.verifiedBytes(en)
		e.measure(en)
	}
	if err := e.st.save(en.rec); err != nil {
		return "", fmt.Errorf("can't save the torrent: %w", err)
	}
	if r.Private {
		e.priv.set(r.Hash, true)
	}
	e.ents[r.Hash] = en
	if !r.Pending {
		e.logAdded(en, r.SavePath)
	}
	if onDisk {
		en.verifying = true
		en.cancel = make(chan struct{})
		go e.verify(en, en.cancel)
	}
	e.poke()
	return r.Hash, nil
}

// allPiecesGood says the piece records know every piece of the torrent to
// be good.
func (e *Engine) allPiecesGood(hash string, info *metainfo.Info) bool {
	ih := metainfo.NewHashFromHex(hash)
	for i := range info.NumPieces() {
		c, err := e.pc.Get(metainfo.PieceKey{InfoHash: ih, Index: i})
		if err != nil || !c.Ok || !c.Complete {
			return false
		}
	}
	return true
}

// hasFilesIn says whether any of a torrent's files are in folder.
func hasFilesIn(info *metainfo.Info, folder string) bool {
	for _, f := range fileList(info) {
		if p, ok := inside(folder, f.Name); ok {
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				return true
			}
		}
	}
	return false
}

// logAdded notes a torrent being added into folder, for the Logs page.
func (e *Engine) logAdded(en *entry, folder string) {
	from := "a .torrent file"
	if !en.rec.HaveInfo {
		from = "a magnet link"
	}
	e.logger.Info("added from "+from, "torrent", en.rec.Name, "hash", en.rec.Hash, "folder", folder)
}

var errClosed = errors.New("the engine is shutting down")

// lastPosition is the biggest queue position in use (0 when the queue is empty).
func (e *Engine) lastPosition() int64 {
	var m int64
	for _, en := range e.ents {
		m = max(m, en.rec.Position)
	}
	return m
}

func (e *Engine) firstPosition() int64 {
	m := int64(1)
	for _, en := range e.ents {
		m = min(m, en.rec.Position)
	}
	return m
}

// writeFileAtomic writes a file so that it is either whole or not there.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:gosec // the engine's own paths: a torrent's hash, 40 hex digits (checked on restore)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// infoBytes is the info section of a torrent's saved .torrent file.
func (e *Engine) infoBytes(en *entry) ([]byte, error) {
	b, err := os.ReadFile(e.torrentPath(en.rec.Hash))
	if err != nil {
		return nil, err
	}
	mi, err := metainfo.Load(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return mi.InfoBytes, nil
}

// learnInfo saves the details a magnet link's torrent has just received, as a
// .torrent file, and forgets the magnet link.
func (e *Engine) learnInfo(en *entry, t *torrent.Torrent) error {
	info := t.Info()
	if info == nil {
		return errors.New("no details yet")
	}
	// The details come without trackers, and anacrolix's own list has the
	// addresses the engine looked up for UDP trackers' names, so the
	// torrent keeps the trackers it was added with, by name.
	mi := t.Metainfo()
	mi.AnnounceList, mi.Announce = en.rec.Trackers, ""
	if len(en.rec.Trackers) > 0 && len(en.rec.Trackers[0]) > 0 {
		mi.Announce = en.rec.Trackers[0][0]
	}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		return err
	}
	if err := writeFileAtomic(e.torrentPath(en.rec.Hash), buf.Bytes()); err != nil {
		return err
	}
	en.info = info
	en.rec.HaveInfo, en.rec.Magnet = true, ""
	en.rec.Name, en.rec.Size = info.BestName(), info.TotalLength()
	en.rec.Private = info.Private != nil && *info.Private
	en.have = haveOf(t, info, t.Stats().PiecesComplete)
	e.measure(en)
	e.logger.Info("its details arrived", "torrent", en.rec.Name, "files", len(info.UpvertedFiles()), "size", en.rec.Size)
	if en.rec.Private {
		e.priv.set(en.rec.Hash, true)
	}
	return e.st.save(en.rec)
}

// ErrNotFound means the engine has no torrent with that hash.
var ErrNotFound = errors.New("no such torrent")

// find returns the torrents with these hashes. All must exist, so a
// mistyped hash changes nothing.
func (e *Engine) find(hashes []string) ([]*entry, error) {
	out := make([]*entry, 0, len(hashes))
	for _, h := range hashes {
		en, ok := e.ents[strings.ToLower(h)]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, h)
		}
		out = append(out, en)
	}
	return out, nil
}

// List gives every torrent, in queue order.
func (e *Engine) List() []Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	out := make([]Status, 0, len(e.ents))
	for _, en := range e.ents {
		if en.rec.Pending {
			continue // not added yet (pending.go)
		}
		out = append(out, e.statusLocked(en, now))
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := e.ents[out[i].Hash].rec, e.ents[out[j].Hash].rec
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.Hash < b.Hash
	})
	return out
}

// Stop pauses torrents; Start resumes them. Starting also forgets an error,
// so a torrent that couldn't write its files tries again.
func (e *Engine) Stop(hashes []string) error {
	return e.setStopped(hashes, true)
}

// Start resumes torrents (see Stop).
func (e *Engine) Start(hashes []string) error {
	return e.setStopped(hashes, false)
}

func (e *Engine) setStopped(hashes []string, stopped bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	for _, en := range ens {
		en.rec.Stopped = stopped
		if !stopped {
			en.problem = ""
			startedPastGoal(en)
		}
		en.dirty = true
	}
	e.reconcile(time.Now())
	return e.saveDirtyLocked()
}

// ForceStart makes torrents run whatever the queue limits say (on), or
// puts them back under the limits (off). It also resumes paused ones.
func (e *Engine) ForceStart(hashes []string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	for _, en := range ens {
		en.rec.Force = on
		if on {
			en.rec.Stopped, en.problem = false, ""
			startedPastGoal(en)
		}
		en.dirty = true
	}
	e.reconcile(time.Now())
	return e.saveDirtyLocked()
}

// Top moves torrents to the front of the queue, keeping their order among
// themselves.
func (e *Engine) Top(hashes []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	first := e.firstPosition()
	for i, en := range ens {
		en.rec.Position = first - int64(len(ens)) + int64(i)
		en.dirty = true
	}
	e.reconcile(time.Now())
	return e.saveDirtyLocked()
}

// Bottom moves torrents to the back of the queue, keeping their order
// among themselves.
func (e *Engine) Bottom(hashes []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	last := e.lastPosition()
	for i, en := range ens {
		en.rec.Position = last + 1 + int64(i)
		en.dirty = true
	}
	e.reconcile(time.Now())
	return e.saveDirtyLocked()
}

// Up moves each torrent one place earlier in its queue, past the torrent
// just ahead of it. Unfinished and finished torrents queue separately (for
// downloading and for seeding), so a torrent only passes one of its own
// kind. Torrents moved together keep their order among themselves.
func (e *Engine) Up(hashes []string) error { return e.nudgeQueue(hashes, true) }

// Down moves each torrent one place later in its queue; see Up.
func (e *Engine) Down(hashes []string) error { return e.nudgeQueue(hashes, false) }

func (e *Engine) nudgeQueue(hashes []string, up bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	moving := map[*entry]bool{}
	for _, en := range ens {
		moving[en] = true
	}
	for _, done := range []bool{false, true} {
		// The queue in the direction of travel: each moving torrent swaps
		// places with the one before it there, unless that one moves too.
		var q []*entry
		for _, en := range e.ents {
			if en.done() == done {
				q = append(q, en)
			}
		}
		slices.SortFunc(q, func(a, b *entry) int {
			if up {
				return cmp.Compare(a.rec.Position, b.rec.Position)
			}
			return cmp.Compare(b.rec.Position, a.rec.Position)
		})
		for i := 1; i < len(q); i++ {
			if moving[q[i]] && !moving[q[i-1]] {
				q[i].rec.Position, q[i-1].rec.Position = q[i-1].rec.Position, q[i].rec.Position
				q[i].dirty, q[i-1].dirty = true, true
				q[i-1], q[i] = q[i], q[i-1]
			}
		}
	}
	e.reconcile(time.Now())
	return e.saveDirtyLocked()
}

// SetCategory changes torrents' category ("" for none). Their files stay
// where they are (Dan, 2026-10-28): moving is SetFolder.
func (e *Engine) SetCategory(hashes []string, category string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	for _, en := range ens {
		en.rec.Category = category
		en.dirty = true
	}
	return e.saveDirtyLocked()
}

// SetTags adds and removes tags on torrents. A tag in both lists is added.
func (e *Engine) SetTags(hashes []string, add, remove []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	for _, en := range ens {
		tags := slices.DeleteFunc(slices.Clone(en.rec.Tags), func(t string) bool { return slices.Contains(remove, t) })
		for _, t := range add {
			if !slices.Contains(tags, t) {
				tags = append(tags, t)
			}
		}
		slices.Sort(tags)
		en.rec.Tags = tags
		en.dirty = true
	}
	return e.saveDirtyLocked()
}

// Remove drops torrents from the engine, and deletes their files too when
// deleteFiles is set. Files are only ever deleted inside the torrent's own
// folder, and only the ones the torrent lists.
//
// Deleting big files on a network share, and forgetting every piece, can take
// seconds, so that happens after the lock is let go: the torrents are no longer
// listed by then, and adding one of them again waits until it is done.
func (e *Engine) Remove(hashes []string, deleteFiles bool) error {
	var toDelete []*entry
	defer func() {
		for _, en := range toDelete {
			e.deleteFiles(en)
			e.mu.Lock()
			delete(e.deleting, en.rec.Hash)
			e.mu.Unlock()
			e.deletions.Done()
		}
	}()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.shut {
		return errClosed
	}
	ens, err := e.find(hashes)
	if err != nil {
		return err
	}
	for _, en := range ens {
		if en.busy != "" {
			return fmt.Errorf("the engine is busy with %s; try again in a moment", en.rec.Name)
		}
	}
	for _, en := range ens {
		if err := e.dropLocked(en); err != nil {
			return err
		}
		if !en.rec.Pending {
			e.logger.Info("removed", "torrent", en.rec.Name, "hash", en.rec.Hash, "deleteFiles", deleteFiles)
		}
		if deleteFiles {
			e.deleting[en.rec.Hash] = true
			e.deletions.Add(1)
			toDelete = append(toDelete, en)
		}
	}
	return nil
}

// dropLocked takes a torrent out of the engine and its records (its files
// stay).
func (e *Engine) dropLocked(en *entry) error {
	e.stopRunning(en)
	if en.cancel != nil {
		close(en.cancel) // a check in progress stops
		en.cancel = nil
	}
	// Not listed any more from this moment, whatever happens next.
	delete(e.ents, en.rec.Hash)
	if err := e.st.remove(en.rec.Hash); err != nil {
		return err
	}
	e.priv.set(en.rec.Hash, false)
	e.trk.forget(en.rec.Hash)
	_ = os.Remove(e.torrentPath(en.rec.Hash))
	// Forget its pieces, so the same torrent added again has its files
	// checked: they may have changed since, or it may be given another
	// folder, and it must never be called complete without looking.
	e.forgetPieces(en)
	return nil
}

// deleteFiles deletes the files a torrent lists from its folder, then the
// folders that are left empty (up to, never including, the folder itself).
func (e *Engine) deleteFiles(en *entry) {
	if e.beforeDelete != nil {
		e.beforeDelete(en.rec.Hash)
	}
	if en.info == nil || !filepath.IsAbs(en.rec.SavePath) || filepath.Dir(en.rec.SavePath) == en.rec.SavePath {
		return
	}
	var dirs []string
	for _, f := range fileList(en.info) {
		p, ok := inside(en.rec.SavePath, f.Name)
		if !ok {
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			e.logger.Warn("couldn't delete a file of a removed torrent", "file", p, "error", err)
		}
		for d := filepath.Dir(p); d != en.rec.SavePath && strings.HasPrefix(d, en.rec.SavePath); d = filepath.Dir(d) {
			dirs = append(dirs, d)
		}
	}
	// Deepest first; a folder with anything else in it stays.
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		_ = os.Remove(d)
	}
}

// TrackerMessages are what the torrent's trackers last said that was a
// failure, such as "Unregistered torrent".
func (e *Engine) TrackerMessages(hash string) ([]string, error) {
	e.mu.Lock()
	_, err := e.find([]string{hash})
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return e.trk.messages(strings.ToLower(hash)), nil
}

// Source is what another client needs to be given this torrent: its .torrent
// file, or the magnet link while the details aren't known yet.
type Source struct {
	Torrent []byte
	Magnet  string
}

// Source gives the torrent back.
func (e *Engine) Source(hash string) (Source, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find([]string{hash})
	if err != nil {
		return Source{}, err
	}
	en := ens[0]
	if en.rec.HaveInfo {
		b, err := os.ReadFile(e.torrentPath(en.rec.Hash))
		if err != nil {
			return Source{}, fmt.Errorf("the engine's copy of the .torrent file can't be read: %w", err)
		}
		return Source{Torrent: b}, nil
	}
	if en.rec.Magnet == "" {
		return Source{}, errors.New("the engine has neither the .torrent file nor the magnet link")
	}
	return Source{Magnet: en.rec.Magnet}, nil
}

// Magnet gives the torrent's magnet link: its info hash, name, size (xl,
// as qBittorrent's links have it) and trackers. While a magnet link is
// still fetching the details, that's the link it was added with.
func (e *Engine) Magnet(hash string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find([]string{hash})
	if err != nil {
		return "", err
	}
	r := ens[0].rec
	if !r.HaveInfo && r.Magnet != "" {
		return r.Magnet, nil
	}
	m := metainfo.Magnet{InfoHash: metainfo.NewHashFromHex(r.Hash), DisplayName: r.Name}
	if r.Size > 0 {
		m.Params = url.Values{"xl": {strconv.FormatInt(r.Size, 10)}}
	}
	for _, tier := range r.Trackers {
		m.Trackers = append(m.Trackers, tier...)
	}
	return m.String(), nil
}

// Layout says where a torrent's files are.
type Layout struct {
	// Files are named relative to Folder: a torrent of several files has its
	// own folder first. Empty until the torrent's details are known.
	Files []FileEntry
	// Folder is the folder the torrent is saved in.
	Folder string
}

// FileEntry is one file of a torrent.
type FileEntry struct {
	Name string
	Size int64
}

// Layout gives the torrent's files and folder.
func (e *Engine) Layout(hash string) (Layout, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find([]string{hash})
	if err != nil {
		return Layout{}, err
	}
	l := Layout{Folder: ens[0].rec.SavePath}
	if ens[0].info != nil {
		for _, f := range fileList(ens[0].info) {
			l.Files = append(l.Files, FileEntry(f))
		}
	}
	return l, nil
}
