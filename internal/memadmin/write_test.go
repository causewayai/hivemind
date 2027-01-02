package memadmin

import (
	"context"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/memapi"
	"github.com/causewayai/hivemind/internal/store"
)

func TestAddTagDelete(t *testing.T) {
	_, c := setup(t)
	ctx := context.Background()

	e, err := c.Add(ctx, memapi.NewEntry{Content: "friday deploys", Project: "p", Tags: []string{"a"}})
	if err != nil || e.Scope != "user" || e.Source != "cli" || e.Project != "p" {
		t.Fatalf("Add = %+v, %v", e, err)
	}
	if _, err := c.Add(ctx, memapi.NewEntry{Content: "  "}); err == nil {
		t.Error("empty content accepted")
	}

	got, err := c.Tag(ctx, e.ID[:8], []string{"b", "a"}, nil)
	slices.Sort(got.Tags)
	if err != nil || !slices.Equal(got.Tags, []string{"a", "b"}) {
		t.Fatalf("Tag add = %q, %v", got.Tags, err)
	}
	got, err = c.Tag(ctx, e.ID, nil, []string{"a"})
	if err != nil || !slices.Equal(got.Tags, []string{"b"}) {
		t.Fatalf("Tag remove = %q, %v", got.Tags, err)
	}

	if _, err := c.Delete(ctx, e.ID[:3]); err == nil {
		t.Error("deleted by a 3-character id")
	}
	gone, err := c.Delete(ctx, e.ID[:8])
	if err != nil || gone.ID != e.ID {
		t.Fatalf("Delete = %+v, %v", gone, err)
	}
	for name, f := range map[string]memapi.Filter{"list": {}, "search": {Text: "friday"}} {
		if left, err := c.List(ctx, f); err != nil || len(left) != 0 {
			t.Errorf("%s after delete: %+v, %v", name, left, err)
		}
	}
}

func TestPromote(t *testing.T) {
	s, c := setup(t)
	ctx := context.Background()
	e := add(t, s, "worth keeping", "session", "a")

	got, err := c.Promote(ctx, e.ID)
	if err != nil || got.Scope != "user" || got.SessionID != "" {
		t.Fatalf("Promote = %+v, %v", got, err)
	}
	if _, err := c.Promote(ctx, e.ID); err != nil {
		t.Errorf("promoting twice: %v", err)
	}
	found, err := s.Search(store.SearchInput{Text: "keeping", SessionID: "another"})
	if err != nil || len(found) != 1 {
		t.Errorf("another session sees %d entries, %v", len(found), err)
	}
}

func TestPromote_ExternalIDAlreadyShared(t *testing.T) {
	s, c := setup(t)
	mk := func(scope, session string) *store.MemoryEntry {
		e, err := s.CreateMemory(store.CreateMemoryInput{
			Content: "x", Scope: scope, SessionID: session, Source: "t", SourceType: "etl", ExternalID: "k",
		})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	mk("user", "")
	if _, err := c.Promote(context.Background(), mk("session", "a").ID); err == nil {
		t.Error("promotion over an existing entry succeeded")
	}
}

type sameMeaning struct{}

func (sameMeaning) Embed(context.Context, string) ([]float32, error) {
	v := make([]float32, embedding.Dim)
	v[0] = 1
	return v, nil
}

func TestAddedMemoryIsFoundByMeaning(t *testing.T) {
	s, err := store.Open(t.TempDir()+"/test.db", 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ts := httptest.NewServer(NewHandler(s, sameMeaning{}))
	t.Cleanup(ts.Close)
	c := memapi.Client{Base: ts.URL}

	if _, err := c.Add(context.Background(), memapi.NewEntry{Content: "releases ship on fridays"}); err != nil {
		t.Fatal(err)
	}
	found, err := c.List(context.Background(), memapi.Filter{Text: "when do we publish?"})
	if err != nil || len(found) != 1 {
		t.Fatalf("search = %+v, %v", found, err)
	}
}
