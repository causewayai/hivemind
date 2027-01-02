package store

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
)

// SearchInput configures a keyword search over session and user memory.
type SearchInput struct {
	Text      string
	SessionID string // empty means user-scope entries only
	// AllSessions searches every session's entries, for the person's own view.
	// MCP handlers must not set it.
	AllSessions bool
	Scope       string // "session" or "user"; empty means both
	Tags        []string
	Source      string
	Project     string // that project's entries plus those for all projects
	SourceType  string
	TopK        int
	// Vector is Text as embedded by Model. Without it the search is by keyword
	// alone.
	Vector []float32
	Model  Model
}

const (
	// modelMaxDistance is the L2 distance beyond which an entry is not a match.
	// Both vectors have length 1. The #19 trial's 1.0 kept 1 of 24 right
	// answers and 1.25 kept 20.
	modelMaxDistance = 1.25
	// fusionPool is how far down each ranking is read before they are combined.
	fusionPool = 50
	// fusionK damps the lead of the top ranks in reciprocal rank fusion. It is
	// small so that the best of either ranking stays near the top: with the usual
	// 60, anything in both outranks everything in only one.
	fusionK = 1
)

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

// Search returns up to TopK entries that share words with q.Text or, given
// q.Vector, are close to it in meaning, best first, from user scope and
// q.SessionID's own session scope.
func (s *Store) Search(q SearchInput) ([]*MemoryEntry, error) {
	match := matchExpression(q.Text)
	if match == "" {
		return nil, nil
	}
	if q.TopK <= 0 {
		q.TopK = 10
	}
	depth := q.TopK
	if q.Vector != nil {
		depth = max(depth, fusionPool)
	}
	filters, filterArgs := q.filters()

	args := append([]any{match}, filterArgs...)
	ids, err := s.ids(`SELECT e.id FROM memory_fts f JOIN memory_entries e ON e.rowid = f.rowid
		WHERE memory_fts MATCH ?`+filters+` ORDER BY f.rank, e.created_at DESC LIMIT ?`,
		append(args, depth)...)
	if err != nil {
		return nil, err
	}

	if q.Vector != nil {
		blob, err := sqlite_vec.SerializeFloat32(q.Vector)
		if err != nil {
			return nil, err
		}
		// Filtered before the limit, so that other projects and sessions cannot
		// crowd out results.
		args = append([]any{q.Model.ID, q.Model.Revision, blob, modelMaxDistance}, filterArgs...)
		near, err := s.ids(`SELECT e.id FROM memory_model_vectors v JOIN memory_entries e ON e.id = v.entry_id
			WHERE v.model = ? AND v.revision = ? AND vec_distance_L2(v.embedding, ?) <= ?`+filters+`
			ORDER BY vec_distance_L2(v.embedding, ?), e.created_at DESC LIMIT ?`,
			append(args, blob, depth)...)
		if err != nil {
			return nil, err
		}
		ids = fuse(ids, near)
	}
	ids = ids[:min(len(ids), q.TopK)]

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

// filters are the conditions on memory_entries e that every part of a search
// applies.
func (q SearchInput) filters() (where string, args []any) {
	// A session entry never has an empty session_id, so "" matches none.
	if !q.AllSessions {
		where += " AND (e.scope = 'user' OR (e.scope = 'session' AND e.session_id = ?))"
		args = append(args, q.SessionID)
	}
	if q.Scope != "" {
		where += " AND e.scope = ?"
		args = append(args, q.Scope)
	}
	if q.Source != "" {
		where += " AND e.source = ?"
		args = append(args, q.Source)
	}
	if q.SourceType != "" {
		where += " AND e.source_type = ?"
		args = append(args, q.SourceType)
	}
	if q.Project != "" {
		where += " AND " + projectClause
		args = append(args, q.Project)
	}
	if len(q.Tags) > 0 {
		placeholders := make([]string, len(q.Tags))
		for i, tag := range q.Tags {
			placeholders[i] = "?"
			args = append(args, tag)
		}
		where += " AND EXISTS (SELECT 1 FROM memory_tags t WHERE t.memory_id = e.id AND t.tag IN (" +
			joinPlaceholders(placeholders) + "))"
	}
	return where, args
}

// ids runs a query selecting one text column, and closes it before returning:
// there is only one connection.
func (s *Store) ids(query string, args ...any) ([]string, error) {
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
	return ids, rows.Err()
}

// fuse combines rankings by reciprocal rank fusion: an entry scores for each
// ranking it is in, more the higher it is there. Ties keep the earlier
// ranking's first.
func fuse(rankings ...[]string) []string {
	score := map[string]float64{}
	var ids []string
	for _, ranking := range rankings {
		for rank, id := range ranking {
			if _, seen := score[id]; !seen {
				ids = append(ids, id)
			}
			score[id] += 1 / float64(fusionK+rank+1)
		}
	}
	slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(score[b], score[a]) })
	return ids
}
