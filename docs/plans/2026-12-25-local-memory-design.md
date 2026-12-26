# Local memory that is useful day to day

Status: approved 2026-12-25.

## Goal

Something learned in one session is there in the next, in any MCP harness, with
no extra account or API key.

**Done when:** a fact saved in one Claude Code session is used in a new session
on the same repository without the user asking for it.

## Decisions

- **Harnesses write lasting memory directly.** In the Local Edition,
  `memory_write` with `scope: "user"` is allowed. The user reviews, deletes and
  promotes through the CLI. The human gate on promotion applies to Cloud Edition
  team sharing.
- **No extra account.** Hivemind must work with any harness without another
  subscription or API key.
- **The harness does not supply embeddings.** Claude has no embedding model, so
  the PRD's assumption that a harness can provide vectors with its own
  credentials does not hold in general. The daemon produces them.
- **Recall is prompted.** A rules snippet says when to search and save. Where
  hooks exist, a short list of the project's memories is shown at session start.
  This changes the PRD's "no automatic context injection".
- **Claude Code first.** Other harnesses start with MCP plus the snippet.

## Design

**Projects.** Each memory records the repository it came from, so one project's
notes do not crowd another's.

**Search.** Keyword search (SQLite FTS5) replaces the hash embedding and stays
as the fallback. A local model adds semantic search afterwards.

**CLI.** `hivemind memory` lists, searches, shows, adds, tags, promotes and
deletes entries through the daemon.

**Session start.** Any connected harness can write a memory that later sessions
see automatically. The list is therefore short, marked as reference data rather
than instructions, and shows each entry's source. It leaves out `etl` entries,
such as CI logs, which can contain text written by outsiders.

## Order

1. **Memory you can use:** docs, keyword search, projects, CLI, MCP cleanup,
   setup, session-start list, two weeks of real use.
2. **Semantic search:** trial a model inside the daemon on macOS, Linux and
   Windows (speed, download size, build). If it works, ship it by default;
   otherwise offer Ollama as an optional local add-on. Re-index existing
   memories and recalibrate the distance cutoff.
3. **Later:** `gh` interception, hosted embedding endpoint, public tap and
   bucket, more harness adapters (#6), daemon idle shutdown (#7).

The Cloud Edition is not planned yet.
