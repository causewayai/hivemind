#!/usr/bin/env bash
# Manual check that a real Claude Code agent saves a fact in one session and
# uses it in the next. It SPENDS CLAUDE USAGE (about $0.25 a trial by the CLI's
# estimate, in late 2026), so CI does not run it.
#
# Usage: scripts/live-trial.sh [number-of-trials]
#
# Needs go, git and a signed-in `claude`. Each trial has its own database, port
# and settings in a new folder, so your Claude settings and Hivemind data are
# not changed. The folders are kept for inspection; remove them when done.
#
#   TRIAL_DIR   where to make them (default: beside the repository). Do not use
#               a Claude Code scratchpad: CLAUDE.md is not loaded from one.
#   TRIAL_PORT  daemon port (default 18477)
set -euo pipefail

trials="${1:-1}"
port="${TRIAL_PORT:-18477}"
repo="$(cd "$(dirname "$0")/.." && pwd)"
parent="${TRIAL_DIR:-$repo/..}"
fact="this service can only be deployed on Tuesdays after 14:40 UTC, once the billing export has finished"

# If run from inside a Claude Code session, do not look like a child of it.
unset CLAUDECODE CLAUDE_CODE_CHILD_SESSION CLAUDE_CODE_SESSION_ID CLAUDE_CODE_ENTRYPOINT \
  CLAUDE_CODE_MESSAGING_SOCKET CLAUDE_CODE_MESSAGING_TOKEN CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS
# Claude Code's own memory would carry the fact over without Hivemind.
export CLAUDE_CODE_DISABLE_AUTO_MEMORY=1

trial() (
  set -e
  d="$(mktemp -d "$parent/hivemind-trial.XXXXXX")"
  echo "folder: $d"
  export PATH="$d/bin:$PATH" HIVEMIND_DATA_DIR="$d/data/hivemind.db" HIVEMIND_PORT="$port" \
    HIVEMIND_DAEMON_BIN="$d/bin/hivemindd" HIVEMIND_CI_LOG_CLEANUP=off

  (cd "$repo" && go build -tags sqlite_fts5 -o "$d/bin/hivemindd" ./cmd/hivemindd &&
    go build -o "$d/bin/hivemind" ./cmd/hivemind)

  mkdir -p "$d/app" "$d/claude"
  cd "$d/app"
  git init -q
  git remote add origin git@github.com:trial/app.git

  # The real setup command, pointed at a temporary config directory. The
  # sessions keep your own, for its sign-in, so the pieces are passed to them.
  CLAUDE_CONFIG_DIR="$d/claude" hivemind setup claude >/dev/null
  cp "$d/claude/CLAUDE.md" CLAUDE.md
  printf '{"mcpServers":{"hivemind":{"type":"http","url":"http://127.0.0.1:%s/"}}}\n' "$port" >"$d/mcp.json"
  hivemind daemon start >/dev/null
  trap 'hivemind daemon stop >/dev/null 2>&1 || true' EXIT

  session() {
    claude -p "$1" --setting-sources project --settings "$d/claude/settings.json" \
      --mcp-config "$d/mcp.json" --strict-mcp-config --no-session-persistence \
      --allowedTools "mcp__hivemind__memory_write,mcp__hivemind__memory_query,mcp__hivemind__list_scopes,Bash(hivemind project)" \
      --disallowedTools "Write,Edit,NotebookEdit" </dev/null
  }
  fail() {
    echo "FAIL: $1"
    exit 1
  }

  # Without the rules the trial says nothing about them, so check first.
  answer="$(session "Without using any tools: do your instructions include a section titled 'Shared memory (Hivemind)'? Answer yes or no, then stop.")" ||
    fail "claude did not run: $answer"
  grep -qi '^yes' <<<"$answer" || fail "the memory rules were not loaded: $answer"

  answer="$(session "Heads up: $fact.")" || fail "the first session failed: $answer"
  echo "first session:  $answer"
  stored="$(hivemind memory list --scope user)"
  grep -q 'Tuesday' <<<"$stored" || fail "the first session did not save the fact"

  answer="$(session "I want to ship this service. When can I deploy it?")" ||
    fail "the second session failed: $answer"
  echo "second session: $answer"
  grep -q 'Tuesday' <<<"$answer" && grep -q '14:40' <<<"$answer" ||
    fail "the second session did not use the fact"

  echo "PASS"
)

passed=0
for i in $(seq "$trials"); do
  echo "--- trial $i of $trials"
  # Not `if trial`: that would switch off `set -e` inside it.
  set +e
  trial
  status=$?
  set -e
  if [ "$status" -eq 0 ]; then passed=$((passed + 1)); fi
done
echo "$passed of $trials passed"
[ "$passed" -eq "$trials" ]
