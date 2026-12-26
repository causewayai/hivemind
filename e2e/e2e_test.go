// Package e2e drives the built binaries the way Claude Code does.
package e2e

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeClaude stands in for the Claude Code CLI: it records what it was asked to
// add and reports that no server is registered yet.
const fakeClaude = `package main

import (
	"os"
	"strings"
)

func main() {
	if len(os.Args) > 2 && os.Args[2] == "get" {
		os.Exit(1)
	}
	if err := os.WriteFile(os.Getenv("FAKE_CLAUDE_LOG"), []byte(strings.Join(os.Args[1:], " ")), 0o600); err != nil {
		os.Exit(2)
	}
}
`

type machine struct {
	t    *testing.T
	bin  string
	root string
	env  []string
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func command(t *testing.T, dir string, env []string, stdin, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = 10 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", filepath.Base(name), args, err, stderr.String())
	}
	return string(out)
}

// watchSources reads what the binaries are built from. The test cache records
// the files a test reads, but not what a `go build` it runs reads, and would
// otherwise replay a pass after the code had changed.
func watchSources(t *testing.T) {
	t.Helper()
	for _, dir := range []string{"../cmd", "../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			_, err = os.ReadFile(path)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// newMachine builds the binaries and gives them a home of their own.
func newMachine(t *testing.T) *machine {
	t.Helper()
	// Not t.TempDir: on Windows the daemon can hold its log open a moment after
	// it is stopped, and that must not fail the test.
	root, err := os.MkdirTemp("", "hivemind-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	m := &machine{t: t, root: root, bin: filepath.Join(root, "bin")}
	watchSources(t)

	src := filepath.Join(root, "claude.go")
	if err := os.WriteFile(src, []byte(fakeClaude), 0o600); err != nil {
		t.Fatal(err)
	}
	for out, pkg := range map[string]string{
		"hivemind": "../cmd/hivemind", "hivemindd": "../cmd/hivemindd", "claude": src,
	} {
		command(t, ".", os.Environ(), "", "go", "build", "-tags", "sqlite_fts5", "-o", filepath.Join(m.bin, exe(out)), pkg)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	m.env = append(os.Environ(),
		"PATH="+m.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+filepath.Join(root, "home"),
		"USERPROFILE="+filepath.Join(root, "home"),
		"CLAUDE_CONFIG_DIR="+filepath.Join(root, "claude-config"),
		"FAKE_CLAUDE_LOG="+filepath.Join(root, "claude.log"),
		"HIVEMIND_DATA_DIR="+filepath.Join(root, "data", "hivemind.db"),
		"HIVEMIND_DAEMON_BIN="+filepath.Join(m.bin, exe("hivemindd")),
		"HIVEMIND_PORT="+strconv.Itoa(port),
		"HIVEMIND_CI_LOG_CLEANUP=off",
	)
	t.Cleanup(func() { m.hivemind(root, "", "daemon", "stop") })
	return m
}

func (m *machine) hivemind(dir, stdin string, args ...string) string {
	m.t.Helper()
	return command(m.t, dir, m.env, stdin, filepath.Join(m.bin, exe("hivemind")), args...)
}

func (m *machine) repo(name string) string {
	m.t.Helper()
	dir := filepath.Join(m.root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.t.Fatal(err)
	}
	command(m.t, dir, m.env, "", "git", "init", "-q")
	command(m.t, dir, m.env, "", "git", "remote", "add", "origin", "git@github.com:e2e/"+name+".git")
	return dir
}

// startSession runs the hooks setup installed, as Claude Code does when a
// session opens in dir, and returns the context they add.
func (m *machine) startSession(dir string) string {
	m.t.Helper()
	raw, err := os.ReadFile(filepath.Join(m.root, "claude-config", "settings.json"))
	if err != nil {
		m.t.Fatal(err)
	}
	var settings struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct{ Command string }
			}
		}
	}
	if err := json.Unmarshal(raw, &settings); err != nil || len(settings.Hooks.SessionStart) != 1 {
		m.t.Fatalf("settings.json: %v\n%s", err, raw)
	}
	args := strings.Fields(settings.Hooks.SessionStart[0].Hooks[0].Command)
	if args[0] != "hivemind" {
		m.t.Fatalf("hook command = %q", args)
	}
	in, err := json.Marshal(map[string]string{"cwd": dir, "hook_event_name": "SessionStart"})
	if err != nil {
		m.t.Fatal(err)
	}
	out := m.hivemind(dir, string(in), args[1:]...)
	if out == "" {
		return ""
	}
	var reply struct {
		Out struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		m.t.Fatalf("hook output %q: %v", out, err)
	}
	return reply.Out.Context
}

// call makes one MCP tool call to the server setup registered.
func (m *machine) call(tool string, args map[string]any) string {
	m.t.Helper()
	added, err := os.ReadFile(filepath.Join(m.root, "claude.log"))
	if err != nil {
		m.t.Fatal(err)
	}
	fields := strings.Fields(string(added))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: fields[len(fields)-1]}, nil)
	if err != nil {
		m.t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil || res.IsError {
		m.t.Fatalf("%s: %v %+v", tool, err, res)
	}
	out, err := json.Marshal(res.StructuredContent)
	if err != nil {
		m.t.Fatal(err)
	}
	return string(out)
}

func expect(t *testing.T, what, got string, want bool, text string) {
	t.Helper()
	if strings.Contains(got, text) != want {
		t.Errorf("%s: contains %q = %v, want %v:\n%s", what, text, !want, want, got)
	}
}

func TestMemoryCarriesFromOneSessionToTheNext(t *testing.T) {
	m := newMachine(t)
	app, other := m.repo("app"), m.repo("other")

	m.hivemind(app, "", "setup", "claude")

	// The first session, in an empty store.
	if got := m.startSession(app); got != "" {
		t.Errorf("new store: %q", got)
	}
	name := strings.TrimSpace(m.hivemind(app, "", "project"))
	if name != "github.com/e2e/app" {
		t.Fatalf("project = %q", name)
	}
	m.call("memory_write", map[string]any{
		"scope": "user", "project": name, "source": "claude-code",
		"content": "deploys for this service go out on Thursdays",
	})
	m.call("memory_write", map[string]any{
		"session_id": "first", "project": name, "source": "claude-code",
		"content": "scratch note about deploys",
	})

	// The daemon restarts in between, so only what was stored can carry over.
	m.hivemind(app, "", "daemon", "stop")

	list := m.startSession(app)
	expect(t, "session start", list, true, "go out on Thursdays")
	expect(t, "session start", list, false, "scratch note")
	expect(t, "another repository", m.startSession(other), false, "Thursdays")

	found := m.call("memory_query", map[string]any{
		"session_id": "second", "project": name, "query": "when do we deploy?",
	})
	expect(t, "query", found, true, "go out on Thursdays")
	expect(t, "query", found, false, "scratch note")

	table := m.hivemind(app, "", "memory", "search", "deploys", "--project", ".", "--scope", "user")
	expect(t, "CLI search", table, true, "go out on Thursdays")

	id := strings.Fields(strings.Split(table, "\n")[1])[0]
	m.hivemind(app, "", "memory", "delete", id)
	expect(t, "after delete", m.startSession(app), false, "Thursdays")
}
