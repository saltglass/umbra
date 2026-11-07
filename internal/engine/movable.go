package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// Moving a torrent's files without taking it out of the client.
//
// A torrent dropped from anacrolix can't run again in the same client (it
// becomes tracker-blind, see stopRunning), so the client has to be rebuilt,
// which interrupts every other torrent. Moves would make that common: every
// "Move to…", and every download that finishes in the incomplete-downloads
// folder. So each torrent's storage is a movableStorage: a thin layer that
// sends reads and writes to the real file storage, and can be pointed at a
// new folder while the torrent stays loaded.
//
// relocate does the move:
//
//   - A finished torrent's files don't change, so files going to another
//     filesystem are copied while it keeps seeding from the old ones. Then
//     its storage is locked for a moment, files on the same filesystem are
//     renamed, the storage is repointed, and the old copies are deleted.
//   - An unfinished torrent is parked (no peers, no data) and its storage
//     locked for the whole move, since its files are still being written.
//
// Either way no other torrent is touched, and the torrent never leaves the
// client.

// movableClient is the storage.ClientImpl given to anacrolix for one
// torrent. anacrolix opens the torrent's storage once its details are
// known; the opened storage is kept on the entry for relocate.
type movableClient struct {
	e *Engine
	// folder is where storage opens; a move before the details arrive
	// changes it.
	folder atomic.Pointer[string]
	opened atomic.Pointer[movableStorage]
}

func (e *Engine) newMovable(folder string) *movableClient {
	c := &movableClient{e: e}
	c.setFolder(folder)
	return c
}

func (c *movableClient) setFolder(f string) { c.folder.Store(&f) }

func (c *movableClient) OpenTorrent(ctx context.Context, info *metainfo.Info, ih metainfo.Hash) (storage.TorrentImpl, error) {
	ms := &movableStorage{e: c.e, info: info, ih: ih, folder: *c.folder.Load()}
	if err := ms.open(ctx); err != nil {
		return storage.TorrentImpl{}, err
	}
	c.opened.Store(ms)
	return storage.TorrentImpl{
		PieceWithHash: ms.piece,
		Close:         ms.close,
	}, nil
}

// movableStorage is one torrent's files, in a folder that can change.
type movableStorage struct {
	e    *Engine
	info *metainfo.Info
	ih   metainfo.Hash

	// mu is held for reading by every read and write of the files, and for
	// writing while they are being moved.
	mu     sync.RWMutex
	folder string
	inner  storage.TorrentImpl
	closed bool
}

func (ms *movableStorage) open(ctx context.Context) error {
	inner, err := ms.e.storageFor(ms.folder).OpenTorrent(ctx, ms.info, ms.ih)
	if err != nil {
		return err
	}
	ms.inner = inner
	return nil
}

func (ms *movableStorage) close() error {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.closed {
		return nil
	}
	ms.closed = true
	if ms.inner.Close != nil {
		return ms.inner.Close()
	}
	return nil
}

// piece hands anacrolix a piece whose every call goes to the storage's
// current folder.
func (ms *movableStorage) piece(p metainfo.Piece, hash g.Option[[]byte]) storage.PieceImpl {
	return &movablePiece{ms: ms, p: p, hash: hash}
}

func (ms *movableStorage) innerPiece(p metainfo.Piece, hash g.Option[[]byte]) storage.PieceImpl {
	if ms.inner.PieceWithHash != nil {
		return ms.inner.PieceWithHash(p, hash)
	}
	return ms.inner.Piece(p)
}

type movablePiece struct {
	ms   *movableStorage
	p    metainfo.Piece
	hash g.Option[[]byte]
}

var errStorageClosed = errors.New("the torrent's storage is closed")

func (mp *movablePiece) with(f func(storage.PieceImpl) error) error {
	mp.ms.mu.RLock()
	defer mp.ms.mu.RUnlock()
	if mp.ms.closed {
		return errStorageClosed
	}
	return f(mp.ms.innerPiece(mp.p, mp.hash))
}

func (mp *movablePiece) ReadAt(b []byte, off int64) (n int, err error) {
	err = mp.with(func(p storage.PieceImpl) error {
		n, err = p.ReadAt(b, off)
		return err
	})
	return n, err
}

func (mp *movablePiece) WriteAt(b []byte, off int64) (n int, err error) {
	err = mp.with(func(p storage.PieceImpl) error {
		n, err = p.WriteAt(b, off)
		return err
	})
	return n, err
}

func (mp *movablePiece) MarkComplete() error {
	return mp.with(func(p storage.PieceImpl) error { return p.MarkComplete() })
}

func (mp *movablePiece) MarkNotComplete() error {
	return mp.with(func(p storage.PieceImpl) error { return p.MarkNotComplete() })
}

// Completion never waits for a move: anacrolix asks it with its own lock
// held, so waiting here would stall every torrent. While the files are
// being moved, the piece database answers.
func (mp *movablePiece) Completion() storage.Completion {
	if mp.ms.mu.TryRLock() {
		defer mp.ms.mu.RUnlock()
		if !mp.ms.closed {
			return mp.ms.innerPiece(mp.p, mp.hash).Completion()
		}
	}
	c, err := mp.ms.e.pc.Get(metainfo.PieceKey{InfoHash: mp.ms.ih, Index: mp.p.Index()})
	if err != nil {
		return storage.Completion{Err: err}
	}
	return c
}

// relocate moves the storage's files from its folder to `to` and points it
// there. live: the files aren't changing (a finished torrent), so copies
// to another filesystem are made before the storage is locked.
func (ms *movableStorage) relocate(to string, live bool) error {
	ms.mu.RLock()
	from := ms.folder
	ms.mu.RUnlock()
	plan, err := planMove(ms.info, from, to)
	if err != nil {
		return err
	}
	var copied []moveStep
	cleanup := func() {
		for _, s := range copied {
			_ = os.Remove(s.dst)
		}
	}
	if live {
		for _, s := range plan {
			if sameFilesystem(s.src, filepath.Dir(s.dst)) {
				continue
			}
			if err := copyFile(s.src, s.dst); err != nil {
				cleanup()
				return fmt.Errorf("couldn't copy %s: %w", filepath.Base(s.src), err)
			}
			copied = append(copied, s)
		}
	}

	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.closed {
		cleanup()
		return errStorageClosed
	}
	if ms.inner.Close != nil {
		_ = ms.inner.Close() // let go of open files before renaming them
	}
	var done []moveStep
	for _, s := range plan {
		if isCopied(copied, s) {
			continue
		}
		if err := renameOrCopy(s.src, s.dst); err != nil {
			// Put back what was moved and carry on from the old folder.
			undoMoves(done, to)
			cleanup()
			_ = ms.open(context.Background())
			return fmt.Errorf("couldn't move %s: %w", filepath.Base(s.src), err)
		}
		done = append(done, s)
	}
	ms.folder = to
	if err := ms.open(context.Background()); err != nil {
		return err
	}
	for _, s := range copied {
		_ = os.Remove(s.src)
	}
	removeEmptyDirs(plan, from)
	return nil
}

func isCopied(copied []moveStep, s moveStep) bool {
	for _, c := range copied {
		if c == s {
			return true
		}
	}
	return false
}

type moveStep struct{ src, dst string }

// planMove lists the files to move from one folder to another. A file that
// isn't there is skipped (the torrent may not have it yet); one that is
// already in the way stops the move before anything is touched.
func planMove(info *metainfo.Info, from, to string) ([]moveStep, error) {
	if err := os.MkdirAll(to, 0o755); err != nil { //nolint:gosec // see Add
		return nil, err
	}
	if info == nil {
		return nil, nil
	}
	var steps []moveStep
	for _, f := range fileList(info) {
		src, ok1 := inside(from, f.Name)
		dst, ok2 := inside(to, f.Name)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("%s would be outside the torrent's folder", f.Name)
		}
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if _, err := os.Lstat(dst); err == nil {
			return nil, fmt.Errorf("%s is already in %s, and Umbra won't overwrite it", f.Name, to)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil { //nolint:gosec // see Add
			return nil, err
		}
		steps = append(steps, moveStep{src, dst})
	}
	return steps, nil
}

// undoMoves puts the files of a move that failed part way back where they
// were, the way they went (a rename, or a copy back to the other
// filesystem), last first, and removes the folders that leaves empty in to.
// Then the torrent's files are all in its recorded folder again, and trying
// the move again doesn't find its own files in the way.
func undoMoves(done []moveStep, to string) {
	back := make([]moveStep, 0, len(done))
	for i := len(done) - 1; i >= 0; i-- {
		back = append(back, moveStep{src: done[i].dst, dst: done[i].src})
	}
	for _, s := range back {
		_ = renameOrCopy(s.src, s.dst)
	}
	removeEmptyDirs(back, to)
}

// removeEmptyDirs removes the folders a move left empty inside from.
func removeEmptyDirs(steps []moveStep, from string) {
	for _, s := range steps {
		for d := filepath.Dir(s.src); d != from && len(d) > len(from); d = filepath.Dir(d) {
			if os.Remove(d) != nil {
				break
			}
		}
	}
}
