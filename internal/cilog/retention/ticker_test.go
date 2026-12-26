package retention

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/causewayai/hivemind/internal/ghcache"
	"github.com/causewayai/hivemind/internal/store"
)

func TestRunTicker_SweepsOnStartThenStopsOnCancel(t *testing.T) {
	s, err := store.Open(t.TempDir()+"/db.sqlite", 8)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	dir := t.TempDir()

	old := filepath.Join(dir, "o", "r", "1", "run.log")
	writeLog(t, old, 10, 72*time.Hour)
	seedEntry(t, s, "o/r#1", old)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		RunTicker(ctx, s, TickerConfig{Dir: dir, MaxAge: time.Hour, MaxSize: 1 << 30, Interval: time.Hour})
		close(done)
	}()

	// The immediate startup sweep must remove the stale file well before the first tick.
	deadline := time.After(2 * time.Second)
	for {
		if err := statMissing(old); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("startup sweep did not run within 2s")
		case <-time.After(20 * time.Millisecond):
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunTicker did not return after context cancel")
	}
}

// sweepOnce runs the startup sweep and returns.
func sweepOnce(s *store.Store, cfg TickerConfig) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // one immediate sweep, then return
	RunTicker(ctx, s, cfg)
}

// saveGH saves an entry under key and ages its stdout.
func saveGH(t *testing.T, c ghcache.Cache, key string, size int, age time.Duration) string {
	t.Helper()
	path, err := c.Save(key, ghcache.Entry{Stdout: make([]byte, size)})
	if err != nil {
		t.Fatal(err)
	}
	mt := time.Now().Add(-age)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunTicker_SweepsGHCache(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "h.db"), 8)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	c := ghcache.Cache{Root: filepath.Join(dir, "gh-cache")}
	expired := saveGH(t, c, "old", 1, 48*time.Hour)
	fresh := saveGH(t, c, "new", 1, 0)
	seedEntry(t, s, "o/r#1", expired)

	sweepOnce(s, TickerConfig{
		Dir: filepath.Join(dir, "ci-logs"), GHCacheDir: c.Root,
		MaxAge: 24 * time.Hour, Interval: time.Hour,
	})

	if err := statMissing(filepath.Dir(expired)); err != nil {
		t.Errorf("expired gh entry not removed: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh gh entry removed: %v", err)
	}
	left, err := s.ListMemories(store.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("%d memory entries outlived their gh log", len(left))
	}
}

// Each cache has the size limit to itself.
func TestRunTicker_SizeLimitIsPerCache(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "h.db"), 8)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ciLog := filepath.Join(dir, "ci-logs", "run.log")
	writeLog(t, ciLog, 10, 3*time.Hour)
	c := ghcache.Cache{Root: filepath.Join(dir, "gh-cache")}
	older := saveGH(t, c, "old", 10, 2*time.Hour)
	newer := saveGH(t, c, "new", 10, time.Hour)

	sweepOnce(s, TickerConfig{
		Dir: filepath.Dir(ciLog), GHCacheDir: c.Root,
		MaxSize: 15, Interval: time.Hour,
	})

	if _, err := os.Stat(ciLog); err != nil {
		t.Errorf("ci log removed: %v", err)
	}
	if _, err := os.Stat(newer); err != nil {
		t.Errorf("newest gh entry removed: %v", err)
	}
	if err := statMissing(older); err != nil {
		t.Errorf("gh cache left over its limit: %v", err)
	}
}

// An empty answer takes no room under the size limit, and still expires.
func TestRunTicker_EmptyGHAnswer(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "h.db"), 8)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	c := ghcache.Cache{Root: filepath.Join(dir, "gh-cache")}
	expired := saveGH(t, c, "old", 0, 48*time.Hour)
	saveGH(t, c, "empty", 0, 0)
	saveGH(t, c, "full", 10, time.Hour)

	sweepOnce(s, TickerConfig{
		Dir: filepath.Join(dir, "ci-logs"), GHCacheDir: c.Root,
		MaxAge: 24 * time.Hour, MaxSize: 10, Interval: time.Hour,
	})

	if err := statMissing(filepath.Dir(expired)); err != nil {
		t.Errorf("expired empty entry not removed: %v", err)
	}
	for _, key := range []string{"empty", "full"} {
		if _, ok := c.Load(key); !ok {
			t.Errorf("%s entry lost", key)
		}
	}
}
