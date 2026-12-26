# Hivemind (Local Edition)

Hivemind gives AI harnesses a persistent, queryable memory store — a place to
write down facts, preferences, and context discovered during a session, and
read them back later or from another harness running on the same machine.

This repository currently contains the **Local Edition daemon**: a single
binary (`hivemindd`) that runs on your machine and speaks
[MCP](https://modelcontextprotocol.io) (Model Context Protocol) over HTTP.
A companion CLI, `hivemind`, manages the daemon and provides
[`hivemind gh`](#hivemind-gh); there is no web UI — see
[Limitations](#limitations) below.

For the full product vision, see [`intent.md`](intent.md) and
[`docs/PRD.md`](docs/PRD.md). For implementation notes and open design
questions, see [`docs/DESIGN.md`](docs/DESIGN.md).

## Goals

Something learned in one session should be there in the next.

- **Any MCP harness, no extra account or API key.** Claude has no embedding
  model, so Hivemind does not ask the harness for vectors; the daemon is
  responsible for search.
- **Harnesses save lasting memory directly** (`user` scope). You review and
  delete it. Human approval is for sharing with other people, in the future
  Cloud Edition.
- **Recall is prompted.** Harness instructions say when to search and save, and
  a short list of the project's memories is shown at session start where the
  harness supports it.

Some of this is still being built: see the
[milestones](https://github.com/causewayai/hivemind/milestones).

## Requirements

- Go 1.25+
- A C compiler (the SQLite and vector-search dependencies use cgo — on
  macOS, the Xcode Command Line Tools; on Linux, `gcc` or `clang`)

## Install

Hivemind ships **two** binaries: `hivemindd` (the daemon) and `hivemind`
(a client CLI — daemon management plus [`hivemind gh`](#hivemind-gh)).
Both are distributed via a Homebrew tap (macOS + Linux) and a Scoop
bucket (Windows). The `hivemind` source repo and its releases are public, but
the tap/bucket repos (`causewayai/homebrew-causewayai`,
`causewayai/scoop-causewayai`) are still private for now — each hosts
formulas/manifests for more than just this project, and going public is
tracked as a near-term follow-up. Until then, both package managers need a
one-time credential to access the tap/bucket itself (not to download
`hivemindd`'s binary, which is already public).

### macOS / Linux (Homebrew)

One-time setup — set a GitHub personal access token so `brew` can read the
private tap (ask a maintainer for `causewayai` org access):

```bash
export HOMEBREW_GITHUB_API_TOKEN=<your PAT with read access to causewayai>
```

Add that line to your shell profile so it persists across sessions. Then:

```bash
brew tap causewayai/causewayai
brew install hivemind           # installs both hivemindd and hivemind
brew services start hivemindd   # runs hivemindd in the background at login
```

> Earlier releases used a formula named `hivemindd`; it's now `hivemind` and
> carries both binaries. If you installed the old one:
> `brew uninstall hivemindd && brew install causewayai/causewayai/hivemind`.
> `hivemind` also starts `hivemindd` on demand, so `brew services` is
> optional — use it only if you want the daemon running at login.

Check it's running: `brew services list`. Stop it with
`brew services stop hivemindd`.

### Windows (Scoop)

One-time setup — Scoop uses its own config setting for GitHub auth, not an
environment variable:

```powershell
scoop config gh_token <your PAT with read access to causewayai>
```

Then:

```powershell
scoop bucket add causewayai https://github.com/causewayai/scoop-causewayai
scoop install hivemind   # installs both hivemindd.exe and hivemind.exe
```

(Earlier releases used a manifest named `hivemindd`; it's now `hivemind` and
ships both binaries.) Scoop doesn't manage background services — run
`hivemindd` directly, let `hivemind` start it on demand, or wire it into
Task Scheduler yourself.

### Build from source

```bash
git clone https://github.com/causewayai/hivemind.git
cd hivemind
make build
```

This produces `hivemindd` and `hivemind` binaries in the repository root.
There's no `go install` path yet since they aren't published to a module
proxy-visible location — build from a local clone.

## Running the daemon

```bash
make run
# or, directly:
./hivemindd
```

By default, `hivemindd` listens on `127.0.0.1:8420` **only** — it never
binds to a non-loopback address, so it's not reachable from other machines.
Data is stored in a SQLite database at `~/.hivemind/hivemind.db`.

### Configuration

All configuration is via environment variables; there is no config file.

| Variable | Default | Description |
|---|---|---|
| `HIVEMIND_PORT` | `8420` | TCP port to listen on (loopback only); `0` picks a free port |
| `HIVEMIND_DATA_DIR` | `~/.hivemind/hivemind.db` | SQLite database file. Its parent directory also holds the daemon's `daemon.port` / `daemon.pid` files and the `gh-cache` directory |
| `HIVEMIND_EMBEDDING_DIM` | `768` | Dimensionality of stored embeddings — see [Embeddings](#embeddings-current-limitation) |
| `HIVEMIND_CI_LOG_DIR` | `<data dir>/ci-logs` | Directory of logs saved by older `ci-logs` versions, which the cleanup still prunes. The CLI no longer uses it |
| `HIVEMIND_CI_LOG_MAX_AGE` | `720h` | Answers in `gh-cache` (and old CI logs) saved longer ago than this are pruned by the hourly cleanup |
| `HIVEMIND_CI_LOG_MAX_SIZE` | `524288000` | Soft cap (bytes) on saved output, applied to `gh-cache` and `ci-logs` separately; oldest pruned first |
| `HIVEMIND_CI_LOG_CLEANUP` | (unset) | Set to `off` to disable the daemon's hourly cleanup of both |
| `HIVEMIND_DEBUG` | (unset) | Read by the CLI. Any value makes `hivemind gh` print to stderr why it checked through `gh` instead of the daemon, or failed to record a run |

Example, running on a custom port with an isolated data file (useful for
trying things out without touching your real data):

```bash
HIVEMIND_PORT=9000 HIVEMIND_DATA_DIR=/tmp/hivemind-test.db ./hivemindd
```

Stop the daemon with `Ctrl-C`, `kill` its process, or `hivemind daemon stop`.
`hivemind daemon status` reports whether one is running and on which port.

## Connecting a harness

Point your MCP client at `http://127.0.0.1:8420/` using the Streamable HTTP
transport. The daemon is **stateless** (no session cookies/headers to
manage) — every tool call is a self-contained JSON-RPC request.

You are responsible for generating and passing a `session_id` on every
`memory_write`/`memory_query` call. This is how the daemon knows which
harness session a memory belongs to and enforces the isolation described
below — it is not derived from the MCP transport session. Use any string
that's stable for the lifetime of your harness session (e.g. a UUID
generated once at startup).

### Manual smoke test

If you want to confirm the daemon is reachable without writing a client:

```bash
curl -s -X POST http://127.0.0.1:8420/ \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"smoke-test","version":"0.0.1"}}}'
```

A healthy daemon responds with a JSON-RPC result containing `serverInfo` and
`capabilities`.

## `hivemind gh`

`hivemind gh` runs the GitHub CLI behind a cache, so that reading the same
issue, API path or run log again does not fetch it again. Stdout, stderr and
the exit code are `gh`'s own. A saved answer is used only after GitHub replies
`304 Not Modified` to a conditional request, so every call needs the network.

```bash
hivemind gh issue view 44 --comments
hivemind gh api "repos/OWNER/REPO/issues?state=open&labels=ready"
hivemind gh run view <run-id> --log-failed -R owner/repo
```

`hivemind ci-logs` remains for existing hooks and rules, but only fetches run
logs: `run view <run-id>` with `--log` or `--log-failed`, and optionally `-R`.
Anything else exits 2 without running `gh`. A repeat `ci-logs run view` now
prints the log itself, not a summary of it.

### What is cached

| Command | Flags allowed | Checked against |
|---|---|---|
| `issue view <number>` | `-R`, `-c`/`--comments`, `--json`, `-q`, `-t` | the issue; its comments if they are shown; with neither `--comments` nor `--json`, its sub-issues and blocking/blocked-by lists |
| `api <path>` (GET) | `-X GET`, `-q`, `-t` | the same path |
| `run view <run-id> --log` or `--log-failed` | `-R` | the run |

Everything else passes through to `gh` uncached, including:

- any other command or flag: all writes, `issue list`, issue URLs,
  `gh api -H` / `--paginate` / `-f` / `graphql` / `{owner}` placeholders
- `--json` fields other than `assignees`, `author`, `body`, `closedAt`,
  `comments`, `createdAt`, `id`, `labels`, `milestone`, `number`,
  `reactionGroups`, `state`, `stateReason`, `title`, `updatedAt`, `url`
- `--jq` or `--template` expressions that depend on the clock or environment
  (`now`, `env`, `timeago`, ...)
- stdout on a terminal (also `GH_FORCE_TTY` or `CLICOLOR_FORCE`)
- `GH_DEBUG`, `DEBUG`, `GH_TELEMETRY=log`, or `http2debug` in `GODEBUG`
- more than 100 comments, sub-issues or dependencies
- a repository that cannot be determined, or a failed freshness check

Failed commands are never saved, nor are empty run logs, which can have content
later. An empty answer from `issue view` or `api` is saved like any other.

Answers are saved under `<data dir>/gh-cache` (by default
`~/.hivemind/gh-cache`), readable only by you since they may come from private
repositories. Saving a run log also records a run summary and one entry per
failed job in memory, queryable with `source: "github-actions"` and
`external_id: "owner/repo#<run-id>"`. A re-run fetches the new log but does not
update the existing summary.

Use a recent `gh`: 2.63.2 was too old for `issue view` and run logs.

### The daemon and speed

On github.com, `hivemindd` makes the freshness checks over connections it keeps
open. To do so it takes your `gh` token from `gh auth token`, keeps it in memory
only and sends it only to `api.github.com`. The CLI starts the daemon if none is
running. If the daemon cannot answer, the checks go through `gh api`, which is
slower.

- Restart the daemon after upgrading (`hivemind daemon stop`, or restart your
  service). An older one that is still running is not replaced by `hivemind gh`.
- The daemon needs `gh` on its own `PATH`, which under a service manager may
  differ from your shell's.
- `HIVEMIND_DEBUG=1` shows why a check did not use the daemon.

Measured on one issue: a direct `gh` call took about 0.85s, a cache hit about
0.45s and a miss about 1.3s. Caching pays off only on repeat reads.

### Claude Code integration

```bash
hivemind hook install
```

registers a `PreToolUse` hook that rewrites a cacheable `gh ...` command to
`hivemind gh ...`. It only rewrites a single plain command beginning with `gh`:
no pipes, redirects, chaining, variables or leading assignments.
`hivemind hook print` emits the settings snippet for manual installation. For
other harnesses, see
[`docs/ci-log-cache-rules.md`](docs/ci-log-cache-rules.md).

**Check your permission rules:**

- Do not allow `Bash(hivemind gh:*)`. Commands that are not cached pass
  through, so it would also allow writes and deletes.
  Allow read forms only, such as `Bash(hivemind gh issue view:*)` and
  `Bash(hivemind gh run view:*)`. `hivemind gh api` can write too.
- Deny and ask rules for `gh ...` will not match the rewritten
  `hivemind gh ...`. Mirror them.

### Known limits

- `issue view` shows project board information that the checks do not cover,
  so that line can be stale.
- A shell alias or function named `gh` is bypassed: `hivemind gh` runs the `gh`
  found on `PATH`.

### Managing the daemon

```bash
hivemind daemon status   # running? which port?
hivemind daemon start    # start it (also happens automatically on first use)
hivemind daemon stop     # stop the running daemon
```

The cleanup of `gh-cache` is configured with the `HIVEMIND_CI_LOG_*` variables
in [Configuration](#configuration), set in the daemon's environment. Age counts
from when an answer was saved, not last read, and the cleanup runs only while
the daemon does.

## Available tools

### `memory_write`

Writes a new memory entry. By default it's scoped to the calling session —
a harness cannot promote a memory to a broader scope after the fact (see
[Scopes](#scopes-and-isolation)) — but the optional `scope` / `source_type` /
`external_id` fields open the ETL upsert path used by, e.g., the run records of
[`hivemind gh`](#hivemind-gh).

| Field | Required | Description |
|---|---|---|
| `session_id` | yes | Your harness session's identifier (ignored when `scope` is `user`) |
| `content` | yes | The freeform text to remember |
| `source` | yes | An identifier for the writer (harness name, or an ETL source like `"github-actions"`) |
| `tags` | no | Labels for later filtering |
| `embedding` | no | A precomputed embedding vector. If omitted, the daemon generates one itself (see [Embeddings](#embeddings-current-limitation)) |
| `scope` | no | `"session"` (default) or `"user"` |
| `source_type` | no | `"harness"` (default) or `"etl"` |
| `external_id` | no | An external key (e.g. `"owner/repo#12345"`). When set, the write is an **idempotent upsert** on `(source, external_id, scope)` — re-writing the same key returns the existing entry's id and changes nothing else |

Returns `{"id": "<uuid>"}`.

Example call (as a `tools/call` JSON-RPC request body):

```json
{
  "jsonrpc": "2.0", "id": 2, "method": "tools/call",
  "params": {
    "name": "memory_write",
    "arguments": {
      "session_id": "sess-demo",
      "content": "the build is broken on main",
      "source": "claude-code",
      "tags": ["ci", "urgent"]
    }
  }
}
```

### `memory_query`

Searches memory using free-text (semantic) search combined with optional
tag/source filters. Returns your own session's matching entries **and**
matching `user`-scope entries shared across all local harnesses — never
another session's entries (see [Scopes](#scopes-and-isolation)).

**When `query` is omitted**, the daemon runs a purely structured lookup —
no embedding, no semantic-distance cutoff — returning the entries that match
`external_id` / `tags` / `source`, newest first. This is the "do I already
have X cached?" path.

| Field | Required | Description |
|---|---|---|
| `session_id` | yes | Your harness session's identifier |
| `query` | no | Free text for semantic search; omit for an exact structured lookup |
| `tags` | no | Only return entries with at least one of these tags |
| `source` | no | Only return entries written by this source |
| `external_id` | no | Exact match on the ETL key; only honored when `query` is omitted |
| `top_k` | no | Max results to return (default 10) |

Example call and response, following on from the `memory_write` example
above:

```json
{
  "jsonrpc": "2.0", "id": 3, "method": "tools/call",
  "params": {
    "name": "memory_query",
    "arguments": {
      "session_id": "sess-demo",
      "query": "the build is broken on main",
      "top_k": 5
    }
  }
}
```

```json
{
  "results": [{
    "ID": "271b53c5-5b6c-4fdb-af8d-57bafc14fac1",
    "Content": "the build is broken on main",
    "Scope": "session",
    "SessionID": "sess-demo",
    "Source": "claude-code",
    "SourceType": "harness",
    "ExternalID": "",
    "Tags": ["ci", "urgent"],
    "CreatedAt": "2026-09-05T11:58:53Z",
    "UpdatedAt": "2026-09-05T11:58:53Z"
  }]
}
```

(Result field names are capitalized as shown — this is a known rough edge,
not a typo; see [Limitations](#limitations).)

### `list_scopes`

Takes no input. Returns the scopes available in this edition:

```json
{"scopes": ["session", "user"]}
```

## Scopes and isolation

- **`session`** — private to the harness session that wrote it. Other
  sessions, including other harnesses running locally, cannot see it.
- **`user`** — shared across every local harness session. There's no
  concept of separate users in the Local Edition; anything at `user` scope
  is visible to any harness that queries it.

**A harness cannot promote its own memory from `session` to `user` scope.**
This is intentional (see `intent.md`'s "Core Principle") — that decision
requires explicit human action, and the Local Edition doesn't yet have a
command or UI to perform it. In practice, everything a harness writes today
stays at `session` scope for the lifetime of that session.

## Embeddings (current limitation)

Out of the box, `hivemindd` uses a deterministic **hash-based** stand-in for
a real embedding model (`internal/embedding.HashProvider`). It is
explicitly **not semantic** — it exists so the daemon is fully runnable and
testable without any external model configured. This means:

- `memory_query`'s free-text search will reliably find entries whose
  content is identical or near-identical to your query text, but will
  **not** find entries that are only conceptually related (paraphrases,
  synonyms, etc.).
- If you write content and then query with unrelated wording, expect
  `results: []`/`null` — this is expected with the default provider, not a
  bug.

A harness can work around this today by supplying its own precomputed
`embedding` on `memory_write` (using whatever model it already has
credentials for — see `docs/PRD.md`'s Retrieval section). A real pluggable
embedding provider (e.g. an HTTP call to an OpenAI-compatible endpoint) is
planned but not yet implemented.

## Data and backups

All data lives in one SQLite file at `HIVEMIND_DATA_DIR` (plus its
`-wal`/`-shm` sidecar files while the daemon is running). To back up or
reset your memory store:

```bash
# Back up (stop the daemon first, or accept a WAL-consistent copy)
cp ~/.hivemind/hivemind.db ~/hivemind-backup.db

# Reset (deletes all memory)
rm ~/.hivemind/hivemind.db ~/.hivemind/hivemind.db-wal ~/.hivemind/hivemind.db-shm
```

## Development

```bash
make test   # run the test suite
make lint   # go vet + golangci-lint (naming, architecture, correctness checks)
make check  # lint + test
```

See [`docs/DESIGN.md`](docs/DESIGN.md) for architecture notes, and
[`docs/plans/2026-09-04-local-daemon.md`](docs/plans/2026-09-04-local-daemon.md)
for the implementation plan this daemon was built from.

## Limitations

This is an early Local Edition MVP. Known gaps, in rough order of impact:

- **No memory management in the CLI, and no UI** — no way to promote memory to
  `user` scope, browse/edit/delete entries, or manage tags. Reading and writing
  memory means talking MCP directly.
- **No real embedding provider** — see [Embeddings](#embeddings-current-limitation) above.
- **Result JSON uses Go's default field casing** (`ID`, `SessionID`, ...)
  rather than `snake_case` — a client consuming `memory_query` results
  needs to account for this until it's normalized.
- **Not a fully static binary** — despite being one file, `hivemindd`
  still dynamically links the host's libc (a consequence of the cgo-based
  SQLite/vector-search dependencies). A Linux build isn't guaranteed to run
  on an arbitrary/older glibc. See `docs/DESIGN.md`.

None of this affects the single-machine, single-user use case the Local
Edition targets today, but plan accordingly if you're scripting against it.
