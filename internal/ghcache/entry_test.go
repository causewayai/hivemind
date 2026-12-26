package ghcache

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestCacheRoundTripAndPrune(t *testing.T) {
	c := Cache{Root: t.TempDir()}
	key := Key("", "o/r", []string{"issue", "view", "1"})
	if key == Key("", "o/r", []string{"issue", "view", "2"}) {
		t.Fatal("different args must give different keys")
	}
	if _, ok := c.Load(key); ok {
		t.Fatal("empty cache must miss")
	}
	in := Entry{ETags: map[string]string{"p": `W/"a"`}, Stdout: []byte("out\x00\n"), Stderr: []byte("warn\n")}
	path, err := c.Save(key, in)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := c.Load(key)
	if !ok || string(got.Stdout) != "out\x00\n" || string(got.Stderr) != "warn\n" || got.ETags["p"] != `W/"a"` {
		t.Fatalf("round trip = %+v ok=%v", got, ok)
	}
	in.Stdout = []byte("new")
	if _, err := c.Save(key, in); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Load(key); string(got.Stdout) != "new" {
		t.Fatalf("overwrite = %q", got.Stdout)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Load(key); ok {
		t.Fatal("entry without stdout.log must miss")
	}
	if err := c.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.dir(key)); !os.IsNotExist(err) {
		t.Fatalf("prune left the entry: %v", err)
	}
}

// An empty answer is an entry like any other: it loads, survives Prune, and is
// still tied to its checksum.
func TestCacheEmptyStdout(t *testing.T) {
	c := Cache{Root: t.TempDir()}
	path, err := c.Save("k", Entry{ETags: map[string]string{"p": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Prune(); err != nil {
		t.Fatal(err)
	}
	if e, ok := c.Load("k"); !ok || len(e.Stdout) != 0 || e.ETags["p"] != "1" {
		t.Fatalf("Load = %+v ok=%v", e, ok)
	}
	if err := os.WriteFile(path, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Load("k"); ok {
		t.Error("changed stdout.log still hits")
	}
}

func TestKeyKeepsInvalidUTF8Distinct(t *testing.T) {
	if Key("", "o/r", []string{"api", "p", "-q", "\xff"}) == Key("", "o/r", []string{"api", "p", "-q", "\xfe"}) {
		t.Fatal("different bytes must give different keys")
	}
}

// matched returns an entry whose three parts all name the same writer.
func matched(n int) Entry {
	s := fmt.Sprint(n)
	return Entry{ETags: map[string]string{"p": s}, Stdout: []byte("out" + s), Stderr: []byte("err" + s)}
}

func checkMatched(t *testing.T, e Entry) {
	t.Helper()
	n := e.ETags["p"]
	if string(e.Stdout) != "out"+n || string(e.Stderr) != "err"+n {
		t.Errorf("mixed entry: etag=%q stdout=%q stderr=%q", n, e.Stdout, e.Stderr)
	}
}

// Writers that race may fail or leave a miss, but never a mixed entry.
func TestCacheConcurrentSaveSameKey(t *testing.T) {
	c := Cache{Root: t.TempDir()}
	var writers, reader sync.WaitGroup
	done := make(chan struct{})
	reader.Add(1)
	go func() {
		defer reader.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			if e, ok := c.Load("k"); ok {
				checkMatched(t, e)
			}
			time.Sleep(100 * time.Microsecond)
		}
	}()
	for w := range 8 {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for range 25 {
				_, _ = c.Save("k", matched(w)) // losing a race is allowed
			}
		}()
	}
	writers.Wait()
	close(done)
	reader.Wait()

	if _, err := c.Save("k", matched(9)); err != nil {
		t.Fatalf("Save after the race: %v", err)
	}
	e, ok := c.Load("k")
	if !ok {
		t.Fatal("miss after an uncontended save")
	}
	checkMatched(t, e)
	if left, err := os.ReadDir(filepath.Join(c.Root, "tmp")); err != nil || len(left) != 0 {
		t.Fatalf("temp left behind: %v %v", left, err)
	}
}

func TestCacheLoadRejectsMismatchedParts(t *testing.T) {
	for _, name := range []string{stdoutName, stderrName} {
		c := Cache{Root: t.TempDir()}
		if _, err := c.Save("k", matched(1)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(c.dir("k"), name), []byte("other"), 0o600); err != nil {
			t.Fatal(err)
		}
		if e, ok := c.Load("k"); ok {
			t.Errorf("replaced %s still hits: %+v", name, e)
		}
	}
}

// A process killed mid-Save leaves private output behind in tmp.
func TestCachePruneRemovesAbandonedTemp(t *testing.T) {
	c := Cache{Root: t.TempDir()}
	abandoned := filepath.Join(c.Root, "tmp", "abandoned")
	active := filepath.Join(c.Root, "tmp", "active")
	for _, d := range []string{abandoned, active} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, stderrName), []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(abandoned, old, old); err != nil {
		t.Fatal(err)
	}
	if err := c.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Errorf("abandoned temp kept: %v", err)
	}
	if _, err := os.Stat(active); err != nil {
		t.Errorf("in-progress temp removed: %v", err)
	}
}

func TestCacheIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix permissions")
	}
	c := Cache{Root: filepath.Join(t.TempDir(), "gh-cache")}
	if _, err := c.Save("k", matched(1)); err != nil {
		t.Fatal(err)
	}
	err := filepath.Walk(c.Root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		want := os.FileMode(0o600)
		if info.IsDir() {
			want = 0o700
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCacheRecorded(t *testing.T) {
	c := Cache{Root: t.TempDir()}
	if err := c.MarkRecorded("k"); err == nil {
		t.Error("marked an entry that does not exist")
	}
	path, err := c.Save("k", Entry{Stdout: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.StdoutPath("k"); got != path {
		t.Errorf("StdoutPath = %q, Save returned %q", got, path)
	}
	if c.Recorded("k") {
		t.Error("new entry is already recorded")
	}
	if err := c.MarkRecorded("k"); err != nil {
		t.Fatal(err)
	}
	if !c.Recorded("k") {
		t.Error("mark not seen")
	}
	// A refetched answer has not been recorded.
	if _, err := c.Save("k", Entry{Stdout: []byte("y")}); err != nil {
		t.Fatal(err)
	}
	if c.Recorded("k") {
		t.Error("mark survived a new save")
	}
}
