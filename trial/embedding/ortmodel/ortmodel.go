// Package ortmodel runs an ONNX embedding model with ONNX Runtime, through cgo.
// The runtime is a shared library loaded when the provider is made.
//
// onnxruntime_go is pinned to v1.25.0, which asks for the C API of ONNX Runtime
// 1.23: the last release with a build for Intel macOS.
package ortmodel

import (
	"context"
	"fmt"
	"path/filepath"

	ort "github.com/yalue/onnxruntime_go"

	"github.com/causewayai/hivemind/trial/embedding/bert"
	"github.com/causewayai/hivemind/trial/embedding/models"
)

// Provider implements embedding.Provider.
type Provider struct {
	tok     *bert.Tokenizer
	session *ort.DynamicAdvancedSession
	inputs  []string
	prefix  string
	cls     bool
}

// New loads model.onnx and tokenizer.json from dir, with the runtime in library.
func New(library, dir string, spec models.Spec, prefix string) (*Provider, error) {
	tok, err := bert.NewTokenizer(dir, spec)
	if err != nil {
		return nil, err
	}
	if !ort.IsInitialized() {
		ort.SetSharedLibraryPath(library)
		if err := ort.InitializeEnvironment(); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, "model.onnx")
	in, out, err := ort.GetInputOutputInfo(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(in))
	for i, info := range in {
		names[i] = info.Name
	}
	session, err := ort.NewDynamicAdvancedSession(path, names, []string{out[0].Name}, nil)
	if err != nil {
		return nil, err
	}
	return &Provider{tok: tok, session: session, inputs: names, prefix: prefix, cls: spec.CLS}, nil
}

// Embed implements embedding.Provider. A run cannot be cancelled part way.
func (p *Provider) Embed(ctx context.Context, text string) (vector []float32, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids, mask, types := p.tok.Inputs(p.prefix + text)
	all := map[string][]int64{"input_ids": ids, "attention_mask": mask, "token_type_ids": types}

	inputs := make([]ort.Value, 0, len(p.inputs))
	defer func() {
		for _, v := range inputs {
			_ = v.Destroy()
		}
	}()
	for _, name := range p.inputs {
		t, err := ort.NewTensor(ort.NewShape(1, int64(len(ids))), all[name])
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, t)
	}
	outputs := []ort.Value{nil} // the runtime allocates it
	if err := p.session.Run(inputs, outputs); err != nil {
		return nil, err
	}
	defer func() { _ = outputs[0].Destroy() }()
	hidden, ok := outputs[0].(*ort.Tensor[float32])
	if !ok || len(hidden.GetShape()) != 3 {
		return nil, fmt.Errorf("model output is not a float32 [batch tokens dim] tensor")
	}
	return bert.Pool(hidden.GetData(), int(hidden.GetShape()[2]), p.cls), nil
}
