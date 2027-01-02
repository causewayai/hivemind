package memadmin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/memapi"
	"github.com/causewayai/hivemind/internal/store"
)

func setup(t *testing.T) (*store.Store, memapi.Client) {
	t.Helper()
	s, err := store.Open(t.TempDir()+"/test.db", 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ts := httptest.NewServer(NewHandler(s, nil))
	t.Cleanup(ts.Close)
	return s, memapi.Client{Base: ts.URL}
}

func add(t *testing.T, s *store.Store, content, scope, session string) *store.MemoryEntry {
	t.Helper()
	e, err := s.CreateMemory(store.CreateMemoryInput{
		Content: content, Scope: scope, SessionID: session, Source: "t", SourceType: "harness",
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestListSearchShow_CoverEverySession(t *testing.T) {
	s, c := setup(t)
	ctx := context.Background()
	a := add(t, s, "alpha note", "session", "a")
	add(t, s, "beta note", "session", "b")
	add(t, s, "shared note", "user", "")

	for name, f := range map[string]memapi.Filter{"list": {}, "search": {Text: "note"}} {
		got, err := c.List(ctx, f)
		if err != nil || len(got) != 3 {
			t.Errorf("%s: %d entries, %v", name, len(got), err)
		}
	}
	got, err := c.List(ctx, memapi.Filter{Text: "note", Scope: "user"})
	if err != nil || len(got) != 1 {
		t.Errorf("scope filter: %+v, %v", got, err)
	}
	e, err := c.Get(ctx, a.ID[:8])
	if err != nil || e.ID != a.ID || e.Content != "alpha note" {
		t.Errorf("Get by prefix = %+v, %v", e, err)
	}
	if _, err := c.Get(ctx, "zzzz"); err == nil || !strings.Contains(err.Error(), "no memory") {
		t.Errorf("missing id: %v", err)
	}
	if _, err := c.Get(ctx, "%"); err == nil {
		t.Error("a wildcard matched")
	}
}

func TestGuard_RefusesBrowsers(t *testing.T) {
	_, c := setup(t)
	for name, change := range map[string]func(*http.Request){
		"origin":    func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		"host":      func(r *http.Request) { r.Host = "evil.example:80" },
		"no header": func(r *http.Request) { r.Header.Del(memapi.Header) },
	} {
		req, err := http.NewRequest(http.MethodGet, c.Base+memapi.Path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(memapi.Header, "1")
		change(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %s, want 403", name, res.Status)
		}
	}
}
