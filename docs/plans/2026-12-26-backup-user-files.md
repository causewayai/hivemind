# Backup Before Changing User Files Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** `setup claude` and `hook install` keep a copy of each user file before changing it (#41).

**Architecture:** A `backupAndWrite` helper in `cmd/hivemind/backup.go` copies the original beside the given path, then calls `writeFileAtomic`. `installRules` and `installHook` call it instead.

**Tech Stack:** Go standard library.

Design: `docs/plans/2026-12-26-backup-user-files-design.md`

---

### Task 1: The helper

**Files:**
- Create: `cmd/hivemind/backup.go`
- Test: `cmd/hivemind/backup_test.go`

**Step 1: Write the failing tests**

```go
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
```

**Step 2: Run them**

Run: `go test ./cmd/hivemind -run TestBackupAndWrite`
Expected: build FAIL, `undefined: now`, `undefined: backupAndWrite`

**Step 3: Implement**

```go
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"
)

// now dates backups; tests replace it.
var now = time.Now

// backupAndWrite is writeFileAtomic for a file the user may want back: what was
// there is first copied beside path, and the copy is reported. It writes nothing
// if the copy cannot be made.
func backupAndWrite(path string, data []byte) error {
	backup, err := backupFile(path)
	if err != nil {
		return fmt.Errorf("could not back up %s, so it was not changed: %w", path, err)
	}
	if err := writeFileAtomic(path, data); err != nil {
		return err
	}
	if backup != "" {
		fmt.Printf("saved the earlier %s as %s\ncompare them with: diff -u %s %s\n",
			path, backup, shellQuote(backup), shellQuote(path))
	}
	return nil
}

// backupFile copies the file at path, with its permissions, to a new file beside
// it. It returns "" if there is no file to copy. A symlink is read through, but
// the copy stays beside the link, out of any repository the target is in.
func backupFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}

	stem := path + ".hivemind-" + now().Format("20060102-150405")
	name := stem + ".bak"
	var f *os.File
	for i := 1; ; i++ {
		f, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
		name = fmt.Sprintf("%s-%d.bak", stem, i)
	}
	if err != nil {
		return "", err
	}
	// Chmod, since the mode given to OpenFile is subject to the umask.
	_, err = f.Write(data)
	err = errors.Join(err, f.Chmod(info.Mode().Perm()), f.Sync(), f.Close())
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
```

**Step 4: Run them**

Run: `go test ./cmd/hivemind -run TestBackupAndWrite -v`
Expected: PASS

**Step 5: Commit** `feat: helper that backs a file up before replacing it`

### Task 2: Use it, and document it

**Files:**
- Modify: `cmd/hivemind/setup_cmd.go` (`installRules`)
- Modify: `cmd/hivemind/hook_install.go` (`installHook`)
- Modify: `README.md` (around lines 170 and 288)
- Test: `cmd/hivemind/backup_test.go`

**Step 1: Write the failing test**

```go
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
```

`hook install` shares `installHook`, so this covers its write too.

**Step 2:** `go test ./cmd/hivemind -run TestSetup_BacksUp` — FAIL, `backups = []`

**Step 3:** In `installRules`, replace `return writeFileAtomic(path, []byte(doc))` with
`return backupAndWrite(path, []byte(doc))`. In `installHook`, replace
`return true, writeFileAtomic(path, out.Bytes())` with
`return true, backupAndWrite(path, out.Bytes())`.

In `README.md`, after "`settings.json` keys may be reordered." add:
"Before changing either file it saves the original beside it as
`<file>.hivemind-<date>-<time>.bak` and prints a `diff` command to compare them."
Under `hivemind hook install` add: "An existing `settings.json` is backed up the
same way first."

**Step 4:** `go test ./... && go vet ./...` — PASS

**Step 5: Commit** `feat: back up CLAUDE.md and settings.json before changing them` with `Closes #41`.
