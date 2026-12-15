//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// passthroughGH replaces this process with gh, so that signals, streams and the
// exit status are gh's own. It returns only if gh could not be started.
func passthroughGH(_ context.Context, args []string) int {
	path, err := exec.LookPath("gh")
	if err == nil {
		err = syscall.Exec(path, append([]string{"gh"}, args...), os.Environ())
	}
	fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
	return 127
}
