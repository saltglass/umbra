// Package prefs stores each user's UI preferences: which columns the
// torrent list shows and in what order, the detail panel's height, the
// theme, and so on. They're kept on the server so they follow the user from
// one browser to another.
//
// The document is opaque here: the API layer checks its shape (from
// api/openapi.yaml) and this package only stores it, capped in size.
package prefs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/saltglass/umbra/internal/store"
)

// MaxBytes caps a preferences document. Real ones are a few hundred bytes.
const MaxBytes = 32 << 10

// ErrTooLarge means the document is over MaxBytes.
var ErrTooLarge = errors.New("preferences are too large")

// Shared is the owner for requests without an account (the bypass list and
// the API key): they share one set of preferences.
const Shared = "shared"

// UserOwner is the owner key for an account.
func UserOwner(userID int64) string { return "user:" + strconv.FormatInt(userID, 10) }

// Service reads and writes preferences.
type Service struct{ db *store.Store }

// New returns a Service.
func New(db *store.Store) *Service { return &Service{db: db} }

// Get returns owner's preferences as JSON, or "{}" if none are saved.
func (s *Service) Get(ctx context.Context, owner string) (json.RawMessage, error) {
	var v string
	err := s.db.DB.NewRaw("SELECT value FROM preferences WHERE owner = ?", owner).Scan(ctx, &v)
	if errors.Is(err, sql.ErrNoRows) {
		return json.RawMessage("{}"), nil
	}
	if err != nil {
		return nil, fmt.Errorf("load preferences: %w", err)
	}
	return json.RawMessage(v), nil
}

// Put replaces owner's preferences with doc, which must be a JSON object.
func (s *Service) Put(ctx context.Context, owner string, doc json.RawMessage) error {
	if len(doc) > MaxBytes {
		return ErrTooLarge
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(doc, &obj); err != nil || obj == nil {
		return errors.New("preferences must be a JSON object")
	}
	_, err := s.db.DB.NewRaw(
		`INSERT INTO preferences (owner, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT (owner) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		owner, string(doc), time.Now().UTC(),
	).Exec(ctx)
	if err != nil {
		return fmt.Errorf("save preferences: %w", err)
	}
	return nil
}
