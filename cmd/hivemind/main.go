// Command hivemind is the client CLI for the Hivemind Local Edition daemon.
// It talks to a local hivemindd over MCP (loopback HTTP), starting one on
// demand if none is running. Its `gh` command is a revalidating
// cache in front of the GitHub CLI.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/causewayai/hivemind/internal/ghcache"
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
	case "gh":
		return runGH(args[1:])
	case "ci-logs": // kept for existing hooks and rules
		return runCILogs(args[1:])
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

// runCILogs accepts only run log commands. Rules that allow `hivemind ci-logs`
// were written when it could not write, so it must not pass other commands on.
func runCILogs(args []string) int {
	if cmd, ok := ghcache.Classify(args); !ok || cmd.Kind != ghcache.RunLog {
		fmt.Fprintln(os.Stderr, ciLogsUsage)
		return 2
	}
	return runGH(args)
}

const ciLogsUsage = `usage: hivemind ci-logs run view <run-id> --log|--log-failed [-R owner/repo]
for other gh commands, use hivemind gh`

const usage = `usage: hivemind <command> [args]

commands:
  gh        run gh with a revalidating cache (see: hivemind gh issue view 1)
  memory    browse stored memories (hivemind memory list)
  project   print this directory's project name, used to scope memory
  model     download the model for semantic search (model download)
  setup     connect an agent harness to hivemind memory
  daemon    manage the local hivemindd (start|stop|status)
  hook      Claude Code PreToolUse integration (claude|install|print)
  version   print version`
