package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/ghcache"
)

// fakeGH answers freshness checks from etag and real commands from out.
type fakeGH struct {
	etag, out    string
	code         int
	offline      bool
	repoURL      string // answer to gh repo view
	real, passed int
	binary       string // identity of the gh binary
	views        int
	checked      []string
	recorded     []string
}

// isolateGH clears the environment that changes what hivemind gh does.
func isolateGH(t *testing.T) {
	t.Helper()
	for _, k := range []string{"GH_HOST", "GH_REPO", "GH_DEBUG", "DEBUG", "GH_FORCE_TTY", "CLICOLOR_FORCE", "HIVEMIND_DEBUG", "GH_TELEMETRY"} {
		t.Setenv(k, "")
	}
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
}

func (f *fakeGH) deps(t *testing.T, stdout, stderr *bytes.Buffer) ghDeps {
	t.Helper()
	isolateGH(t)
	return ghDeps{
		stdout: stdout, stderr: stderr,
		cache:  ghcache.Cache{Root: t.TempDir()},
		binary: func() (string, error) { return f.binary, nil },
		capture: func(_ context.Context, args ...string) (ghResult, error) {
			if len(args) > 2 && args[0] == "api" && args[1] == "-i" {
				f.checked = append(f.checked, args[2])
				switch {
				case f.offline:
					return ghResult{code: 1}, nil
				case args[len(args)-1] == "If-None-Match: "+f.etag:
					return ghResult{stdout: []byte("HTTP/2.0 304 Not Modified\n\n"), code: 1}, nil
				}
				return ghResult{stdout: []byte("HTTP/2.0 200 OK\nEtag: " + f.etag + "\n\n{}")}, nil
			}
			if len(args) > 1 && args[0] == "repo" && args[1] == "view" {
				f.views++
				return ghResult{stdout: []byte(f.repoURL + "\n")}, nil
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
	cases := []struct {
		name, args string
		setup      func(*testing.T, *ghDeps, *fakeGH)
	}{
		{"write", "issue edit 1", func(*testing.T, *ghDeps, *fakeGH) {}},
		{"terminal", "issue view 1 -R o/r", func(_ *testing.T, d *ghDeps, _ *fakeGH) { d.tty = true }},
		{"check fails", "issue view 2 -R o/r", func(_ *testing.T, _ *ghDeps, f *fakeGH) { f.offline = true }},
		// Debug logs on stderr describe one run and must not be replayed.
		{"GH_DEBUG", "issue view 1 -R o/r", func(t *testing.T, _ *ghDeps, _ *fakeGH) { t.Setenv("GH_DEBUG", "api") }},
		{"DEBUG", "issue view 1 -R o/r", func(t *testing.T, _ *ghDeps, _ *fakeGH) { t.Setenv("DEBUG", "1") }},
		{"GH_TELEMETRY=log", "issue view 1 -R o/r", func(t *testing.T, _ *ghDeps, _ *fakeGH) { t.Setenv("GH_TELEMETRY", "LOG") }},
		{"telemetry: log in gh config", "issue view 1 -R o/r", func(t *testing.T, _ *ghDeps, _ *fakeGH) {
			writeGHConfig(t, "version: \"1\"\ntelemetry: log\n")
		}},
		{"gh cannot be identified", "issue view 1 -R o/r", func(_ *testing.T, d *ghDeps, _ *fakeGH) {
			d.binary = func() (string, error) { return "", exec.ErrNotFound }
		}},
		{"gh cannot be captured", "issue view 1 -R o/r", func(_ *testing.T, d *ghDeps, _ *fakeGH) {
			check := d.capture
			d.capture = func(ctx context.Context, args ...string) (ghResult, error) {
				if args[0] != "api" {
					return ghResult{}, exec.ErrNotFound
				}
				return check(ctx, args...)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeGH{etag: `"1"`, out: "x"}
			var out, errOut bytes.Buffer
			d := f.deps(t, &out, &errOut)
			c.setup(t, &d, f)
			runGHWith(context.Background(), d, strings.Fields(c.args))
			if f.passed != 1 || f.real != 0 || out.Len() != 0 || errOut.Len() != 0 {
				t.Errorf("passed=%d real=%d stdout=%q stderr=%q", f.passed, f.real, out.String(), errOut.String())
			}
		})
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

// A 304 carries no Link header, so once the issue has changed the comments page
// must be fetched in full to see whether it now has a next page.
func TestGH_ChangedIssueDetectsNewCommentsPage(t *testing.T) {
	f := &fakeGH{out: "comments\n"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	issueETag, paged := `"i1"`, false
	real := d.capture
	d.capture = func(ctx context.Context, args ...string) (ghResult, error) {
		if args[0] != "api" {
			return real(ctx, args...)
		}
		etag, link := issueETag, ""
		if strings.Contains(args[2], "/comments") {
			etag = `"c"` // the first page itself never changes
			if paged {
				link = "Link: <u>; rel=\"next\"\n"
			}
		}
		if args[len(args)-1] == "If-None-Match: "+etag {
			return ghResult{stdout: []byte("HTTP/2.0 304 Not Modified\n\n"), code: 1}, nil
		}
		return ghResult{stdout: []byte("HTTP/2.0 200 OK\nEtag: " + etag + "\n" + link + "\n[]")}, nil
	}
	args := strings.Fields("issue view 44 --comments -R o/r")
	runGHWith(context.Background(), d, args)
	if f.real != 1 || f.passed != 0 {
		t.Fatalf("first call: real=%d passed=%d", f.real, f.passed)
	}

	issueETag, paged = `"i2"`, true
	runGHWith(context.Background(), d, args)
	if f.real != 1 || f.passed != 1 {
		t.Fatalf("second call: real=%d passed=%d, want a pass-through", f.real, f.passed)
	}
}

// gitRepoWithRemote moves into a new git repository with an origin remote.
func gitRepoWithRemote(t *testing.T, url string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_DIR", "")
	_ = os.Unsetenv("GIT_DIR")
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", url}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	t.Chdir(dir)
}

func TestGH_ResolvesRepoOnce(t *testing.T) {
	gitRepoWithRemote(t, "https://github.com/o/r.git")
	f := &fakeGH{etag: `"1"`, out: "x\n", repoURL: "https://github.com/o/r"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	for i := 0; i < 2; i++ {
		runGHWith(context.Background(), d, strings.Fields("issue view 44"))
	}
	if f.views != 1 || f.real != 1 || f.passed != 0 {
		t.Fatalf("views=%d real=%d passed=%d", f.views, f.real, f.passed)
	}
	if f.checked[0] != "repos/o/r/issues/44" {
		t.Fatalf("checked %v", f.checked)
	}
}

// gh api asks the default host, so a repository on any other host cannot be
// checked: a same-named repository on the default host would answer for it.
func TestGH_RepoOnAnotherHostPassesThrough(t *testing.T) {
	gitRepoWithRemote(t, "https://ghe.example.com/o/r.git")
	f := &fakeGH{etag: `"1"`, out: "x\n", repoURL: "https://ghe.example.com/o/r"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	runGHWith(context.Background(), d, strings.Fields("issue view 44"))
	if f.passed != 1 || f.real != 0 || len(f.checked) != 0 {
		t.Fatalf("passed=%d real=%d checked=%v", f.passed, f.real, f.checked)
	}

	t.Setenv("GH_HOST", "ghe.example.com")
	runGHWith(context.Background(), d, strings.Fields("issue view 44"))
	if f.passed != 1 || f.real != 1 {
		t.Fatalf("with GH_HOST: passed=%d real=%d", f.passed, f.real)
	}
}

func writeGHConfig(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("GH_CONFIG_DIR"), "config.yml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// GH_TELEMETRY takes precedence over the config file, as in gh.
func TestGH_TelemetryOffIsCached(t *testing.T) {
	for name, c := range map[string]struct{ env, config string }{
		"env overrides config": {"false", "telemetry: log\n"},
		"enabled in config":    {"", "telemetry: enabled\n"},
	} {
		f := &fakeGH{etag: `"1"`, out: "x"}
		var out, errOut bytes.Buffer
		d := f.deps(t, &out, &errOut)
		t.Setenv("GH_TELEMETRY", c.env)
		writeGHConfig(t, c.config)
		runGHWith(context.Background(), d, strings.Fields("issue view 1 -R o/r"))
		if f.passed != 0 || f.real != 1 {
			t.Errorf("%s: passed=%d real=%d", name, f.passed, f.real)
		}
	}
}

func TestGH_AnotherGHBinaryRefetches(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "old format\n", binary: "gh-1"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	args := strings.Fields("issue view 44 -R o/r")
	runGHWith(context.Background(), d, args)

	f.binary, f.out = "gh-2", "new format\n"
	out.Reset()
	runGHWith(context.Background(), d, args)
	if out.String() != "new format\n" || f.real != 2 {
		t.Fatalf("after upgrade: %q real=%d", out.String(), f.real)
	}
}

func git(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// gh sees remote URLs after url.*.insteadOf rewriting, and follows
// gh repo set-default, so a change to either must resolve the repository again.
func TestGH_RepoMemoFollowsEffectiveRemotes(t *testing.T) {
	gitRepoWithRemote(t, "work:r.git")
	git(t, "config", "url.https://github.com/o/.insteadOf", "work:")
	f := &fakeGH{etag: `"1"`, out: "x\n", repoURL: "https://github.com/o/r"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	view := func() {
		f.checked = nil
		runGHWith(context.Background(), d, strings.Fields("issue view 44 --json title"))
	}
	view()

	git(t, "config", "--unset", "url.https://github.com/o/.insteadOf")
	git(t, "config", "url.https://github.com/p/.insteadOf", "work:")
	f.repoURL = "https://github.com/p/r"
	view()
	if f.views != 2 || f.checked[0] != "repos/p/r/issues/44" {
		t.Fatalf("after insteadOf change: views=%d checked=%v", f.views, f.checked)
	}

	git(t, "config", "remote.origin.gh-resolved", "q/r")
	f.repoURL = "https://github.com/q/r"
	view()
	view()
	if f.views != 3 || f.checked[0] != "repos/q/r/issues/44" {
		t.Fatalf("after set-default: views=%d checked=%v", f.views, f.checked)
	}
}
