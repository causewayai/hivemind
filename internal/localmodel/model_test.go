//go:build modelfiles

// These tests run the real model, so they need its files: `make model-check`.
// They are apart from `make test`, which needs no network, and fail, not skip,
// without the files.
package localmodel

import (
	"context"
	"encoding/json"
	"flag"
	"math"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
)

var update = flag.Bool("update", false, "rewrite this processor type's expected vectors")

// The int8 model's vectors differ a little between processor types, equally far
// from the full-precision model's, so each type has its own record.
var golden = "testdata/vectors_" + runtime.GOARCH + ".json"

var fixed = []string{
	"deploys happen on tuesdays",
	"When do we ship new versions?",
	"Ünïcode, punctuation!? and CamelCase in internal/store/search.go:42",
	strings.Repeat("the linter must be rebuilt after a toolchain upgrade ", 60),
}

func load(t *testing.T) *Local {
	t.Helper()
	models := os.Getenv("HIVEMIND_MODEL_DIR")
	l := New(embedding.MiniLM, models)
	if loaded, err := l.Load(); !loaded || err != nil {
		t.Fatalf("no model under %q (%v): run `hivemind model download` and set HIVEMIND_MODEL_DIR", models, err)
	}
	return l
}

func embed(t *testing.T, l *Local, text string) []float32 {
	t.Helper()
	v, err := l.Embed(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A change here means stored vectors no longer compare with new ones: a GoMLX
// upgrade that causes it needs more than a new file.
func TestVectorsHaveNotChanged(t *testing.T) {
	l := load(t)
	var got [][]float32
	for _, text := range fixed {
		got = append(got, embed(t, l, text))
	}
	if *update {
		b, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	var want [][]float32
	if err := json.Unmarshal(b, &want); err != nil || len(want) != len(fixed) {
		t.Fatalf("%s: %d vectors, %v", golden, len(want), err)
	}
	for i := range fixed {
		if len(got[i]) != embedding.Dim || len(want[i]) != embedding.Dim {
			t.Fatalf("input %d: %d values, recorded %d", i, len(got[i]), len(want[i]))
		}
		for j := range got[i] {
			if math.Abs(float64(got[i][j]-want[i][j])) > 1e-4 {
				t.Errorf("input %d, value %d: %v, recorded %v", i, j, got[i][j], want[i][j])
				break
			}
		}
	}
}
