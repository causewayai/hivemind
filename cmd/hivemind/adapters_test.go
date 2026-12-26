package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestSetupGemini(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".gemini")
	got := setupTwice(t, "gemini", filepath.Join(dir, "settings.json"), filepath.Join(dir, "GEMINI.md"))
	wantAll(t, got[0], `"httpUrl": "http://127.0.0.1:8420/"`, `"SessionStart"`, "--format gemini-cli")
	wantAll(t, got[1], rulesStart)
}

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

func TestSetupCursor(t *testing.T) {
	dir := filepath.Join(fakeHome(t), ".cursor")
	got := setupTwice(t, "cursor", filepath.Join(dir, "mcp.json"), filepath.Join(dir, "hooks.json"))
	wantAll(t, got[0], `"url": "http://127.0.0.1:8420/"`)
	wantAll(t, got[1], `"version": 1`, `"sessionStart"`, "--format cursor")
}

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
