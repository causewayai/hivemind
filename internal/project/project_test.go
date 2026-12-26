package project

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestFromRemote(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:Owner/Repo.git":                 "github.com/owner/repo",
		"https://github.com/owner/repo":                 "github.com/owner/repo",
		"https://x-access-token:s3cret@github.com/o/r/": "github.com/o/r",
		"ssh://git@example.com:2222/group/sub/repo.git": "example.com/group/sub/repo",
		"/srv/git/repo.git":                             "",
		"file:///srv/git/repo.git":                      "",
		`C:\code\repo`:                                  "",
		"../sibling":                                    "",
		"":                                              "",
	} {
		if got := FromRemote(in); got != want {
			t.Errorf("FromRemote(%q) = %q, want %q", in, got, want)
		}
	}
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestDetect(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if got := Detect(ctx, dir); !strings.HasPrefix(got, "path:") {
		t.Errorf("outside git: %q", got)
	}
	run(t, dir, "init", "-q")
	if got := Detect(ctx, dir); !strings.HasPrefix(got, "path:") {
		t.Errorf("no remote: %q", got)
	}
	run(t, dir, "remote", "add", "upstream", "git@github.com:o/up.git")
	if got := Detect(ctx, dir); got != "github.com/o/up" {
		t.Errorf("only remote: %q", got)
	}
	run(t, dir, "remote", "add", "origin", "git@github.com:o/r.git")
	if got := Detect(ctx, dir); got != "github.com/o/r" {
		t.Errorf("origin: %q", got)
	}
}
