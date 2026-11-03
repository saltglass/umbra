package main

import (
	"context"
	"io/fs"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/saltglass/umbra/tools/internal/swarm"
)

// capDisk keeps the demo's folder (dir, which holds Umbra's data folder)
// under limit bytes: every 30 seconds it measures the folder, slows the
// seeders to a trickle (swarm.Trickle) once it reaches the limit, and lets them go again
// once it is back under 90% of it (torrents removed with their files).
func capDisk(ctx context.Context, dir string, limit int64, seeders []*swarm.Seeder, logger *slog.Logger) {
	capped := false
	for {
		used := diskUsed(dir)
		switch {
		case !capped && used >= limit:
			capped = true
			logger.Info("the demo reached its disk cap; downloads slow to a trickle (`just demo-reset` starts over)",
				"used GB", used>>30, "cap GB", limit>>30)
		case capped && used < limit/10*9:
			capped = false
			logger.Info("the demo is back under its disk cap; downloads run at full speed again", "used GB", used>>30)
		}
		for _, s := range seeders {
			s.Throttle(capped)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// diskUsed is the disk space the files under dir take. Files Umbra hasn't
// filled yet can be sparse, so the space they take, not their length,
// counts (see allocated).
func diskUsed(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // a file that vanished mid-walk counts as nothing
		}
		if info, err := d.Info(); err == nil {
			total += allocated(info)
		}
		return nil
	})
	return total
}
