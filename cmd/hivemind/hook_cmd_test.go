package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Installs from before `hivemind gh` was removed still run this before every
// Bash call until setup takes it out. Exit 2 would block the call.
func TestHookClaude_IsSilent(t *testing.T) {
	for _, payload := range []string{
		`{"tool_name":"Bash","tool_input":{"command":"gh run view 42 --log -R o/r"}}`,
		`{"tool_name":"Bash","tool_input":{"command":"gh issue view 1"}}`,
		`not json`,
		``,
	} {
		path := filepath.Join(t.TempDir(), "stdin")
		if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdin
		os.Stdin = f
		var code int
		out, errOut := captureStd(t, func() { code = dispatch([]string{"hook", "claude"}) })
		os.Stdin = old
		_ = f.Close()
		if code != 0 || out != "" || errOut != "" {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", payload, code, out, errOut)
		}
	}
}
