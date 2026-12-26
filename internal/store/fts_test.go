package store

import "testing"

func TestBuild_HasFTS5(t *testing.T) {
	s := openTestStore(t, 4)
	if _, err := s.db.Exec(`CREATE VIRTUAL TABLE probe USING fts5(x)`); err != nil {
		t.Fatalf("FTS5 unavailable, build with -tags sqlite_fts5: %v", err)
	}
}
