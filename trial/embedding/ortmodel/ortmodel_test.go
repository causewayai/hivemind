package ortmodel

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/causewayai/hivemind/trial/embedding/eval"
	"github.com/causewayai/hivemind/trial/embedding/gomodel"
	"github.com/causewayai/hivemind/trial/embedding/models"
)

// The two runtimes must give the same vectors, or the quality measured with one
// says nothing about the other.
func TestONNXRuntimeAgreesWithPureGo(t *testing.T) {
	root, library := os.Getenv("HIVEMIND_TRIAL_MODELS"), os.Getenv("HIVEMIND_TRIAL_ORT")
	if root == "" || library == "" {
		t.Fatal("set HIVEMIND_TRIAL_MODELS (see fetch.sh) and HIVEMIND_TRIAL_ORT (the ONNX Runtime 1.23.2 library)")
	}
	dir := filepath.Join(root, models.MiniLM.Name)
	native, err := New(library, dir, models.MiniLM, "")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	pure, err := gomodel.New(dir, models.MiniLM)
	if err != nil {
		t.Fatalf("gomodel.New() error = %v", err)
	}
	for _, pair := range eval.Pairs[:5] {
		a, err := native.Embed(context.Background(), pair.Memory)
		if err != nil {
			t.Fatalf("Embed() error = %v", err)
		}
		b, err := pure.Embed(context.Background(), pair.Memory)
		if err != nil {
			t.Fatalf("pure Embed() error = %v", err)
		}
		if len(a) != len(b) {
			t.Fatalf("vector sizes differ: %d and %d", len(a), len(b))
		}
		for i := range a {
			if math.Abs(float64(a[i]-b[i])) > 1e-4 {
				t.Fatalf("%q differs at %d: %f and %f", pair.Memory, i, a[i], b[i])
			}
		}
	}
}
