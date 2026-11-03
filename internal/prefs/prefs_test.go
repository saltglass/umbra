package prefs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/store/storetest"
)

func TestGetPut(t *testing.T) {
	ctx := context.Background()
	s := New(storetest.New(t))

	got, err := s.Get(ctx, UserOwner(1))
	if err != nil || string(got) != "{}" {
		t.Fatalf("unsaved = %s, %v; want {}", got, err)
	}
	if err := s.Put(ctx, UserOwner(1), json.RawMessage(`{"theme":"light"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, UserOwner(1), json.RawMessage(`{"theme":"dark"}`)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(ctx, UserOwner(1))
	if string(got) != `{"theme":"dark"}` {
		t.Errorf("got %s", got)
	}
	if other, _ := s.Get(ctx, Shared); string(other) != "{}" {
		t.Errorf("owners must be separate, shared = %s", other)
	}
}

func TestPutRefuses(t *testing.T) {
	ctx := context.Background()
	s := New(storetest.New(t))
	for _, bad := range []string{`[]`, `"x"`, `null`, `{`} {
		if err := s.Put(ctx, Shared, json.RawMessage(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	big := `{"x":"` + strings.Repeat("a", MaxBytes) + `"}`
	if err := s.Put(ctx, Shared, json.RawMessage(big)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized: %v", err)
	}
}
