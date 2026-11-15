// Package store owns the SQLite database and its schema migrations.
//
// Umbra uses SQLite only: a torrent client's state belongs to the machine
// it runs on, and one engine means one set of migrations to test.
// Migrations are goose SQL files in migrations/, applied in order at
// startup. Settings, accounts, sessions and preferences live here; the
// torrent engine keeps its own records in the data folder.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"

	// Registers the pure-Go "sqlite" database/sql driver (no CGO).
	_ "modernc.org/sqlite"
)

// backupsKept is how many pre-migration backups are kept. Older ones are
// deleted after a successful new backup.
const backupsKept = 3

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Store is an open database. DB is the Bun query layer; feature packages
// build their queries on it.
type Store struct {
	DB *bun.DB
	// migrations is the migration folder. Tests can swap it.
	migrations fs.FS
}

// Open opens (creating if needed) the SQLite database at path and checks
// that it answers. It does not run migrations; call Migrate for that.
func Open(ctx context.Context, path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create database folder: %w", err)
		}
	}
	sqldb, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := sqldb.PingContext(ctx); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic(err) // the embed path is fixed at compile time
	}
	return &Store{DB: bun.NewDB(sqldb, sqlitedialect.New()), migrations: sub}, nil
}

// dsn adds the connection settings every connection needs:
//   - foreign_keys: SQLite ignores foreign keys unless asked.
//   - journal_mode WAL: readers don't block the writer.
//   - busy_timeout: wait for a lock instead of failing at once.
//   - synchronous NORMAL: safe with WAL and much faster than FULL.
//   - _txlock=immediate: transactions take the write lock up front, which
//     avoids "database is locked" errors when two writers race.
//
// The path is escaped because it's read as a URI: a "?" or "#" in a folder
// name would otherwise cut it short and open a different file.
func dsn(path string) string {
	escaped := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
	return "file:" + escaped +
		"?_pragma=foreign_keys(1)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_txlock=immediate"
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

// MigrateResult describes what Migrate did.
type MigrateResult struct {
	From, To int64
	// Applied is the number of migrations run.
	Applied int
	// Backup is the path of the copy taken first, if any.
	Backup string
}

// Migrate applies all pending migrations. If the database already has a
// schema and migrations are pending, it first copies the database into
// backupDir, so a failed or unwanted upgrade can be undone by restoring
// that file.
func (s *Store) Migrate(ctx context.Context, backupDir string) (MigrateResult, error) {
	p, err := goose.NewProvider(goose.DialectSQLite3, s.DB.DB, s.migrations)
	if err != nil {
		return MigrateResult{}, err
	}
	current, target, err := p.GetVersions(ctx)
	if err != nil {
		return MigrateResult{}, fmt.Errorf("read schema version: %w", err)
	}
	res := MigrateResult{From: current, To: current}
	if current >= target {
		return res, nil
	}
	if current > 0 && backupDir != "" {
		res.Backup, err = s.backup(ctx, backupDir, current)
		if err != nil {
			return res, fmt.Errorf("back up before migrating (nothing was changed): %w", err)
		}
	}
	results, err := p.Up(ctx)
	res.Applied = len(results)
	if len(results) > 0 {
		res.To = results[len(results)-1].Source.Version
	}
	if err != nil {
		if res.Backup != "" {
			return res, fmt.Errorf("migrate: %w (a copy of the database from before the upgrade is at %s)", err, res.Backup)
		}
		return res, fmt.Errorf("migrate: %w", err)
	}
	return res, nil
}

// Versions says which schema version the database is at, and the newest
// one this Umbra knows. It changes nothing. A database at a newer version
// than this Umbra knows was made by a newer Umbra (restoring a backup
// checks this, as such a database can't be read safely here).
func (s *Store) Versions(ctx context.Context) (current, latest int64, err error) {
	p, err := goose.NewProvider(goose.DialectSQLite3, s.DB.DB, s.migrations)
	if err != nil {
		return 0, 0, err
	}
	current, latest, err = p.GetVersions(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("read schema version: %w", err)
	}
	return current, latest, nil
}

// CopyTo writes a consistent copy of the database to path (which mustn't
// exist yet) with VACUUM INTO, safe while the database is in use. For
// System → Backup.
func (s *Store) CopyTo(ctx context.Context, path string) error {
	_, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", path)
	return err
}

// backup writes a consistent copy of the database with VACUUM INTO, which
// is safe while the database is open, then prunes old copies.
func (s *Store) backup(ctx context.Context, dir string, version int64) (string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	name := fmt.Sprintf("umbra-pre-migrate-v%d-%s.db", version, time.Now().UTC().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if _, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return "", err
	}
	pruneBackups(dir, "umbra-pre-migrate-", backupsKept)
	return path, nil
}

// pruneBackups keeps the newest `keep` files in dir whose names start with
// prefix. The names end in a timestamp, which sorts them. Failing to delete
// an old copy is harmless and ignored.
func pruneBackups(dir, prefix string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			names = append(names, e.Name())
		}
	}
	if len(names) <= keep {
		return
	}
	stamp := func(n string) string {
		n = strings.TrimSuffix(n, ".db")
		return n[max(0, len(n)-15):]
	}
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(stamp(b), stamp(a)) })
	for _, n := range names[keep:] {
		_ = os.Remove(filepath.Join(dir, n))
	}
}
