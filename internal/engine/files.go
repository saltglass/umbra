package engine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/types"
)

// Choosing files: each file of a torrent is skipped, normal or high
// priority. Size, progress and "finished" count only the files that aren't
// skipped, so a torrent with half its files skipped is finished when the
// other half is.
//
// A piece can span the end of a wanted file and the start of a skipped one;
// anacrolix then writes the part of the skipped file inside that piece, so
// a few MB of a skipped file can appear on disk. Accepted for v1 (Dan,
// 2026-10-28); qBittorrent hides these bytes in a ".parts" file.

// Priority is how much a file is wanted. The zero value is Normal, so a
// torrent whose priorities were never set wants everything.
type Priority int8

// The priorities.
const (
	PrioritySkip   Priority = -1
	PriorityNormal Priority = 0
	PriorityHigh   Priority = 1
)

func (p Priority) valid() bool { return p >= PrioritySkip && p <= PriorityHigh }

func (p Priority) anacrolix() types.PiecePriority {
	switch p {
	case PrioritySkip:
		return types.PiecePriorityNone
	case PriorityHigh:
		return types.PiecePriorityHigh
	}
	return types.PiecePriorityNormal
}

// priority is file i's priority (Normal for a record that has none).
func (r *record) priority(i int) Priority {
	if i < len(r.Priorities) {
		return r.Priorities[i]
	}
	return PriorityNormal
}

// ErrNoDetails means a magnet link's details haven't arrived, so its files
// aren't known yet.
var ErrNoDetails = errors.New("the torrent's details haven't arrived yet, so its files aren't known")

// SetFilePriorities sets the priority of the files at these indexes (in the
// torrent's file order). Other files keep theirs. A finished torrent given
// a file it hadn't downloaded becomes unfinished and joins the download
// queue again.
func (e *Engine) SetFilePriorities(hash string, files map[int]Priority) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find([]string{hash})
	if err != nil {
		return err
	}
	en := ens[0]
	if en.info == nil {
		return ErrNoDetails
	}
	n := len(en.info.UpvertedFiles())
	prios := make([]Priority, n)
	copy(prios, en.rec.Priorities)
	for i, p := range files {
		if i < 0 || i >= n {
			return fmt.Errorf("the torrent has no file number %d", i)
		}
		if !p.valid() {
			return fmt.Errorf("%d isn't a file priority", p)
		}
		prios[i] = p
	}
	if !slices.ContainsFunc(prios, func(p Priority) bool { return p != PriorityNormal }) {
		prios = nil
	}
	en.rec.Priorities = prios
	en.dirty = true
	e.applyPriorities(en)
	e.measure(en)
	e.reconcile(time.Now())
	return e.saveDirtyLocked()
}

// applyPriorities tells anacrolix which files to fetch, on the torrent's
// running or parked handle. Without priorities it fetches everything.
func (e *Engine) applyPriorities(en *entry) {
	t := en.t
	if t == nil {
		t = en.parked
	}
	if t == nil || t.Info() == nil {
		return
	}
	if en.rec.Pending {
		return // nothing is fetched until the files are chosen (pending.go)
	}
	if en.rec.Priorities == nil {
		t.DownloadAll()
		return
	}
	for i, f := range t.Files() {
		f.SetPriority(en.rec.priority(i).anacrolix())
	}
}

// measure works out how big the wanted files are and how much of them is
// verified, from the running torrent's pieces or, when it isn't loaded,
// from the piece database. Call it whenever have changes.
func (e *Engine) measure(en *entry) {
	if en.info == nil {
		en.wantSize, en.haveWant = 0, 0
		return
	}
	if en.rec.Priorities == nil {
		// Everything is wanted: no need to look at pieces again.
		en.wantSize, en.haveWant = en.info.TotalLength(), en.have
		return
	}
	complete := e.pieceCompleteFunc(en)
	en.wantSize, en.haveWant = 0, 0
	for i, f := range fileSpans(en.info) {
		if en.rec.priority(i) == PrioritySkip {
			continue
		}
		en.wantSize += f.length
		en.haveWant += f.completed(en.info, complete)
	}
}

// FileStatus is one file of a torrent, for the Files tab.
type FileStatus struct {
	// Index is its place in the torrent's file order.
	Index int
	// Path is relative to the torrent's folder, "/"-separated; a torrent of
	// several files has its own folder first.
	Path     string
	Size     int64
	Have     int64
	Priority Priority
}

// Files lists a torrent's files with their progress and priority.
func (e *Engine) Files(hash string) ([]FileStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ens, err := e.find([]string{hash})
	if err != nil {
		return nil, err
	}
	en := ens[0]
	if en.info == nil {
		return []FileStatus{}, nil
	}
	complete := e.pieceCompleteFunc(en)
	names := fileList(en.info)
	out := make([]FileStatus, 0, len(names))
	for i, f := range fileSpans(en.info) {
		out = append(out, FileStatus{
			Index: i, Path: names[i].Name, Size: f.length,
			Have: f.completed(en.info, complete), Priority: en.rec.priority(i),
		})
	}
	return out, nil
}

// pieceCompleteFunc reports whether a piece is verified: from the loaded
// torrent if there is one, else from the piece database.
func (e *Engine) pieceCompleteFunc(en *entry) func(int) bool {
	t := en.t
	if t == nil {
		t = en.parked
	}
	if t != nil && t.Info() != nil {
		return func(i int) bool { return t.PieceState(i).Complete }
	}
	ih := metainfo.NewHashFromHex(en.rec.Hash)
	return func(i int) bool {
		c, err := e.pc.Get(metainfo.PieceKey{InfoHash: ih, Index: i})
		return err == nil && c.Ok && c.Complete
	}
}

// span is where a file sits in the torrent's byte stream.
type span struct{ offset, length int64 }

func fileSpans(info *metainfo.Info) []span {
	files := info.UpvertedFiles()
	out := make([]span, len(files))
	var off int64
	for i, f := range files {
		out[i] = span{off, f.Length}
		off += f.Length
	}
	return out
}

// completed is how many of the file's bytes lie in verified pieces.
func (s span) completed(info *metainfo.Info, complete func(int) bool) int64 {
	if s.length == 0 {
		return 0
	}
	pl := info.PieceLength
	end := s.offset + s.length
	var n int64
	for p := int(s.offset / pl); int64(p)*pl < end; p++ {
		if !complete(p) {
			continue
		}
		lo, hi := max(int64(p)*pl, s.offset), min(int64(p+1)*pl, end)
		n += hi - lo
	}
	return n
}
