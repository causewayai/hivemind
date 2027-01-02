// Package embedding defines the pluggable embedding-provider interface used
// by the daemon to convert freeform text into vectors for semantic search.
package embedding

import "context"

// Provider generates an embedding vector for freeform text. ctx carries
// cancellation/timeout for providers that call out over the network (see
// HashProvider for a non-network stand-in).
//
// A caller (harness) may also supply a precomputed vector when writing a memory.
// It is stored, but not searched: it cannot be compared with the local model's.
type Provider interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}
