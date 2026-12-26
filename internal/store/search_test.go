package store

import "testing"

func seed(t *testing.T, s *Store, content, scope, session, source string, tags ...string) {
	t.Helper()
	if _, err := s.CreateMemory(CreateMemoryInput{
		Content: content, Scope: scope, SessionID: session,
		Source: source, SourceType: "harness", Tags: tags,
	}); err != nil {
		t.Fatal(err)
	}
}

func contents(t *testing.T, s *Store, in SearchInput) []string {
	t.Helper()
	got, err := s.Search(in)
	if err != nil {
		t.Fatalf("Search(%+v) error = %v", in, err)
	}
	var out []string
	for _, e := range got {
		out = append(out, e.Content)
	}
	return out
}

func TestSearch_RanksSharedWordsAndStems(t *testing.T) {
	s := openTestStore(t, 4)
	seed(t, s, "the release build uses cgo", "user", "", "t")
	seed(t, s, "builds on Windows need the release flag", "user", "", "t")
	seed(t, s, "lunch is at noon", "user", "", "t")

	got := contents(t, s, SearchInput{Text: "why does the Windows build fail?"})
	if len(got) != 2 || got[0] != "builds on Windows need the release flag" {
		t.Fatalf("got %q", got)
	}
}

func TestSearch_Filters(t *testing.T) {
	s := openTestStore(t, 4)
	seed(t, s, "secret mine", "session", "a", "t")
	seed(t, s, "secret theirs", "session", "b", "t")
	seed(t, s, "secret shared", "user", "", "other", "ci")

	for _, tc := range []struct {
		name string
		in   SearchInput
		want int
	}{
		{"own session and user", SearchInput{Text: "secret", SessionID: "a"}, 2},
		{"no session", SearchInput{Text: "secret"}, 1},
		{"tag", SearchInput{Text: "secret", SessionID: "a", Tags: []string{"ci"}}, 1},
		{"source", SearchInput{Text: "secret", SessionID: "a", Source: "t"}, 1},
		{"limit", SearchInput{Text: "secret", SessionID: "a", TopK: 1}, 1},
	} {
		if got := contents(t, s, tc.in); len(got) != tc.want {
			t.Errorf("%s: got %q, want %d", tc.name, got, tc.want)
		}
	}
}

// Free text must never be read as FTS5 query syntax.
func TestSearch_AnyTextIsSafe(t *testing.T) {
	s := openTestStore(t, 4)
	seed(t, s, "owner/repo#12 failed", "user", "", "t")

	for _, q := range []string{`"unbalanced`, `a AND`, `NEAR(`, `col:x`, `*`, `-`, ``, `???`} {
		contents(t, s, SearchInput{Text: q})
	}
	if got := contents(t, s, SearchInput{Text: "owner/repo#12"}); len(got) != 1 {
		t.Errorf("got %q", got)
	}
}
