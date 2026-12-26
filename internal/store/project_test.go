package store

import (
	"database/sql"
	"slices"
	"testing"
)

func TestProjectFilter(t *testing.T) {
	s := openTestStore(t, 4)
	for _, p := range []string{"one", "two", ""} {
		if _, err := s.CreateMemory(CreateMemoryInput{
			Content: "note " + p, Scope: "user", Source: "t", SourceType: "harness", Project: p,
		}); err != nil {
			t.Fatal(err)
		}
	}
	names := func(entries []*MemoryEntry, err error) []string {
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range entries {
			out = append(out, e.Project)
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range []struct {
		project string
		want    []string
	}{
		{"one", []string{"", "one"}},
		{"", []string{"", "one", "two"}},
	} {
		if got := names(s.ListMemories(ListFilter{Project: tc.project})); !slices.Equal(got, tc.want) {
			t.Errorf("list %q = %q, want %q", tc.project, got, tc.want)
		}
		if got := names(s.Search(SearchInput{Text: "note", Project: tc.project})); !slices.Equal(got, tc.want) {
			t.Errorf("search %q = %q, want %q", tc.project, got, tc.want)
		}
	}
}

func TestOpen_AddsProjectColumnToOldDatabase(t *testing.T) {
	path := t.TempDir() + "/old.db"
	old, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(structuredSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(
		`INSERT INTO memory_entries (id, content, scope, source, source_type, created_at, updated_at)
		 VALUES ('a', 'kept', 'user', 't', 'harness', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
	); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	for range 2 {
		s, err := Open(path, 4)
		if err != nil {
			t.Fatal(err)
		}
		e, err := s.GetMemory("a")
		if err != nil || e.Content != "kept" || e.Project != "" {
			t.Fatalf("GetMemory = %+v, %v", e, err)
		}
		_ = s.Close()
	}
}
