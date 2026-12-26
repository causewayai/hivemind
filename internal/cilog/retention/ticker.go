package retention

import (
	"context"
	"log"
	"time"

	"github.com/causewayai/hivemind/internal/ghcache"
	"github.com/causewayai/hivemind/internal/store"
)

// TickerConfig parameterizes RunTicker. Interval is injectable so tests need
// not wait an hour; the daemon passes time.Hour.
type TickerConfig struct {
	Dir string // the CI log cache
	// GHCacheDir is the gh cache; empty means there is none.
	GHCacheDir string
	MaxAge     time.Duration
	MaxSize    int64 // applies to each cache separately
	Interval   time.Duration
}

// RunTicker sweeps both caches immediately, then again every cfg.Interval,
// until ctx is cancelled. Errors are logged, not fatal.
func RunTicker(ctx context.Context, s *store.Store, cfg TickerConfig) {
	sweep := func() {
		for _, dir := range []string{cfg.Dir, cfg.GHCacheDir} {
			if dir == "" {
				continue
			}
			res, err := Sweep(s, dir, cfg.MaxAge, cfg.MaxSize, time.Now())
			if err != nil {
				log.Printf("cache sweep error in %s: %v", dir, err)
				continue
			}
			if res.FilesDeleted > 0 {
				log.Printf("cache sweep %s: removed %d files (%d bytes), %d memory entries",
					dir, res.FilesDeleted, res.BytesDeleted, res.EntriesDeleted)
			}
		}
		if cfg.GHCacheDir != "" {
			if err := (ghcache.Cache{Root: cfg.GHCacheDir}).Prune(); err != nil {
				log.Printf("gh cache prune error: %v", err)
			}
		}
	}

	sweep()
	t := time.NewTicker(cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sweep()
		}
	}
}
