package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/causewayai/hivemind/internal/embedding"
)

// fakeModelHost serves a small stand-in for the model, and counts requests.
func fakeModelHost(t *testing.T, body string) *atomic.Int32 {
	t.Helper()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(body))
	}))
	sum := sha256.Sum256([]byte("weights"))
	oldSpec, oldInput, oldTerminal := modelSpec, modelInput, atTerminal
	t.Cleanup(func() {
		srv.Close()
		modelSpec, modelInput, atTerminal = oldSpec, oldInput, oldTerminal
	})
	modelSpec = embedding.Spec{
		ID: "fake", Revision: "r1", Source: "example.test", Repo: "o/fake", Licence: "Apache-2.0", BaseURL: srv.URL,
		Files: []embedding.File{{Name: "model.onnx", Path: "model.onnx", Size: 7, SHA256: hex.EncodeToString(sum[:])}},
	}
	t.Setenv("HIVEMIND_DATA_DIR", t.TempDir()+"/hivemind.db")
	return &requests
}

func answer(terminal bool, text string) {
	atTerminal = func() bool { return terminal }
	modelInput = strings.NewReader(text)
}

func TestModelDownloadNeedsConfirmation(t *testing.T) {
	requests := fakeModelHost(t, "weights")
	for name, tc := range map[string]struct {
		terminal bool
		typed    string
	}{
		"declined":    {true, "n\n"},
		"just enter":  {true, "\n"},
		"input ended": {true, ""},
		"no terminal": {false, "y\n"},
	} {
		answer(tc.terminal, tc.typed)
		if code := runModel([]string{"download"}); code == 0 {
			t.Errorf("%s: exit 0", name)
		}
	}
	if n := requests.Load(); n != 0 || semanticOff() == "" {
		t.Fatalf("%d requests without confirmation", n)
	}

	answer(true, "y\n")
	if code := runModel([]string{"download"}); code != 0 || requests.Load() != 1 || semanticOff() != "" {
		t.Fatalf("after yes: exit %d, %d requests, %q", code, requests.Load(), semanticOff())
	}
	// Agreeing to one revision is not agreeing to the next.
	modelSpec.Revision = "r2"
	answer(true, "n\n")
	if code := runModel([]string{"download"}); code == 0 || requests.Load() != 1 {
		t.Errorf("new revision: exit %d, %d requests", code, requests.Load())
	}
}

func TestModelDownloadWithFlag(t *testing.T) {
	requests := fakeModelHost(t, "weights")
	answer(false, "")
	if code := runModel([]string{"download", "--yes"}); code != 0 || requests.Load() != 1 || semanticOff() != "" {
		t.Fatalf("exit %d, %d requests, %q", code, requests.Load(), semanticOff())
	}
}

func TestModelDownloadRefusesOtherContents(t *testing.T) {
	for _, body := range []string{"WEIGHTS", "weights and more", "w"} {
		fakeModelHost(t, body)
		if code := runModel([]string{"download", "--yes"}); code == 0 || semanticOff() == "" {
			t.Errorf("%q accepted", body)
		}
	}
}

func TestSetupOffersTheModelOnlyAtATerminal(t *testing.T) {
	requests := fakeModelHost(t, "weights")
	fakeClaude(t)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())

	for _, tc := range []struct {
		terminal bool
		typed    string
		want     int32
	}{{false, "y\n", 0}, {true, "n\n", 0}, {true, "y\n", 1}} {
		answer(tc.terminal, tc.typed)
		if code := runSetup([]string{"claude"}); code != 0 || requests.Load() != tc.want {
			t.Fatalf("terminal %v, typed %q: exit %d, %d requests", tc.terminal, tc.typed, code, requests.Load())
		}
	}
}

func TestTheNullDeviceIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if isTerminal(f) {
		t.Errorf("%s is taken for a terminal", os.DevNull)
	}
}

func TestStatusReadsWhySemanticSearchFails(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", t.TempDir()+"/hivemind.db")
	if got := semanticFailing(); got != "" {
		t.Errorf("with no error file: %q", got)
	}
	if err := os.WriteFile(semanticErrorPath(), []byte("cannot parse the model"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := semanticFailing(); !strings.Contains(got, "cannot parse the model") {
		t.Errorf("got %q", got)
	}
}
