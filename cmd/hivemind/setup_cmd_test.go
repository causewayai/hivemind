package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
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
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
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
	hooks := readJSON(t, filepath.Join(dir, "settings.json"))["hooks"].(map[string]any)
	if starts := hooks["SessionStart"].([]any); len(starts) != 1 {
		t.Errorf("SessionStart hooks = %v", starts)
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
	for _, damaged := range []string{rulesStart, rulesEnd, rulesEnd + "\n" + rulesStart} {
		if _, err := withRules(damaged); err == nil {
			t.Errorf("%q: no error", damaged)
		}
	}
}

func TestWithRules_ProseMentioningAMarkerIsKept(t *testing.T) {
	mine := "Do not touch the `" + rulesStart + "` marker.\n\n## My rules\nkeep me\n"
	once, err := withRules(mine)
	if err != nil {
		t.Fatal(err)
	}
	twice, err := withRules(once)
	if err != nil || twice != once || !strings.HasPrefix(once, mine) {
		t.Errorf("text lost, err = %v:\n%s", err, twice)
	}
}

func TestWithRules_RefusesASecondBlock(t *testing.T) {
	block := rulesStart + "\nx\n" + rulesEnd + "\n"
	if _, err := withRules(block + "mine\n" + block); err == nil {
		t.Error("two blocks: no error")
	}
}

func TestMemoryRules_AskForAUniqueSessionID(t *testing.T) {
	if !strings.Contains(memoryRules, "random UUID") {
		t.Error("agents that pick the same session_id read each other's session memories")
	}
}

func TestMemoryRules_SayToLoadDeferredToolsFirst(t *testing.T) {
	if !strings.Contains(memoryRules, "load `memory_query` and `memory_write`") {
		t.Error("agents that call a tool before its schema is loaded get the arguments wrong")
	}
}

// A daemon from before an upgrade keeps running; setup has to say so.
func TestSetup_WarnsAboutAnOlderDaemon(t *testing.T) {
	fakeClaude(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	s, err := store.Open(filepath.Join(dir, "hivemind.db"), 8)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	// MCP only, as a daemon from before the memory API serves.
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return testMCPServer(s, embedding.NewHashProvider(8))
	}, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(ts.Close)
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(portFilePath(), []byte(strconv.Itoa(port)), 0o644); err != nil {
		t.Fatal(err)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	code := runSetup([]string{"claude"})
	os.Stderr = stderr
	_ = w.Close()
	said, _ := io.ReadAll(r)

	if code != 0 || !strings.Contains(string(said), "restart it") {
		t.Errorf("exit %d, stderr %q", code, said)
	}
}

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
