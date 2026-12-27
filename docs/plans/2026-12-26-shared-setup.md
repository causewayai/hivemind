# Shared Harness Setup Implementation Plan (#62)

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Make `setup` reusable by other harnesses, without changing what `setup claude` sets up.

**Architecture:** Config-file helpers that refuse to guess (`config.go`), one source-neutral rules text, a `harness` value that `runSetup` walks through, and `--format` on the session-start hook.

**Tech Stack:** Go standard library. Run tests with `make test` (it sets the FTS5 tag), lint with `GOTOOLCHAIN=go1.26.12 make lint`.

Design: `docs/plans/2026-12-26-harness-setup-design.md`. All paths are under `cmd/hivemind/`. Each task: write the test, see it fail, implement, see it pass, commit.

---

### Task 1: Config files that are never guessed at

**Files:** create `config.go`, `config_test.go`; modify `hook_install.go`.

**Test** (`config_test.go`):

```go
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInstallHook_LeavesWhatItDoesNotUnderstand(t *testing.T) {
	for _, content := range []string{
		"null", "[]", `{"a":1} x`,
		`{"hooks":null}`, `{"hooks":[]}`, `{"hooks":{"SessionStart":{}}}`,
	} {
		path := write(t, content)
		if _, err := installHook(path, "SessionStart", "", "cmd"); err == nil {
			t.Errorf("%s: no error", content)
		}
		wantFile(t, path, content)
	}
}

func TestInstallHook_KeepsLargeNumbers(t *testing.T) {
	path := write(t, `{"n":12345678901234567890}`)
	if _, err := installHook(path, "SessionStart", "", "cmd"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "12345678901234567890") {
		t.Errorf("number changed:\n%s", b)
	}
}

func TestAddMCPServer(t *testing.T) {
	path := write(t, `{"mcpServers":{"other":{"url":"u"}}}`)
	for i, want := range []bool{true, false} {
		added, err := addMCPServer(path, map[string]any{"url": "mine"})
		if err != nil || added != want {
			t.Fatalf("run %d: %v, %v", i, added, err)
		}
	}
	servers := readJSON(t, path)["mcpServers"].(map[string]any)
	if len(servers) != 2 || servers["hivemind"].(map[string]any)["url"] != "mine" {
		t.Errorf("servers = %v", servers)
	}
	if got := backups(t, path); len(got) != 1 {
		t.Errorf("backups = %v", got)
	}
}
```

**Implement** (`config.go`):

```go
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
```

Replace `installHook` in `hook_install.go`, and drop the unused `bytes` and `errors` imports:

```go
func installHook(path, event, matcher, command string) (bool, error) {
	root, err := readConfig(path)
	if err != nil {
		return false, err
	}
	hooks, err := member[map[string]any](root, "hooks")
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	existing, err := member[[]any](hooks, event)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if hookInstalled(root, event, command) {
		return false, nil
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
	return true, writeConfig(path, root)
}
```

Commit: `fix: refuse config files that are not shaped as expected` (`Refs #37`).

### Task 2: One rules text for every harness

**Files:** modify `setup_cmd.go`, `setup_cmd_test.go`.

**Test:**

```go
func TestMemoryRules_NameNoSingleHarnessAsSource(t *testing.T) {
	if strings.Contains(memoryRules, `source: "claude-code"`) {
		t.Error("another harness reading this would record itself as Claude Code")
	}
	for _, name := range []string{"claude-code", "copilot-cli", "codex", "gemini-cli", "antigravity", "opencode", "cursor"} {
		if !strings.Contains(memoryRules, name) {
			t.Errorf("no source name for %s", name)
		}
	}
}
```

**Implement:** in `memoryRules`, replace the three lines from "a surprise about how things work" with:

```
  a surprise about how things work), call ` + "`memory_write`" + ` with ` + "`scope: \"user\"`" + `,
  the project, and as ` + "`source`" + ` the harness you are running in: ` + "`claude-code`" + `,
  ` + "`copilot-cli`" + `, ` + "`codex`" + `, ` + "`gemini-cli`" + `, ` + "`antigravity`" + `, ` + "`opencode`" + ` or ` + "`cursor`" + `.
  Leave ` + "`project`" + ` out only if it applies
  everywhere. One fact per memory, written to be understood on its own.
```

Commit: `fix: let each harness record its own name in memories` (`Refs #62`).

### Task 3: A harness is data

**Files:** create `harness.go`; modify `setup_cmd.go`, `setup_cmd_test.go`, `main.go`.

**Test:**

```go
func TestSetup_ChangesNothingIfAConfigIsUnreadable(t *testing.T) {
	added := fakeClaude(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runSetup([]string{"claude"}); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "CLAUDE.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("CLAUDE.md was touched: %v", err)
	}
	if len(*added) != 0 {
		t.Errorf("claude calls = %q", *added)
	}
}
```

**Implement** (`harness.go`):

```go
package main

import (
	"context"
	"errors"
	"path/filepath"
)

// harness is what setup has to do for one agent tool.
type harness struct {
	// configs are the JSON files to be edited; all are read before any change.
	configs []string
	// register adds the MCP server, unless it is there.
	register func(context.Context) error
	// rules is the user-level instructions file, or "" to print the rules.
	rules string
	// hook installs the session-start hook and returns its file. Nil if the
	// harness has none.
	hook func() (string, error)
}

// harnesses finds each supported harness's files, by the name given to setup.
var harnesses = map[string]func() (harness, error){
	"claude": claudeHarness,
}

func claudeHarness() (harness, error) {
	dir := defaultClaudeDir()
	if dir == "" {
		return harness{}, errors.New("cannot locate ~/.claude; set CLAUDE_CONFIG_DIR")
	}
	settings := filepath.Join(dir, "settings.json")
	return harness{
		configs:  []string{settings},
		register: registerMCP,
		rules:    filepath.Join(dir, "CLAUDE.md"),
		hook: func() (string, error) {
			_, err := installHook(settings, "SessionStart", "", sessionStartCommand)
			return settings, err
		},
	}, nil
}
```

Replace `runSetup` in `setup_cmd.go`:

```go
func runSetup(args []string) int {
	var find func() (harness, error)
	if len(args) == 1 {
		find = harnesses[args[0]]
	}
	if find == nil {
		fmt.Fprintln(os.Stderr, setupUsage)
		return 2
	}
	h, err := find()
	if err != nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 1
	}
	for _, path := range h.configs {
		if _, err := readConfig(path); err != nil {
			fmt.Fprintf(os.Stderr, "hivemind: %v\nnothing was changed\n", err)
			return 1
		}
	}

	ctx := context.Background()
	code := 0
	if err := h.register(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		code = 1
	}
	warnIfDaemonIsOld(ctx)
	if h.rules == "" {
		fmt.Printf("add these rules to your user instructions:\n\n%s\n", memoryRules)
	} else if err := installRules(h.rules); err != nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 1
	} else {
		fmt.Printf("memory rules are in %s\n", h.rules)
	}
	if h.hook != nil {
		path, err := h.hook()
		if err != nil {
			fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
			return 1
		}
		fmt.Printf("the session start hook is in %s\n", path)
	}
	return code
}
```

In `main.go`, change the `setup` usage line to `connect an agent harness to hivemind memory`.

Commit: `refactor: describe each harness's setup as data` (`Refs #62`).

### Task 4: Session-start output per harness

**Files:** modify `session_start.go`, `hook_cmd.go`, `session_start_test.go`.

**Test** (and update the existing call to `runHookSessionStart(..., "claude-code")`):

```go
func TestSessionStartReply(t *testing.T) {
	for format, want := range map[string]string{
		"claude-code": `{"hookSpecificOutput":{"additionalContext":"x","hookEventName":"SessionStart"}}`,
		"codex":       `{"hookSpecificOutput":{"additionalContext":"x","hookEventName":"SessionStart"}}`,
		"gemini-cli":  `{"hookSpecificOutput":{"additionalContext":"x","hookEventName":"SessionStart"}}`,
		"copilot-cli": `{"additionalContext":"x"}`,
		"cursor":      `{"additional_context":"x"}`,
		"antigravity": `{"injectSteps":[{"systemMessage":{"systemMessage":"x"}}]}`,
	} {
		got, err := json.Marshal(sessionStartFormats[format]("x"))
		if err != nil || string(got) != want {
			t.Errorf("%s: %s, %v", format, got, err)
		}
	}
}

func TestSessionStartDir(t *testing.T) {
	for in, want := range map[string]string{
		`{"cwd":"/a"}`:               "/a",
		`{"workspace_roots":["/b"]}`: "/b",
		`{"workspacePaths":["/c"]}`:  "/c",
		`not json`:                   ".",
	} {
		if got := sessionStartDir([]byte(in)); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestHookSessionStart_UnknownFormat(t *testing.T) {
	if code := runHook([]string{"session-start", "--format", "nope"}); code != 1 {
		t.Errorf("exit %d", code)
	}
}
```

**Implement** in `session_start.go`:

```go
func claudeReply(text string) any {
	return map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": "SessionStart", "additionalContext": text,
	}}
}

// sessionStartFormats shapes the list as each harness's hook expects it.
var sessionStartFormats = map[string]func(string) any{
	"claude-code": claudeReply,
	"codex":       claudeReply,
	"gemini-cli":  claudeReply,
	"copilot-cli": func(t string) any { return map[string]any{"additionalContext": t} },
	"cursor":      func(t string) any { return map[string]any{"additional_context": t} },
	"antigravity": func(t string) any {
		return map[string]any{"injectSteps": []any{
			map[string]any{"systemMessage": map[string]any{"systemMessage": t}},
		}}
	},
}

// sessionStartDir is the session's directory, under whichever name the harness
// sends it.
func sessionStartDir(raw []byte) string {
	var p struct {
		CWD    string   `json:"cwd"`
		Roots  []string `json:"workspace_roots"`
		Paths  []string `json:"workspacePaths"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return "."
	}
	for _, dir := range append(append([]string{p.CWD}, p.Roots...), p.Paths...) {
		if dir != "" {
			return dir
		}
	}
	return "."
}
```

`runHookSessionStart(r, w, format)` reads stdin, passes it to `sessionStartDir` (`"."` on a read error), and encodes `sessionStartFormats[format](text)`. In `hook_cmd.go`:

```go
	case "session-start":
		flags := flag.NewFlagSet("hook session-start", flag.ContinueOnError)
		format := flags.String("format", "claude-code", "the harness to answer")
		if flags.Parse(args[1:]) != nil || sessionStartFormats[*format] == nil {
			fmt.Fprintln(os.Stderr, "usage: hivemind hook session-start [--format <harness>]")
			return 1
		}
		return runHookSessionStart(os.Stdin, os.Stdout, *format)
```

Exit 1, not 2: several harnesses treat 2 from a hook as "block".

Commit: `feat: answer each harness's session-start hook in its own shape` (`Refs #62`).

### Finish

`make test`, `GOTOOLCHAIN=go1.26.12 make lint`, then a PR with `Closes #62`.
