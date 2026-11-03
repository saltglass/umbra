package settings

import (
	"context"
	"encoding/json"

	"github.com/saltglass/umbra/internal/validation"
)

// group is one settings group stored as a JSON row: its key, its defaults
// and its rules. Security has its own code (it holds a sealed credential
// and its update is a different shape); the torrent groups use this.
type group[T any] struct {
	key      string
	defaults func() T
	check    func(*T, *validation.Errors)
}

// loadGroup reads g, starting from its defaults so a field added in a later
// version gets its default without a migration.
func loadGroup[T any](ctx context.Context, s *Service, g group[T]) (T, error) {
	v := g.defaults()
	_, err := s.load(ctx, g.key, &v)
	return v, err
}

// saveGroup checks next and, if it's valid, stores it in *cur and tells
// listeners. The value is cloned through JSON so callers can't change the
// cached copy through a slice they still hold.
func saveGroup[T any](ctx context.Context, s *Service, g group[T], cur *T, next T) (T, error) {
	var errs validation.Errors
	g.check(&next, &errs)
	if err := errs.Err(); err != nil {
		var zero T
		return zero, err
	}
	s.mu.Lock()
	err := s.put(ctx, g.key, next)
	if err == nil {
		*cur = clone(next)
	}
	s.mu.Unlock()
	if err != nil {
		var zero T
		return zero, err
	}
	s.notify(g.key)
	return clone(next), nil
}

// read returns a copy of *cur under the read lock.
func read[T any](s *Service, cur *T) T {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clone(*cur)
}

func clone[T any](v T) T {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // settings are plain data; this can't fail
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	return out
}
