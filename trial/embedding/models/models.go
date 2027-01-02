// Package models describes the embedding models the trial compares.
package models

// Spec is what a runtime needs to know to run a model.
type Spec struct {
	Name        string // directory under the models directory
	CLS         bool   // take the first token's vector; otherwise mean pool
	QueryPrefix string // what the model's card says to put before a query
	DocPrefix   string // and before a stored text
	MaxTokens   int
}

// MiniLM is sentence-transformers/all-MiniLM-L6-v2.
var MiniLM = Spec{Name: "all-MiniLM-L6-v2", MaxTokens: 256}

// MiniLMInt8 is the same model with its weights quantised to 8 bits.
var MiniLMInt8 = Spec{Name: "all-MiniLM-L6-v2-int8", MaxTokens: 256}

// All lists every model the trial measured.
var All = []Spec{
	MiniLM,
	MiniLMInt8,
	{Name: "bge-small-en-v1.5", CLS: true, QueryPrefix: "Represent this sentence for searching relevant passages: ", MaxTokens: 512},
	{Name: "snowflake-arctic-embed-xs", CLS: true, QueryPrefix: "Represent this sentence for searching relevant passages: ", MaxTokens: 512},
	{Name: "nomic-embed-text-v1.5", QueryPrefix: "search_query: ", DocPrefix: "search_document: ", MaxTokens: 512},
}
