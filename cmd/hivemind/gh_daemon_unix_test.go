//go:build !windows

package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/ghcheck"
)

// githubFunc stands in for api.github.com.
type githubFunc func(*http.Request) (*http.Response, error)

func (f githubFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The real CLI against the real handler: the hit is checked without gh api.
func TestRunGH_HitThroughTheDaemon(t *testing.T) {
	isolateGH(t)
	dir := t.TempDir()
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	calls := filepath.Join(dir, "calls")
	t.Setenv("FAKE_GH_CALLS", calls)
	installFakeGH(t, `
echo "$1" >> "$FAKE_GH_CALLS"
[ "$1" = auth ] && { echo fake-token-alpha; exit 0; }
[ "$1" = api ] && exit 1
printf 'title: x\n'
`)
	serveDaemonPort(t, ghcheck.NewHandler(
		func(context.Context) (string, error) { return "fake-token-alpha", nil },
		&http.Client{Transport: githubFunc(func(r *http.Request) (*http.Response, error) {
			status := http.StatusOK
			if r.Header.Get("If-None-Match") == `"1"` {
				status = http.StatusNotModified
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Etag": {`"1"`}},
				Body: io.NopCloser(strings.NewReader(""))}, nil
		})}))
	for i := 0; i < 2; i++ {
		if code, out, errOut := runCLI(t, cli("gh issue view 44 -R o/r")); code != 0 || out != "title: x\n" || errOut != "" {
			t.Fatalf("call %d: code=%d stdout=%q stderr=%q", i, code, out, errOut)
		}
	}
	if b, err := os.ReadFile(calls); err != nil || string(b) != "auth\nissue\nauth\n" {
		t.Fatalf("gh ran %q, %v", b, err)
	}
}
