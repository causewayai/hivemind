package main

import (
	"context"
	"log"
	"time"

	"github.com/causewayai/hivemind/internal/localmodel"
	"github.com/causewayai/hivemind/internal/semantic"
	"github.com/causewayai/hivemind/internal/store"
)

// modelInterval is how often the daemon looks for the model, and for entries
// still to embed.
const modelInterval = 5 * time.Second

// runSemantic loads the model once its files appear, and embeds what has no
// vector, until ctx ends. It never downloads anything.
func runSemantic(ctx context.Context, s *store.Store, model *localmodel.Local) {
	index := semantic.Index{Store: s, Embedder: model}
	tick := time.NewTicker(modelInterval)
	defer tick.Stop()
	var loaded bool
	var failed string // the last error logged, not to repeat it every tick
	for {
		ok, err := model.Load()
		if ok {
			if !loaded {
				loaded = true
				log.Print("semantic search is on")
			}
			err = index.Backfill(ctx)
		}
		if err != nil && ctx.Err() == nil && err.Error() != failed {
			failed = err.Error()
			log.Printf("semantic search: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
