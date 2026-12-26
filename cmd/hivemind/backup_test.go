package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func backups(t *testing.T, path string) []string {
	t.Helper()
	m, err := filepath.Glob(path + ".hivemind-*.bak")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func wantFile(t *testing.T, path, content string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != content {
		t.Errorf("%s = %q, %v; want %q", path, b, err, content)
	}
}

func TestBackupAndWrite_KeepsEveryEarlierVersion(t *testing.T) {
	old := now
	t.Cleanup(func() { now = old })
	now = func() time.Time { return time.Date(2026, 12, 26, 15, 4, 5, 0, time.UTC) }

	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, next := range []string{"two", "three"} {
		if err := backupAndWrite(path, []byte(next)); err != nil {
			t.Fatal(err)
		}
	}

	first := path + ".hivemind-20261226-150405.bak"
	second := path + ".hivemind-20261226-150405-1.bak"
	wantFile(t, first, "one")
	wantFile(t, second, "two")
	wantFile(t, path, "three")
	if info, err := os.Stat(first); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("backup mode: %v, %v", info, err)
	}
}

func TestBackupAndWrite_NewFileHasNoBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "CLAUDE.md")
	if err := backupAndWrite(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	wantFile(t, path, "new")
	if got := backups(t, path); len(got) != 0 {
		t.Errorf("backups = %v", got)
	}
}

// linked makes link/CLAUDE.md a symlink to dotfiles/CLAUDE.md.
func linked(t *testing.T) (link, target string) {
	t.Helper()
	link = filepath.Join(t.TempDir(), "CLAUDE.md")
	target = filepath.Join(t.TempDir(), "CLAUDE.md")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	return link, target
}

func TestBackupAndWrite_SymlinkIsCopiedBesideTheLink(t *testing.T) {
	link, target := linked(t)
	if err := backupAndWrite(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	got := backups(t, link)
	if len(got) != 1 || len(backups(t, target)) != 0 {
		t.Fatalf("backups: link %v, target %v", got, backups(t, target))
	}
	wantFile(t, got[0], "old")
	wantFile(t, target, "new")
}

func TestBackupAndWrite_NoBackupNoWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("cannot make a directory read-only")
	}
	link, target := linked(t)
	dir := filepath.Dir(link)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if err := backupAndWrite(link, []byte("new")); err == nil {
		t.Error("no error")
	}
	wantFile(t, target, "old")
}

func TestSetup_BacksUpOnlyWhatItChanges(t *testing.T) {
	fakeClaude(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	rules := filepath.Join(dir, "CLAUDE.md")
	settings := filepath.Join(dir, "settings.json")
	for path, content := range map[string]string{rules: "# mine\n", settings: `{"model":"sonnet"}`} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for range 2 {
		if code := runSetup([]string{"claude"}); code != 0 {
			t.Fatalf("exit %d", code)
		}
	}

	for path, content := range map[string]string{rules: "# mine\n", settings: `{"model":"sonnet"}`} {
		got := backups(t, path)
		if len(got) != 1 {
			t.Fatalf("%s: backups = %v", path, got)
		}
		wantFile(t, got[0], content)
	}
}
