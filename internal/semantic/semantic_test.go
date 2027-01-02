package semantic

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/store"
)

// fake embeds every text the same way, so everything is close in meaning to
// everything: only the filters keep entries apart.
type fake struct {
	err    error
	during func() // runs while an entry is being embedded
}

func (f fake) Embed(context.Context, string) ([]float32, error) {
	if f.during != nil {
		f.during()
	}
	v := make([]float32, embedding.Dim)
	v[0] = 1
	return v, f.err
}

func open(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir()+"/test.db", 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func add(t *testing.T, s *store.Store, in store.CreateMemoryInput) *store.MemoryEntry {
	t.Helper()
	if in.Scope == "" {
		in.Scope = "user"
	}
	if in.Source == "" {
		in.Source = "h"
	}
	if in.SourceType == "" {
		in.SourceType = "harness"
	}
	e, err := s.CreateMemory(in)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func search(t *testing.T, ix Index, q store.SearchInput) []string {
	t.Helper()
	found, err := ix.Search(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range found {
		got = append(got, e.Content)
	}
	slices.Sort(got)
	return got
}

func TestSearchByMeaningAppliesEveryFilter(t *testing.T) {
	s := open(t)
	ix := Index{Store: s, Embedder: fake{}}
	// Enough that an unfiltered ranking would not reach the ones wanted.
	for range 2 * 50 {
		ix.Add(context.Background(), add(t, s, store.CreateMemoryInput{
			Content: "other session", Scope: "session", SessionID: "B", Project: "q", Source: "x", SourceType: "etl",
		}))
	}
	for _, in := range []store.CreateMemoryInput{
		{Content: "own session", Scope: "session", SessionID: "A", Project: "p", Tags: []string{"k"}},
		{Content: "user", Project: "p"},
		{Content: "global", Source: "x", SourceType: "etl"},
		{Content: "other project", Project: "q"},
	} {
		ix.Add(context.Background(), add(t, s, in))
	}

	for name, tc := range map[string]struct {
		q    store.SearchInput
		want []string
	}{
		"session":     {store.SearchInput{SessionID: "A", Project: "p"}, []string{"global", "own session", "user"}},
		"no session":  {store.SearchInput{}, []string{"global", "other project", "user"}},
		"scope":       {store.SearchInput{SessionID: "A", Scope: "session"}, []string{"own session"}},
		"tags":        {store.SearchInput{SessionID: "A", Tags: []string{"k"}}, []string{"own session"}},
		"source":      {store.SearchInput{Source: "x"}, []string{"global"}},
		"source type": {store.SearchInput{SourceType: "etl"}, []string{"global"}},
		"all":         {store.SearchInput{AllSessions: true, Project: "p", Scope: "session"}, nil},
	} {
		tc.q.Text, tc.q.TopK = "unshared", 10
		if name == "all" {
			tc.want = []string{"own session"}
		}
		if got := search(t, ix, tc.q); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestSearchFallsBackToKeywords(t *testing.T) {
	s := open(t)
	Index{Store: s, Embedder: fake{}}.Add(context.Background(), add(t, s, store.CreateMemoryInput{Content: "release day"}))
	add(t, s, store.CreateMemoryInput{Content: "release notes"})
	for name, e := range map[string]embedding.Provider{
		"nil":      nil,
		"no model": fake{err: embedding.ErrNoModel},
		"failing":  fake{err: errors.New("boom")},
	} {
		got := search(t, Index{Store: s, Embedder: e}, store.SearchInput{Text: "day"})
		if want := []string{"release day"}; !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestBackfill(t *testing.T) {
	s := open(t)
	for range backfillBatch + 1 {
		add(t, s, store.CreateMemoryInput{Content: "kept"})
	}
	doomed := add(t, s, store.CreateMemoryInput{Content: "deleted while being embedded"})
	calls := 0
	ix := Index{Store: s, Embedder: fake{during: func() {
		// The store is free during an embedding: this would otherwise hang.
		if calls++; calls == backfillBatch+2 {
			if err := s.DeleteMemory(doomed.ID); err != nil {
				t.Error(err)
			}
		}
	}}}
	if err := ix.Backfill(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.ListUnembedded(model(), 0, 100); err != nil || len(pending) != 0 {
		t.Errorf("still pending: %+v, %v", pending, err)
	}
	got := search(t, ix, store.SearchInput{Text: "unshared", TopK: 100})
	if len(got) != backfillBatch+1 || slices.Contains(got, doomed.Content) {
		t.Errorf("found %d entries: %q", len(got), got)
	}
}

func TestBackfillReportsWhatItCouldNotEmbed(t *testing.T) {
	s := open(t)
	add(t, s, store.CreateMemoryInput{Content: "a"})
	ix := Index{Store: s, Embedder: fake{err: errors.New("boom")}}
	if err := ix.Backfill(context.Background()); err == nil {
		t.Error("the failure was not reported")
	}
}
