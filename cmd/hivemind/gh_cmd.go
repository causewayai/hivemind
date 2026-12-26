package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/causewayai/hivemind/internal/ghcache"
)

type ghDeps struct {
	stdout, stderr io.Writer
	tty            bool // gh formats differently on a terminal
	cache          ghcache.Cache
	binary         func() (string, error) // identifies the gh that will run
	capture        ghCapture
	signingKey     func(ctx context.Context) []byte // from the github.com token
	daemon         ghDaemon
	passthrough    func(ctx context.Context, args []string) int
	record         func(ctx context.Context, repo, runID string, log []byte, logPath string) error
}

func runGH(args []string) int {
	info, err := os.Stdout.Stat()
	tty := err == nil && info.Mode()&os.ModeCharDevice != 0
	return runGHWith(context.Background(), ghDeps{
		stdout: os.Stdout, stderr: os.Stderr,
		tty:         tty || os.Getenv("GH_FORCE_TTY") != "" || os.Getenv("CLICOLOR_FORCE") != "",
		cache:       ghcache.Cache{Root: filepath.Join(runtimeDir(), "gh-cache")},
		binary:      ghBinaryID,
		capture:     captureGH,
		signingKey:  ghSigningKey,
		daemon:      daemonCheck,
		passthrough: passthroughGH,
		record:      recordRunInMemory,
	}, args)
}

// ghBinaryID identifies the gh on PATH by its resolved path, size and mtime.
// Versions format output differently, so one must not replay another's answer.
func ghBinaryID() (string, error) {
	path, err := exec.LookPath("gh")
	if err != nil {
		return "", err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %d %d", path, info.Size(), info.ModTime().UnixNano()), nil
}

// captureGH returns an error only if gh did not start, so that the caller may
// then run it another way without running it twice.
func captureGH(ctx context.Context, args ...string) (ghResult, error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); cmd.ProcessState == nil {
		return ghResult{}, err
	}
	return ghResult{stdout: out.Bytes(), stderr: errOut.Bytes(), code: exitCode(cmd.ProcessState)}, nil
}

// exitCode is the status a shell would report for ps: 128+n for a death by
// signal n, which ProcessState.ExitCode gives as -1.
func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}

// recordTimeout bounds how long recording may delay the caller, whose output
// has already been written.
const recordTimeout = 30 * time.Second

// recordRunInMemory writes nothing to the caller's streams. It uses ensureDaemon, not connectChecked, because restarting an older daemon
// prints to stdout and stderr, and an older daemon takes these writes anyway.
func recordRunInMemory(ctx context.Context, repo, runID string, log []byte, logPath string) error {
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	gh := func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "gh", args...).Output()
	}
	sess, err := ensureDaemon(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	return recordRun(ctx, gh, sess, repo, runID, log, logPath)
}

// recordLog records the run log saved under key and marks the entry, so that a
// failure is tried again on the next hit. It is best effort: it must not change
// what the caller sees.
func recordLog(ctx context.Context, d ghDeps, key, repo, runID string, log []byte) {
	err := d.record(ctx, repo, runID, log, d.cache.StdoutPath(key))
	if err == nil {
		err = d.cache.MarkRecorded(key)
	}
	if err != nil && os.Getenv("HIVEMIND_DEBUG") != "" {
		_, _ = fmt.Fprintf(d.stderr, "hivemind: recording run: %v\n", err)
	}
}

// resolveGHRepo answers which repository gh would use here. gh repo view costs
// an API call, so the answer is remembered until the git remotes change.
//
// The checks go to gh's default host, so a repository that gh finds on another
// host (from a git remote) is not resolved.
func resolveGHRepo(ctx context.Context, d ghDeps, explicit string) (string, bool) {
	if explicit != "" {
		return explicit, true
	}
	if env := os.Getenv("GH_REPO"); env != "" {
		return env, ghcache.ValidRepo(env)
	}
	remotes, ok := gitRemotes(ctx)
	if !ok {
		return "", false
	}
	memo := filepath.Join(d.cache.Root, "repos", ghcache.Key(os.Getenv("GH_HOST"), "", remotes))
	// The newline marks a complete write: a cut-off name could be another repo.
	if b, err := os.ReadFile(memo); err == nil {
		if repo, complete := strings.CutSuffix(string(b), "\n"); complete && ghcache.ValidRepo(repo) {
			return repo, true
		}
	}
	res, err := d.capture(ctx, "repo", "view", "--json", "url", "-q", ".url")
	if err != nil || res.code != 0 {
		return "", false
	}
	repo, ok := repoOnDefaultHost(strings.TrimSpace(string(res.stdout)))
	if !ok {
		return "", false
	}
	if os.MkdirAll(filepath.Dir(memo), 0o700) == nil {
		_ = os.WriteFile(memo, []byte(repo+"\n"), 0o600)
	}
	return repo, true
}

// gitRemotes returns what decides which repository gh picks here: the remote
// URLs as git rewrites them (url.*.insteadOf), and any gh repo set-default.
func gitRemotes(ctx context.Context) ([]string, bool) {
	urls, err := exec.CommandContext(ctx, "git", "remote", "-v").Output()
	if err != nil || len(urls) == 0 {
		return nil, false
	}
	resolved, err := exec.CommandContext(ctx, "git", "config", "--get-regexp", `^remote\..*\.gh-resolved$`).Output()
	// git config exits 1 when nothing matches.
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, false
	}
	return []string{string(urls), string(resolved)}, true
}

// repoOnDefaultHost returns the "owner/name" of a repository URL if it is on
// the host that gh api asks: GH_HOST, else github.com.
func repoOnDefaultHost(repoURL string) (string, bool) {
	host := os.Getenv("GH_HOST")
	if host == "" {
		host = "github.com"
	}
	u, err := url.Parse(repoURL)
	if err != nil || !strings.EqualFold(u.Host, host) {
		return "", false
	}
	repo := strings.TrimPrefix(u.Path, "/")
	return repo, ghcache.ValidRepo(repo)
}

func runGHWith(ctx context.Context, d ghDeps, args []string) int {
	cmd, ok := ghcache.Classify(args)
	// Debug and telemetry logs on stderr describe one run, so they cannot be
	// replayed.
	// gh's HTTP/2 log (GODEBUG=http2debug) also carries its token, so it must
	// not reach the cache.
	debugging := os.Getenv("GH_DEBUG") != "" || os.Getenv("DEBUG") != "" ||
		strings.Contains(os.Getenv("GODEBUG"), "http2debug")
	telemetry := strings.EqualFold(strings.TrimSpace(os.Getenv("GH_TELEMETRY")), "log")
	if !ok || d.tty || debugging || telemetry {
		return d.passthrough(ctx, args)
	}
	binary, err := d.binary()
	if err != nil {
		return d.passthrough(ctx, args)
	}
	var repo string
	if cmd.NeedsRepo() {
		if repo, ok = resolveGHRepo(ctx, d, cmd.Repo); !ok {
			return d.passthrough(ctx, args)
		}
	}

	var signingKey []byte
	if onGitHubCom() {
		signingKey = d.signingKey(ctx)
	}
	key := ghcache.Key(os.Getenv("GH_HOST"), repo, append([]string{binary, accountID(signingKey)}, args...))
	saved, hit := d.cache.Load(key)

	etags, current, ok := checkFreshness(ctx, d, signingKey, cmd.Checks(repo), saved, hit)
	if !ok {
		return d.passthrough(ctx, args)
	}
	if current {
		code := emit(d, saved.Stdout, saved.Stderr, 0)
		if cmd.Kind == ghcache.RunLog && !d.cache.Recorded(key) {
			recordLog(ctx, d, key, repo, cmd.Arg, saved.Stdout)
		}
		return code
	}

	res, err := d.capture(ctx, args...)
	if err != nil {
		return d.passthrough(ctx, args)
	}
	code := emit(d, res.stdout, res.stderr, res.code)
	// An empty answer is an answer (an issue with no comments), except for a run
	// log: GitHub or an old gh can return an empty log that later has content.
	if res.code != 0 || (cmd.Kind == ghcache.RunLog && len(res.stdout) == 0) {
		return code
	}
	_, err = d.cache.Save(key, ghcache.Entry{ETags: etags, Stdout: res.stdout, Stderr: res.stderr})
	if err == nil && cmd.Kind == ghcache.RunLog {
		recordLog(ctx, d, key, repo, cmd.Arg, res.stdout)
	}
	return code
}

// revalidate asks GitHub about every check of a saved entry (hit says there is
// one). It returns the ETags to save with a new answer, and whether the saved
// one is current. ok is false if anything is doubtful.
//
// The first check, of the resource itself, runs alone and the rest then run
// together. All of them have finished when it returns, and all start before the
// real command, so a change made in between causes a refetch next time.
func revalidate(ctx context.Context, run ghCapture, checks []ghcache.Check,
	saved ghcache.Entry, hit bool) (etags map[string]string, current, ok bool) {
	type answer struct {
		etag      string
		unchanged bool
		ok        bool
	}
	ask := func(c ghcache.Check, changed bool) answer {
		old := saved.ETags[c.Path]
		if c.SinglePage && changed {
			// A 304 carries no Link header. Once the answer is known to have
			// changed, force a 200 so that a newly added next page is visible.
			old = ""
		}
		res, err := checkETag(ctx, run, c.Path, old)
		switch {
		case err != nil || (c.SinglePage && res.hasNext):
			return answer{}
		case res.unchanged:
			return answer{etag: old, unchanged: true, ok: true}
		}
		return answer{etag: res.etag, ok: true}
	}

	answers := make([]answer, len(checks))
	answers[0] = ask(checks[0], !hit)
	if !answers[0].ok {
		return nil, false, false
	}
	// The later checks are lists belonging to the first resource, which changes
	// when one of them gains an item. So its answer alone decides how they are
	// asked.
	changed := !hit || !answers[0].unchanged
	var wg sync.WaitGroup
	for i := 1; i < len(checks); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = ask(checks[i], changed)
		}()
	}
	wg.Wait()

	etags, current = map[string]string{}, hit
	for i, a := range answers {
		if !a.ok {
			return nil, false, false
		}
		etags[checks[i].Path] = a.etag
		current = current && a.unchanged
	}
	return etags, current, true
}

func emit(d ghDeps, stdout, stderr []byte, code int) int {
	_, _ = d.stderr.Write(stderr)
	if _, err := d.stdout.Write(stdout); err != nil {
		return 1
	}
	return code
}
