// Package gomodel runs an ONNX embedding model in pure Go, with onnx-gomlx and
// GoMLX's Go backend. It needs no C compiler and no shared library.
package gomodel

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/gomlx/compute"
	_ "github.com/gomlx/compute/gobackend" // registers the "go" backend
	"github.com/gomlx/gomlx/core/graph"
	"github.com/gomlx/gomlx/core/tensors"
	gomlxmodel "github.com/gomlx/gomlx/ml/model"
	"github.com/gomlx/onnx-gomlx/onnx/parser"

	"github.com/causewayai/hivemind/trial/embedding/bert"
	"github.com/causewayai/hivemind/trial/embedding/models"
)

// Provider implements embedding.Provider.
type Provider struct {
	mu     sync.Mutex
	tok    *bert.Tokenizer
	exec   *gomlxmodel.Exec
	prefix string
	cls    bool
}

// New loads model.onnx and tokenizer.json from dir.
func New(dir string, spec models.Spec) (*Provider, error) {
	return NewWithPrefix(dir, spec, "")
}

// NewWithPrefix is New for a model that wants text put before each input.
func NewWithPrefix(dir string, spec models.Spec, prefix string) (*Provider, error) {
	tok, err := bert.NewTokenizer(dir, spec)
	if err != nil {
		return nil, err
	}
	parsed, err := parser.ParseFile(filepath.Join(dir, "model.onnx"))
	if err != nil {
		return nil, err
	}
	store := gomlxmodel.NewStore()
	if err := parsed.VariablesToScope(store.RootScope()); err != nil {
		return nil, err
	}
	backend, err := compute.NewWithConfig("go")
	if err != nil {
		return nil, err
	}
	// Some exports have no token_type_ids input.
	inputs, _ := parsed.Inputs()
	exec, err := gomlxmodel.NewExec(backend, store, func(scope *gomlxmodel.Scope, ids, mask, types *graph.Node) *graph.Node {
		all := map[string]*graph.Node{"input_ids": ids, "attention_mask": mask, "token_type_ids": types}
		feed := map[string]*graph.Node{}
		for _, name := range inputs {
			feed[name] = all[name]
		}
		return parsed.CallGraph(scope, ids.Graph(), feed)[0]
	})
	if err != nil {
		return nil, err
	}
	axes := []string{"batch", "seq"}
	exec.WithDynamicAxes(axes, axes, axes)
	return &Provider{tok: tok, exec: exec, prefix: prefix, cls: spec.CLS}, nil
}

// Embed implements embedding.Provider. A run cannot be cancelled part way.
func (p *Provider) Embed(ctx context.Context, text string) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids, mask, types := p.tok.Inputs(p.prefix + text)
	shaped := func(v []int64) *tensors.Tensor { return tensors.FromFlatDataAndDimensions(v, 1, len(v)) }

	p.mu.Lock()
	defer p.mu.Unlock()
	out, err := p.exec.Call1(shaped(ids), shaped(mask), shaped(types))
	if err != nil {
		return nil, err
	}
	defer func() { _ = out.FinalizeAll() }()
	dims := out.Shape().Dimensions
	if len(dims) != 3 {
		return nil, fmt.Errorf("model output has shape %v, want [batch tokens dim]", dims)
	}
	hidden, err := tensors.CopyFlatData[float32](out)
	if err != nil {
		return nil, err
	}
	return bert.Pool(hidden, dims[2], p.cls), nil
}
