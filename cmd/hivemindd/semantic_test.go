package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSemanticHealthBacksOffAndRecovers(t *testing.T) {
	file := filepath.Join(t.TempDir(), "semantic.error")
	h := semanticHealth{errorFile: file}
	broken := errors.New("cannot parse the model")

	if first, second := h.record(broken), h.record(broken); first != modelInterval || second != 2*modelInterval {
		t.Errorf("waits = %v, %v", first, second)
	}
	for range 20 {
		h.record(broken)
	}
	if h.wait != maxModelInterval {
		t.Errorf("wait = %v, want %v", h.wait, maxModelInterval)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != broken.Error() {
		t.Errorf("error file = %q, %v", b, err)
	}

	if wait := h.record(nil); wait != modelInterval || h.failed != "" {
		t.Errorf("after recovery: wait %v, failed %q", wait, h.failed)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("error file is still there: %v", err)
	}
}
