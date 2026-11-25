package engine

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"go.etcd.io/bbolt"
	bberrors "go.etcd.io/bbolt/errors"
)

// The engine's part of a backup (System → Backup): its torrent records,
// which of each torrent's pieces are good, and the .torrent files. They are
// written as plain files (the records and pieces as JSON) rather than as
// copies of the databases, so a backup is taken safely while torrents run,
// and doesn't depend on how the databases store them.
//
// The pieces are kept so a restored Umbra doesn't read every file again
// (hours, for a big library); pieces not known to be good are checked
// when it starts, as after any restart.

// Names of the engine's files inside a backup.
const (
	BackupRecords  = "engine/records.json"
	BackupPieces   = "engine/pieces.json"
	backupTorrents = "engine/torrents/"
)

// Backup hands each of the engine's files for a backup to add, by its name
// inside the backup: the .torrent files one at a time, then the records,
// then the pieces.
//
// The records are noted under the engine's lock, but the .torrent files are
// read after it's let go (a big library has thousands), so a torrent can be
// removed in between. Its .torrent file is then gone, and so is it from the
// backup: the records and pieces are written last, without any torrent whose
// .torrent file couldn't be put in, so a restore never brings back a
// torrent with its details but no .torrent file.
func (e *Engine) Backup(add func(name string, data []byte) error) error {
	e.mu.Lock()
	if e.shut {
		e.mu.Unlock()
		return errClosed
	}
	var recs []record
	pieces := map[string]string{}
	var hashes []string
	for _, en := range e.ents {
		if en.rec.Pending {
			continue // waiting in an Add dialog; never kept across a restart
		}
		recs = append(recs, e.recordNow(en))
		if en.rec.HaveInfo {
			hashes = append(hashes, en.rec.Hash)
		}
		if en.info != nil {
			complete := e.pieceCompleteFunc(en)
			bits := make([]byte, (en.info.NumPieces()+7)/8)
			for i := range en.info.NumPieces() {
				if complete(i) {
					bits[i/8] |= 0x80 >> (i % 8)
				}
			}
			pieces[en.rec.Hash] = base64.StdEncoding.EncodeToString(bits)
		}
	}
	e.mu.Unlock()

	gone := map[string]bool{}
	for _, h := range hashes {
		t, err := os.ReadFile(e.torrentPath(h))
		if errors.Is(err, os.ErrNotExist) {
			gone[h] = true // removed meanwhile
			continue
		}
		if err != nil {
			return err
		}
		if err := add(backupTorrents+h+".torrent", t); err != nil {
			return err
		}
	}
	recs = slices.DeleteFunc(recs, func(r record) bool { return gone[r.Hash] })
	for h := range gone {
		delete(pieces, h)
	}

	b, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	if err := add(BackupRecords, b); err != nil {
		return err
	}
	if b, err = json.Marshal(pieces); err != nil {
		return err
	}
	return add(BackupPieces, b)
}

// ErrInUse means an Umbra has the data folder's torrent records open: it
// is still running.
var ErrInUse = errors.New("a running Umbra is using this data folder: stop it first")

// CheckNotInUse fails with ErrInUse while a running engine has dataDir's
// torrent records open. A running engine holds a lock on its records file
// (engine/state.db) for as long as it is open, so this asks for that lock
// briefly, reading only. A folder whose engine has never run passes.
func CheckNotInUse(dataDir string) error {
	path := filepath.Join(dataDir, "engine", "state.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: 500 * time.Millisecond, ReadOnly: true})
	if errors.Is(err, bberrors.ErrTimeout) {
		return ErrInUse
	}
	if err != nil {
		return fmt.Errorf("can't open Umbra's records: %w", err)
	}
	return db.Close()
}

// Restore puts the engine's files from a backup into a data folder whose
// engine has never run (it refuses one that has).
type Restore struct {
	dir      string
	records  []byte
	pieces   []byte
	torrents map[string][]byte
}

// NewRestore starts restoring into dataDir.
func NewRestore(dataDir string) (*Restore, error) {
	dir := filepath.Join(dataDir, "engine")
	if _, err := os.Stat(filepath.Join(dir, "state.db")); err == nil {
		return nil, fmt.Errorf("%s already has Umbra's torrent records: restore into an empty data folder", dataDir)
	}
	return &Restore{dir: dir, torrents: map[string][]byte{}}, nil
}

// Add takes one of the engine's files from the backup; it reports whether
// the name was one of the engine's.
func (r *Restore) Add(name string, data []byte) bool {
	switch {
	case name == BackupRecords:
		r.records = data
	case name == BackupPieces:
		r.pieces = data
	case strings.HasPrefix(name, backupTorrents):
		hash := strings.TrimSuffix(path.Base(name), ".torrent")
		if len(hash) != 40 || strings.Trim(hash, "0123456789abcdef") != "" {
			return true // not one Umbra wrote; skipped
		}
		r.torrents[hash] = data
	default:
		return false
	}
	return true
}

// Finish writes the engine's databases and files, and says how many torrents
// were restored.
func (r *Restore) Finish() (int, error) {
	if r.records == nil {
		return 0, errors.New("the backup has no torrent records: it isn't one of Umbra's backups, or it's cut short")
	}
	var recs []record
	if err := json.Unmarshal(r.records, &recs); err != nil {
		return 0, fmt.Errorf("the backup's torrent records are damaged: %w", err)
	}
	pieces := map[string]string{}
	if r.pieces != nil {
		if err := json.Unmarshal(r.pieces, &pieces); err != nil {
			return 0, fmt.Errorf("the backup's piece records are damaged: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Join(r.dir, torrentsDir), 0o750); err != nil {
		return 0, err
	}
	for hash, data := range r.torrents {
		if err := writeFileAtomic(filepath.Join(r.dir, torrentsDir, hash+".torrent"), data); err != nil {
			return 0, err
		}
	}
	st, err := openStore(r.dir)
	if err != nil {
		return 0, err
	}
	if err := st.save(recs...); err != nil {
		_ = st.close()
		return 0, err
	}
	if err := st.close(); err != nil {
		return 0, err
	}
	pc, err := storage.NewBoltPieceCompletion(r.dir)
	if err != nil {
		return 0, err
	}
	defer func() { _ = pc.Close() }()
	for hash, enc := range pieces {
		bits, err := base64.StdEncoding.DecodeString(enc)
		if err != nil || len(hash) != 40 {
			continue // that torrent's pieces are checked when Umbra starts
		}
		ih := metainfo.NewHashFromHex(hash)
		for i := range len(bits) * 8 {
			if bits[i/8]&(0x80>>(i%8)) != 0 {
				if err := pc.Set(metainfo.PieceKey{InfoHash: ih, Index: i}, g.Some(true)); err != nil {
					return 0, err
				}
			}
		}
	}
	return len(recs), nil
}
