package settings

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/saltglass/umbra/internal/validation"
)

func ptr[T any](v T) *T { return &v }

// A new install has no seed goals.
func TestSeedingDefaults(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	if g := s.Seeding(); g.Ratio != nil || g.SeedingMinutes != nil || g.InactiveMinutes != nil {
		t.Errorf("seeding = %+v", g)
	}
}

func TestSaveSeeding(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()
	_, err := s.SaveSeeding(ctx, Seeding{Ratio: ptr(-1.0), SeedingMinutes: ptr(-5), InactiveMinutes: ptr(maxMinutes + 1)})
	errs, ok := validation.As(err)
	if !ok {
		t.Fatalf("bad goals accepted: %v", err)
	}
	for _, f := range []string{"ratio", "seedingMinutes", "inactiveMinutes"} {
		if _, bad := errs[f]; !bad {
			t.Errorf("no error for %s: %v", f, errs)
		}
	}
	heard := ""
	s.OnChange(func(g string) { heard = g })
	saved, err := s.SaveSeeding(ctx, Seeding{Ratio: ptr(2.0), SeedingMinutes: ptr(0)})
	if err != nil || *saved.Ratio != 2 || *saved.SeedingMinutes != 0 || saved.InactiveMinutes != nil || heard != GroupSeeding {
		t.Errorf("saved %+v, %v, heard %q", saved, err, heard)
	}
}

// A category's goals may be negative ("none for this category"), its
// speeds may not.
func TestCategoryLimits(t *testing.T) {
	s, db := open(t, filepath.Join(t.TempDir(), "umbra.db"), key)
	defer db.Close()
	ctx := context.Background()
	_, err := s.SaveDownloads(ctx, Downloads{Categories: []Category{
		{Name: "tv", Ratio: ptr(-1.0), SeedingMinutes: ptr(600), DownloadLimitKBs: 100},
		{Name: "films", Ratio: ptr(-2.0), UploadLimitKBs: -1},
	}})
	errs, ok := validation.As(err)
	if !ok {
		t.Fatalf("bad limits accepted: %v", err)
	}
	if _, bad := errs["categories.1.ratio"]; !bad {
		t.Errorf("ratio -2 accepted: %v", errs)
	}
	if _, bad := errs["categories.1.uploadLimitKBs"]; !bad {
		t.Errorf("a negative speed accepted: %v", errs)
	}
	if _, bad := errs["categories.0.ratio"]; bad {
		t.Errorf("ratio -1 (none) refused: %v", errs)
	}
}
