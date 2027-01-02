// Package localmodel runs the embedding model. Only the daemon imports it: the
// CLI, which downloads the files, does not carry the runtime.
package localmodel

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"sync"

	"github.com/gomlx/compute"
	_ "github.com/gomlx/compute/gobackend" // registers the "go" backend
	"github.com/gomlx/go-huggingface/tokenizers/hftokenizer"
	"github.com/gomlx/gomlx/core/graph"
	"github.com/gomlx/gomlx/core/tensors"
	gomlxmodel "github.com/gomlx/gomlx/ml/model"
	"github.com/gomlx/onnx-gomlx/onnx/parser"

	"github.com/causewayai/hivemind/internal/embedding"
)

// maxTokens is the model card's limit. tokenizer.json asks for 128, which the
// tokenizer library ignores, so the cut is made here.
const maxTokens = 256

// Local runs the model in this process, in pure Go. It embeds nothing until
// Load has found the files, and never downloads them.
type Local struct {
	spec embedding.Spec
	dir  string

	mu   sync.Mutex // guards tok and exec, and one embedding at a time
	tok  *hftokenizer.Tokenizer
	exec *gomlxmodel.Exec
}

// New returns a Local for the model under the models directory.
func New(spec embedding.Spec, models string) *Local {
	return &Local{spec: spec, dir: spec.Dir(models)}
}

// Load loads the model if its verified files are there, and reports whether it
// is loaded. Missing files are not an error.
func (l *Local) Load() (loaded bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.exec != nil {
		return true, nil
	}
	if !l.spec.Installed(l.dir) {
		return false, nil
	}
	defer recoverAsError(&err)
	tok, err := hftokenizer.NewFromFile(nil, filepath.Join(l.dir, "tokenizer.json"))
	if err != nil {
		return false, err
	}
	parsed, err := parser.ParseFile(filepath.Join(l.dir, "model.onnx"))
	if err != nil {
		return false, err
	}
	vars := gomlxmodel.NewStore()
	if err := parsed.VariablesToScope(vars.RootScope()); err != nil {
		return false, err
	}
	backend, err := compute.NewWithConfig("go")
	if err != nil {
		return false, err
	}
	exec, err := gomlxmodel.NewExec(backend, vars, func(scope *gomlxmodel.Scope, ids, mask, types *graph.Node) *graph.Node {
		return parsed.CallGraph(scope, ids.Graph(), map[string]*graph.Node{
			"input_ids": ids, "attention_mask": mask, "token_type_ids": types,
		})[0]
	})
	if err != nil {
		return false, err
	}
	axes := []string{"batch", "seq"}
	exec.WithDynamicAxes(axes, axes, axes)
	l.tok, l.exec = tok, exec
	return true, nil
}

// Embed implements embedding.Provider: mean pooled and of length 1. A run cannot be
// cancelled part way.
func (l *Local) Embed(ctx context.Context, text string) (vec []float32, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.exec == nil {
		return nil, embedding.ErrNoModel
	}
	// A failed run must not take the daemon down.
	defer recoverAsError(&err)

	ids, mask, types := inputs(l.tok.Encode(text))
	shaped := func(v []int64) *tensors.Tensor { return tensors.FromFlatDataAndDimensions(v, 1, len(v)) }
	out, err := l.exec.Call1(shaped(ids), shaped(mask), shaped(types))
	if err != nil {
		return nil, err
	}
	defer func() { _ = out.FinalizeAll() }()
	dims := out.Shape().Dimensions
	if len(dims) != 3 || dims[2] != embedding.Dim {
		return nil, fmt.Errorf("model output has shape %v, want [1 tokens %d]", dims, embedding.Dim)
	}
	hidden, err := tensors.CopyFlatData[float32](out)
	if err != nil {
		return nil, err
	}
	return pool(hidden, embedding.Dim), nil
}

func recoverAsError(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("embedding model: %v", r)
	}
}

// inputs returns input_ids, attention_mask and token_type_ids for one encoded
// text, without padding and cut to maxTokens with the closing [SEP] kept.
func inputs(encoded []int) (ids, mask, types []int64) {
	// Padding is 0.
	for len(encoded) > 0 && encoded[len(encoded)-1] == 0 {
		encoded = encoded[:len(encoded)-1]
	}
	if len(encoded) > maxTokens {
		last := encoded[len(encoded)-1]
		encoded = append(encoded[:maxTokens-1:maxTokens-1], last)
	}
	ids = make([]int64, len(encoded))
	mask = make([]int64, len(encoded))
	for i, id := range encoded {
		ids[i], mask[i] = int64(id), 1
	}
	return ids, mask, make([]int64, len(encoded))
}

// pool averages a model's last hidden state, tokens rows of dim values, into one
// vector of length 1.
func pool(hidden []float32, dim int) []float32 {
	v := make([]float32, dim)
	for i, x := range hidden {
		v[i%dim] += x
	}
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if norm := float32(math.Sqrt(sum)); norm > 0 {
		for i := range v {
			v[i] /= norm
		}
	}
	return v
}
