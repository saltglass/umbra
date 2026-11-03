package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestMigrateFreshThenNoop(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "sub", "umbra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	res, err := db.Migrate(ctx, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if res.From != 0 || res.Applied == 0 || res.Backup != "" {
		t.Errorf("fresh migrate = %+v; a new database needs no backup", res)
	}
	again, err := db.Migrate(ctx, filepath.Join(dir, "backups"))
	if err != nil || again.Applied != 0 {
		t.Errorf("second migrate = %+v, %v; want nothing to do", again, err)
	}
}

func TestMigrateBacksUpFirst(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "umbra.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Migrate(ctx, ""); err != nil {
		t.Fatal(err)
	}

	// A later version adds a migration.
	next := fstest.MapFS{}
	entries, _ := migrationFiles.ReadDir("migrations")
	for _, e := range entries {
		b, _ := migrationFiles.ReadFile("migrations/" + e.Name())
		next[e.Name()] = &fstest.MapFile{Data: b}
	}
	next["99999_later.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE later (id INTEGER);\n")}
	db.migrations = next

	res, err := db.Migrate(ctx, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup == "" {
		t.Fatal("no backup taken before upgrading an existing database")
	}
	if _, err := os.Stat(res.Backup); err != nil {
		t.Errorf("backup file: %v", err)
	}
}

func TestPathWithURICharacters(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "odd?name#here", "umbra.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, ""); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("database not at the given path: %v", err)
	}
}

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	names := []string{
		"umbra-pre-migrate-v1-20260101-000000.db",
		"umbra-pre-migrate-v2-20260102-000000.db",
		"umbra-pre-migrate-v3-20260103-000000.db",
		"umbra-pre-migrate-v4-20260104-000000.db",
		"something-else.db",
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pruneBackups(dir, "umbra-pre-migrate-", 3)
	if _, err := os.Stat(filepath.Join(dir, names[0])); !os.IsNotExist(err) {
		t.Error("oldest backup should be gone")
	}
	for _, n := range names[1:] {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s should be kept", n)
		}
	}
}
