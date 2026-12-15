# `hivemind gh`: a revalidating cache around `gh`

Date: 2026-12-13
Status: approach approved; details below await review

## Goal

Agents find GitHub issues to work on, read them and do the work. Hivemind
should cut repeat GitHub requests without ever handing an agent stale or
altered output.

Creating, claiming, commenting on and closing issues are out of scope. Those
commands pass straight through.

## Rules

1. Hivemind wraps `gh`. It adds no issue commands of its own.
2. Output, stderr and exit code are exactly what `gh` would produce.
3. A saved answer is used only after GitHub confirms nothing has changed.
4. Anything hivemind does not recognize runs unchanged and is not cached.

## Usage

    hivemind gh issue view 44 --comments
    hivemind gh api "repos/OWNER/REPO/issues?state=open&labels=ready"
    hivemind gh run view 123 --log

## Freshness check

A table maps a command to the REST paths that show whether its answer changed.
Hivemind sends each a conditional request (`If-None-Match`). All `304` means
the saved output is returned. Otherwise the real command runs.

| Command | Paths checked |
|---|---|
| `issue view N` | `repos/{o}/{r}/issues/N` |
| `issue view N --comments` | the above and `.../issues/N/comments?per_page=100` |
| `api <path>` (plain GET) | `<path>` |
| `run view ID --log`, `--log-failed` | `repos/{o}/{r}/actions/runs/ID` |

`--json` requests for `comments` also check the comments path.

The ETags are read before the real command runs, so a change made in between
causes a refetch next time rather than being missed.

A test on 2026-12-13 against `ProjectDetour/Detour` sent three conditional
requests for the open issue list. All returned `304` and the remaining rate
limit did not move.

## Pass-through cases

- Any command or flag not in the table.
- `gh api` with `-X` other than `GET`, `-f`, `-F`, `--input`, `--paginate`
  or `graphql`.
- `--web`, or stdout is a terminal (`gh` formats differently there).
- An issue with more than 100 comments.
- The freshness check fails (offline, auth, unexpected status).

## Storage

One directory per entry under `<data dir>/gh-cache`, holding the raw output
and a small JSON file of ETags. The key covers the host, the resolved
repository and the full argument list. Files are `0600`, directories `0700`,
because the content may come from private repositories.

This needs no daemon. The existing hourly sweep extends to this directory with
the same age and size limits.

## CI log fixes

The current `ci-logs` command breaks rules 2 and 3:

- A cache hit returns a summary and failure extracts, not the log.
- An empty log is cached and served from then on.
- `--log` and `--log-failed` write the same `run.log`, so one overwrites the
  other.

Under this design each variant is its own entry, a hit returns the saved bytes,
and empty output is not cached. A re-run changes the run resource, which
forces a refetch. The summary and failure memory entries are still written for
search. `hivemind ci-logs` stays as an alias.

## Hook

`hivemind hook claude` rewrites the table's commands to `hivemind gh ...`,
under the same conservative rule as today: a single leading command with no
shell metacharacters. Quoted `gh api` paths containing `&` or `?` must be
parsed as quoted arguments, not rejected or split.

## Known limits

- `issue view` shows project board information, which the REST issue may not
  reflect. A moved card could be shown stale. Untested.
- Every cached call still needs the network.
- A changed or new entry costs the check plus the real command.

## Testing

Use a fake `gh` to cover: hit, miss, changed, check failure, empty output,
non-zero exit, each pass-through case, and byte-for-byte equality between
cached and direct output. Then run a manual pass against Detour.

## Addendum: faster checks through the daemon

Added 2026-12-14. A cached `issue view` took 1.1s against 0.99s uncached,
because each check started a `gh` process (about 480ms per check, mostly a new
connection). `hivemindd` now performs the checks over kept-alive connections.
Commands themselves still run through `gh`.

- **Endpoint:** `POST /gh/check` on the daemon's loopback listener. The request
  holds a token fingerprint and a list of `{path, etag}`. The reply holds, per
  path, `unchanged` or a new ETag and whether there is a next page. Response
  bodies from GitHub are never returned.
- **Token:** the daemon runs `gh auth token --hostname github.com` itself and
  keeps the result in memory only. The CLI runs the same command and sends the
  SHA-256 of the result. A mismatch (after refreshing once) is refused. The
  token never crosses the loopback connection and is never written or logged.
  The fingerprint is also part of the cache key, so accounts never share
  answers.
- **Limits:** github.com only; GET only; relative paths under
  `https://api.github.com/`; redirects are not followed; requests carrying an
  `Origin` header are rejected.
- **Fallback:** any failure (no daemon, older daemon, other host, mismatch,
  unexpected status) means checking through `gh api` as before. A daemon that
  is not running is started once.
- **Meaning is unchanged:** only a 304 for an ETag that was sent counts as
  unchanged. A saved answer is never used without a check.
