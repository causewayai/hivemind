package mcpserver

import (
	"context"

	"github.com/causewayai/hivemind/internal/store"
	"github.com/causewayai/hivemind/internal/textsafe"
)

// MemoryQueryInput is the memory_query tool's input schema. Read-only; never a
// write path.
//
// A non-empty Query is a search by keyword and, with the local model, by
// meaning, best match first.
//
// When Query is empty the daemon runs a structured-only lookup (no text
// matching): results are the entries matching the
// external_id / tags / source filters, newest first. This is the "do I already
// have run X cached?" path — see the CI log ingestion design doc.
type MemoryQueryInput struct {
	SessionID  string   `json:"session_id,omitempty" jsonschema:"the calling harness's session identifier; without it only user-scope memories are returned"`
	Query      string   `json:"query,omitempty" jsonschema:"free text to search for: matches entries sharing words with it, or close in meaning when the local model is installed; omit for an exact structured lookup"`
	Tags       []string `json:"tags,omitempty"`
	Source     string   `json:"source,omitempty"`
	ExternalID string   `json:"external_id,omitempty" jsonschema:"exact ETL key match; only honored on a structured-only query (no free text)"`
	TopK       int      `json:"top_k,omitempty"`
	Project    string   `json:"project,omitempty" jsonschema:"limit to this repository (as printed by hivemind project) plus memories that apply everywhere"`
}

// MemoryQueryOutput is the memory_query tool's output.
type MemoryQueryOutput struct {
	Results []*store.MemoryEntry `json:"results"`
}

func (s *Server) handleMemoryQuery(ctx context.Context, in MemoryQueryInput) (*MemoryQueryOutput, error) {
	out, err := s.query(ctx, in)
	if err != nil {
		return nil, err
	}
	// Every result leaves through here, so none carries text a person cannot see.
	for _, e := range out.Results {
		e.Content, e.Source = textsafe.Clean(e.Content), textsafe.Clean(e.Source)
		e.Project, e.ExternalID = textsafe.Clean(e.Project), textsafe.Clean(e.ExternalID)
		for i, t := range e.Tags {
			e.Tags[i] = textsafe.Clean(t)
		}
	}
	return out, nil
}

func (s *Server) query(ctx context.Context, in MemoryQueryInput) (*MemoryQueryOutput, error) {
	if in.TopK <= 0 {
		in.TopK = 10
	}

	if in.Query == "" {
		return s.structuredQuery(in)
	}

	results, err := s.index.Search(ctx, store.SearchInput{
		Text: in.Query, SessionID: in.SessionID, Tags: in.Tags, Source: in.Source, TopK: in.TopK,
		Project: in.Project,
	})
	if err != nil {
		return nil, err
	}
	return &MemoryQueryOutput{Results: results}, nil
}

// structuredQuery serves the no-free-text path: exact filters, newest first,
// same session-isolation rule as keyword search (own session scope + all
// user scope).
func (s *Server) structuredQuery(in MemoryQueryInput) (*MemoryQueryOutput, error) {
	// ListMemories reads an empty SessionID as "any session", so only ask for
	// session entries when the caller has one.
	var own []*store.MemoryEntry
	if in.SessionID != "" {
		var err error
		own, err = s.store.ListMemories(store.ListFilter{
			Scope: "session", SessionID: in.SessionID,
			Tags: in.Tags, Source: in.Source, ExternalID: in.ExternalID, Limit: in.TopK,
			Project: in.Project,
		})
		if err != nil {
			return nil, err
		}
	}
	shared, err := s.store.ListMemories(store.ListFilter{
		Scope: "user",
		Tags:  in.Tags, Source: in.Source, ExternalID: in.ExternalID, Limit: in.TopK,
		Project: in.Project,
	})
	if err != nil {
		return nil, err
	}
	own = append(own, shared...)
	if len(own) > in.TopK {
		own = own[:in.TopK]
	}
	return &MemoryQueryOutput{Results: own}, nil
}
