package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

var testModel = Model{ID: "m", Revision: "r1"}

func modelVector(axis int) []float32 {
	v := make([]float32, modelDim)
	v[axis] = 1
	return v
}

func count(t *testing.T, s *Store, table string) (n int) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func addWithVectors(t *testing.T, s *Store) *MemoryEntry {
	t.Helper()
	e, err := s.CreateMemory(CreateMemoryInput{
		Content: "a", Scope: "user", Source: "t", SourceType: "harness", Embedding: make([]float32, 8),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetModelVector(e.ID, "a", testModel, modelVector(0)); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestModelVectorFollowsEntry(t *testing.T) {
	s := openTestStore(t, 8)
	e := addWithVectors(t, s)
	if _, err := s.db.Exec(`UPDATE memory_entries SET content = 'b' WHERE id = ?`, e.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "memory_model_vectors"); n != 0 {
		t.Errorf("after an edit there are %d model vectors, want 0", n)
	}
	// A vector of the old content, embedded while the edit was made.
	if err := s.SetModelVector(e.ID, "a", testModel, modelVector(0)); err != nil {
		t.Fatal(err)
	}
	pending, err := s.ListUnembedded(testModel, 0, 10)
	if err != nil || len(pending) != 1 || pending[0].Content != "b" {
		t.Fatalf("pending = %+v, %v", pending, err)
	}

	e = addWithVectors(t, s)
	if err := s.DeleteMemory(e.ID); err != nil {
		t.Fatal(err)
	}
	if v, m := count(t, s, "memory_vectors"), count(t, s, "memory_model_vectors"); v != 1 || m != 0 {
		t.Errorf("after delete: %d caller vectors and %d model vectors, want 1 and 0", v, m)
	}
}

func TestAnotherRevisionIsEmbeddedAgain(t *testing.T) {
	s := openTestStore(t, 8)
	addWithVectors(t, s)
	next := Model{ID: "m", Revision: "r2"}
	if pending, err := s.ListUnembedded(next, 0, 10); err != nil || len(pending) != 1 {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	found, err := s.Search(SearchInput{Text: "zzz", Vector: modelVector(0), Model: next})
	if err != nil || len(found) != 0 {
		t.Errorf("compared with another revision's vector: %+v, %v", found, err)
	}
}

// Entries written before there was a model are all waiting for one.
func TestEarlierDatabasesAreBackfilled(t *testing.T) {
	fixtures, err := filepath.Glob("testdata/*.db")
	if err != nil || len(fixtures) < 3 {
		t.Fatalf("fixtures = %v, %v", fixtures, err)
	}
	for _, fixture := range fixtures {
		original, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "hivemind.db")
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Fatal(err)
		}
		s := reopen(t, path)
		if pending, err := s.ListUnembedded(testModel, 0, 10); err != nil || len(pending) != 4 {
			t.Errorf("%s: pending = %+v, %v", fixture, pending, err)
		}
	}
}

// Entries found by both searches must not push the best of either one out.
func TestTheBestOfEitherSearchSurvivesFusion(t *testing.T) {
	s := openTestStore(t, 8)
	add := func(content string, axis int) string {
		t.Helper()
		e, err := s.CreateMemory(CreateMemoryInput{Content: content, Scope: "user", Source: "t", SourceType: "harness"})
		if err != nil {
			t.Fatal(err)
		}
		if axis >= 0 {
			// Near the query vector, the further the greater the axis.
			v := modelVector(0)
			v[1] = float32(axis) * 0.01
			if err := s.SetModelVector(e.ID, content, testModel, v); err != nil {
				t.Fatal(err)
			}
		}
		return e.ID
	}
	meaning := add("unrelated words", 0)
	word := add("apple apple apple", -1)
	for i := 1; i <= 20; i++ {
		add(fmt.Sprintf("apple and quite a lot of other filler text number %d", i), i)
	}

	found, err := s.Search(SearchInput{Text: "apple", Vector: modelVector(0), Model: testModel, TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range found {
		got[e.ID] = true
	}
	if !got[meaning] || !got[word] {
		t.Errorf("best by meaning found: %v, best by word found: %v", got[meaning], got[word])
	}
}

// A dump and reload renumbers the rows of memory_entries, whose key is not its
// rowid.
func TestModelVectorSurvivesRenumberedRows(t *testing.T) {
	s := openTestStore(t, 8)
	first := addWithVectors(t, s)
	second := addWithVectors(t, s)
	if err := s.SetModelVector(second.ID, "a", testModel, modelVector(1)); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMemory(first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE memory_entries SET rowid = rowid + 100`); err != nil {
		t.Fatal(err)
	}
	found, err := s.Search(SearchInput{Text: "zzz", Vector: modelVector(1), Model: testModel})
	if err != nil || len(found) != 1 || found[0].ID != second.ID {
		t.Fatalf("found = %+v, %v", found, err)
	}
	if pending, err := s.ListUnembedded(testModel, 0, 10); err != nil || len(pending) != 0 {
		t.Errorf("pending = %+v, %v", pending, err)
	}
}
