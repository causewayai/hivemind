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
