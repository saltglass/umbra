// Package backup makes and restores a backup of an Umbra (System → Backup,
// `umbra restore`, and `umbra restore --replace` for the Mac app): one
// .tar.gz file holding the settings database (with
// the accounts, sessions and settings), the engine's torrent records and
// which pieces are good, and the .torrent files. The downloaded files
// themselves aren't in it.
//
// Credentials in the settings database stay encrypted with the secret
// key, which isn't in the backup: restoring needs the same key
// (UMBRA_SECRET_KEY, or the data folder's secret.key file).
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/config"
	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/store"
)

// format is the backup's layout version; Restore refuses others.
const format = 1

// Names inside the backup.
const (
	manifestName = "manifest.json"
	databaseName = config.DBFileName
)

// manifest says what the backup is.
type manifest struct {
	Format  int       `json:"format"`
	Created time.Time `json:"created"`
	// Version is the Umbra that made it.
	Version string `json:"version"`
	// Torrents is how many it holds, for people reading the file.
	Torrents int `json:"torrents"`
}

// FileName is the name a backup made at t is offered under.
func FileName(t time.Time) string {
	return "umbra-backup-" + t.Format("2006-01-02-150405") + ".tar.gz"
}

// Write writes a backup to w. The database is copied with SQLite's own
// copy (safe while it's in use) into a file in tmpDir first; the engine's
// files go into the backup one at a time, as the engine hands them over,
// so a big library's .torrent files are never all in memory at once. A
// caller sending the backup over the network writes it to a file first,
// so a failure part way doesn't look like a finished download.
func Write(ctx context.Context, w io.Writer, db *store.Store, eng *engine.Engine, tmpDir, version string, now time.Time) error {
	if err := os.MkdirAll(tmpDir, 0o750); err != nil {
		return err
	}
	dbCopy := filepath.Join(tmpDir, fmt.Sprintf("backup-%d.db", now.UnixNano()))
	defer func() { _ = os.Remove(dbCopy) }()
	if err := db.CopyTo(ctx, dbCopy); err != nil {
		return fmt.Errorf("the settings database couldn't be copied: %w", err)
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	put := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := putFile(tw, databaseName, dbCopy, now); err != nil {
		return err
	}
	if err := eng.Backup(func(name string, data []byte) error {
		// The manifest, which counts the records, goes just before them
		// (after the .torrent files: see engine.Backup).
		if name == engine.BackupRecords {
			var recs []json.RawMessage
			_ = json.Unmarshal(data, &recs)
			m, _ := json.MarshalIndent(manifest{Format: format, Created: now.UTC(), Version: version, Torrents: len(recs)}, "", "  ")
			if err := put(manifestName, m); err != nil {
				return err
			}
		}
		return put(name, data)
	}); err != nil {
		return fmt.Errorf("the torrent records couldn't be read: %w", err)
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// putFile adds a file on disk to the archive without reading it all into
// memory (the database can be large).
func putFile(tw *tar.Writer, name, path string, now time.Time) error {
	f, err := os.Open(path) //nolint:gosec // the copy Write just made
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// Restored is what Restore put back.
type Restored struct {
	Created  time.Time
	Version  string
	Torrents int
}

// Restore puts a backup into dataDir, which must hold no Umbra yet (no
// settings database, no torrent records). On any problem nothing is left
// behind in it. version is this Umbra's own: a backup made by a newer one
// is refused (see checkVersions).
func Restore(dataDir string, r io.Reader, version string) (Restored, error) {
	dbPath := filepath.Join(dataDir, databaseName)
	if _, err := os.Stat(dbPath); err == nil {
		return Restored{}, fmt.Errorf("%s already has an Umbra in it (%s): restore into an empty data folder", dataDir, databaseName)
	}
	eng, err := engine.NewRestore(dataDir)
	if err != nil {
		return Restored{}, err
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return Restored{}, err
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return Restored{}, errors.New("this isn't one of Umbra's backups (not a .tar.gz file)")
	}
	tmpDB := dbPath + ".restoring"
	defer func() {
		for _, p := range []string{tmpDB, tmpDB + "-wal", tmpDB + "-shm"} {
			_ = os.Remove(p)
		}
	}()
	var m *manifest
	haveDB := false
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Restored{}, fmt.Errorf("the backup is damaged or cut short: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		switch h.Name {
		case manifestName:
			m = &manifest{}
			if err := json.NewDecoder(tr).Decode(m); err != nil {
				return Restored{}, fmt.Errorf("the backup's manifest is damaged: %w", err)
			}
			if m.Format != format {
				return Restored{}, fmt.Errorf("this backup is in format %d, and this Umbra reads format %d: use a newer Umbra", m.Format, format)
			}
		case databaseName:
			if err := writeFrom(tmpDB, tr); err != nil {
				return Restored{}, err
			}
			haveDB = true
		default:
			data, err := io.ReadAll(tr)
			if err != nil {
				return Restored{}, fmt.Errorf("the backup is damaged or cut short: %w", err)
			}
			eng.Add(h.Name, data)
		}
	}
	if m == nil || !haveDB {
		return Restored{}, errors.New("this isn't one of Umbra's backups, or it's cut short (no manifest or settings database)")
	}
	if err := checkVersions(tmpDB, m.Version, version); err != nil {
		return Restored{}, err
	}
	n, err := eng.Finish()
	if err != nil {
		_ = os.RemoveAll(filepath.Join(dataDir, "engine"))
		return Restored{}, err
	}
	if err := os.Rename(tmpDB, dbPath); err != nil {
		_ = os.RemoveAll(filepath.Join(dataDir, "engine"))
		return Restored{}, err
	}
	return Restored{Created: m.Created, Version: m.Version, Torrents: n}, nil
}

func writeFrom(path string, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // in the data folder being restored into
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil { //nolint:gosec // the person's own backup; its size is theirs
		_ = f.Close()
		return fmt.Errorf("the backup is damaged or cut short: %w", err)
	}
	return f.Close()
}

// checkVersions refuses a backup this Umbra can't safely read: one whose
// settings database isn't a database, has no schema at all, or is at a
// newer schema version than this Umbra knows (made by a newer Umbra, which
// may store things this one would misread). As a second check, a backup
// whose manifest names a newer release than this one (by its x.y.z) is
// refused too. Versions that aren't x.y.z (such as "dev") are compared by
// the schema alone.
func checkVersions(dbPath, made, own string) error {
	ctx := context.Background()
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("the backup's settings database is damaged: %w", err)
	}
	current, latest, err := db.Versions(ctx)
	_ = db.Close()
	switch {
	case err != nil:
		return fmt.Errorf("the backup's settings database is damaged: %w", err)
	case current < 1:
		return errors.New("the backup's settings database is empty: it isn't one of Umbra's backups")
	case current > latest:
		return fmt.Errorf("this backup was made by a newer Umbra (%s): its settings database is version %d, and this Umbra (%s) reads up to %d. Use Umbra %s or newer to restore it", made, current, own, latest, made)
	}
	if newerRelease(made, own) {
		return fmt.Errorf("this backup was made by a newer Umbra (%s) than this one (%s). Use Umbra %s or newer to restore it", made, own, made)
	}
	return nil
}

// newerRelease says whether release a is newer than b, by their x.y.z
// (a leading "v" and anything after the third number, such as
// "-28-g9866b79", are ignored). False when either isn't x.y.z.
func newerRelease(a, b string) bool {
	x, okA := releaseNumbers(a)
	y, okB := releaseNumbers(b)
	if !okA || !okB {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func releaseNumbers(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
