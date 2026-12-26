package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The fixtures in testdata were written by earlier builds, with the libraries of
// their time. Opening them shows that an upgrade, of this code or of SQLite and
// sqlite-vec, can still read and change what a user already has.
//
// Never regenerate one. When the schema or a storage library changes, add a
// fixture written by the version before the change. Each holds the same
// entries, embedded in 8 dimensions.
func TestOpensDatabasesWrittenByEarlierVersions(t *testing.T) {
	fixtures, err := filepath.Glob("testdata/*.db")
	if err != nil || len(fixtures) < 2 {
		t.Fatalf("fixtures = %v, %v", fixtures, err)
	}
	// The entry embedded along each axis. The one along axis 4 was deleted.
	written := []string{
		"deploys happen on tuesdays",
		"the linter must be rebuilt after a toolchain upgrade",
		"scratch note for one session",
		"build 17 failed on windows",
	}

	for _, fixture := range fixtures {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			original, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "hivemind.db")
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Fatal(err)
			}
			s := reopen(t, path)

			entries, err := s.ListMemories(ListFilter{})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range entries {
				got = append(got, e.Content)
			}
			slices.Sort(got)
			if want := slices.Sorted(slices.Values(written)); !slices.Equal(got, want) {
				t.Fatalf("entries = %q, want %q", got, want)
			}

			tagged, err := s.ListMemories(ListFilter{Tags: []string{"deploy"}})
			if err != nil || len(tagged) != 1 || len(tagged[0].Tags) != 2 {
				t.Fatalf("by tag: %+v, %v", tagged, err)
			}
			found, err := s.Search(SearchInput{Text: "tuesdays"})
			if err != nil || len(found) != 1 || found[0].Content != written[0] {
				t.Fatalf("keyword search: %+v, %v", found, err)
			}
			for axis, content := range written {
				assertNearest(t, s, axis, content)
			}

			added, err := s.CreateMemory(CreateMemoryInput{
				Content: "written after the upgrade", Scope: "user", Source: "test",
				SourceType: "harness", Embedding: axisVector(5),
			})
			if err != nil {
				t.Fatalf("write: %v", err)
			}
			if err := s.DeleteMemory(tagged[0].ID); err != nil {
				t.Fatalf("delete: %v", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			s = reopen(t, path)
			assertNearest(t, s, 5, added.Content)
			if found, err := s.Search(SearchInput{Text: "tuesdays"}); err != nil || len(found) != 0 {
				t.Errorf("deleted entry still found: %+v, %v", found, err)
			}
			var check string
			if err := s.db.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
				t.Errorf("integrity_check = %q, %v", check, err)
			}
		})
	}
}

func reopen(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path, 8)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func axisVector(axis int) []float32 {
	v := make([]float32, 8)
	v[axis] = 1
	return v
}

// assertNearest checks that the vector search along axis finds content first.
func assertNearest(t *testing.T, s *Store, axis int, content string) {
	t.Helper()
	ids, err := s.searchVectors(axisVector(axis), 1)
	if err != nil || len(ids) != 1 {
		t.Fatalf("vector search, axis %d: %v, %v", axis, ids, err)
	}
	var got string
	if err := s.db.QueryRow(`SELECT content FROM memory_entries WHERE rowid = ?`, ids[0]).Scan(&got); err != nil || got != content {
		t.Errorf("vector search, axis %d: %q, %v; want %q", axis, got, err, content)
	}
}
