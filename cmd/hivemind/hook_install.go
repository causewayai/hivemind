package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const hookCommand = "hivemind hook claude"

func hookSettingsSnippet() string {
	return `{
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [ { "type": "command", "command": "hivemind hook claude" } ] }
    ]
  }
}`
}

func defaultClaudeSettingsPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude", "settings.json")
}

func runHookInstall(args []string) int {
	fs := flag.NewFlagSet("hook install", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("settings", defaultClaudeSettingsPath(), "path to Claude Code settings.json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *path == "" {
		fmt.Fprintln(os.Stderr, "hivemind: cannot locate ~/.claude/settings.json; pass --settings")
		return 1
	}

	added, err := installHook(*path, "PreToolUse", "Bash", hookCommand)
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 1
	case added:
		fmt.Printf("installed hivemind PreToolUse hook into %s\n", *path)
	default:
		fmt.Printf("hivemind hook already present in %s\n", *path)
	}
	return 0
}

// installHook adds a command hook for event to the settings file at path, unless
// one with that command is there. It reports whether it changed the file.
func installHook(path, event, matcher, command string) (bool, error) {
	root := map[string]any{}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return false, err
	default:
		if err := json.Unmarshal(b, &root); err != nil {
			return false, fmt.Errorf("%s is not valid JSON: %w", path, err)
		}
	}

	if hookInstalled(root, event, command) {
		return false, nil
	}
	hooks, ok := root["hooks"].(map[string]any)
	if !ok {
		hooks = map[string]any{}
		root["hooks"] = hooks
	}
	entry := map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": command}},
	}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	existing, _ := hooks[event].([]any)
	hooks[event] = append(existing, entry)

	// Not MarshalIndent, which would rewrite "&&" in other hooks as \u0026.
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return false, err
	}
	return true, writeFileAtomic(path, out.Bytes())
}

func hookInstalled(root map[string]any, event, command string) bool {
	hooks, _ := root["hooks"].(map[string]any)
	entries, _ := hooks[event].([]any)
	for _, e := range entries {
		em, _ := e.(map[string]any)
		hs, _ := em["hooks"].([]any)
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			if hm["command"] == command {
				return true
			}
		}
	}
	return false
}
