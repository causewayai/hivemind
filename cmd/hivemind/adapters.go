package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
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

// runHarnessCLI runs a harness's command line; tests replace it.
var runHarnessCLI = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

var (
	ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")
	// listedName matches hivemind as a name in a list, not as part of a path.
	listedName = regexp.MustCompile(`(?m)(^|\s)hivemind(\s|:|$)`)
)

// registerCLI adds the daemon with the harness's own command, unless its list of
// servers names hivemind.
func registerCLI(name string, add ...string) func(context.Context) error {
	return func(ctx context.Context) error {
		byHand := name + " " + strings.Join(add, " ")
		out, err := runHarnessCLI(ctx, name, "mcp", "list")
		if err != nil {
			return fmt.Errorf("could not list %s's MCP servers (%w); run: %s", name, err, byHand)
		}
		if listedName.Match(ansi.ReplaceAll(out, nil)) {
			fmt.Printf("%s already has an MCP server named hivemind; left as it is\n", name)
			return nil
		}
		if _, err := runHarnessCLI(ctx, name, add...); err != nil {
			return fmt.Errorf("could not register the MCP server (%w); run: %s", err, byHand)
		}
		fmt.Printf("registered the hivemind MCP server with %s\n", name)
		return nil
	}
}

func codexHarness() (harness, error) {
	dir, err := configDir("CODEX_HOME", ".codex")
	if err != nil {
		return harness{}, err
	}
	// Codex reads a non-empty override in place of AGENTS.md.
	rules := filepath.Join(dir, "AGENTS.md")
	override := filepath.Join(dir, "AGENTS.override.md")
	if b, err := os.ReadFile(override); err == nil && len(bytes.TrimSpace(b)) > 0 {
		rules = override
	}
	hooks := filepath.Join(dir, "hooks.json")
	return harness{
		configs:  []string{hooks},
		register: registerCLI("codex", "mcp", "add", "hivemind", "--url", mcpURL()),
		rules:    rules,
		hook: func() (string, error) {
			_, err := installHook(hooks, "SessionStart", "", hookFor("codex"))
			return hooks, err
		},
		note: "Codex skips a new hook until you trust it: start codex and run /hooks",
	}, nil
}

func geminiHarness() (harness, error) {
	dir, err := configDir("", ".gemini")
	if err != nil {
		return harness{}, err
	}
	settings := filepath.Join(dir, "settings.json")
	return harness{
		configs:  []string{settings},
		register: registerJSON(settings, map[string]any{"httpUrl": mcpURL()}),
		rules:    filepath.Join(dir, "GEMINI.md"),
		hook: func() (string, error) {
			_, err := installHook(settings, "SessionStart", "", hookFor("gemini-cli"))
			return settings, err
		},
	}, nil
}

func openCodeHarness() (harness, error) {
	dir, err := configDir("", ".config", "opencode")
	if err != nil {
		return harness{}, err
	}
	claude, err := configDir("", ".claude", "CLAUDE.md")
	if err != nil {
		return harness{}, err
	}
	rules := filepath.Join(dir, "AGENTS.md")
	off := os.Getenv("OPENCODE_DISABLE_CLAUDE_CODE") + os.Getenv("OPENCODE_DISABLE_CLAUDE_CODE_PROMPT")
	if !exists(rules) && exists(claude) && off == "" {
		rules = claude
	}
	return harness{
		register: registerCLI("opencode", "mcp", "add", "hivemind", "--global", "--url", mcpURL()),
		rules:    rules,
		note:     "OpenCode has no session start hook, so memories are not listed when a session starts",
	}, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func cursorHarness() (harness, error) {
	dir, err := configDir("", ".cursor")
	if err != nil {
		return harness{}, err
	}
	mcp := filepath.Join(dir, "mcp.json")
	hooks := filepath.Join(dir, "hooks.json")
	return harness{
		configs:  []string{mcp, hooks},
		register: registerJSON(mcp, map[string]any{"url": mcpURL()}),
		hook: func() (string, error) {
			return hooks, addListHook(hooks, "sessionStart", "command",
				map[string]any{"command": hookFor("cursor")})
		},
		note: "Cursor keeps user rules in the app: paste the rules above into Customize → Rules",
	}, nil
}

// addNamedHook adds the group "hivemind" to Antigravity's hooks file, unless
// there is one.
func addNamedHook(path string) error {
	root, err := readConfig(path)
	if err != nil {
		return err
	}
	if _, ok := root["hivemind"]; ok {
		return nil
	}
	root["hivemind"] = map[string]any{"SessionStart": []any{
		map[string]any{"type": "command", "command": hookFor("antigravity"), "timeout": 30},
	}}
	return writeConfig(path, root)
}

func antigravityHarness() (harness, error) {
	dir, err := configDir("", ".gemini")
	if err != nil {
		return harness{}, err
	}
	mcp := filepath.Join(dir, "config", "mcp_config.json")
	hooks := filepath.Join(dir, "config", "hooks.json")
	return harness{
		configs:  []string{mcp, hooks},
		register: registerJSON(mcp, map[string]any{"serverUrl": mcpURL()}),
		rules:    filepath.Join(dir, "GEMINI.md"),
		hook:     func() (string, error) { return hooks, addNamedHook(hooks) },
	}, nil
}
