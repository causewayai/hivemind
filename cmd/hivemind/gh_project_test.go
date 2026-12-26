package main

import "testing"

func TestRepoProject(t *testing.T) {
	for in, want := range map[string]string{
		"Owner/Repo":          "github.com/owner/repo",
		"ghe.example.com/o/r": "ghe.example.com/o/r",
	} {
		if got := repoProject(in); got != want {
			t.Errorf("repoProject(%q) = %q, want %q", in, got, want)
		}
	}
}
