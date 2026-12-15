//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/causewayai/hivemind/internal/cilog"
	"github.com/causewayai/hivemind/internal/embedding"
	"github.com/causewayai/hivemind/internal/mcpserver"
	"github.com/causewayai/hivemind/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// installFakeGH puts a gh shell script first on PATH.
func installFakeGH(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestMain lets a test run this binary as the hivemind CLI: pass-through
// replaces the process, so it cannot be called from inside a test.
func TestMain(m *testing.M) {
	if os.Getenv("HIVEMIND_TEST_CLI") != "" {
		os.Exit(dispatch(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// cli is a hivemind command run in its own process.
func cli(args string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], strings.Fields(args)...)
	cmd.Env = append(os.Environ(), "HIVEMIND_TEST_CLI=1")
	return cmd
}

func runCLI(t *testing.T, cmd *exec.Cmd) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return exitCode(cmd.ProcessState), out.String(), errOut.String()
}

// captureStd runs fn and returns what it wrote to the process's own streams.
func captureStd(t *testing.T, fn func()) (string, string) {
	t.Helper()
	files := [2]*os.File{}
	for i := range files {
		f, err := os.CreateTemp(t.TempDir(), "std")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		files[i] = f
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = files[0], files[1]
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	fn()
	var got [2]string
	for i, f := range files {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		got[i] = string(b)
	}
	return got[0], got[1]
}

func TestRunGH_CachedBytesMatchDirect(t *testing.T) {
	isolateGH(t)
	dir := t.TempDir()
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	runs := filepath.Join(dir, "runs")
	t.Setenv("FAKE_GH_RUNS", runs)
	installFakeGH(t, `
[ "$1" = auth ] && exit 1 # no token: the daemon is not used
if [ "$1" = api ]; then
  case "$*" in *'If-None-Match: "1"'*) printf 'HTTP/2.0 304 Not Modified\n\r\n'; exit 1;; esac
  printf 'HTTP/2.0 200 OK\nEtag: "1"\r\n\r\n{}'; exit 0
fi
echo run >> "$FAKE_GH_RUNS"
printf 'a\r\nb\000c\377'
printf 'note\n' >&2
`)
	for i := 0; i < 2; i++ {
		code, out, errOut := runCLI(t, cli("gh issue view 44 -R o/r"))
		if code != 0 || out != "a\r\nb\x00c\xff" || errOut != "note\n" {
			t.Fatalf("call %d: code=%d stdout=%q stderr=%q", i, code, out, errOut)
		}
	}
	if b, err := os.ReadFile(runs); err != nil || string(b) != "run\n" {
		t.Fatalf("real runs = %q, %v", b, err)
	}
}

func TestGHExitCodes(t *testing.T) {
	installFakeGH(t, `
case "$1" in
  die) kill -TERM $$ ;;
  *) echo out; echo err >&2; exit 4 ;;
esac
`)
	ctx := context.Background()
	res, err := captureGH(ctx, "x")
	if err != nil || res.code != 4 || string(res.stdout) != "out\n" || string(res.stderr) != "err\n" {
		t.Errorf("captureGH = %+v, %v", res, err)
	}
	// A shell reports a signal death as 128+n, so that is what gh "produces".
	if res, err := captureGH(ctx, "die"); err != nil || res.code != 143 {
		t.Errorf("captureGH killed: code=%d err=%v", res.code, err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := captureGH(ctx, "x"); err == nil {
		t.Error("captureGH with no gh: want an error")
	}
}

func TestPassthrough(t *testing.T) {
	isolateGH(t)
	installFakeGH(t, `
case "$3" in
  wait) echo $$; exec sleep 5 ;;
  die) kill -TERM $$ ;;
  *) printf '%s\n' "$*"; cat; echo err >&2; exit 4 ;;
esac
`)
	cmd := cli("gh issue edit 1")
	cmd.Stdin = strings.NewReader("in\n")
	if code, out, errOut := runCLI(t, cmd); code != 4 || out != "issue edit 1\nin\n" || errOut != "err\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if code, _, _ := runCLI(t, cli("gh issue edit die")); code != 143 {
		t.Errorf("killed gh: code=%d", code)
	}

	// gh takes over the process, so a signal sent to hivemind reaches it.
	cmd = cli("gh issue edit wait")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(line), strconv.Itoa(cmd.Process.Pid); got != want {
		t.Errorf("gh runs as pid %s, hivemind is %s", got, want)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if code := exitCode(cmd.ProcessState); code != 143 {
		t.Errorf("after SIGTERM: code=%d", code)
	}

	cmd = cli("gh issue edit 1")
	cmd.Env = append(cmd.Env, "PATH="+t.TempDir())
	if code, out, errOut := runCLI(t, cmd); code != 127 || out != "" || !strings.HasPrefix(errOut, "hivemind: ") {
		t.Errorf("no gh: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

func TestRecordRunInMemory_IsSilent(t *testing.T) {
	isolateGH(t)
	dir := t.TempDir()
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	installFakeGH(t, `echo '{"workflowName":"CI","conclusion":"success"}'`)
	old := version
	version = "9.9.9"
	defer func() { version = old }()

	var recordErr error
	record := func() {
		recordErr = recordRunInMemory(context.Background(), "o/r", "42", []byte("log"), filepath.Join(dir, "stdout.log"))
	}

	t.Setenv("HIVEMIND_DAEMON_BIN", filepath.Join(dir, "no-such-daemon"))
	if out, errOut := captureStd(t, record); out != "" || errOut != "" {
		t.Errorf("no daemon: stdout=%q stderr=%q", out, errOut)
	}
	if recordErr == nil {
		t.Error("no daemon: want an error, so that it is tried again")
	}

	// An older daemon still takes writes; restarting it would print.
	s, err := store.Open(filepath.Join(dir, "hivemind.db"), 768)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		m := mcp.NewServer(&mcp.Implementation{Name: "hivemind", Version: "0.0.1"}, nil)
		srv := mcpserver.New(s, embedding.NewHashProvider(768))
		mcp.AddTool(m, &mcp.Tool{Name: "memory_write"}, srv.HandleMemoryWrite)
		return m
	}, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer ts.Close()
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(filepath.Join(dir, "daemon.port"), []byte(strconv.Itoa(port)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, errOut := captureStd(t, record); out != "" || errOut != "" {
		t.Errorf("older daemon: stdout=%q stderr=%q", out, errOut)
	}
	if recordErr != nil {
		t.Errorf("older daemon: %v", recordErr)
	}
	m, err := s.GetMemoryByExternalID(cilog.Source, cilog.RunExternalID("o/r", "42"), "user")
	if err != nil || m == nil {
		t.Errorf("run not recorded: %v, %v", m, err)
	}
}

func TestGHBinaryID(t *testing.T) {
	installFakeGH(t, "exit 0\n")
	target, err := exec.LookPath("gh")
	if err != nil {
		t.Fatal(err)
	}
	// As Homebrew does: a link on PATH into a versioned directory.
	bin := t.TempDir()
	link := filepath.Join(bin, "gh")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	id := func() string {
		t.Helper()
		got, err := ghBinaryID()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := id()
	if again := id(); again != first {
		t.Errorf("not stable: %q then %q", first, again)
	}

	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	touched := id()
	if touched == first {
		t.Error("new mtime, same id")
	}
	if err := os.WriteFile(target, []byte("#!/bin/sh\nexit 0\n# longer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	if id() == touched {
		t.Error("new size, same id")
	}

	other := filepath.Join(t.TempDir(), "gh")
	if err := os.Link(target, other); err != nil {
		t.Fatal(err)
	}
	resized := id()
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	if id() == resized {
		t.Error("new path, same id")
	}
}

func TestCILogs_RunsOnlyRunLogCommands(t *testing.T) {
	isolateGH(t)
	dir := t.TempDir()
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	calls := filepath.Join(dir, "calls")
	t.Setenv("FAKE_GH_CALLS", calls)
	// Every call is logged. The api call fails, so an accepted command is not
	// cached and no daemon or memory write is involved.
	installFakeGH(t, `
echo "$*" >> "$FAKE_GH_CALLS"
case "$1" in auth|api) exit 1 ;; esac
echo log
`)
	for _, args := range []string{
		"ci-logs",
		"ci-logs issue view 1 -R o/r",
		"ci-logs issue close 1",
		"ci-logs pr merge 1",
		"ci-logs api repos/o/r",
		"ci-logs api -X DELETE repos/o/r",
		"ci-logs run rerun 42",
		"ci-logs run delete 42",
		"ci-logs run view 42",
		"ci-logs run view 42 --web",
		"ci-logs run view 42 --log --web",
	} {
		code, out, errOut := runCLI(t, cli(args))
		if code != 2 || out != "" || !strings.Contains(errOut, "hivemind gh") {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
		if b, err := os.ReadFile(calls); !os.IsNotExist(err) {
			t.Fatalf("%q ran gh: %q, %v", args, b, err)
		}
	}
	for _, args := range []string{
		"ci-logs run view 42 --log -R o/r",
		"ci-logs run view --log-failed 42 --repo=o/r",
	} {
		code, out, errOut := runCLI(t, cli(args))
		if code != 0 || out != "log\n" || errOut != "" {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, code, out, errOut)
		}
		b, err := os.ReadFile(calls)
		if want := strings.TrimPrefix(args, "ci-logs ") + "\n"; err != nil || !strings.HasSuffix(string(b), want) {
			t.Errorf("%q: gh calls = %q, %v", args, b, err)
		}
	}
}
