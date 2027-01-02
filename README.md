<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/lockup-dark.svg">
  <img alt="Hivemind" src="docs/brand/lockup.svg" height="72">
</picture>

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

- Go 1.27 or later. An older Go downloads it on its own, unless
  `GOTOOLCHAIN=local` is set
- A C compiler (the SQLite and vector-search dependencies use cgo — on
  macOS, the Xcode Command Line Tools; on Linux, `gcc` or `clang`)
- For [semantic search](#search), which is optional: a 23 MB model download, and
  about 120 MB more memory in the daemon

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

This produces `hivemindd` and `hivemind` binaries in `bin/`.

To install them and (re)start the daemon in one step:

```bash
make install                              # into ~/bin
make install BINDIR="$HOME/.local/bin"    # or another folder on your PATH
```
There's no `go install` path yet since they aren't published to a module
proxy-visible location — build from a local clone. Use `make`: a plain
`go build` or `go test` also needs `-tags sqlite_fts5`, or the daemon stops
with `no such module: fts5`.

## Running the daemon

```bash
make run
# or, directly:
./bin/hivemindd
```

By default, `hivemindd` listens on `127.0.0.1:8420` **only** — it never
binds to a non-loopback address, so it's not reachable from other machines.
Data is stored in a SQLite database at `~/.hivemind/hivemind.db`.

### Configuration

All configuration is via environment variables; there is no config file.

| Variable | Default | Description |
|---|---|---|
| `HIVEMIND_PORT` | `8420` | TCP port to listen on (loopback only); `0` picks a free port |
| `HIVEMIND_DATA_DIR` | `~/.hivemind/hivemind.db` | SQLite database file. Its parent directory also holds the daemon's `daemon.port` / `daemon.pid` files and the `gh-cache` and `models` directories |
| `HIVEMIND_EMBEDDING_DIM` | `768` | Size of the `embedding` vectors a caller may supply to `memory_write`. It does not set the local model's, which is always 384 — see [Search](#search) |
| `HIVEMIND_CI_LOG_DIR` | `<data dir>/ci-logs` | Directory of logs saved by older `ci-logs` versions, which the cleanup still prunes. The CLI no longer uses it |
| `HIVEMIND_CI_LOG_MAX_AGE` | `720h` | Answers in `gh-cache` (and old CI logs) saved longer ago than this are pruned by the hourly cleanup |
| `HIVEMIND_CI_LOG_MAX_SIZE` | `524288000` | Soft cap (bytes) on saved output, applied to `gh-cache` and `ci-logs` separately; oldest pruned first |
| `HIVEMIND_CI_LOG_CLEANUP` | (unset) | Set to `off` to disable the daemon's hourly cleanup of both |
| `HIVEMIND_DEBUG` | (unset) | Read by the CLI. Any value makes `hivemind gh` print to stderr why it checked through `gh` instead of the daemon, or failed to record a run |

Example, running on a custom port with an isolated data file (useful for
trying things out without touching your real data):

```bash
HIVEMIND_PORT=9000 HIVEMIND_DATA_DIR=/tmp/hivemind-test.db ./bin/hivemindd
```

Stop the daemon with `Ctrl-C`, `kill` its process, or `hivemind daemon stop`.
`hivemind daemon status` reports whether one is running and on which port.

## Semantic search

Keyword search works out of the box. To also find memories by meaning, download
the model once:

```bash
hivemind model download
```

It shows the model (`all-MiniLM-L6-v2`, int8), where it comes from
(huggingface.co), its size (23 MB) and licence (Apache-2.0), and asks before
downloading. Each file is checked against a pinned SHA-256 and saved under
`models` in the data directory. With no terminal to ask at, nothing is
downloaded unless you pass `--yes`.

If it cannot load or run the model, `hivemind daemon status` says why. The
daemon never downloads the model, and the release archives do not contain
it. A running daemon loads it within a few seconds of its arrival and embeds the
memories already stored, in the background. No account or key is needed, and
text is embedded on your machine. A later release that uses another model or
revision will ask again.

The CLI and the daemon must agree on `HIVEMIND_DATA_DIR`. If the daemon runs as a
service with its own, set the same one when downloading.

## Connecting a harness

### Claude Code

```bash
hivemind setup claude
```

This registers the MCP server for your user, adds a short section to
`~/.claude/CLAUDE.md` (or `$CLAUDE_CONFIG_DIR`) saying when to search and save,
and adds a `SessionStart` hook to `settings.json`. It only changes its own
entries, so it is safe to run again; `settings.json` keys may be reordered.
Before changing either file it saves the original beside it as
`<file>.hivemind-<date>-<time>.bak` and prints a `diff` command to compare them.
Run at a terminal, it then offers to download the
[semantic search](#semantic-search) model, if you do not have it.

The hook starts the daemon if needed and lists up to 10 of this project's
`user` memories (and global ones), newest first. Imported records such as CI
logs are left out. Any connected harness can write a memory that later sessions
see this way, so the list is marked as reference data and shows each source.

The daemon should be running when Claude Code connects:
`brew services start hivemindd` keeps it up. Claude Code asks
before using the tools until you allow them.

### Other harnesses

1. Point the MCP client at the daemon, as below.
2. Add to the harness's instructions file: search memory with `memory_query`
   before a task, and save lasting facts with `memory_write`, `scope: "user"`
   and the project name printed by `hivemind project`.

### Any MCP client

Point your MCP client at `http://127.0.0.1:8420/` using the Streamable HTTP
transport. The daemon is **stateless** (no session cookies/headers to
manage) — every tool call is a self-contained JSON-RPC request.

You are responsible for generating a `session_id` and passing it on
`memory_write`/`memory_query` calls. It is required for `session`-scope writes,
and without it a query returns only `user`-scope memories. This is how the
daemon knows which harness session a memory belongs to and enforces the
isolation described below — it is not derived from the MCP transport session.
Use any string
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
An existing `settings.json` is backed up the same way first.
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
hivemind daemon status   # running? which port? is semantic search off or failing?
hivemind daemon start    # start it (also happens automatically on first use)
hivemind daemon stop     # stop the running daemon
```

The cleanup of `gh-cache` is configured with the `HIVEMIND_CI_LOG_*` variables
in [Configuration](#configuration), set in the daemon's environment. Age counts
from when an answer was saved, not last read, and the cleanup runs only while
the daemon does.

## Managing memory

```bash
hivemind memory list --project .          # this repository's memories and global ones
hivemind memory search release build      # see Search
hivemind memory show 271b53c5             # a unique start of the id is enough
hivemind memory add "deploys go out on Friday" --project . --tag release
hivemind memory tag 271b53c5 ci           # --remove takes the tag off
hivemind memory promote 271b53c5          # session memory -> user memory
hivemind memory delete 271b53c5           # permanent, no confirmation
```

These commands show every session's memories, so they are not offered to
harnesses over MCP. A harness that can run shell commands can still run them:
keep `hivemind memory` out of your allow rules if that matters. `list` and
`search` take `--project`, `--scope`, `--tag`, `--source`, `--limit` and `--json`.

## Available tools

### `memory_write`

Writes a new memory entry. By default it's scoped to the calling session —
a harness cannot promote a memory to a broader scope after the fact (see
[Scopes](#scopes-and-isolation)) — but the optional `scope` / `source_type` /
`external_id` fields open the ETL upsert path used by, e.g., the run records of
[`hivemind gh`](#hivemind-gh).

| Field | Required | Description |
|---|---|---|
| `session_id` | for `session` scope | Your harness session's identifier (not needed when `scope` is `user`) |
| `content` | yes | The freeform text to remember |
| `source` | yes | An identifier for the writer (harness name, or an ETL source like `"github-actions"`) |
| `tags` | no | Labels for later filtering |
| `embedding` | no | A precomputed embedding of `HIVEMIND_EMBEDDING_DIM` values. Stored, but not used by search: it cannot be compared with the local model's vectors (see [Search](#search)) |
| `scope` | no | `"session"` (default) or `"user"` |
| `source_type` | no | `"harness"` (default) or `"etl"` |
| `project` | no | Repository the memory is about, as printed by `hivemind project` (for example `github.com/owner/repo`). Omit it for memories that apply everywhere |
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

Searches memory by keyword and, with the model, by meaning (see
[Search](#search)), best match first, combined with optional tag/source
filters. Returns your own session's matching entries **and**
matching `user`-scope entries shared across all local harnesses — never
another session's entries (see [Scopes](#scopes-and-isolation)).

**When `query` is omitted**, the daemon runs a purely structured lookup —
no text matching — returning the entries that match
`external_id` / `tags` / `source`, newest first. This is the "do I already
have X cached?" path.

| Field | Required | Description |
|---|---|---|
| `session_id` | no | Your harness session's identifier; without it only `user`-scope memories are returned |
| `query` | no | Free text; matches entries sharing words with it or, with the model, close in meaning; omit for an exact structured lookup |
| `tags` | no | Only return entries with at least one of these tags |
| `source` | no | Only return entries written by this source |
| `external_id` | no | Exact match on the ETL key; only honored when `query` is omitted |
| `project` | no | Only this project's memories, plus those that apply everywhere. Omit to search all projects |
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
    "id": "271b53c5-5b6c-4fdb-af8d-57bafc14fac1",
    "content": "the build is broken on main",
    "scope": "session",
    "session_id": "sess-demo",
    "source": "claude-code",
    "source_type": "harness",
    "external_id": "",
    "tags": ["ci", "urgent"],
    "created_at": "2026-09-05T11:58:53Z",
    "updated_at": "2026-09-05T11:58:53Z"
  }]
}
```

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

A harness cannot promote an existing `session` memory to `user` scope over MCP;
`hivemind memory promote` does that. A harness can write new `user` memory
directly, so review it with `hivemind memory list --scope user` and delete what
should not be there.

## Search

A search (`memory_query` with a `query`, or `hivemind memory search`) always
matches words, with SQLite FTS5: any word of the query, and simple word endings
(`build` finds `builds`).

With the [model](#semantic-search) downloaded it also matches meaning, so that
"when do we publish new versions?" can find "releases ship on fridays". The two
rankings are combined (reciprocal rank fusion), and both apply the same session,
scope, project, tag and source filters.

Without the model, or if embedding fails, results are by keyword only: try
several wordings, or use tags.

Matching by meaning is approximate. It can miss a memory, and can return one
that is not relevant. In a small trial, 20 of 24 reworded queries were within
the distance cutoff of their memory, and 2 of 10 queries that nothing answered
still returned one. See the
[decision document](docs/plans/2027-01-01-embedding-model-decision.md).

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
make model-check  # the real model's vectors are unchanged (needs `hivemind model download`)
make vuln   # known vulnerabilities (govulncheck)
```

`make test` includes an end-to-end test of the built binaries (`e2e/`). It does
not involve a real agent. To check that Claude Code actually saves and recalls a
memory, run `scripts/live-trial.sh` by hand. It spends Claude usage, so CI does
not run it.

### Secrets

```bash
make hooks     # once per clone: refuse commits that hold a secret
make secrets   # scan the branch's history
```

Both use [betterleaks](https://github.com/betterleaks/betterleaks), downloaded
into `bin/tools/` on first use, and CI runs `make secrets` too. The hook only
protects clones where it is installed, and CI sees a secret after it has been
pushed. **A pushed secret must be revoked**; removing it from history is not
enough. For a false positive, add its fingerprint to `.betterleaksignore` with
the reason.

See [`docs/DESIGN.md`](docs/DESIGN.md) for architecture notes, and
[`docs/plans/2026-09-04-local-daemon.md`](docs/plans/2026-09-04-local-daemon.md)
for the implementation plan this daemon was built from.

## Limitations

This is an early Local Edition MVP. Known gaps, in rough order of impact:

- **No UI** — memory is managed from the CLI (see [Managing memory](#managing-memory)).
- **Semantic search is basic** — the model is small, mainly trained on English,
  and reads only the first 256 tokens of a memory. Keyword search covers the
  whole text. Embedding in pure Go takes tens of milliseconds for a short memory
  and about a quarter of a second for a long one (Apple M2).
- **Not a fully static binary** — despite being one file, `hivemindd`
  still dynamically links the host's libc (a consequence of the cgo-based
  SQLite/vector-search dependencies). A Linux build isn't guaranteed to run
  on an arbitrary/older glibc. See `docs/DESIGN.md`.

None of this affects the single-machine, single-user use case the Local
Edition targets today, but plan accordingly if you're scripting against it.
