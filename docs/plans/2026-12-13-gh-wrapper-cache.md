# `hivemind gh` Revalidating Cache Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** `hivemind gh <args>` behaves exactly like `gh <args>`, serving a saved answer only after GitHub confirms nothing changed.

**Architecture:** A pure, stdlib-only package `internal/ghcache` classifies commands, stores answers on disk and decides what the hook may rewrite. The CLI sends conditional requests through `gh api -i`, then either replays the saved bytes or runs the real command. The daemon is only needed to record CI run summaries in memory and to sweep old files.

**Tech Stack:** Go, the `gh` CLI, existing MCP client code.

**Design:** `docs/plans/2026-12-13-gh-wrapper-cache-design.md`

**Background for the implementer**

- GitHub returns an `ETag` header on REST GETs. Sending it back as `If-None-Match` gives `304 Not Modified` if unchanged, which does not count against the rate limit.
- `gh api -i <path>` prints the status line and headers, a blank line, then the body. On a 304 `gh` exits non-zero, so read stdout regardless of the exit code.
- Run tests with `make test`, lint with `make lint`. Both set the cgo flags you need.
- The CLI must stay cgo-free: never import `internal/store` from `cmd/hivemind` non-test code.

**Refinements to the design** (Task 8 writes them back into the design doc)

1. `--json` is cached only for fields the REST issue and comments reflect.
2. Without `-R` or `GH_REPO`, the repository comes from `gh repo view`, remembered until the git remote configuration changes.
3. Saved stdout is named `stdout.log`, so the existing retention sweep handles age, size and linked memory entries. The size limit applies to `gh-cache` separately from `ci-logs`.

---

### Task 0: Branch

```bash
cd ~/causeway/hivemind
git switch -c feat/gh-wrapper-cache
git add docs/plans/2026-12-13-gh-wrapper-cache*.md
git commit -m "docs: design and plan for the hivemind gh cache"
make test
```

Expected: all packages `ok`. Leave `scripts/` untracked.

---

### Task 1: Classify commands

**Files:**
- Create: `internal/ghcache/classify.go`
- Test: `internal/ghcache/classify_test.go`

**Step 1: Write the failing test**

```go
package ghcache

import (
	"reflect"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		args string
		ok   bool
		want []Check // checks for repo o/r
	}{
		{"issue view 44", true, []Check{{Path: "repos/o/r/issues/44"}}},
		{"issue view -R o/r 44 --comments", true, []Check{
			{Path: "repos/o/r/issues/44"},
			{Path: "repos/o/r/issues/44/comments?per_page=100", SinglePage: true},
		}},
		{"issue view 44 --json title,comments -q .title", true, []Check{
			{Path: "repos/o/r/issues/44"},
			{Path: "repos/o/r/issues/44/comments?per_page=100", SinglePage: true},
		}},
		{"issue view 44 --json=title,body", true, []Check{{Path: "repos/o/r/issues/44"}}},
		{"issue view 44 --json projectItems", false, nil},
		{"issue view 44 --web", false, nil},
		{"issue view https://github.com/o/r/issues/44", false, nil},
		{"issue view 44 -R ghe.example.com/o/r", false, nil},
		{"issue list", false, nil},
		{"issue edit 44 --add-assignee @me", false, nil},
		{"api repos/o/r/issues?state=open", true, []Check{{Path: "repos/o/r/issues?state=open"}}},
		{"api /repos/o/r/issues --jq .[].number", true, []Check{{Path: "repos/o/r/issues"}}},
		{"api -X GET repos/o/r", true, []Check{{Path: "repos/o/r"}}},
		{"api -X POST repos/o/r/issues", false, nil},
		{"api repos/o/r/issues -f title=x", false, nil},
		{"api repos/o/r/issues -ftitle=x", false, nil},
		{"api repos/o/r/issues --paginate", false, nil},
		{"api repos/o/r/issues -i", false, nil},
		{"api repos/{owner}/{repo}/issues", false, nil},
		{"api graphql", false, nil},
		{"run view 7 --log", true, []Check{{Path: "repos/o/r/actions/runs/7"}}},
		{"run view --log-failed 7", true, []Check{{Path: "repos/o/r/actions/runs/7"}}},
		{"run view 7", false, nil},
		{"run view 7 --log --job 3", false, nil},
		{"run view abc --log", false, nil},
	}
	for _, c := range cases {
		cmd, ok := Classify(strings.Fields(c.args))
		if ok != c.ok {
			t.Errorf("Classify(%q) ok = %v, want %v", c.args, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if got := cmd.Checks("o/r"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Classify(%q).Checks = %+v, want %+v", c.args, got, c.want)
		}
	}
}
```

**Step 2:** Run `go test ./internal/ghcache/`. Expected: FAIL, `undefined: Classify`.

**Step 3: Implement**

```go
// Package ghcache is the pure (stdlib-only) half of `hivemind gh`: which gh
// commands may be cached, how to check they are current, and where the saved
// answers live.
package ghcache

import (
	"regexp"
	"strings"
)

// Kind is the family of a cacheable command.
type Kind int

// The cacheable command families.
const (
	IssueView Kind = iota + 1
	API
	RunLog
)

// Command is a gh invocation that may be served from cache.
type Command struct {
	Kind     Kind
	Arg      string // issue number, run id, or API path
	Repo     string // from -R/--repo; "" if not given
	Comments bool
}

// Check is one REST path whose ETag shows whether a saved answer is current.
type Check struct {
	Path string
	// SinglePage means the answer spans every page, so a response with a next
	// page cannot be validated by this one request.
	SinglePage bool
}

// NeedsRepo reports whether the checks depend on the repository.
func (c Command) NeedsRepo() bool { return c.Kind != API }

// Checks returns the REST paths to revalidate for repo ("owner/name").
func (c Command) Checks(repo string) []Check {
	switch c.Kind {
	case API:
		return []Check{{Path: c.Arg}}
	case RunLog:
		return []Check{{Path: "repos/" + repo + "/actions/runs/" + c.Arg}}
	default:
		base := "repos/" + repo + "/issues/" + c.Arg
		out := []Check{{Path: base}}
		if c.Comments {
			out = append(out, Check{Path: base + "/comments?per_page=100", SinglePage: true})
		}
		return out
	}
}

var (
	numberRE = regexp.MustCompile(`^[0-9]+$`)
	repoRE   = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9._-]+$`)
)

// ValidRepo reports whether s is a plain "owner/name".
func ValidRepo(s string) bool { return repoRE.MatchString(s) }

// restFields are the `issue view --json` fields that change only when the REST
// issue or its comments change.
var restFields = map[string]bool{
	"assignees": true, "author": true, "body": true, "closedAt": true,
	"comments": true, "createdAt": true, "id": true, "labels": true,
	"milestone": true, "number": true, "reactionGroups": true, "state": true,
	"stateReason": true, "title": true, "updatedAt": true, "url": true,
}

// Classify reports whether args (everything after "gh") may be cached. It
// accepts only flags it knows; anything else is not cacheable.
func Classify(args []string) (Command, bool) {
	switch {
	case len(args) >= 2 && args[0] == "issue" && args[1] == "view":
		return classifyIssue(args[2:])
	case len(args) >= 2 && args[0] == "run" && args[1] == "view":
		return classifyRun(args[2:])
	case len(args) >= 1 && args[0] == "api":
		return classifyAPI(args[1:])
	}
	return Command{}, false
}

type flagSpec map[string]bool // flag name -> takes a value

// parseFlags splits args into known flags and positionals.
func parseFlags(args []string, spec flagSpec) (map[string]string, []string, bool) {
	flags := map[string]string{}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		name, value, hasValue := a, "", false
		if strings.HasPrefix(a, "--") {
			name, value, hasValue = strings.Cut(a, "=")
		}
		takesValue, known := spec[name]
		if !known || (!takesValue && hasValue) {
			return nil, nil, false
		}
		if takesValue && !hasValue {
			if i+1 >= len(args) {
				return nil, nil, false
			}
			i++
			value = args[i]
		}
		flags[name] = value
	}
	return flags, pos, true
}

func first(flags map[string]string, names ...string) (string, bool) {
	for _, n := range names {
		if v, ok := flags[n]; ok {
			return v, true
		}
	}
	return "", false
}

func repoFlag(flags map[string]string) (string, bool) {
	r, ok := first(flags, "-R", "--repo")
	if ok && !ValidRepo(r) {
		return "", false
	}
	return r, true
}

func classifyIssue(args []string) (Command, bool) {
	flags, pos, ok := parseFlags(args, flagSpec{
		"-R": true, "--repo": true, "-c": false, "--comments": false,
		"--json": true, "-q": true, "--jq": true, "-t": true, "--template": true,
	})
	if !ok || len(pos) != 1 || !numberRE.MatchString(pos[0]) {
		return Command{}, false
	}
	repo, ok := repoFlag(flags)
	if !ok {
		return Command{}, false
	}
	_, comments := first(flags, "-c", "--comments")
	if fields, has := first(flags, "--json"); has {
		for _, f := range strings.Split(fields, ",") {
			if !restFields[f] {
				return Command{}, false
			}
			comments = comments || f == "comments"
		}
	}
	return Command{Kind: IssueView, Arg: pos[0], Repo: repo, Comments: comments}, true
}

func classifyRun(args []string) (Command, bool) {
	flags, pos, ok := parseFlags(args, flagSpec{
		"-R": true, "--repo": true, "--log": false, "--log-failed": false,
	})
	if !ok || len(pos) != 1 || !numberRE.MatchString(pos[0]) {
		return Command{}, false
	}
	_, all := flags["--log"]
	_, failed := flags["--log-failed"]
	repo, ok := repoFlag(flags)
	if !ok || all == failed {
		return Command{}, false
	}
	return Command{Kind: RunLog, Arg: pos[0], Repo: repo}, true
}

func classifyAPI(args []string) (Command, bool) {
	flags, pos, ok := parseFlags(args, flagSpec{
		"-X": true, "--method": true, "-q": true, "--jq": true, "-t": true, "--template": true,
	})
	if !ok || len(pos) != 1 {
		return Command{}, false
	}
	if m, has := first(flags, "-X", "--method"); has && !strings.EqualFold(m, "GET") {
		return Command{}, false
	}
	path := strings.TrimPrefix(pos[0], "/")
	if path == "graphql" || strings.Contains(path, "{") || strings.Contains(path, "://") {
		return Command{}, false
	}
	return Command{Kind: API, Arg: path}, true
}
```

**Step 4:** Run `go test ./internal/ghcache/`. Expected: PASS.

**Step 5:** `git add internal/ghcache && git commit -m "feat: classify cacheable gh commands"`

---

### Task 2: Store answers on disk

**Files:**
- Create: `internal/ghcache/entry.go`
- Test: `internal/ghcache/entry_test.go`

**Step 1: Write the failing test**

```go
package ghcache

import (
	"os"
	"testing"
)

func TestCacheRoundTripAndPrune(t *testing.T) {
	c := Cache{Root: t.TempDir()}
	key := Key("", "o/r", []string{"issue", "view", "1"})
	if key == Key("", "o/r", []string{"issue", "view", "2"}) {
		t.Fatal("different args must give different keys")
	}
	if _, ok := c.Load(key); ok {
		t.Fatal("empty cache must miss")
	}
	in := Entry{ETags: map[string]string{"p": `W/"a"`}, Stdout: []byte("out\x00\n"), Stderr: []byte("warn\n")}
	path, err := c.Save(key, in)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := c.Load(key)
	if !ok || string(got.Stdout) != "out\x00\n" || string(got.Stderr) != "warn\n" || got.ETags["p"] != `W/"a"` {
		t.Fatalf("round trip = %+v ok=%v", got, ok)
	}
	in.Stdout = []byte("new")
	if _, err := c.Save(key, in); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Load(key); string(got.Stdout) != "new" {
		t.Fatalf("overwrite = %q", got.Stdout)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Load(key); ok {
		t.Fatal("entry without stdout.log must miss")
	}
	if err := c.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.dir(key)); !os.IsNotExist(err) {
		t.Fatalf("prune left the entry: %v", err)
	}
}
```

**Step 2:** Run `go test ./internal/ghcache/`. Expected: FAIL, `undefined: Cache`.

**Step 3: Implement**

```go
package ghcache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

// Cache is a directory of saved gh answers.
type Cache struct{ Root string }

// Entry is one saved answer and the ETags it was valid for.
type Entry struct {
	ETags  map[string]string `json:"etags"`
	Stdout []byte            `json:"-"`
	Stderr []byte            `json:"-"`
}

// stdoutName ends in .log so the retention sweep manages it.
const (
	stdoutName = "stdout.log"
	stderrName = "stderr"
	metaName   = "meta.json"
)

// Key identifies a command for a host and repository.
func Key(host, repo string, args []string) string {
	b, _ := json.Marshal(append([]string{host, repo}, args...))
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (c Cache) dir(key string) string { return filepath.Join(c.Root, "entries", key) }

// Load returns the saved entry. Any missing or unreadable part is a miss.
func (c Cache) Load(key string) (Entry, bool) {
	var e Entry
	meta, err := os.ReadFile(filepath.Join(c.dir(key), metaName))
	if err != nil || json.Unmarshal(meta, &e) != nil {
		return Entry{}, false
	}
	if e.Stdout, err = os.ReadFile(filepath.Join(c.dir(key), stdoutName)); err != nil {
		return Entry{}, false
	}
	if e.Stderr, err = os.ReadFile(filepath.Join(c.dir(key), stderrName)); err != nil {
		return Entry{}, false
	}
	return e, true
}

// Save writes e under key and returns the path of the saved stdout. The entry
// is built aside and renamed into place so readers never see a mix.
func (c Cache) Save(key string, e Entry) (string, error) {
	tmpRoot := filepath.Join(c.Root, "tmp")
	for _, d := range []string{tmpRoot, filepath.Join(c.Root, "entries")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
	}
	tmp, err := os.MkdirTemp(tmpRoot, "e")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	meta, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	for name, body := range map[string][]byte{metaName: meta, stdoutName: e.Stdout, stderrName: e.Stderr} {
		if err := os.WriteFile(filepath.Join(tmp, name), body, 0o600); err != nil {
			return "", err
		}
	}
	if err := os.RemoveAll(c.dir(key)); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, c.dir(key)); err != nil {
		return "", err
	}
	return filepath.Join(c.dir(key), stdoutName), nil
}

// Prune removes entries whose stdout the retention sweep has deleted.
func (c Cache) Prune() error {
	root := filepath.Join(c.Root, "entries")
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range entries {
		dir := filepath.Join(root, d.Name())
		if _, err := os.Stat(filepath.Join(dir, stdoutName)); os.IsNotExist(err) {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return nil
}
```

**Step 4:** Run `go test ./internal/ghcache/`. Expected: PASS.

**Step 5:** `git add internal/ghcache && git commit -m "feat: on-disk store for gh answers"`

---

### Task 3: Freshness check

**Files:**
- Create: `cmd/hivemind/gh_check.go`
- Test: `cmd/hivemind/gh_check_test.go`

**Step 1: Write the failing test**

```go
package main

import (
	"context"
	"testing"
)

func TestCheckETag(t *testing.T) {
	cases := []struct {
		name, out string
		code      int
		want      checkResult
		wantErr   bool
		etag      string // sent with the request
	}{
		{"fresh", "HTTP/2.0 200 OK\r\nEtag: W/\"a\"\r\n\r\n{}", 0, checkResult{etag: `W/"a"`}, false, ""},
		{"unchanged", "HTTP/2.0 304 Not Modified\r\n\r\n", 1, checkResult{unchanged: true}, false, "x"},
		{"paged", "HTTP/2.0 200 OK\r\nETag: \"b\"\r\nLink: <u>; rel=\"next\"\r\n\r\n[]", 0, checkResult{etag: `"b"`, hasNext: true}, false, ""},
		{"not found", "HTTP/2.0 404 Not Found\r\n\r\n", 1, checkResult{}, true, ""},
		{"offline", "", 1, checkResult{}, true, ""},
		{"no etag", "HTTP/2.0 200 OK\r\n\r\n{}", 0, checkResult{}, true, ""},
	}
	for _, c := range cases {
		run := func(context.Context, ...string) (ghResult, error) {
			return ghResult{stdout: []byte(c.out), code: c.code}, nil
		}
		got, err := checkETag(context.Background(), run, "p", c.etag)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("%s: got %+v err=%v", c.name, got, err)
		}
	}
}
```

**Step 2:** Run `make test`. Expected: FAIL, `undefined: checkResult`.

**Step 3: Implement**

```go
package main

import (
	"context"
	"fmt"
	"strings"
)

// ghResult is the captured outcome of one gh process.
type ghResult struct {
	stdout, stderr []byte
	code           int
}

// ghCapture runs gh and captures it. err is set only if gh could not run.
type ghCapture func(ctx context.Context, args ...string) (ghResult, error)

type checkResult struct {
	unchanged bool
	etag      string
	hasNext   bool
}

// checkETag asks GitHub whether path still matches etag.
func checkETag(ctx context.Context, run ghCapture, path, etag string) (checkResult, error) {
	args := []string{"api", "-i", path}
	if etag != "" {
		args = append(args, "-H", "If-None-Match: "+etag)
	}
	res, err := run(ctx, args...)
	if err != nil {
		return checkResult{}, err
	}
	head, _, _ := strings.Cut(strings.ReplaceAll(string(res.stdout), "\r\n", "\n"), "\n\n")
	lines := strings.Split(head, "\n")
	status := strings.Fields(lines[0])
	if len(status) < 2 || !strings.HasPrefix(status[0], "HTTP/") {
		return checkResult{}, fmt.Errorf("no HTTP status from gh api %s", path)
	}
	if status[1] == "304" && etag == "" {
		return checkResult{}, fmt.Errorf("unexpected 304 for %s", path)
	}
	if status[1] == "304" {
		return checkResult{unchanged: true}, nil
	}
	if status[1] != "200" {
		return checkResult{}, fmt.Errorf("gh api %s: HTTP %s", path, status[1])
	}
	var out checkResult
	for _, l := range lines[1:] {
		name, value, _ := strings.Cut(l, ":")
		switch strings.ToLower(name) {
		case "etag":
			out.etag = strings.TrimSpace(value)
		case "link":
			out.hasNext = strings.Contains(value, `rel="next"`)
		}
	}
	if out.etag == "" {
		return checkResult{}, fmt.Errorf("gh api %s: no ETag", path)
	}
	return out, nil
}
```

**Step 4:** Run `make test`. Expected: PASS.

**Step 5:** `git add cmd/hivemind && git commit -m "feat: ETag freshness check through gh api"`

---

### Task 4: Extract CI run recording

A refactor with no behavior change, so the next task can delete the old command.

**Files:**
- Create: `cmd/hivemind/gh_record.go`
- Modify: `cmd/hivemind/cilogs_cmd.go`

**Step 1:** Move `writeArgs`, `writeEntry` and `itoa64` into `gh_record.go`, and add `recordRun` there, cut from `cacheMiss` (everything from the `--json` metadata call through the failed-jobs loop, minus writing `run.log`):

```go
// recordRun writes the run-summary and failed-job memory entries for a log
// that is already saved at logPath.
func recordRun(ctx context.Context, gh func(context.Context, ...string) ([]byte, error),
	sess *mcp.ClientSession, repo, runID string, logOut []byte, logPath string) error {
	metaOut, err := gh(ctx, "run", "view", runID, "-R", repo, "--json",
		"workflowName,conclusion,headSha,headBranch,event,jobs")
	if err != nil {
		return fmt.Errorf("gh metadata fetch: %w", err)
	}
	var meta cilog.RunMeta
	if err := json.Unmarshal(metaOut, &meta); err != nil {
		return fmt.Errorf("parsing gh metadata: %w", err)
	}
	meta.Repo, meta.RunID = repo, runID

	tags := append(cilog.Tags(repo, runID, meta.WorkflowName, meta.HeadSHA, meta.StatusWord()), cilog.LogPathTag(logPath))
	if err := writeEntry(ctx, sess, writeArgs{
		content:    cilog.BuildRunSummary(meta),
		externalID: cilog.RunExternalID(repo, runID),
		tags:       tags,
	}); err != nil {
		return fmt.Errorf("caching summary: %w", err)
	}
	for _, j := range meta.FailedJobs() {
		body := cilog.ExtractJobFailure(string(logOut), j.Name)
		if body == "" {
			body = fmt.Sprintf("job %q failed (no error lines isolated; see %s)", j.Name, logPath)
		}
		if err := writeEntry(ctx, sess, writeArgs{
			content:    body,
			externalID: cilog.JobExternalID(repo, runID, itoa64(j.DatabaseID)),
			tags: []string{
				"repo:" + repo, "run_id:" + runID, "job:" + j.Name,
				"status:fail", cilog.LogPathTag(logPath),
			},
		}); err != nil {
			return fmt.Errorf("caching job failure: %w", err)
		}
	}
	return nil
}
```

In `cacheMiss`, after writing `run.log`, replace the moved block with:

```go
	if err := recordRun(ctx, d.gh, sess, repo, a.runID, logOut, runLog); err != nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 1
	}
```

**Step 2:** The next task deletes `cilogs_cmd_test.go`, which holds the only check that memory entries get written. Keep that coverage: create `cmd/hivemind/gh_record_test.go` with a `TestRecordRun_WritesSummaryAndFailures` built from `TestCILogs_CacheMissFetchesAndPopulates`. Keep its store, test server and port file setup and its `metaJSON` and `logText`, then replace the `runCILogsWith` call with:

```go
	sess, err := dialDaemon(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	gh := func(context.Context, ...string) ([]byte, error) { return []byte(metaJSON), nil }
	if err := recordRun(context.Background(), gh, sess, "causewayai/hivemind", "42",
		[]byte(logText), filepath.Join(dir, "stdout.log")); err != nil {
		t.Fatal(err)
	}
```

Keep its two `GetMemoryByExternalID` assertions.

Run `make test`. Expected: PASS.

**Step 3:** `git add cmd/hivemind && git commit -m "refactor: extract CI run recording"`

---

### Task 5: The `hivemind gh` command

**Files:**
- Create: `cmd/hivemind/gh_cmd.go`, `cmd/hivemind/gh_cmd_test.go`
- Modify: `cmd/hivemind/main.go`
- Delete: `cmd/hivemind/cilogs_cmd.go`, `cmd/hivemind/cilogs_cmd_test.go`

**Step 1: Write the failing tests**

```go
package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/ghcache"
)

// fakeGH answers freshness checks from etag and real commands from out.
type fakeGH struct {
	etag, out       string
	code            int
	offline         bool
	real, passed    int
	recorded        []string
}

func (f *fakeGH) deps(t *testing.T, stdout, stderr *bytes.Buffer) ghDeps {
	t.Helper()
	return ghDeps{
		stdout: stdout, stderr: stderr,
		cache: ghcache.Cache{Root: t.TempDir()},
		capture: func(_ context.Context, args ...string) (ghResult, error) {
			if len(args) > 2 && args[0] == "api" && args[1] == "-i" {
				switch {
				case f.offline:
					return ghResult{code: 1}, nil
				case args[len(args)-1] == "If-None-Match: "+f.etag:
					return ghResult{stdout: []byte("HTTP/2.0 304 Not Modified\n\n"), code: 1}, nil
				}
				return ghResult{stdout: []byte("HTTP/2.0 200 OK\nEtag: " + f.etag + "\n\n{}")}, nil
			}
			f.real++
			return ghResult{stdout: []byte(f.out), stderr: []byte("note\n"), code: f.code}, nil
		},
		passthrough: func(context.Context, []string) int { f.passed++; return 0 },
		record: func(_ context.Context, repo, runID string, _ []byte, _ string) {
			f.recorded = append(f.recorded, repo+"#"+runID)
		},
	}
}

func TestGH_HitReplaysAndChangeRefetches(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "title: x\n"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	args := strings.Fields("issue view 44 -R o/r")

	for i := 0; i < 2; i++ {
		out.Reset()
		errOut.Reset()
		if code := runGHWith(context.Background(), d, args); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if out.String() != "title: x\n" || errOut.String() != "note\n" {
			t.Fatalf("call %d: stdout=%q stderr=%q", i, out.String(), errOut.String())
		}
	}
	if f.real != 1 {
		t.Fatalf("real runs = %d, want 1", f.real)
	}

	f.etag, f.out = `"2"`, "title: y\n"
	out.Reset()
	runGHWith(context.Background(), d, args)
	if out.String() != "title: y\n" || f.real != 2 {
		t.Fatalf("changed issue: %q real=%d", out.String(), f.real)
	}
}

func TestGH_NotCached(t *testing.T) {
	for name, f := range map[string]*fakeGH{
		"empty output": {etag: `"1"`, out: ""},
		"failure":      {etag: `"1"`, out: "boom", code: 1},
	} {
		var out, errOut bytes.Buffer
		d := f.deps(t, &out, &errOut)
		args := strings.Fields("run view 7 --log -R o/r")
		for i := 0; i < 2; i++ {
			if code := runGHWith(context.Background(), d, args); code != f.code {
				t.Fatalf("%s: exit %d, want %d", name, code, f.code)
			}
		}
		if f.real != 2 || len(f.recorded) != 0 {
			t.Fatalf("%s: real=%d recorded=%v", name, f.real, f.recorded)
		}
	}
}

func TestGH_Passthrough(t *testing.T) {
	cases := map[string]func(*ghDeps, *fakeGH){
		"issue edit 1":          func(*ghDeps, *fakeGH) {},
		"issue view 1 -R o/r":   func(d *ghDeps, _ *fakeGH) { d.tty = true },
		"issue view 2 -R o/r":   func(_ *ghDeps, f *fakeGH) { f.offline = true },
	}
	for args, setup := range cases {
		f := &fakeGH{etag: `"1"`, out: "x"}
		var out, errOut bytes.Buffer
		d := f.deps(t, &out, &errOut)
		setup(&d, f)
		runGHWith(context.Background(), d, strings.Fields(args))
		if f.passed != 1 || f.real != 0 {
			t.Errorf("%q: passed=%d real=%d", args, f.passed, f.real)
		}
	}
}

func TestGH_RunLogReturnsRawLogAndRecordsOnce(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "build\tstep\tline\n"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	for i := 0; i < 2; i++ {
		out.Reset()
		runGHWith(context.Background(), d, strings.Fields("run view 7 --log -R o/r"))
		if out.String() != f.out {
			t.Fatalf("call %d returned %q", i, out.String())
		}
	}
	if len(f.recorded) != 1 || f.recorded[0] != "o/r#7" {
		t.Fatalf("recorded = %v", f.recorded)
	}
}
```

**Step 2:** Run `make test`. Expected: FAIL, `undefined: ghDeps`.

**Step 3: Implement `gh_cmd.go`**

```go
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/causewayai/hivemind/internal/ghcache"
)

type ghDeps struct {
	stdout, stderr io.Writer
	tty            bool // gh formats differently on a terminal
	cache          ghcache.Cache
	capture        ghCapture
	passthrough    func(ctx context.Context, args []string) int
	record         func(ctx context.Context, repo, runID string, log []byte, logPath string)
}

func runGH(args []string) int {
	info, err := os.Stdout.Stat()
	tty := err == nil && info.Mode()&os.ModeCharDevice != 0
	return runGHWith(context.Background(), ghDeps{
		stdout: os.Stdout, stderr: os.Stderr,
		tty:         tty || os.Getenv("GH_FORCE_TTY") != "" || os.Getenv("CLICOLOR_FORCE") != "",
		cache:       ghcache.Cache{Root: filepath.Join(runtimeDir(), "gh-cache")},
		capture:     captureGH,
		passthrough: passthroughGH,
		record:      recordRunInMemory,
	}, args)
}

func captureGH(ctx context.Context, args ...string) (ghResult, error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return ghResult{}, err
	}
	return ghResult{stdout: out.Bytes(), stderr: errOut.Bytes(), code: cmd.ProcessState.ExitCode()}, nil
}

func passthroughGH(ctx context.Context, args []string) int {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return exit.ExitCode()
	case err != nil:
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 127
	}
	return 0
}

// recordRunInMemory is best effort: it must not change what the caller sees.
func recordRunInMemory(ctx context.Context, repo, runID string, log []byte, logPath string) {
	gh := func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "gh", args...).Output()
	}
	sess, err := connectChecked(ctx)
	if err == nil {
		defer func() { _ = sess.Close() }()
		err = recordRun(ctx, gh, sess, repo, runID, log, logPath)
	}
	if err != nil && os.Getenv("HIVEMIND_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "hivemind: recording run: %v\n", err)
	}
}

// resolveGHRepo answers which repository gh would use here. gh repo view costs
// an API call, so the answer is remembered until the git remotes change.
func resolveGHRepo(ctx context.Context, d ghDeps, explicit string) (string, bool) {
	if explicit != "" {
		return explicit, true
	}
	if env := os.Getenv("GH_REPO"); env != "" {
		return env, ghcache.ValidRepo(env)
	}
	remotes, err := exec.CommandContext(ctx, "git", "config", "--get-regexp", `^remote\.`).Output()
	if err != nil {
		return "", false
	}
	memo := filepath.Join(d.cache.Root, "repos", ghcache.Key(os.Getenv("GH_HOST"), "", []string{string(remotes)}))
	if b, err := os.ReadFile(memo); err == nil && ghcache.ValidRepo(string(b)) {
		return string(b), true
	}
	res, err := d.capture(ctx, "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
	repo := strings.TrimSpace(string(res.stdout))
	if err != nil || res.code != 0 || !ghcache.ValidRepo(repo) {
		return "", false
	}
	if os.MkdirAll(filepath.Dir(memo), 0o700) == nil {
		_ = os.WriteFile(memo, []byte(repo), 0o600)
	}
	return repo, true
}

func runGHWith(ctx context.Context, d ghDeps, args []string) int {
	cmd, ok := ghcache.Classify(args)
	if !ok || d.tty {
		return d.passthrough(ctx, args)
	}
	var repo string
	if cmd.NeedsRepo() {
		if repo, ok = resolveGHRepo(ctx, d, cmd.Repo); !ok {
			return d.passthrough(ctx, args)
		}
	}

	key := ghcache.Key(os.Getenv("GH_HOST"), repo, args)
	saved, hit := d.cache.Load(key)

	// ETags are read before the real command runs, so a change made in between
	// causes a refetch next time.
	etags := map[string]string{}
	for _, c := range cmd.Checks(repo) {
		old := saved.ETags[c.Path]
		if c.SinglePage && !hit {
			// A 304 carries no Link header. If anything earlier changed, force
			// a 200 so that a newly added next page is visible.
			old = ""
		}
		res, err := checkETag(ctx, d.capture, c.Path, old)
		if err != nil || (c.SinglePage && res.hasNext) {
			return d.passthrough(ctx, args)
		}
		if res.unchanged {
			etags[c.Path] = old
			continue
		}
		etags[c.Path], hit = res.etag, false
	}
	if hit {
		return emit(d, saved.Stdout, saved.Stderr, 0)
	}

	res, err := d.capture(ctx, args...)
	if err != nil {
		return d.passthrough(ctx, args)
	}
	code := emit(d, res.stdout, res.stderr, res.code)
	if res.code != 0 || len(res.stdout) == 0 {
		return code
	}
	path, err := d.cache.Save(key, ghcache.Entry{ETags: etags, Stdout: res.stdout, Stderr: res.stderr})
	if err == nil && cmd.Kind == ghcache.RunLog {
		d.record(ctx, repo, cmd.Arg, res.stdout, path)
	}
	return code
}

func emit(d ghDeps, stdout, stderr []byte, code int) int {
	_, _ = d.stderr.Write(stderr)
	if _, err := d.stdout.Write(stdout); err != nil {
		return 1
	}
	return code
}
```

Also add a test: save an `issue view N --comments` answer, then have the issue path return a new ETag while the comments path would answer 304 to the old one and reports `rel="next"` on a 200. The command must pass through.

**Step 4: Wire it up.** Delete `cilogs_cmd.go` and its test. In `main.go`:

```go
	case "gh":
		return runGH(args[1:])
	case "ci-logs": // alias kept for existing hooks and rules
		return runGH(args[1:])
```

Replace the `ci-logs` usage line with:

```
  gh        run gh with a revalidating cache (see: hivemind gh issue view 1)
```

Update the package comment in `main.go` to name `gh` instead of `ci-logs`. If `main_test.go` asserts on the old usage text, update it.

**Step 5:** Run `make test`. Expected: PASS.

**Step 6:** `git add -A cmd && git commit -m "feat: hivemind gh, a revalidating cache that returns gh's own output"`

---

### Task 6: Hook rewrite

**Files:**
- Create: `internal/ghcache/rewrite.go`, `internal/ghcache/rewrite_test.go`
- Modify: `cmd/hivemind/hook_cmd.go`, `cmd/hivemind/hook_cmd_test.go`
- Delete: `internal/cilog/rewrite.go`, `internal/cilog/rewrite_test.go`

**Step 1: Write the failing test**

```go
package ghcache

import "testing"

func TestRewrite(t *testing.T) {
	yes := []string{
		`gh run view 42 --log -R o/r`,
		`gh issue view 44 -R o/r --comments`,
		`gh api "repos/o/r/issues?state=open&labels=ready&per_page=100"`,
		`gh api repos/o/r/issues --jq '.[] | [.number, .title] | @tsv'`,
	}
	for _, in := range yes {
		if got, ok := Rewrite(in); !ok || got != "hivemind "+in {
			t.Errorf("Rewrite(%q) = %q, %v", in, got, ok)
		}
	}
	no := []string{
		`gh issue list`,
		`echo gh issue view 1`,
		`hivemind gh issue view 1`,
		`gh issue view 1 && rm -rf /`,
		`gh issue view 1 | head`,
		`gh issue view 1 > f`,
		`gh issue view 1 2>&1`,
		`gh issue view $N`,
		`gh api "repos/o/r/$(whoami)"`,
		"gh api repos/o/r\nrm x",
		`gh api 'unterminated`,
		`GH_HOST=x gh issue view 1`,
	}
	for _, in := range no {
		if got, ok := Rewrite(in); ok {
			t.Errorf("Rewrite(%q) = %q, want no rewrite", in, got)
		}
	}
}
```

**Step 2:** Run `go test ./internal/ghcache/`. Expected: FAIL, `undefined: Rewrite`.

**Step 3: Implement**

```go
package ghcache

import "strings"

// Rewrite returns cmd prefixed with "hivemind " when it is exactly one
// cacheable gh command. It under-matches on purpose: a missed rewrite costs a
// live fetch, a wrong one breaks or launders a command.
func Rewrite(cmd string) (string, bool) {
	trimmed := strings.TrimSpace(cmd)
	words, ok := splitSimple(trimmed)
	if !ok || len(words) < 2 || words[0] != "gh" {
		return "", false
	}
	if _, ok := Classify(words[1:]); !ok {
		return "", false
	}
	return "hivemind " + trimmed, true
}

// splitSimple splits a single shell command into words. It refuses anything
// the shell would do more with than remove quotes.
func splitSimple(s string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	var quote rune
	inWord := false
	for _, r := range s {
		switch {
		case quote == '\'' && r != '\'':
			cur.WriteRune(r)
		case quote == '"' && r != '"':
			if strings.ContainsRune("$`\\", r) {
				return nil, false
			}
			cur.WriteRune(r)
		case quote != 0: // closing quote
			quote = 0
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case strings.ContainsRune("&|;<>()$`\\\n\r#", r):
			return nil, false
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, true
}
```

**Step 4:** In `hook_cmd.go`, replace `cilog.RewriteGHLogCommand(cmd)` with `ghcache.Rewrite(cmd)`, swap the import, and set the reason to `"hivemind gh cache: same output, revalidated with GitHub"`. In `hook_cmd_test.go`, expect `hivemind gh run view 42 --log -R o/r`. Delete the two `cilog` rewrite files.

**Step 5:** Run `make test`. Expected: PASS.

**Step 6:** `git add -A cmd internal && git commit -m "feat: hook rewrites cacheable gh commands to hivemind gh"`

---

### Task 7: Retention and lint

**Files:**
- Modify: `internal/config/config.go`, `internal/cilog/retention/ticker.go`, `cmd/hivemindd/main.go`, `.golangci.yml`
- Test: `internal/cilog/retention/ticker_test.go`

**Step 1: Write the failing test** (add to `ticker_test.go`; match its existing imports)

```go
func TestRunTicker_SweepsGHCache(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "h.db"), 768)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	c := ghcache.Cache{Root: filepath.Join(dir, "gh-cache")}
	path, err := c.Save("k", ghcache.Entry{Stdout: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // one immediate sweep, then return
	RunTicker(ctx, s, TickerConfig{
		Dir: filepath.Join(dir, "ci-logs"), GHCacheDir: c.Root,
		MaxAge: 24 * time.Hour, Interval: time.Hour,
	})
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("expired gh entry not removed: %v", err)
	}
}
```

**Step 2:** Run `make test`. Expected: FAIL, `unknown field GHCacheDir`.

Also in `sweep.go`, `gh-cache` entries can be replaced while the sweep walks them. In the `WalkDir` callback, return `nil` when `d.Info()` fails with `fs.ErrNotExist`.

**Step 3: Implement.** Add `GHCacheDir string` to `TickerConfig`. Replace the `sweep` closure with:

```go
	sweep := func() {
		for _, dir := range []string{cfg.Dir, cfg.GHCacheDir} {
			if dir == "" {
				continue
			}
			res, err := Sweep(s, dir, cfg.MaxAge, cfg.MaxSize, time.Now())
			if err != nil {
				log.Printf("cache sweep error in %s: %v", dir, err)
				continue
			}
			if res.FilesDeleted > 0 {
				log.Printf("cache sweep %s: removed %d files (%d bytes), %d memory entries",
					dir, res.FilesDeleted, res.BytesDeleted, res.EntriesDeleted)
			}
		}
		if cfg.GHCacheDir != "" {
			if err := (ghcache.Cache{Root: cfg.GHCacheDir}).Prune(); err != nil {
				log.Printf("gh cache prune error: %v", err)
			}
		}
	}
```

In `config.go`, add:

```go
// GHCacheDir holds saved `hivemind gh` answers.
func (c *Config) GHCacheDir() string { return filepath.Join(c.RuntimeDir(), "gh-cache") }
```

In `cmd/hivemindd/main.go`, pass `GHCacheDir: cfg.GHCacheDir()` to `TickerConfig`.

In `.golangci.yml`, add under `depguard.rules`:

```yaml
        ghcache:
          files:
            - "**/internal/ghcache/**"
          deny:
            - pkg: github.com/causewayai/hivemind
              desc: "internal/ghcache is linked into the cgo-free CLI and must not depend on any other package in this module"
```

**Step 4:** Run `make check`. Expected: tests PASS, lint 0 issues. Then `go list -deps ./cmd/hivemind | grep internal/store` should print nothing.

**Step 5:** `git add -A && git commit -m "feat: sweep the gh cache with the CI log cache"`

---

### Task 8: Docs

**Files:**
- Modify: `README.md` ("CI log cache" and "Limitations" sections, `ci-logs` mentions), `docs/ci-log-cache-rules.md`, `docs/DESIGN.md`, `docs/plans/2026-12-13-gh-wrapper-cache-design.md`

1. README: document `hivemind gh`: what is cached (the design's table), that everything else passes through, the `gh-cache` location, `HIVEMIND_DEBUG`, and the known limits (project board, needs network).
2. README: warn not to add a blanket `Bash(hivemind gh:*)` permission allow rule, since pass-through means it would also allow writes and deletes. Allow the read forms only, such as `Bash(hivemind gh issue view:*)`.
3. README "Limitations": remove the "No CLI" and "No ETL" claims that are no longer true.
4. Rules snippet: replace `hivemind ci-logs run view` with `hivemind gh run view`, and add the issue and api forms.
5. DESIGN.md: append a section saying why answers are revalidated, not expired, why output is replayed, and that the run summary memory entry is insert-if-absent, so a re-run does not update it.
6. Design doc: add the three refinements from the top of this plan.

Commit: `git commit -am "docs: hivemind gh"`

---

### Task 9: Verify against Detour

Use a throwaway data directory so `~/.hivemind` is untouched.

```bash
cd ~/causeway/hivemind
S=$(mktemp -d)
CGO_ENABLED=1 go build -o "$S/" ./cmd/hivemind ./cmd/hivemindd
export HIVEMIND_DATA_DIR="$S/data/hivemind.db" HIVEMIND_PORT=8931
cd ~/auditballin/Detour
rate() { gh api rate_limit --jq .resources.core.remaining; }
gh issue view 44 -R ProjectDetour/Detour > "$S/direct"
"$S/hivemind" gh issue view 44 -R ProjectDetour/Detour > "$S/first"
before=$(rate)
"$S/hivemind" gh issue view 44 -R ProjectDetour/Detour > "$S/second"
echo "core calls on hit: $((before - $(rate)))"
cmp "$S/direct" "$S/first" && cmp "$S/direct" "$S/second" && echo identical
```

Expected: `core calls on hit: 0` and `identical`. Repeat with `gh api "repos/ProjectDetour/Detour/issues?state=open&labels=ready&per_page=100"`.

For CI logs, use a run of `apple-build.yml` or `swiftlint.yml` if one exists; otherwise report that log caching is unverified against real GitHub.

Finish with `"$S/hivemind" daemon stop` and report the results, including anything that did not match.

---

### Task 6b: Checks through the daemon

Do this before Task 7. Follow the design doc's "Addendum: faster checks through
the daemon" exactly.

**Files:** create `internal/ghcheck/` (stdlib only; the handler, given a token
source and an HTTP client) with tests against `httptest`; mount it at
`/gh/check` in `cmd/hivemindd/main.go`; create `cmd/hivemind/gh_daemon.go` (the
client) and use it from `revalidate`, falling back to `checkETag`. Add a
depguard rule for `internal/ghcheck` like the one for `ghcache`.

**Must be tested:** 304 and 200 results; `Link` next page; fingerprint mismatch
and one token refresh; 401 from GitHub; `Origin` header rejected; a path that
tries to leave api.github.com (`//host`, `http://`, `..`, `@`) rejected;
redirects not followed; the token absent from responses, errors and logs; CLI
fallback for each failure; non-github.com host never sent to the daemon.

Task 9 also records the time of a direct call, a miss and a hit.
