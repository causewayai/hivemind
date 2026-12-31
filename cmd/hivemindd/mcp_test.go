package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectTestDaemon(t *testing.T) func(name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	s, err := store.Open(t.TempDir()+"/test.db", 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	srv := buildMCPServer(s, embedding.NewHashProvider(8))
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(ts.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: ts.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return func(name string, args map[string]any) *mcp.CallToolResult {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
}

func TestMCP_SessionIDOnlyRequiredForSessionWrites(t *testing.T) {
	call := connectTestDaemon(t)

	if res := call("memory_write", map[string]any{"content": "x", "source": "t", "scope": "user"}); res.IsError {
		t.Errorf("user write without session_id failed: %+v", res.Content[0])
	}
	if res := call("memory_write", map[string]any{"content": "x", "source": "t"}); !res.IsError {
		t.Error("session write without session_id succeeded")
	}
}

func TestMCP_QueryWithoutSessionIDReturnsOnlyUserMemories(t *testing.T) {
	call := connectTestDaemon(t)
	call("memory_write", map[string]any{"content": "shared note", "source": "t", "scope": "user"})
	call("memory_write", map[string]any{"content": "private note", "source": "t", "session_id": "s"})

	for name, args := range map[string]map[string]any{
		"keyword":    {"query": "note"},
		"structured": {},
	} {
		res := call("memory_query", args)
		raw, _ := json.Marshal(res.StructuredContent)
		if res.IsError || !strings.Contains(string(raw), "shared note") || strings.Contains(string(raw), "private note") {
			t.Errorf("%s: error = %v, results = %s", name, res.IsError, raw)
		}
	}
}

func TestMCP_QueryResultsAreSnakeCase(t *testing.T) {
	call := connectTestDaemon(t)
	call("memory_write", map[string]any{"session_id": "s", "content": "hello", "source": "t", "tags": []string{"a"}})

	res := call("memory_query", map[string]any{"session_id": "s"})
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Results) != 1 {
		t.Fatalf("results = %s, err = %v", raw, err)
	}
	for _, key := range []string{
		"id", "content", "scope", "session_id", "source", "source_type",
		"external_id", "tags", "created_at", "updated_at",
	} {
		if _, ok := out.Results[0][key]; !ok {
			t.Errorf("missing %q in %s", key, raw)
		}
	}
}

func TestMCP_Project(t *testing.T) {
	call := connectTestDaemon(t)
	for _, p := range []string{"github.com/o/one", "github.com/o/two"} {
		call("memory_write", map[string]any{"content": p, "source": "t", "scope": "user", "project": p})
	}
	res := call("memory_query", map[string]any{"session_id": "s", "project": "github.com/o/one"})
	raw, _ := json.Marshal(res.StructuredContent)
	if res.IsError || !strings.Contains(string(raw), "o/one") || strings.Contains(string(raw), "o/two") {
		t.Fatalf("results = %s", raw)
	}
}
