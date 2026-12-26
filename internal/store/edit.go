package store

import (
	"errors"
	"time"

	sqlite3 "github.com/mattn/go-sqlite3"
)

// ErrExists means user scope already holds an entry with the same source and
// external id.
var ErrExists = errors.New("user memory already has an entry with that source and external id")

// EditTags adds and removes tags on an entry, in one transaction.
func (s *Store) EditTags(id string, add, remove []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, tag := range add {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO memory_tags (memory_id, tag) VALUES (?, ?)`, id, tag); err != nil {
			return err
		}
	}
	for _, tag := range remove {
		if _, err := tx.Exec(`DELETE FROM memory_tags WHERE memory_id = ? AND tag = ?`, id, tag); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE memory_entries SET updated_at = ? WHERE id = ?`, now(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// Promote moves a session entry to user scope. A user entry is left as it is.
func (s *Store) Promote(id string) error {
	_, err := s.db.Exec(
		`UPDATE memory_entries SET scope = 'user', session_id = NULL, updated_at = ?
		 WHERE id = ? AND scope = 'session'`, now(), id)
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique {
		return ErrExists
	}
	return err
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }
