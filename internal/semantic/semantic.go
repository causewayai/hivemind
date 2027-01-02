// Package semantic joins the store to the local embedding model. Everything in
// it falls back to keywords when the model is not there.
package semantic

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/store"
)

const backfillBatch = 32

// Index embeds what is written to Store and what is searched for.
type Index struct {
	Store    *store.Store
	Embedder embedding.Provider // nil, or returning ErrNoModel, means no model
}

func model() store.Model {
	return store.Model{ID: embedding.MiniLM.ID, Revision: embedding.MiniLM.Revision}
}

// embed returns nil, having said why unless there is simply no model, when text
// cannot be embedded.
func (ix Index) embed(ctx context.Context, text string) []float32 {
	if ix.Embedder == nil {
		return nil
	}
	vec, err := ix.Embedder.Embed(ctx, text)
	if err == nil && len(vec) != embedding.Dim {
		err = errors.New("wrong vector size")
	}
	if err != nil {
		if !errors.Is(err, embedding.ErrNoModel) {
			log.Printf("semantic: embedding failed, using keywords: %v", err)
		}
		return nil
	}
	return vec
}

// Search is Store.Search with q.Text's meaning added.
func (ix Index) Search(ctx context.Context, q store.SearchInput) ([]*store.MemoryEntry, error) {
	q.Vector, q.Model = ix.embed(ctx, q.Text), model()
	return ix.Store.Search(q)
}

// Add embeds a stored entry. The entry is already saved, so a failure is only
// logged: Backfill will try again.
func (ix Index) Add(ctx context.Context, e *store.MemoryEntry) {
	vec := ix.embed(ctx, e.Content)
	if vec == nil {
		return
	}
	if err := ix.Store.SetModelVector(e.ID, e.Content, model(), vec); err != nil {
		log.Printf("semantic: %v", err)
	}
}

// Backfill embeds the entries with no vector from the model, outside any
// transaction so that the store stays free meanwhile. It stops when ctx ends or
// there is no model. An entry that fails is left for the next call, and the
// first such failure returned.
func (ix Index) Backfill(ctx context.Context) error {
	if ix.Embedder == nil {
		return nil
	}
	var after int64
	var failed error
	for {
		pending, err := ix.Store.ListUnembedded(model(), after, backfillBatch)
		if err != nil {
			return err
		}
		if len(pending) == 0 {
			return failed
		}
		for _, u := range pending {
			after = u.RowID
			vec, err := ix.Embedder.Embed(ctx, u.Content)
			if ctx.Err() != nil || errors.Is(err, embedding.ErrNoModel) {
				return ctx.Err()
			}
			if err != nil {
				if failed == nil {
					failed = fmt.Errorf("entry %s: %w", u.ID, err)
				}
				continue
			}
			if err := ix.Store.SetModelVector(u.ID, u.Content, model(), vec); err != nil {
				return err
			}
		}
	}
}
