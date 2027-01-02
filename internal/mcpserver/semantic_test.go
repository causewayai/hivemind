package mcpserver

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// fakeModel gives chosen texts chosen directions, so that which texts are close
// in meaning is up to the test.
type fakeModel map[string]int

func (f fakeModel) Embed(_ context.Context, text string) ([]float32, error) {
	axis, ok := f[text]
	if !ok {
		return nil, errors.New("fakeModel: unknown text " + text)
	}
	v := make([]float32, 384)
	v[axis] = 1
	return v, nil
}

func queryContents(t *testing.T, srv *Server, in MemoryQueryInput) []string {
	t.Helper()
	out, err := srv.handleMemoryQuery(context.Background(), in)
	if err != nil {
		t.Fatalf("handleMemoryQuery() error = %v", err)
	}
	var got []string
	for _, e := range out.Results {
		got = append(got, e.Content)
	}
	return got
}

func write(t *testing.T, srv *Server, in MemoryWriteInput) {
	t.Helper()
	if _, err := srv.handleMemoryWrite(context.Background(), in); err != nil {
		t.Fatalf("handleMemoryWrite() error = %v", err)
	}
}

func TestMemoryQuery_ParaphraseFindsMemory(t *testing.T) {
	s := openMCPTestStore(t)
	srv := New(s, fakeModel{
		"releases ship on fridays":     0,
		"the database uses WAL mode":   1,
		"when do we publish versions?": 0,
	})
	write(t, srv, MemoryWriteInput{Content: "releases ship on fridays", Source: "h", Scope: "user"})
	write(t, srv, MemoryWriteInput{Content: "the database uses WAL mode", Source: "h", Scope: "user"})

	got := queryContents(t, srv, MemoryQueryInput{Query: "when do we publish versions?"})
	if want := []string{"releases ship on fridays"}; !slices.Equal(got, want) {
		t.Errorf("results = %q, want %q", got, want)
	}
}
