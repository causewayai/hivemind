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

func fakeClaude(t *testing.T) *[]string {
	t.Helper()
	var added []string
	old := runClaude
	t.Cleanup(func() { runClaude = old })
	runClaude = func(_ context.Context, args ...string) error {
		if args[1] == "get" {
			if added == nil {
				return errors.New("not found")
			}
			return nil
		}
		added = append(added, strings.Join(args, " "))
		return nil
	}
	return &added
}

func TestSetup_TwiceIsTheSameAsOnce(t *testing.T) {
	added := fakeClaude(t)
	t.Setenv("HIVEMIND_PORT", "")
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	rules := filepath.Join(dir, "CLAUDE.md")
	if err := os.WriteFile(rules, []byte("# mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var first []byte
	for i := range 2 {
		if code := runSetup([]string{"claude"}); code != 0 {
			t.Fatalf("run %d: exit %d", i, code)
		}
		b, err := os.ReadFile(rules)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = b
		} else if string(b) != string(first) {
			t.Errorf("second run changed the file:\n%s", b)
		}
	}
	if !strings.HasPrefix(string(first), "# mine\n\n"+rulesStart) {
		t.Errorf("existing text not kept:\n%s", first)
	}
	want := []string{"mcp add --transport http --scope user hivemind http://127.0.0.1:8420/"}
	if !slices.Equal(*added, want) {
		t.Errorf("claude calls = %q", *added)
	}
}

func TestWithRules(t *testing.T) {
	got, err := withRules("a\n" + rulesStart + "\nold\n" + rulesEnd + "\nb\n")
	if err != nil || got != "a\n"+memoryRules+"\nb\n" {
		t.Errorf("update = %q, %v", got, err)
	}
	for _, damaged := range []string{rulesStart, rulesEnd, rulesEnd + rulesStart} {
		if _, err := withRules(damaged); err == nil {
			t.Errorf("%q: no error", damaged)
		}
	}
}
