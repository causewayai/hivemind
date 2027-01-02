// Package bert holds what the two in-process runtimes share: tokenizing for a
// BERT-style model and pooling its output.
package bert

import (
	"math"
	"path/filepath"

	"github.com/gomlx/go-huggingface/tokenizers/hftokenizer"

	"github.com/causewayai/hivemind/trial/embedding/models"
)

// Tokenizer turns text into a model's input ids.
type Tokenizer struct {
	tok *hftokenizer.Tokenizer
	max int
}

// NewTokenizer reads tokenizer.json from dir.
func NewTokenizer(dir string, spec models.Spec) (*Tokenizer, error) {
	tok, err := hftokenizer.NewFromFile(nil, filepath.Join(dir, "tokenizer.json"))
	if err != nil {
		return nil, err
	}
	return &Tokenizer{tok: tok, max: spec.MaxTokens}, nil
}

// Inputs returns input_ids, attention_mask and token_type_ids for one text,
// cut to the model's limit with the closing [SEP] kept.
func (t *Tokenizer) Inputs(text string) (ids, mask, types []int64) {
	encoded := t.tok.Encode(text)
	// Some tokenizer.json files pad or truncate by themselves; padding is 0.
	for len(encoded) > 0 && encoded[len(encoded)-1] == 0 {
		encoded = encoded[:len(encoded)-1]
	}
	if len(encoded) > t.max {
		last := encoded[len(encoded)-1]
		encoded = append(encoded[:t.max-1], last)
	}
	ids = make([]int64, len(encoded))
	mask = make([]int64, len(encoded))
	for i, id := range encoded {
		ids[i], mask[i] = int64(id), 1
	}
	return ids, mask, make([]int64, len(encoded))
}

// Pool turns a model's last hidden state, tokens rows of dim values, into one
// vector of length 1.
func Pool(hidden []float32, dim int, cls bool) []float32 {
	tokens := len(hidden) / dim
	if cls {
		tokens = 1
	}
	v := make([]float32, dim)
	for t := range tokens {
		for i := range dim {
			v[i] += hidden[t*dim+i]
		}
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
