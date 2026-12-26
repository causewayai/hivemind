//go:build !windows

package ghcheck

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGHToken(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
[ "$*" = "auth token --hostname github.com" ] || { echo "fake-token-on-stderr" >&2; exit 1; }
[ -z "$FAKE_GH_EMPTY" ] && echo fake-token-alpha
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	got, err := GHToken(context.Background())
	if err != nil || got != "fake-token-alpha" {
		t.Fatalf("GHToken() = %d bytes, %v", len(got), err)
	}
	t.Setenv("FAKE_GH_EMPTY", "1")
	if got, err := GHToken(context.Background()); err == nil || got != "" {
		t.Errorf("empty output: want an error")
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := GHToken(context.Background()); err == nil || strings.Contains(err.Error(), "fake-token") {
		t.Errorf("no gh: err=%v", err)
	}
}
