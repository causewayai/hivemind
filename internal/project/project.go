// Package project names the repository a memory belongs to, the same way for
// every harness working in it.
package project

import (
	"context"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
)

// Detect identifies the project at dir: its git remote ("origin" first), else
// the repository's directory, else dir itself.
func Detect(ctx context.Context, dir string) string {
	remote, err := git(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		if names, listErr := git(ctx, dir, "remote"); listErr == nil && names != "" {
			first, _, _ := strings.Cut(names, "\n")
			remote, _ = git(ctx, dir, "remote", "get-url", first)
		}
	}
	if name := FromRemote(remote); name != "" {
		return name
	}
	// The common git directory is shared by every worktree of a repository.
	if common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil {
		return "path:" + filepath.ToSlash(filepath.Dir(common))
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return "path:" + filepath.ToSlash(abs)
}

// FromRemote turns a git remote URL into "host/owner/repo", dropping any user
// or token. It returns "" for a local path, which names no shared project.
func FromRemote(remote string) string {
	var host, path string
	switch {
	case strings.Contains(remote, "://"):
		u, err := url.Parse(remote)
		if err != nil || u.Scheme == "file" {
			return ""
		}
		host, path = u.Hostname(), u.Path
	default: // scp form: [user@]host:owner/repo
		before, after, ok := strings.Cut(remote, ":")
		// A one-letter "host" is a Windows drive.
		if !ok || len(before) < 2 || strings.ContainsAny(before, `/\`) {
			return ""
		}
		host, path = before[strings.LastIndex(before, "@")+1:], after
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return ""
	}
	return strings.ToLower(host + "/" + path)
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}
