package main

import "testing"

// A mistyped name must not be measured as MiniLM and reported under the typo.
func TestAnUnknownModelIsRefusedByTheInProcessRuntimes(t *testing.T) {
	for _, provider := range []string{"go", "ort"} {
		if _, err := specFor(provider, "all-MiniLM-L6-v2-int4"); err == nil {
			t.Errorf("specFor(%q, unknown model) gave no error", provider)
		}
	}
	for provider, name := range map[string]string{"go": "all-MiniLM-L6-v2-int8", "ollama": "all-minilm"} {
		if _, err := specFor(provider, name); err != nil {
			t.Errorf("specFor(%q, %q) error = %v", provider, name, err)
		}
	}
	got, err := specFor("ollama", "nomic-embed-text:latest")
	if err != nil || got.Name != "nomic-embed-text-v1.5" {
		t.Errorf("specFor(ollama, nomic-embed-text:latest) = %q, %v, want nomic's prefixes", got.Name, err)
	}
}
