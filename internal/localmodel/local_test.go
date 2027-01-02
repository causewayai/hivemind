package localmodel

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
)

func TestInputsCutAtTheModelsLimit(t *testing.T) {
	long := make([]int, 300)
	for i := range long {
		long[i] = i + 1
	}
	ids, mask, types := inputs(append(long, 0, 0))
	if len(ids) != maxTokens || len(mask) != maxTokens || len(types) != maxTokens || ids[maxTokens-1] != 300 || ids[maxTokens-2] != maxTokens-1 {
		t.Errorf("%d ids ending %v", len(ids), ids[len(ids)-2:])
	}
	if ids, _, _ := inputs([]int{101, 102, 0, 0}); !slices.Equal(ids, []int64{101, 102}) {
		t.Errorf("padding kept: %v", ids)
	}
}

func TestPoolIsTheMeanAtLengthOne(t *testing.T) {
	got := pool([]float32{1, 0, 5, 8}, 2)
	if want := []float64{0.6, 0.8}; math.Abs(float64(got[0])-want[0]) > 1e-6 || math.Abs(float64(got[1])-want[1]) > 1e-6 {
		t.Errorf("pool = %v, want %v", got, want)
	}
}

func TestWithoutFilesNothingIsLoaded(t *testing.T) {
	l := New(embedding.MiniLM, t.TempDir())
	if loaded, err := l.Load(); loaded || err != nil {
		t.Fatalf("Load = %v, %v", loaded, err)
	}
	if _, err := l.Embed(context.Background(), "x"); !errors.Is(err, embedding.ErrNoModel) {
		t.Errorf("Embed error = %v", err)
	}
}
