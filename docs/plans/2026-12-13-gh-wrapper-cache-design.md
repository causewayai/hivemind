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
| `issue view N` | `repos/{o}/{r}/issues/N`, `.../dependencies/blocked_by`, `.../dependencies/blocking`, `.../sub_issues` |
| `issue view N --comments` | `repos/{o}/{r}/issues/N` and `.../issues/N/comments?per_page=100` |
| `api <path>` (plain GET) | `<path>` |
| `run view ID --log`, `--log-failed` | `repos/{o}/{r}/actions/runs/ID` |

`--json` requests for `comments` also check the comments path. Other `--json`
requests check only the issue.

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
- An issue with more than 100 comments, sub-issues or dependencies.
- The freshness check fails (offline, auth, unexpected status).

## Storage

One directory per entry under `<data dir>/gh-cache`, holding the raw output
and a small JSON file of ETags. The key covers the host, the resolved
repository and the full argument list. Files are `0600`, directories `0700`,
because the content may come from private repositories.

This needs no daemon. The existing hourly sweep extends to this directory with
the same age and size limits.

## Refinements made while building

1. `--json` is cached only for fields the REST issue and comments reflect.
2. Without `-R` or `GH_REPO`, the repository comes from `gh repo view`,
   remembered until the git remote configuration changes.
3. Saved stdout is named `stdout.log`, so the existing retention sweep handles
   age, size and linked memory entries. The size limit applies to `gh-cache`
   separately from `ci-logs`.

4. An empty answer with exit 0 from `issue view` or `api` is saved like any
   other: `issue view N --comments` prints nothing for an issue with no
   comments. Only run logs are excluded (below).

## CI log fixes

The current `ci-logs` command breaks rules 2 and 3:

- A cache hit returns a summary and failure extracts, not the log.
- An empty log is cached and served from then on.
- `--log` and `--log-failed` write the same `run.log`, so one overwrites the
  other.

Under this design each variant is its own entry, a hit returns the saved bytes,
and an empty log is not cached. A re-run changes the run resource, which
forces a refetch. The summary and failure memory entries are still written for
search. `hivemind ci-logs` stays for existing hooks and rules, but runs only
`run view <id> --log|--log-failed`: an allow rule for it must not permit writes.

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
  holds a nonce, a timestamp, a list of `{path, etag}` and a MAC. The reply
  holds, per path, `unchanged` or a new ETag and whether there is a next page,
  and its own MAC. Response bodies from GitHub are never returned.
- **Token:** the daemon runs `gh auth token --hostname github.com` itself and
  keeps the result in memory only. The CLI runs the same command. The token
  never crosses the loopback connection and is never written or logged.
- **Signing:** both sides derive a key from the token,
  `HMAC-SHA256(token, "hivemind gh check v1")`, which is never sent. The request
  MAC covers the method, path, nonce, timestamp and checks. The reply MAC covers
  the request nonce and the results. The daemon compares in constant time, and
  refuses a request more than 30s from its clock, older than itself, or with a
  nonce it has seen. The CLI ignores a reply that is unsigned or altered, so a
  process squatting on the daemon's port cannot make a saved answer look current.
- **Refreshing the token:** a request that does not fit the kept token makes the
  daemon read it again, at most once every 5s. Requests that do fit never wait
  for that read.
- **Accounts:** a second value derived from the key is part of the cache key, so
  on github.com accounts never share answers. It never leaves the CLI.
- **Limits:** GET only; relative paths under `https://api.github.com/`;
  redirects are not followed. The `Host` header must name the loopback address,
  requests carrying an `Origin` header are rejected, and the daemon bounds the
  time to read request headers.
- **github.com only:** the CLI uses the daemon only if `GH_HOST` is github.com,
  or is unset and gh's `hosts.yml` is absent, empty or lists github.com. This is
  a file read, not a process.
- **HTTP/1.1 only:** with `GODEBUG=http2debug`, which an autostarted daemon
  inherits, Go's HTTP/2 client logs the `Authorization` header. The daemon
  therefore speaks HTTP/1.1 to GitHub, keeping one connection per parallel
  check. A connection that does not answer within 2s is replaced and the check
  made again. The daemon log is created `0600`. `hivemind gh` passes through
  under `http2debug`, so that gh's own log is never saved.
- **Fallback:** any failure (no daemon, older daemon, other host, mismatch,
  unexpected status, unsigned reply) means checking through `gh api` as before.
  A daemon that is not running is started once, and waited for 2s at most.
- **Meaning is unchanged:** only a 304 for an ETag that was sent counts as
  unchanged. A saved answer is never used without a check.
