package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"go.etcd.io/bbolt"
	bberrors "go.etcd.io/bbolt/errors"
)

// record is everything the engine remembers about one torrent between runs.
// It is kept in engine/state.db in the data folder (not in Umbra's
// database), so, like an external client's torrent list, it isn't part of
// Umbra's backups.
type record struct {
	// Hash is the torrent's v1 info hash in lower-case hex.
	Hash     string `json:"hash"`
	Category string `json:"category"`
	// Tags are the extra labels Umbra gave it (the indexer's name,
	// "requested").
	Tags []string `json:"tags,omitempty"`
	Name string   `json:"name"`
	// SavePath is the folder its files are in (or go in).
	SavePath string `json:"savePath"`
	// FinalPath is where it moves when it finishes, while it waits in the
	// incomplete folder (SavePath); empty otherwise.
	FinalPath string `json:"finalPath,omitempty"`
	// Magnet is kept until the torrent's details are known and its .torrent
	// file is saved.
	Magnet string `json:"magnet,omitempty"`
	// Trackers are the tracker addresses to use, in tiers.
	Trackers [][]string `json:"trackers,omitempty"`
	// Pending is a magnet link waiting for its files to be chosen, not
	// added yet (pending.go).
	Pending bool `json:"pending,omitempty"`
	// HaveInfo says the .torrent file is saved (torrents/<hash>.torrent).
	HaveInfo bool `json:"haveInfo,omitempty"`
	Private  bool `json:"private,omitempty"`
	// Size is the torrent's size in bytes, known once it has its details.
	Size int64 `json:"size,omitempty"`

	Added     time.Time  `json:"added"`
	Completed *time.Time `json:"completed,omitempty"`
	// Position is its place in the queue: lower goes first. "Move to top"
	// gives a torrent a lower one than any other.
	Position int64 `json:"position"`
	// Stopped means someone paused it. Only they (or a move) resume it.
	Stopped bool `json:"stopped,omitempty"`
	// Force runs it whatever the queue limits say (force start).
	Force bool `json:"force,omitempty"`
	// Priorities are its files' priorities, in file order; nil means every
	// file is wanted at normal priority.
	Priorities []Priority `json:"priorities,omitempty"`

	// Uploaded and Downloaded are the payload bytes moved in earlier runs;
	// SeedSeconds how long it has been uploading, also from earlier runs.
	Uploaded    int64 `json:"uploaded,omitempty"`
	Downloaded  int64 `json:"downloaded,omitempty"`
	SeedSeconds int64 `json:"seedSeconds,omitempty"`

	// Limits are its own share and speed limits; nil for GlobalLimits
	// (limits.go).
	Limits *Limits `json:"limits,omitempty"`
	// AtGoal is the seed goal it was stopped at (GoalRatio, ...), until it's
	// started again. PastGoal: someone started it again after that, so it
	// seeds on and its goals aren't acted on until they change (goals.go).
	AtGoal   Goal `json:"atGoal,omitempty"`
	PastGoal bool `json:"pastGoal,omitempty"`
	// OwnFiles says Umbra made this torrent itself (Create, with seeding
	// on) from files that were already there, and seeds it from where
	// they are: its files are the person's own originals, not a
	// download. Records from before 2026-11-14, and every torrent added
	// the ordinary way, don't have it (false). It stays through a move
	// and a backup and restore, like the rest of the record.
	OwnFiles bool `json:"ownFiles,omitempty"`
}

// store is the state database.
type store struct {
	db *bbolt.DB
}

var torrentsBucket = []byte("torrents")

func openStore(dir string) (*store, error) {
	db, err := bbolt.Open(filepath.Join(dir, "state.db"), 0o600, &bbolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		if errors.Is(err, bberrors.ErrTimeout) {
			return nil, errors.New("the engine's records (engine/state.db) are in use by another Umbra")
		}
		return nil, fmt.Errorf("can't open Umbra's records: %w", err)
	}
	if err := db.Update(func(tx *bbolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(torrentsBucket)
		return err
	}); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

func (s *store) all() ([]record, error) {
	var out []record
	err := s.db.View(func(tx *bbolt.Tx) error {
		return tx.Bucket(torrentsBucket).ForEach(func(k, v []byte) error {
			var r record
			if err := json.Unmarshal(v, &r); err != nil {
				return fmt.Errorf("a stored torrent record (%s) is damaged: %w", k, err)
			}
			out = append(out, r)
			return nil
		})
	})
	return out, err
}

// save writes these records in one transaction.
func (s *store) save(rs ...record) error {
	if len(rs) == 0 {
		return nil
	}
	return s.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket(torrentsBucket)
		for _, r := range rs {
			v, err := json.Marshal(r)
			if err != nil {
				return err
			}
			if err := b.Put([]byte(r.Hash), v); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *store) remove(hash string) error {
	return s.db.Update(func(tx *bbolt.Tx) error { return tx.Bucket(torrentsBucket).Delete([]byte(hash)) })
}

func (s *store) close() error { return s.db.Close() }
