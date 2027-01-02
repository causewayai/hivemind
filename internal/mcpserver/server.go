// Package mcpserver implements the MCP tool handlers (memory_write,
// memory_query, list_scopes) that back the Local Edition daemon.
package mcpserver

import (
	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/semantic"
	"github.com/causewayai/hivemind/internal/store"
)

// Server holds the dependencies shared by all MCP tool handlers.
type Server struct {
	store *store.Store
	index semantic.Index
}

// New constructs a Server backed by the given store and embedding provider,
// which may be nil to search by keyword only.
func New(s *store.Store, embedder embedding.Provider) *Server {
	return &Server{store: s, index: semantic.Index{Store: s, Embedder: embedder}}
}
