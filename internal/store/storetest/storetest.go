// Package storetest gives tests a fresh, migrated database.
package storetest

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/saltglass/umbra/internal/store"
)

// Each runs fn against a fresh, migrated SQLite database in a temporary
// folder. (Named Each so a second engine could be added without touching
// callers; Umbra has only SQLite.)
func Each(t *testing.T, fn func(t *testing.T, db *store.Store)) {
	t.Helper()
	fn(t, New(t))
}

// New returns a fresh, migrated SQLite database, closed when the test ends.
func New(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "umbra.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(ctx, ""); err != nil {
		t.Fatal(err)
	}
	return db
}
