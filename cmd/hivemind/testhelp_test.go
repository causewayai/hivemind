package main

import (
	"io"
	"os"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/mcpserver"
	"github.com/causewayai/hivemind/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// testMCPServer builds an in-process MCP server backed by s, matching the tool
// set the real daemon exposes. Used by the CLI's connection tests.
func testMCPServer(s *store.Store, e embedding.Provider) *mcp.Server {
	srv := mcpserver.New(s, e)
	m := mcp.NewServer(&mcp.Implementation{Name: "hivemind", Version: "test"}, nil)
	mcp.AddTool(m, &mcp.Tool{Name: "memory_write"}, srv.HandleMemoryWrite)
	mcp.AddTool(m, &mcp.Tool{Name: "memory_query"}, srv.HandleMemoryQuery)
	mcp.AddTool(m, &mcp.Tool{Name: "list_scopes"}, srv.HandleListScopes)
	return m
}

// captureStd runs fn and returns what it wrote to the process's own streams.
func captureStd(t *testing.T, fn func()) (string, string) {
	t.Helper()
	files := [2]*os.File{}
	for i := range files {
		f, err := os.CreateTemp(t.TempDir(), "std")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		files[i] = f
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = files[0], files[1]
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	fn()
	var got [2]string
	for i, f := range files {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		got[i] = string(b)
	}
	return got[0], got[1]
}
