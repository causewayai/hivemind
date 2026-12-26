package store

import (
	"database/sql"
	"testing"
)

func TestBuild_HasFTS5(t *testing.T) {
	s := openTestStore(t, 4)
	if _, err := s.db.Exec(`CREATE VIRTUAL TABLE probe USING fts5(x)`); err != nil {
		t.Fatalf("FTS5 unavailable, build with -tags sqlite_fts5: %v", err)
	}
}

func ftsCount(t *testing.T, s *Store, match string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM memory_fts WHERE memory_fts MATCH ?`, match).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func TestFTS_FollowsInsertAndDelete(t *testing.T) {
	s := openTestStore(t, 4)
	e, err := s.CreateMemory(CreateMemoryInput{
		Content: "deploys run on fridays", Scope: "user", Source: "t", SourceType: "harness",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := ftsCount(t, s, "deploy"); got != 1 {
		t.Fatalf("after insert: %d matches, want 1", got)
	}
	if err := s.DeleteMemory(e.ID); err != nil {
		t.Fatal(err)
	}
	if got := ftsCount(t, s, "deploy"); got != 0 {
		t.Fatalf("after delete: %d matches, want 0", got)
	}
}

func TestOpen_BackfillsKeywordIndex(t *testing.T) {
	path := t.TempDir() + "/old.db"

	// A database as written before the keyword index existed.
	old, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(structuredSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(
		`INSERT INTO memory_entries (id, content, scope, source, source_type, created_at, updated_at)
		 VALUES ('a', 'an older memory', 'user', 't', 'harness', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
	); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	for range 2 { // the second open must not index the row twice
		s, err := Open(path, 4)
		if err != nil {
			t.Fatal(err)
		}
		if got := ftsCount(t, s, "older"); got != 1 {
			t.Fatalf("matches = %d, want 1", got)
		}
		_ = s.Close()
	}
}
