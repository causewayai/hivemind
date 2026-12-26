package store

import (
	"strings"
	"unicode"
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
		WHERE memory_fts MATCH ?`
	args := []any{match}
	if !q.AllSessions {
		query += " AND (e.scope = 'user' OR (e.scope = 'session' AND e.session_id = ?))"
		args = append(args, q.SessionID)
	}
	if q.Scope != "" {
		query += " AND e.scope = ?"
		args = append(args, q.Scope)
	}
	if q.Source != "" {
		query += " AND e.source = ?"
		args = append(args, q.Source)
	}
	if q.SourceType != "" {
		query += " AND e.source_type = ?"
		args = append(args, q.SourceType)
	}
	if q.Project != "" {
		query += " AND " + projectClause
		args = append(args, q.Project)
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
