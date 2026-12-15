package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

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

func passthroughGH(ctx context.Context, args []string) int {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); cmd.ProcessState == nil {
		fmt.Fprintf(os.Stderr, "hivemind: %v\n", err)
		return 127
	}
	return exitCode(cmd.ProcessState)
}

// recordTimeout bounds how long recording may delay the caller, whose output
// has already been written.
const recordTimeout = 30 * time.Second

// recordRunInMemory is best effort: it must not change what the caller sees. It
// uses ensureDaemon, not connectChecked, because restarting an older daemon
// prints to stdout and stderr, and an older daemon takes these writes anyway.
func recordRunInMemory(ctx context.Context, repo, runID string, log []byte, logPath string) {
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	gh := func(ctx context.Context, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "gh", args...).Output()
	}
	sess, err := ensureDaemon(ctx)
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
	remotes, err := exec.CommandContext(ctx, "git", "config", "--get-regexp", `^remote\.`).Output()
	if err != nil {
		return "", false
	}
	memo := filepath.Join(d.cache.Root, "repos", ghcache.Key(os.Getenv("GH_HOST"), "", []string{string(remotes)}))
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
	// Debug logs on stderr describe one run, so they cannot be replayed.
	debugging := os.Getenv("GH_DEBUG") != "" || os.Getenv("DEBUG") != ""
	if !ok || d.tty || debugging {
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
