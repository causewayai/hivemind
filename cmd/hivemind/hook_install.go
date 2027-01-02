package main

import (
	"fmt"
	"slices"
)

// hookCommand is the PreToolUse hook that earlier releases installed.
const hookCommand = "hivemind hook claude"

// installHook adds a command hook for event to the settings file at path, unless
// one with that command is there.
func installHook(path, event, matcher, command string) error {
	root, err := readConfig(path)
	if err != nil {
		return err
	}
	hooks, err := member[map[string]any](root, "hooks")
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	existing, err := member[[]any](hooks, event)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if hookInstalled(root, event, command) {
		return nil
	}
	if hooks == nil {
		hooks = map[string]any{}
		root["hooks"] = hooks
	}
	entry := map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": command}},
	}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	hooks[event] = append(existing, entry)
	return writeConfig(path, root)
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

// removeHook deletes the command hooks for event that run command from the
// settings file at path, along with any matcher group, event or hooks object
// that this leaves empty. It writes only if there was such a hook.
func removeHook(path, event, command string) error {
	root, err := readConfig(path)
	if err != nil {
		return err
	}
	if !hookInstalled(root, event, command) {
		return nil
	}
	// hookInstalled found one, so these are what they look like.
	hooks := root["hooks"].(map[string]any)
	var kept []any
	for _, e := range hooks[event].([]any) {
		group, _ := e.(map[string]any)
		hs, _ := group["hooks"].([]any)
		n := len(hs)
		hs = slices.DeleteFunc(hs, func(h any) bool {
			hm, _ := h.(map[string]any)
			return hm["command"] == command
		})
		if len(hs) < n {
			if len(hs) == 0 {
				continue
			}
			group["hooks"] = hs
		}
		kept = append(kept, e)
	}
	if len(kept) > 0 {
		hooks[event] = kept
	} else {
		delete(hooks, event)
	}
	if len(hooks) == 0 {
		delete(root, "hooks")
	}
	if err := writeConfig(path, root); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
