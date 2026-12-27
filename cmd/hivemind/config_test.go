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
