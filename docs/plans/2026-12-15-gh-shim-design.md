# A `gh` shim in place of command rewriting

Status: draft, awaiting approval.

## Problem

The `PreToolUse` hook rewrites a Bash call only when it is exactly one plain
`gh` command. In a real session on Detour, Claude chained commands
(`gh issue view 12 ...; git status`) and nested them (`$(gh api user ...)`), so
nothing went through `hivemind`.

## Design

Put a program named `gh` first on the session's `PATH`. Every `gh` call then
reaches `hivemind`, however the shell command is written.

**Shim.** `~/.hivemind/shim/gh` is a symlink to the `hivemind` binary. When
`hivemind` is started under the name `gh`, it behaves as `hivemind gh`.

**Finding the real gh.** One function walks `PATH` and returns the first `gh`
that does not resolve to this executable or to any file named `hivemind`. The
second rule stops two installs from calling each other forever. Every place
that now runs or looks up `gh` in the CLI uses it, including the cache key.
If there is no real `gh`, exit 127 with a message.

**Getting it on PATH.** `hivemind hook install` creates the symlink and adds a
`SessionStart` hook. The hook appends this to `$CLAUDE_ENV_FILE`:

    export PATH="$HOME/.hivemind/shim:$PATH"

The `env` key in `settings.json` cannot do this, because it does not expand
`$PATH`.

**The old rewrite hook.** On macOS and Linux, `hook install` removes the
`PreToolUse` entry, and `hook claude` stays as a command so that entries left
behind still work. Windows keeps the rewrite hook, because symlinks need extra
privileges there.

**Daemon.** No change. `gh auth token` is not cacheable, so it passes through
the shim if the daemon inherits this `PATH`.

## What changes for users

- `gh` commands stay as typed, so existing `gh ...` permission rules still match.
- Calls from scripts and other programs in the session also use the cache. Their
  output is the same.
- On a terminal, `gh` passes straight through, as `hivemind gh` does now.
- An uncacheable call costs one extra process start.
- A call by absolute path, such as `/opt/homebrew/bin/gh`, is not caught.

## Testing

- Unit tests for the lookup: skips itself, skips another `hivemind`, reports
  no `gh`.
- End to end with a fake `gh`: chained, piped and `$(...)` calls through the
  shim, with matching output and exit code.
- In a real Claude Code session, confirm that `PATH` is set in the main session,
  in a subagent, and after `/clear` and resume. The documentation does not say
  for the last three. Do this before writing the rest.
