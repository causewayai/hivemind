# Harness Adapters Implementation Plan (#63–#68)

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** `hivemind setup copilot|codex|gemini|opencode|cursor|antigravity`.

**Architecture:** One `harness` value each, on the path added in #69. JSON configs are edited directly; Codex and OpenCode register through their own CLI (TOML and JSONC cannot be rewritten safely).

**Tech Stack:** Go standard library. `make test`; lint with `GOTOOLCHAIN=go1.26.12 PATH="$PATH:$(go env GOPATH)/bin" make lint`.

Design: `docs/plans/2026-12-26-harness-setup-design.md` (it has the vendor formats). All code is under `cmd/hivemind/`. Branch `feat/setup-harnesses`, stacked on `feat/harness-setup`. One commit per task: test, see it fail, implement, see it pass.

---

### Task 1: Copilot CLI (#63) and the shared helpers

**Test** (`adapters_test.go`):

```go
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHome gives setup an empty home directory to write into.
func fakeHome(t *testing.T) string {
	t.Helper()
	fakeClaude(t)
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	for _, key := range []string{"COPILOT_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "HIVEMIND_PORT",
		"OPENCODE_DISABLE_CLAUDE_CODE", "OPENCODE_DISABLE_CLAUDE_CODE_PROMPT"} {
		t.Setenv(key, "")
	}
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(home, "hivemind.db"))
	return home
}

// setupTwice runs setup, then checks that a second run changes nothing.
func setupTwice(t *testing.T, name string, files ...string) []string {
	t.Helper()
	var first []string
	for run := range 2 {
		if code := runSetup([]string{name}); code != 0 {
			t.Fatalf("run %d: exit %d", run, code)
		}
		for i, path := range files {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if run == 0 {
				first = append(first, string(b))
			} else if string(b) != first[i] {
				t.Errorf("second run changed %s:\n%s", path, b)
			}
		}
	}
	return first
}

func wantAll(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(got, part) {
			t.Errorf("no %q in:\n%s", part, got)
		}
	}
}

func TestSetupCopilot(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".copilot")
	got := setupTwice(t, "copilot",
		filepath.Join(dir, "mcp-config.json"),
		filepath.Join(dir, "copilot-instructions.md"),
		filepath.Join(dir, "hooks", "hivemind.json"))
	wantAll(t, got[0], `"type": "http"`, `"url": "http://127.0.0.1:8420/"`, `"*"`)
	wantAll(t, got[1], rulesStart)
	wantAll(t, got[2], `"version": 1`, `"sessionStart"`,
		`"bash": "hivemind hook session-start --format copilot-cli"`, `"powershell"`)
}
```

**Implement** (`adapters.go`):

```go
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
```

In `harness.go` add `"copilot": copilotHarness,` to `harnesses`, and a `note string` field ("printed once setup is done"). At the end of `runSetup`, before `return code`:

```go
	if h.note != "" {
		fmt.Println(h.note)
	}
```

In `setup_cmd.go`:

```go
const setupUsage = `usage: hivemind setup <claude|copilot|codex|gemini|opencode|cursor|antigravity>
connects a harness to hivemind: registers the MCP server, adds memory rules to
your user instructions and, where the harness has one, a session start hook.
Safe to run again. Files it changes are backed up first.`
```

`installRules` must create missing directories: `writeFileAtomic` already does.

### Task 2: Codex (#64)

**Test:**

```go
// fakeCLI stands in for a harness's CLI, listing hivemind once it is added.
func fakeCLI(t *testing.T) *[]string {
	t.Helper()
	var added []string
	old := runHarnessCLI
	t.Cleanup(func() { runHarnessCLI = old })
	runHarnessCLI = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if args[1] == "list" {
			if added == nil {
				return []byte("No MCP servers. See ~/code/hivemind/README\n"), nil
			}
			return []byte("Name      Url\nhivemind  http://127.0.0.1:8420/\n"), nil
		}
		added = append(added, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	return &added
}

func TestSetupCodex(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".codex")
	added := fakeCLI(t)
	got := setupTwice(t, "codex", filepath.Join(dir, "AGENTS.md"), filepath.Join(dir, "hooks.json"))
	wantAll(t, got[0], rulesStart)
	wantAll(t, got[1], `"SessionStart"`, "--format codex")
	want := []string{"codex mcp add hivemind --url http://127.0.0.1:8420/"}
	if !slices.Equal(*added, want) {
		t.Errorf("calls = %q", *added)
	}
}

func TestSetupCodex_UsesTheOverrideFile(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".codex")
	fakeCLI(t)
	override := filepath.Join(dir, "AGENTS.override.md")
	if err := writeFileAtomic(override, []byte("# mine\n")); err != nil {
		t.Fatal(err)
	}
	got := setupTwice(t, "codex", override)
	wantAll(t, got[0], "# mine", rulesStart)
}
```

Add `context` and `slices` to the test imports.

**Implement** in `adapters.go` (adds imports `os/exec`, `regexp`, `strings`):

```go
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
```

(Also import `bytes`.) Add `"codex": codexHarness,`.

Before committing, confirm `codex mcp add --url` and `mcp list` on developers.openai.com/codex; the design read them summarized.

### Task 3: Gemini CLI (#65)

**Test:**

```go
func TestSetupGemini(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".gemini")
	got := setupTwice(t, "gemini", filepath.Join(dir, "settings.json"), filepath.Join(dir, "GEMINI.md"))
	wantAll(t, got[0], `"httpUrl": "http://127.0.0.1:8420/"`, `"SessionStart"`, "--format gemini-cli")
	wantAll(t, got[1], rulesStart)
}
```

**Implement**, and add `"gemini": geminiHarness,`. One file holds both the server and the hook, so a run over an existing file backs it up twice; the first copy is the original.

```go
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
```

### Task 4: OpenCode (#66)

Without a global `AGENTS.md`, OpenCode reads `~/.claude/CLAUDE.md`. Creating one would silently drop those instructions, so the rules go where OpenCode already reads.

**Test:**

```go
func TestSetupOpenCode(t *testing.T) {
	home := fakeHome(t)
	added := fakeCLI(t)
	got := setupTwice(t, "opencode", filepath.Join(home, ".config", "opencode", "AGENTS.md"))
	wantAll(t, got[0], rulesStart)
	want := []string{"opencode mcp add hivemind --global --url http://127.0.0.1:8420/"}
	if !slices.Equal(*added, want) {
		t.Errorf("calls = %q", *added)
	}
}

func TestSetupOpenCode_DoesNotHideClaudeInstructions(t *testing.T) {
	home := fakeHome(t)
	fakeCLI(t)
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	if err := writeFileAtomic(claude, []byte("# mine\n")); err != nil {
		t.Fatal(err)
	}
	got := setupTwice(t, "opencode", claude)
	wantAll(t, got[0], "# mine", rulesStart)
	if _, err := os.Stat(filepath.Join(home, ".config", "opencode", "AGENTS.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("AGENTS.md was created: %v", err)
	}
}
```

Add `errors` to the test imports.

**Implement**, and add `"opencode": openCodeHarness,`:

```go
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
```

### Task 5: Cursor (#67)

**Test:**

```go
func TestSetupCursor(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".cursor")
	got := setupTwice(t, "cursor", filepath.Join(dir, "mcp.json"), filepath.Join(dir, "hooks.json"))
	wantAll(t, got[0], `"url": "http://127.0.0.1:8420/"`)
	wantAll(t, got[1], `"version": 1`, `"sessionStart"`, "--format cursor")
}
```

**Implement**, and add `"cursor": cursorHarness,`. An empty `rules` makes `runSetup` print them.

```go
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
```

### Task 6: Antigravity CLI (#68)

**Test:**

```go
func TestSetupAntigravity(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".gemini")
	got := setupTwice(t, "antigravity",
		filepath.Join(dir, "config", "mcp_config.json"),
		filepath.Join(dir, "GEMINI.md"),
		filepath.Join(dir, "config", "hooks.json"))
	wantAll(t, got[0], `"serverUrl": "http://127.0.0.1:8420/"`)
	wantAll(t, got[1], rulesStart)
	wantAll(t, got[2], `"hivemind"`, `"SessionStart"`, "--format antigravity")
}
```

**Implement**, and add `"antigravity": antigravityHarness,`:

```go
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
```

### Task 7: README, real test, PR

1. In `README.md` replace the "Other harnesses" steps with a table: command, files changed, and these limits: OpenCode lists no memories at session start; Cursor's rules are pasted by hand; Codex hooks need `/hooks`; Gemini CLI serves only Code Assist and paid API keys; apps started outside a shell need `hivemind` on their `PATH`. Keep the manual steps for any other client. Say that only Claude Code and (once tried) Copilot CLI have been run for real.
2. `make test`, lint.
3. With Copilot CLI 1.x (`copilot --version`; 0.0.414 is too old): `make install`, `hivemind setup copilot` (ask the user first, it edits their config), then save a fact in one session and check a new one lists it.
4. PR against `feat/harness-setup` (or `main` if #69 has merged). `Closes #63` only if step 3 passed; `Refs` for #64–#68.
