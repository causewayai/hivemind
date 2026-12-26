package store

import (
	"errors"
	"fmt"
)

var (
	// ErrNotFound means no memory has the id asked for.
	ErrNotFound = errors.New("no memory with that id")
	// ErrAmbiguous means an id prefix matches more than one memory.
	ErrAmbiguous = errors.New("more than one memory starts with that id; use more of it")
)

// ResolveID returns the full id of the one memory whose id starts with prefix.
func (s *Store) ResolveID(prefix string) (string, error) {
	if prefix == "" {
		return "", ErrNotFound
	}
	// substr rather than LIKE, so that % and _ are ordinary characters.
	rows, err := s.db.Query(
		`SELECT id FROM memory_entries WHERE substr(id, 1, length(?1)) = ?1 LIMIT 2`, prefix)
	if err != nil {
		return "", fmt.Errorf("resolving id: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(ids) {
	case 0:
		return "", ErrNotFound
	case 1:
		return ids[0], nil
	default:
		return "", ErrAmbiguous
	}
}
