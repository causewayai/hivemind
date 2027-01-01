// Package keyword scores the daemon's own keyword search on eval.Pairs, as the
// baseline any model has to beat.
package keyword

import (
	"path/filepath"

	"github.com/causewayai/hivemind/internal/store"
	"github.com/causewayai/hivemind/trial/embedding/eval"
)

// Evaluate writes the memories to a store in dir and searches it.
func Evaluate(dir string) (eval.Report, error) {
	var r eval.Report
	s, err := store.Open(filepath.Join(dir, "keyword.db"), 4)
	if err != nil {
		return r, err
	}
	defer func() { _ = s.Close() }()

	ids := make([]string, len(eval.Pairs))
	for i, pair := range eval.Pairs {
		entry, err := s.CreateMemory(store.CreateMemoryInput{Content: pair.Memory, Scope: "user", Source: "trial", SourceType: "harness"})
		if err != nil {
			return r, err
		}
		ids[i] = entry.ID
	}
	for i, pair := range eval.Pairs {
		found, err := s.Search(store.SearchInput{Text: pair.Query, TopK: len(eval.Pairs)})
		if err != nil {
			return r, err
		}
		rank := 0
		for n, entry := range found {
			if entry.ID == ids[i] {
				rank = n + 1
				break
			}
		}
		r.Ranks = append(r.Ranks, rank)
	}
	r.Score()
	return r, nil
}
