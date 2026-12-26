package store

import (
	"fmt"
	"sync"
	"testing"
)

// Agents share one daemon, so writes and reads arrive together.
func TestParallelWritesAndReads(t *testing.T) {
	s := openTestStore(t, 8)
	const writers, each = 4, 25

	var wg sync.WaitGroup
	errs := make(chan error, writers*each*2)
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				if _, err := s.CreateMemory(CreateMemoryInput{
					Content: fmt.Sprintf("note %d %d", w, i), Scope: "user", Source: "t",
					SourceType: "harness", Embedding: make([]float32, 8),
				}); err != nil {
					errs <- err
				}
				if _, err := s.ListMemories(ListFilter{Limit: 5}); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)

	failed := 0
	var first error
	for err := range errs {
		if failed++; first == nil {
			first = err
		}
	}
	if failed > 0 {
		t.Fatalf("%d operations failed, first: %v", failed, first)
	}
	got, err := s.ListMemories(ListFilter{})
	if err != nil || len(got) != writers*each {
		t.Fatalf("stored %d, want %d (%v)", len(got), writers*each, err)
	}
}
