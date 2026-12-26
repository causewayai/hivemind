//go:build !windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEnsureDaemon_LogIsPrivateAndTheWaitEndsWithTheContext(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	bin := filepath.Join(dir, "hivemindd")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIVEMIND_DAEMON_BIN", bin)

	run := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		began := time.Now()
		if _, err := ensureDaemon(ctx); err == nil {
			t.Fatal("want an error: the daemon never listens")
		}
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("waited %s after the context ended", took)
		}
		info, err := os.Stat(logFilePath())
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("daemon log is %o, want 600", got)
		}
	}
	run()
	if err := os.Chmod(logFilePath(), 0o644); err != nil { // as older versions left it
		t.Fatal(err)
	}
	run()
}
