package mcpserver

import (
	"context"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/store"
)

func TestMemoryQuery_SessionIsolation(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir+"/test.db", 8)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	defer func() { _ = s.Close() }()

	provider := embedding.NewHashProvider(8)
	srv := New(s, provider)
	ctx := context.Background()

	if _, err := srv.handleMemoryWrite(ctx, MemoryWriteInput{SessionID: "sess-A", Content: "A's secret", Source: "harness-a"}); err != nil {
		t.Fatalf("write A error = %v", err)
	}
	if _, err := srv.handleMemoryWrite(ctx, MemoryWriteInput{SessionID: "sess-B", Content: "B's secret", Source: "harness-b"}); err != nil {
		t.Fatalf("write B error = %v", err)
	}
	if _, err := s.CreateMemory(store.CreateMemoryInput{
		Content: "shared team secret", Scope: "user", Source: "seed", SourceType: "harness",
	}); err != nil {
		t.Fatalf("seed user-scope entry error = %v", err)
	}

	out, err := srv.handleMemoryQuery(ctx, MemoryQueryInput{SessionID: "sess-A", Query: "secret", TopK: 10})
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}

	var sawOwn, sawOthers, sawShared bool
	for _, e := range out.Results {
		switch e.Content {
		case "A's secret":
			sawOwn = true
		case "B's secret":
			sawOthers = true
		case "shared team secret":
			sawShared = true
		}
	}
	if !sawOwn {
		t.Errorf("expected to see own session-scope entry")
	}
	if sawOthers {
		t.Errorf("must not see another session's session-scope entry")
	}
	if !sawShared {
		t.Errorf("expected to see user-scope entry")
	}
}

// noModel is a daemon whose user has not downloaded the model.
type noModel struct{}

func (noModel) Embed(context.Context, string) ([]float32, error) {
	return nil, embedding.ErrNoModel
}

// countingProvider fails the test if Embed is ever called.
type countingProvider struct{ t *testing.T }

func (p countingProvider) Embed(context.Context, string) ([]float32, error) {
	p.t.Fatalf("embedder must not be called on a structured-only query")
	return nil, nil
}

func TestMemoryQuery_StructuredOnlyByExternalID(t *testing.T) {
	s := openMCPTestStore(t)
	writer := New(s, embedding.NewHashProvider(8))
	if _, err := writer.handleMemoryWrite(context.Background(), MemoryWriteInput{
		Content: "cached run 1", Source: "github-actions",
		Scope: "user", SourceType: "etl", ExternalID: "o/r#1",
	}); err != nil {
		t.Fatalf("seed write error = %v", err)
	}

	reader := New(s, countingProvider{t})
	out, err := reader.handleMemoryQuery(context.Background(), MemoryQueryInput{
		SessionID: "sess-1", ExternalID: "o/r#1", Source: "github-actions", TopK: 10,
	})
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}
	if len(out.Results) != 1 || out.Results[0].Content != "cached run 1" {
		t.Fatalf("Results = %+v, want the one cached entry", out.Results)
	}
}

func TestMemoryQuery_StructuredOnlyRespectsSessionIsolation(t *testing.T) {
	s := openMCPTestStore(t)
	w := New(s, embedding.NewHashProvider(8))
	if _, err := w.handleMemoryWrite(context.Background(), MemoryWriteInput{
		SessionID: "sess-B", Content: "B private", Source: "hb", Tags: []string{"k:v"},
	}); err != nil {
		t.Fatalf("write error = %v", err)
	}
	r := New(s, countingProvider{t})
	out, err := r.handleMemoryQuery(context.Background(), MemoryQueryInput{
		SessionID: "sess-A", Tags: []string{"k:v"}, TopK: 10,
	})
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}
	for _, e := range out.Results {
		if e.Content == "B private" {
			t.Fatal("structured query leaked another session's session-scope entry")
		}
	}
}

func TestMemoryQuery_StructuredMissIsEmptyNotError(t *testing.T) {
	s := openMCPTestStore(t)
	r := New(s, countingProvider{t})
	out, err := r.handleMemoryQuery(context.Background(), MemoryQueryInput{
		SessionID: "sess-1", ExternalID: "o/r#nope", TopK: 10,
	})
	if err != nil {
		t.Fatalf("miss must not error, got %v", err)
	}
	if len(out.Results) != 0 {
		t.Fatalf("expected no results, got %+v", out.Results)
	}
}

func TestMemoryQuery_EmptySessionIDSeesNoSessionEntries(t *testing.T) {
	s := openMCPTestStore(t)
	w := New(s, embedding.NewHashProvider(8))
	if _, err := w.handleMemoryWrite(context.Background(), MemoryWriteInput{
		SessionID: "sess-B", Content: "B private", Source: "hb",
	}); err != nil {
		t.Fatalf("write error = %v", err)
	}
	out, err := w.handleMemoryQuery(context.Background(), MemoryQueryInput{SessionID: ""})
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}
	if len(out.Results) != 0 {
		t.Fatalf("leaked session-scope entries: %+v", out.Results)
	}
}

func TestMemoryQuery_FindsBySharedWords(t *testing.T) {
	s := openMCPTestStore(t)
	srv := New(s, embedding.NewHashProvider(8))
	if _, err := srv.handleMemoryWrite(context.Background(), MemoryWriteInput{
		Scope: "user", Content: "the release build needs cgo", Source: "h",
	}); err != nil {
		t.Fatalf("write error = %v", err)
	}
	reader := New(s, noModel{})
	out, err := reader.handleMemoryQuery(context.Background(), MemoryQueryInput{
		SessionID: "sess-1", Query: "how do I build a release?",
	})
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}
	if len(out.Results) != 1 {
		t.Fatalf("Results = %+v, want the one entry", out.Results)
	}
}
