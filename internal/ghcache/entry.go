package ghcache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Cache is a directory of saved gh answers. It is safe for use by several
// processes at once.
type Cache struct{ Root string }

// Entry is one saved answer and the ETags it was valid for.
type Entry struct {
	ETags  map[string]string `json:"etags"`
	Stdout []byte            `json:"-"`
	Stderr []byte            `json:"-"`
}

// meta is what meta.json holds. The sums tie it to the output saved with it, so
// that files read from two different saves are never taken for one entry.
type meta struct {
	Entry
	StdoutSum string `json:"stdoutSum"`
	StderrSum string `json:"stderrSum"`
}

// stdoutName ends in .log so the retention sweep manages it.
const (
	stdoutName = "stdout.log"
	stderrName = "stderr"
	metaName   = "meta.json"
)

const (
	publishAttempts = 50
	// abandonedAge is how old a temp directory must be before Prune takes it to
	// be left over from a process that died.
	abandonedAge = time.Hour
)

// Key identifies a command for a host and repository.
func Key(host, repo string, args []string) string {
	h := sha256.New()
	// Length prefixes keep the parts apart without re-encoding their bytes.
	for _, s := range append([]string{host, repo}, args...) {
		_, _ = fmt.Fprintf(h, "%d:%s", len(s), s)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (c Cache) entriesDir() string    { return filepath.Join(c.Root, "entries") }
func (c Cache) tmpDir() string        { return filepath.Join(c.Root, "tmp") }
func (c Cache) dir(key string) string { return filepath.Join(c.entriesDir(), key) }

// Load returns the saved entry. A part that is missing, unreadable or not the
// one saved with the rest is a miss.
func (c Cache) Load(key string) (Entry, bool) {
	var m meta
	b, err := os.ReadFile(filepath.Join(c.dir(key), metaName))
	if err != nil || json.Unmarshal(b, &m) != nil {
		return Entry{}, false
	}
	e := m.Entry
	if e.Stdout, err = os.ReadFile(filepath.Join(c.dir(key), stdoutName)); err != nil || sum(e.Stdout) != m.StdoutSum {
		return Entry{}, false
	}
	if e.Stderr, err = os.ReadFile(filepath.Join(c.dir(key), stderrName)); err != nil || sum(e.Stderr) != m.StderrSum {
		return Entry{}, false
	}
	return e, true
}

// Save writes e under key and returns the path of the saved stdout. The entry
// is built aside and renamed into place, so a failed write leaves any earlier
// entry as it was.
func (c Cache) Save(key string, e Entry) (string, error) {
	for _, d := range []string{c.tmpDir(), c.entriesDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
	}
	tmp, err := os.MkdirTemp(c.tmpDir(), "e")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	m, err := json.Marshal(meta{Entry: e, StdoutSum: sum(e.Stdout), StderrSum: sum(e.Stderr)})
	if err != nil {
		return "", err
	}
	for name, body := range map[string][]byte{metaName: m, stdoutName: e.Stdout, stderrName: e.Stderr} {
		if err := os.WriteFile(filepath.Join(tmp, name), body, 0o600); err != nil {
			return "", err
		}
	}
	if err := c.publish(tmp, c.dir(key)); err != nil {
		return "", err
	}
	return filepath.Join(c.dir(key), stdoutName), nil
}

// publish renames the directory src to dst, replacing what is there. A rename
// cannot replace a non-empty directory, so the old one is moved out of the way
// first. Another process may publish in between, and Windows refuses to move a
// directory while a file in it is open, hence the retries.
func (c Cache) publish(src, dst string) error {
	for attempt := 1; ; attempt++ {
		err := os.Rename(src, dst)
		if err == nil || attempt == publishAttempts {
			return err
		}
		trash, err := os.MkdirTemp(c.tmpDir(), "x")
		if err != nil {
			return err
		}
		// Failure means dst is already gone or is in use; try again either way.
		_ = os.Rename(dst, filepath.Join(trash, "old"))
		_ = os.RemoveAll(trash)
		time.Sleep(time.Duration(attempt-1) * time.Millisecond)
	}
}

// Prune removes entries whose stdout the retention sweep has deleted, and temp
// directories abandoned by processes that died.
func (c Cache) Prune() error {
	var errs []error
	entries, err := os.ReadDir(c.entriesDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, d := range entries {
		dir := filepath.Join(c.entriesDir(), d.Name())
		if !swept(dir) {
			continue
		}
		if err := os.MkdirAll(c.tmpDir(), 0o700); err != nil {
			return err
		}
		errs = append(errs, c.dropSwept(dir))
	}

	temps, err := os.ReadDir(c.tmpDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, d := range temps {
		info, err := d.Info()
		if err != nil || time.Since(info.ModTime()) < abandonedAge {
			continue // gone already, or may still be in use
		}
		errs = append(errs, os.RemoveAll(filepath.Join(c.tmpDir(), d.Name())))
	}
	return errors.Join(errs...)
}

func swept(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, stdoutName))
	return errors.Is(err, fs.ErrNotExist)
}

// dropSwept removes the entry at dir. A Save may have replaced it since it was
// found to be swept, so it is moved aside and checked again before deletion.
func (c Cache) dropSwept(dir string) error {
	trash, err := os.MkdirTemp(c.tmpDir(), "x")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(trash) }()

	old := filepath.Join(trash, "old")
	if err := os.Rename(dir, old); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !swept(old) {
		// Put it back. This fails only if a newer entry has taken its place.
		_ = os.Rename(old, dir)
	}
	return nil
}
