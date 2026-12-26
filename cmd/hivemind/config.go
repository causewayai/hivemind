package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// readConfig reads a harness's JSON settings. A missing or blank file is an
// empty object; anything but one object is an error, so nothing gets replaced.
func readConfig(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(bytes.TrimSpace(b)) == 0) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	// Large integers would lose digits as float64.
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%s is not a JSON object: %w", path, err)
	}
	if _, err := dec.Token(); err != io.EOF || root == nil {
		return nil, fmt.Errorf("%s is not a JSON object", path)
	}
	return root, nil
}

func writeConfig(path string, root map[string]any) error {
	// Not MarshalIndent, which would rewrite "&&" in other hooks as \u0026.
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return err
	}
	return backupAndWrite(path, out.Bytes())
}

// member returns parent[key] as a T, or the zero T if there is no such key.
func member[T any](parent map[string]any, key string) (T, error) {
	var zero T
	v, ok := parent[key]
	if !ok {
		return zero, nil
	}
	t, ok := v.(T)
	if !ok {
		return zero, fmt.Errorf("%q is not what was expected", key)
	}
	return t, nil
}

// addMCPServer adds entry as the hivemind server in the mcpServers object of
// the file at path, unless one is there. It reports whether it changed the file.
func addMCPServer(path string, entry map[string]any) (bool, error) {
	root, err := readConfig(path)
	if err != nil {
		return false, err
	}
	servers, err := member[map[string]any](root, "mcpServers")
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if _, ok := servers["hivemind"]; ok {
		return false, nil
	}
	if servers == nil {
		servers = map[string]any{}
		root["mcpServers"] = servers
	}
	servers["hivemind"] = entry
	return true, writeConfig(path, root)
}
