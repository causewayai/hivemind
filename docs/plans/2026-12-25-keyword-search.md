# Keyword Search Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Free-text `memory_query` finds memories that share words with the query (issue #11).

**Architecture:** An FTS5 table mirrors `memory_entries.content`, kept in step by triggers and backfilled on open. A new `Store.Search` ranks with bm25 and applies scope, session, tag and source filters in the same SQL statement. The query handler calls it instead of embedding the query.

**Tech Stack:** Go 1.25, `mattn/go-sqlite3` with the `sqlite_fts5` build tag, SQLite FTS5.

**Not changing:** `memory_write` still stores vectors and `Store.Query` (vector search) stays, both for #20, which re-indexes.

**Before starting:** #25 also edits the `Makefile`. If it has merged, rebase onto `origin/main` first.

**Upgrade note:** once a new daemon has opened a database, an older `hivemindd` can no longer write to it (the triggers need FTS5). Say so in the PR.

Without the tag, `store.Open` fails with `no such module: fts5`. Use `make`, or pass `-tags sqlite_fts5` to `go test`.

---

### Task 1: Build with FTS5

**Files:**
- Modify: `Makefile` (below the `export CGO_CFLAGS` line)
- Modify: `.github/workflows/release.yml` (Build step)
- Create: `internal/store/fts_test.go`

**Step 1: Write the failing test**

```go
package store

import "testing"

func TestBuild_HasFTS5(t *testing.T) {
	s := openTestStore(t, 4)
	if _, err := s.db.Exec(`CREATE VIRTUAL TABLE probe USING fts5(x)`); err != nil {
		t.Fatalf("FTS5 unavailable, build with -tags sqlite_fts5: %v", err)
	}
}
```

**Step 2:** Run `make test`. Expected: FAIL, `no such module: fts5`.

**Step 3: Add the tag**

`Makefile`:

```make
# memory_query's keyword search needs SQLite's FTS5, which go-sqlite3 only
# compiles in with this tag. GOFLAGS covers build, test, vet and golangci-lint.
export GOFLAGS := -tags=sqlite_fts5
```

`release.yml`, the daemon build only (the CLI links no SQLite):

```bash
go build -tags sqlite_fts5 -ldflags "$LDFLAGS" -o "hivemindd${EXT}" ./cmd/hivemindd
```

`ci.yml` needs no change: it uses `make`.

**Step 4:** Run `make test`. Expected: PASS.

**Step 5:** `git add Makefile .github/workflows/release.yml internal/store/fts_test.go && git commit -m "build: compile SQLite with FTS5"`

---

### Task 2: An empty session_id must not read other sessions

`ListMemories` treats an empty `SessionID` as "no filter", and `structuredQuery` passes the caller's value straight through.

**Files:**
- Modify: `internal/mcpserver/query.go` (`structuredQuery`)
- Test: `internal/mcpserver/query_test.go`

**Step 1: Write the failing test**

```go
func TestMemoryQuery_EmptySessionIDSeesNoSessionEntries(t *testing.T) {
	s := openMCPTestStore(t)
	w := New(s, embedding.NewHashProvider(8))
	if _, err := w.handleMemoryWrite(context.Background(), MemoryWriteInput{
		SessionID: "sess-B", Content: "B private", Source: "hb",
	}); err != nil {
		t.Fatalf("write error = %v", err)
	}
	out, err := w.handleMemoryQuery(context.Background(), MemoryQueryInput{SessionID: ""})
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}
	if len(out.Results) != 0 {
		t.Fatalf("leaked session-scope entries: %+v", out.Results)
	}
}
```

**Step 2:** Run `make test`. Expected: FAIL, `leaked session-scope entries`.

**Step 3:** In `structuredQuery`, only list session entries when there is a session:

```go
	var own []*store.MemoryEntry
	if in.SessionID != "" {
		var err error
		own, err = s.store.ListMemories(store.ListFilter{
			Scope: "session", SessionID: in.SessionID,
			Tags: in.Tags, Source: in.Source, ExternalID: in.ExternalID, Limit: in.TopK,
		})
		if err != nil {
			return nil, err
		}
	}
```

**Step 4:** Run `make test`. Expected: PASS.

**Step 5:** `git commit -am "fix: an empty session_id must not read other sessions' memories"`

---

### Task 3: Keyword index, kept in step and backfilled

**Files:**
- Modify: `internal/store/schema.go`, `internal/store/store.go` (`Open`)
- Test: `internal/store/fts_test.go`

**Step 1: Write the failing tests**

```go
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
```

**Step 2:** Run `make test`. Expected: FAIL, `no such table: memory_fts`.

**Step 3: Implement**

`schema.go`:

```go
// keywordSchema mirrors memory_entries.content into an FTS5 index. Triggers
// keep it in step; the final statement indexes rows written before it existed.
const keywordSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS memory_fts
    USING fts5(content, tokenize = 'porter unicode61');

CREATE TRIGGER IF NOT EXISTS memory_fts_insert AFTER INSERT ON memory_entries BEGIN
    INSERT INTO memory_fts(rowid, content) VALUES (new.rowid, new.content);
END;

CREATE TRIGGER IF NOT EXISTS memory_fts_delete AFTER DELETE ON memory_entries BEGIN
    DELETE FROM memory_fts WHERE rowid = old.rowid;
END;

CREATE TRIGGER IF NOT EXISTS memory_fts_update AFTER UPDATE OF content ON memory_entries BEGIN
    UPDATE memory_fts SET content = new.content WHERE rowid = old.rowid;
END;

INSERT INTO memory_fts(rowid, content)
    SELECT rowid, content FROM memory_entries
    WHERE rowid NOT IN (SELECT rowid FROM memory_fts);
`
```

`store.go`, in `Open` after the `vectorSchema` block:

```go
	if _, err := db.Exec(keywordSchema); err != nil {
		_ = db.Close()
		return nil, err
	}
```

**Step 4:** Run `make test`. Expected: PASS.

**Step 5:** `git add internal/store && git commit -m "feat: keep a keyword index of memory content"`

---

### Task 4: Store.Search

**Files:**
- Create: `internal/store/search.go`, `internal/store/search_test.go`

**Step 1: Write the failing tests**

```go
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
```

**Step 2:** Run `make test`. Expected: FAIL to compile, `undefined: SearchInput`.

**Step 3: Implement `search.go`**

```go
package store

import (
	"strings"
	"unicode"
)

// SearchInput configures a keyword search over session and user memory.
type SearchInput struct {
	Text      string
	SessionID string // empty means user-scope entries only
	Tags      []string
	Source    string
	TopK      int
}

// stopwords are too common to say anything about what a query is after.
var stopwords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "at": true, "be": true, "did": true,
	"do": true, "does": true, "for": true, "how": true, "in": true, "is": true, "it": true,
	"of": true, "on": true, "or": true, "the": true, "to": true, "was": true, "we": true,
	"what": true, "when": true, "where": true, "why": true, "with": true,
}

// matchExpression turns free text into an FTS5 query matching any of its words.
// Each word is quoted, so nothing the caller types is read as query syntax.
func matchExpression(text string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	var all, useful []string
	for _, w := range words {
		quoted := `"` + w + `"`
		all = append(all, quoted)
		if !stopwords[w] {
			useful = append(useful, quoted)
		}
	}
	if len(useful) == 0 {
		useful = all
	}
	return strings.Join(useful, " OR ")
}

// Search returns up to TopK entries sharing words with q.Text, best first,
// from user scope and q.SessionID's own session scope.
func (s *Store) Search(q SearchInput) ([]*MemoryEntry, error) {
	match := matchExpression(q.Text)
	if match == "" {
		return nil, nil
	}
	if q.TopK <= 0 {
		q.TopK = 10
	}

	// A session entry never has an empty session_id, so "" matches none.
	query := `SELECT e.id FROM memory_fts f JOIN memory_entries e ON e.rowid = f.rowid
		WHERE memory_fts MATCH ?
		AND (e.scope = 'user' OR (e.scope = 'session' AND e.session_id = ?))`
	args := []any{match, q.SessionID}
	if q.Source != "" {
		query += " AND e.source = ?"
		args = append(args, q.Source)
	}
	if len(q.Tags) > 0 {
		placeholders := make([]string, len(q.Tags))
		for i, tag := range q.Tags {
			placeholders[i] = "?"
			args = append(args, tag)
		}
		query += " AND EXISTS (SELECT 1 FROM memory_tags t WHERE t.memory_id = e.id AND t.tag IN (" +
			joinPlaceholders(placeholders) + "))"
	}
	query += " ORDER BY f.rank, e.created_at DESC LIMIT ?"
	args = append(args, q.TopK)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	entries := make([]*MemoryEntry, 0, len(ids))
	for _, id := range ids {
		entry, err := s.GetMemory(id)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
```

**Step 4:** Run `make test`. Expected: PASS.

**Step 5:** `git add internal/store && git commit -m "feat: keyword search over memory"`

---

### Task 5: Use it in memory_query

**Files:**
- Modify: `internal/mcpserver/query.go`
- Modify: `cmd/hivemindd/main.go` (`memory_query` description)
- Test: `internal/mcpserver/query_test.go`

**Step 1: Write the failing test**

```go
func TestMemoryQuery_FindsBySharedWords(t *testing.T) {
	s := openMCPTestStore(t)
	srv := New(s, embedding.NewHashProvider(8))
	if _, err := srv.handleMemoryWrite(context.Background(), MemoryWriteInput{
		Scope: "user", Content: "the release build needs cgo", Source: "h",
	}); err != nil {
		t.Fatalf("write error = %v", err)
	}
	reader := New(s, countingProvider{t})
	out, err := reader.handleMemoryQuery(context.Background(), MemoryQueryInput{
		SessionID: "sess-1", Query: "how do I build a release?",
	})
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}
	if len(out.Results) != 1 {
		t.Fatalf("Results = %+v, want the one entry", out.Results)
	}
}
```

**Step 2:** Run `make test`. Expected: FAIL, `embedder must not be called`.

**Step 3:** Replace everything in `handleMemoryQuery` after the `in.Query == ""` block with:

```go
	results, err := s.store.Search(store.SearchInput{
		Text: in.Query, SessionID: in.SessionID, Tags: in.Tags, Source: in.Source, TopK: in.TopK,
	})
	if err != nil {
		return nil, err
	}
	return &MemoryQueryOutput{Results: results}, nil
```

Rename `ctx` to `_` in the signature (revive's `unused-parameter`). In the input struct's comment and `jsonschema` tag, say "keyword search: entries sharing words with the query" instead of "semantic". In `main.go`:

```go
Description: "Find memories by keyword (try several wordings) and/or exact filters"
```

**Step 4:** Run `make check`. Expected: PASS, 0 lint issues. `TestMemoryQuery_SessionIsolation` still passes; delete its now-wrong comment and pinned `queryVec`.

**Step 5:** `git commit -am "feat: memory_query searches by keyword"`

---

### Task 6: Documentation

**Files:**
- Modify: `README.md` (`memory_query`, "Embeddings", "Limitations", "Build from source", "Development")
- Modify: `docs/DESIGN.md` (new section at the end)

**Step 1:** README: free-text search is keyword search; it matches words and simple stems, not paraphrases; semantic search is #20. Note that `go build` and `go test` need `-tags sqlite_fts5`. In the `curl` and MCP examples, change nothing that still works.

**Step 2:** DESIGN.md: record that query no longer uses vectors, that `memory_write` still stores them for #20 to replace, the triggers and backfill, and the upgrade note above.

**Step 3:** Run `make check && make build`, then a smoke test against a throwaway database:

```bash
HIVEMIND_PORT=0 HIVEMIND_DATA_DIR="$(mktemp -d)/t.db" HIVEMIND_CI_LOG_CLEANUP=off ./bin/hivemindd
```

(Use `./hivemindd` if #25 has not merged.) Write one memory and query it with a different sentence over `curl`, then stop that process.

**Step 4:** `git commit -am "docs: keyword search"`

**Done when:** the PR's CI passes on all four platforms.
