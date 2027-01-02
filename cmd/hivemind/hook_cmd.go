package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

func runHook(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: hivemind hook <claude|session-start>")
		return 2
	}
	switch args[0] {
	case "claude":
		return runHookClaude(os.Stdin)
	case "session-start":
		flags := flag.NewFlagSet("hook session-start", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		format := flags.String("format", "claude-code", "the harness to answer")
		if flags.Parse(args[1:]) != nil || sessionStartFormats[*format] == nil {
			fmt.Fprintln(os.Stderr, "usage: hivemind hook session-start [--format <harness>]")
			return 1
		}
		return runHookSessionStart(os.Stdin, os.Stdout, *format)
	default:
		fmt.Fprintf(os.Stderr, "hivemind hook: unknown %q\n", args[0])
		return 2
	}
}

// runHookClaude answers the PreToolUse hook that earlier releases installed,
// until setup removes it. It must print nothing and exit 0: exit 2 would block
// every Bash call.
func runHookClaude(r io.Reader) int {
	_, _ = io.Copy(io.Discard, r)
	return 0
}
