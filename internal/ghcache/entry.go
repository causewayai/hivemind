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

// Cache is a directory of saved gh answers. Several processes may use it at
// once: a race between them can lose an entry, which is only a miss, but Load
// never returns parts of two.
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
	// recordedName marks an entry whose answer has been recorded elsewhere.
	recordedName = "recorded"
)

// abandonedAge is how old a temp directory must be before Prune takes it to be
// left over from a process that died.
const abandonedAge = time.Hour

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

// StdoutPath is where the saved stdout of key is.
func (c Cache) StdoutPath(key string) string { return filepath.Join(c.dir(key), stdoutName) }

// Recorded reports whether MarkRecorded was called since key was last saved.
func (c Cache) Recorded(key string) bool {
	_, err := os.Stat(filepath.Join(c.dir(key), recordedName))
	return err == nil
}

// MarkRecorded marks the entry saved under key. Save clears the mark.
func (c Cache) MarkRecorded(key string) error {
	return os.WriteFile(filepath.Join(c.dir(key), recordedName), nil, 0o600)
}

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
// entry as it was. It may fail if another process saves the same key.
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
	if err := os.RemoveAll(c.dir(key)); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, c.dir(key)); err != nil {
		return "", err
	}
	return c.StdoutPath(key), nil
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
		if _, err := os.Stat(filepath.Join(dir, stdoutName)); errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, os.RemoveAll(dir))
		}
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
