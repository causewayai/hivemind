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
