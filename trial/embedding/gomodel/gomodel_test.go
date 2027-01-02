package gomodel

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/causewayai/hivemind/trial/embedding/eval"
	"github.com/causewayai/hivemind/trial/embedding/keyword"
	"github.com/causewayai/hivemind/trial/embedding/models"
)

func TestPureGoProviderFindsParaphrasedMemories(t *testing.T) {
	root := os.Getenv("HIVEMIND_TRIAL_MODELS")
	if root == "" {
		t.Fatal("HIVEMIND_TRIAL_MODELS is not set: run fetch.sh and point it at the models it saved")
	}
	baseline, err := keyword.Evaluate(t.TempDir())
	if err != nil {
		t.Fatalf("keyword.Evaluate() error = %v", err)
	}
	for _, spec := range []models.Spec{models.MiniLM, models.MiniLMInt8} {
		t.Run(spec.Name, func(t *testing.T) {
			p, err := New(filepath.Join(root, spec.Name), spec)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}
			got, err := eval.Evaluate(context.Background(), p, p)
			if err != nil {
				t.Fatalf("Evaluate() error = %v", err)
			}

			if got.Dim != 384 {
				t.Errorf("vector size = %d, want 384", got.Dim)
			}
			if got.Top3 <= baseline.Top3 {
				t.Errorf("found %d of %d in the top 3, no better than keyword search's %d", got.Top3, len(eval.Pairs), baseline.Top3)
			}
			if got.Related.Median >= got.Unrelated.Median {
				t.Errorf("median distance of related pairs = %.3f, want below unrelated pairs' %.3f", got.Related.Median, got.Unrelated.Median)
			}
		})
	}
}
