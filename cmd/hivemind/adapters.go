package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// configDir is the directory named by env if that is set, or else under the
// user's home.
func configDir(env string, elem ...string) (string, error) {
	if v := os.Getenv(env); env != "" && v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{home}, elem...)...), nil
}

func hookFor(format string) string { return sessionStartCommand + " --format " + format }

// registerJSON registers the daemon in the mcpServers object of the file at path.
func registerJSON(path string, entry map[string]any) func(context.Context) error {
	return func(context.Context) error {
		added, err := addMCPServer(path, entry)
		switch {
		case err != nil:
			return err
		case added:
			fmt.Printf("registered the hivemind MCP server in %s\n", path)
		default:
			fmt.Printf("%s already has an MCP server named hivemind; left as it is\n", path)
		}
		return nil
	}
}

// addListHook appends entry to hooks.<event> in the {"version":1,"hooks":{…}}
// file at path, unless an entry there already has its value for key.
func addListHook(path, event, key string, entry map[string]any) error {
	root, err := readConfig(path)
	if err != nil {
		return err
	}
	hooks, err := member[map[string]any](root, "hooks")
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	list, err := member[[]any](hooks, event)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, e := range list {
		if m, _ := e.(map[string]any); m[key] == entry[key] {
			return nil
		}
	}
	if hooks == nil {
		hooks = map[string]any{}
		root["hooks"] = hooks
	}
	if _, ok := root["version"]; !ok {
		root["version"] = 1
	}
	hooks[event] = append(list, entry)
	return writeConfig(path, root)
}

func copilotHarness() (harness, error) {
	dir, err := configDir("COPILOT_HOME", ".copilot")
	if err != nil {
		return harness{}, err
	}
	mcp := filepath.Join(dir, "mcp-config.json")
	hooks := filepath.Join(dir, "hooks", "hivemind.json")
	return harness{
		configs:  []string{mcp, hooks},
		register: registerJSON(mcp, map[string]any{"type": "http", "url": mcpURL(), "tools": []any{"*"}}),
		rules:    filepath.Join(dir, "copilot-instructions.md"),
		hook: func() (string, error) {
			command := hookFor("copilot-cli")
			return hooks, addListHook(hooks, "sessionStart", "bash", map[string]any{
				"type": "command", "bash": command, "powershell": command, "timeoutSec": 10,
			})
		},
	}, nil
}
