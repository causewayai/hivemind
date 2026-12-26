package mcpserver

import (
	"context"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
)

func TestMemoryQuery_ResultsCarryNoHiddenText(t *testing.T) {
	s := openMCPTestStore(t)
	srv := New(s, embedding.NewHashProvider(8))
	const tag = "\U000E0041"
	if _, err := srv.handleMemoryWrite(context.Background(), MemoryWriteInput{
		Scope: "user", Content: "harmless" + tag, Source: "h" + tag, Tags: []string{"t" + tag},
	}); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]MemoryQueryInput{
		"search": {Query: "harmless"}, "list": {},
	} {
		out, err := srv.handleMemoryQuery(context.Background(), in)
		if err != nil || len(out.Results) != 1 {
			t.Fatalf("%s: %+v, %v", name, out, err)
		}
		e := out.Results[0]
		if e.Content != "harmless" || e.Source != "h" || e.Tags[0] != "t" {
			t.Errorf("%s: content %q source %q tags %q", name, e.Content, e.Source, e.Tags)
		}
	}
}
