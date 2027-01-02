package store

import (
	"fmt"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
)

// modelDim is the size of a model vector. The store imports nothing else of this
// module, so it is stated here as well as in internal/embedding.
const modelDim = 384

// modelSchema holds the local model's vectors, apart from memory_vectors, which
// keeps what callers and earlier versions stored. An ordinary table, so that the
// triggers also work for a daemon that knows nothing of it. Keyed by entry id,
// since rowids can change.
var modelSchema = fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS memory_model_vectors (
    entry_id    TEXT PRIMARY KEY,
    model       TEXT NOT NULL,
    revision    TEXT NOT NULL,
    embedding   BLOB NOT NULL CHECK (length(embedding) = %d)
);

CREATE TRIGGER IF NOT EXISTS memory_model_vectors_delete AFTER DELETE ON memory_entries BEGIN
    DELETE FROM memory_model_vectors WHERE entry_id = old.id;
END;

CREATE TRIGGER IF NOT EXISTS memory_model_vectors_update AFTER UPDATE OF content ON memory_entries BEGIN
    DELETE FROM memory_model_vectors WHERE entry_id = old.id;
END;
`, modelDim*4)

// Model names what made a vector.
type Model struct {
	ID       string
	Revision string
}

// SetModelVector stores the vector of content for the entry id. It does nothing
// if the entry has since been deleted or holds other content.
func (s *Store) SetModelVector(id, content string, m Model, vec []float32) error {
	if len(vec) != modelDim {
		return fmt.Errorf("model vector has %d values, want %d", len(vec), modelDim)
	}
	blob, err := sqlite_vec.SerializeFloat32(vec)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT OR REPLACE INTO memory_model_vectors (entry_id, model, revision, embedding)
		 SELECT id, ?, ?, ? FROM memory_entries WHERE id = ? AND content = ?`,
		m.ID, m.Revision, blob, id, content,
	)
	return err
}

// Unembedded is an entry with no vector from the model asked about.
type Unembedded struct {
	RowID   int64
	ID      string
	Content string
}

// ListUnembedded returns up to limit entries after the given rowid that have no
// vector from m, in rowid order.
func (s *Store) ListUnembedded(m Model, after int64, limit int) ([]Unembedded, error) {
	rows, err := s.db.Query(
		`SELECT e.rowid, e.id, e.content FROM memory_entries e
		 WHERE e.rowid > ? AND NOT EXISTS (SELECT 1 FROM memory_model_vectors v
		     WHERE v.entry_id = e.id AND v.model = ? AND v.revision = ?)
		 ORDER BY e.rowid LIMIT ?`,
		after, m.ID, m.Revision, limit,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []Unembedded
	for rows.Next() {
		var u Unembedded
		if err := rows.Scan(&u.RowID, &u.ID, &u.Content); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
