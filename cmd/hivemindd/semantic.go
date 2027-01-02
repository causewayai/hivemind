package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/causewayai/hivemind/internal/localmodel"
	"github.com/causewayai/hivemind/internal/semantic"
	"github.com/causewayai/hivemind/internal/store"
)

const (
	// modelInterval is how often the daemon looks for the model, and for
	// entries still to embed.
	modelInterval = 5 * time.Second
	// maxModelInterval is the longest it waits after failing repeatedly.
	maxModelInterval = 5 * time.Minute
)

// runSemantic loads the model once its files appear, and embeds what has no
// vector, until ctx ends. It never downloads anything. What is failing is kept
// in errorFile, for `hivemind daemon status`.
func runSemantic(ctx context.Context, s *store.Store, model *localmodel.Local, errorFile string) {
	index := semantic.Index{Store: s, Embedder: model}
	var loaded bool
	health := semanticHealth{errorFile: errorFile}
	health.record(nil) // what an earlier run left
	for {
		ok, err := model.Load()
		if ok {
			if !loaded {
				loaded = true
				log.Print("semantic search is on")
			}
			err = index.Backfill(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(health.record(err)):
		}
	}
}

// semanticHealth follows the outcome of each pass.
type semanticHealth struct {
	errorFile string
	failed    string // the last error logged, not to repeat it every pass
	wait      time.Duration
}

// record notes the outcome of a pass and returns how long to wait before the
// next, longer each time it fails.
func (h *semanticHealth) record(err error) time.Duration {
	if err == nil {
		h.failed, h.wait = "", modelInterval
		_ = os.Remove(h.errorFile)
		return h.wait
	}
	h.wait = min(max(2*h.wait, modelInterval), maxModelInterval)
	if msg := err.Error(); msg != h.failed {
		h.failed = msg
		log.Printf("semantic search: %v", err)
		// Only for status to read: the log has it too.
		_ = os.WriteFile(h.errorFile, []byte(msg), 0o600)
	}
	return h.wait
}
