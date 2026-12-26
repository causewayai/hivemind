package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

// passthroughGH runs gh on this process's streams. Windows has no exec, so gh
// runs as a child.
func passthroughGH(ctx context.Context, args []string) int {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); cmd.ProcessState == nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 127
	}
	return exitCode(cmd.ProcessState)
}
