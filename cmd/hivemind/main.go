// Command hivemind is the client CLI for the Hivemind Local Edition daemon.
// It talks to a local hivemindd over MCP (loopback HTTP), starting one on
// demand if none is running.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/causewayai/hivemind/internal/project"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func versionString() string {
	return fmt.Sprintf("hivemind %s (commit %s, built %s)", version, commit, date)
}

func main() { os.Exit(dispatch(os.Args[1:])) }

func dispatch(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "--version", "-version":
		fmt.Println(versionString())
		return 0
	case "project":
		fmt.Println(project.Detect(context.Background(), "."))
		return 0
	case "memory":
		return runMemory(args[1:])
	case "model":
		return runModel(args[1:])
	case "setup":
		return runSetup(args[1:])
	case "daemon":
		return runDaemonCmd(args[1:])
	case "hook":
		return runHook(args[1:])
	case "help", "-h", "--help":
		fmt.Println(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "hivemind: unknown subcommand %q\n\n%s\n", args[0], usage)
		return 2
	}
}

const usage = `usage: hivemind <command> [args]

commands:
  memory    browse stored memories (hivemind memory list)
  project   print this directory's project name, used to scope memory
  model     download the model for semantic search (model download)
  setup     connect an agent harness to hivemind memory
  daemon    manage the local hivemindd (start|stop|status)
  hook      Claude Code hooks (session-start|claude)
  version   print version`
