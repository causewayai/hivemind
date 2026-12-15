package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/ghcheck"
)

func view(t *testing.T, d ghDeps, args string) {
	t.Helper()
	if code := runGHWith(context.Background(), d, strings.Fields(args)); code != 0 {
		t.Fatalf("%s: exit %d", args, code)
	}
}

func TestGH_ChecksThroughTheDaemon(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "x\n", account: "fp-a"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	view(t, d, "issue view 44 -R o/r")
	view(t, d, "issue view 44 -R o/r")
	if f.real != 1 || len(f.checked) != 0 || out.String() != "x\nx\n" {
		t.Fatalf("real=%d gh checks=%v out=%q", f.real, f.checked, out.String())
	}
	if len(f.daemonAsked) != 2 {
		t.Fatalf("daemon asked %d times, want one request per command", len(f.daemonAsked))
	}
	for i, batch := range f.daemonAsked {
		if len(batch) != 4 {
			t.Fatalf("request %d: %+v", i, batch)
		}
		for _, q := range batch {
			if want := []string{"", `"1"`}[i]; q.ETag != want {
				t.Errorf("request %d: %s sent ETag %q, want %q", i, q.Path, q.ETag, want)
			}
		}
	}
}

// A 304 carries no Link header, so lists of a changed issue that came back
// unchanged are asked for again in full.
func TestGH_DaemonRefetchesListsOfAChangedIssue(t *testing.T) {
	for _, paged := range []bool{false, true} {
		f := &fakeGH{etag: `"1"`, out: "x\n", account: "fp-a"}
		var out, errOut bytes.Buffer
		d := f.deps(t, &out, &errOut)
		view(t, d, "issue view 44 --comments -R o/r")

		var batches [][]ghcheck.Query
		d.daemon = func(_ context.Context, _ string, checks []ghcheck.Query) ([]ghcheck.Result, error) {
			batches = append(batches, checks)
			res := make([]ghcheck.Result, len(checks))
			for i, q := range checks {
				switch {
				case q.ETag == "":
					res[i] = ghcheck.Result{Path: q.Path, ETag: `"c"`, HasNext: paged}
				case strings.Contains(q.Path, "comments"):
					res[i] = ghcheck.Result{Path: q.Path, Unchanged: true}
				default:
					res[i] = ghcheck.Result{Path: q.Path, ETag: `"2"`}
				}
			}
			return res, nil
		}
		view(t, d, "issue view 44 --comments -R o/r")
		if len(batches) != 2 || len(batches[1]) != 1 || batches[1][0].ETag != "" ||
			!strings.Contains(batches[1][0].Path, "comments") {
			t.Fatalf("batches = %+v", batches)
		}
		wantReal, wantPassed := 2, 0
		if paged {
			wantReal, wantPassed = 1, 1
		}
		if f.real != wantReal || f.passed != wantPassed || len(f.checked) != 0 {
			t.Errorf("paged=%v: real=%d passed=%d checked=%v", paged, f.real, f.passed, f.checked)
		}
	}
}

func TestGH_DaemonFailureFallsBackToGH(t *testing.T) {
	cases := map[string]func(*ghDeps, *fakeGH){
		"unavailable": func(_ *ghDeps, f *fakeGH) { f.daemonDown = true },
		"second request fails": func(d *ghDeps, _ *fakeGH) {
			calls := 0
			d.daemon = func(_ context.Context, _ string, checks []ghcheck.Query) ([]ghcheck.Result, error) {
				if calls++; calls > 1 {
					return nil, errors.New("gone")
				}
				res := make([]ghcheck.Result, len(checks))
				for i, q := range checks {
					res[i] = ghcheck.Result{Path: q.Path, Unchanged: true}
				}
				res[0] = ghcheck.Result{Path: checks[0].Path, ETag: `"2"`}
				return res, nil
			}
		},
		// Only a 304 to an ETag that was sent counts.
		"unchanged without an ETag": func(d *ghDeps, _ *fakeGH) {
			d.daemon = func(_ context.Context, _ string, checks []ghcheck.Query) ([]ghcheck.Result, error) {
				res := make([]ghcheck.Result, len(checks))
				for i, q := range checks {
					res[i] = ghcheck.Result{Path: q.Path, Unchanged: true}
				}
				return res, nil
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeGH{etag: `"1"`, out: "x\n", account: "fp-a"}
			var out, errOut bytes.Buffer
			d := f.deps(t, &out, &errOut)
			if name != "unchanged without an ETag" {
				view(t, d, "issue view 44 -R o/r")
			}
			f.checked, f.real = nil, 0
			setup(&d, f)
			f.etag, f.out = `"2"`, "y\n"
			out.Reset()
			view(t, d, "issue view 44 -R o/r")
			if len(f.checked) != 4 || f.real != 1 || f.passed != 0 || out.String() != "y\n" {
				t.Errorf("gh checks=%v real=%d passed=%d out=%q", f.checked, f.real, f.passed, out.String())
			}
		})
	}
}

func TestGH_OtherHostNeverReachesTheDaemon(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "x\n", account: "fp-a"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	tokens := 0
	d.fingerprint = func(context.Context) string { tokens++; return "fp-a" }
	t.Setenv("GH_HOST", "ghe.example.com")
	view(t, d, "issue view 44 -R o/r")
	view(t, d, "api repos/o/r")
	if tokens != 0 || len(f.daemonAsked) != 0 || len(f.checked) != 5 || f.real != 2 {
		t.Fatalf("tokens=%d daemon=%v checked=%v real=%d", tokens, f.daemonAsked, f.checked, f.real)
	}

	t.Setenv("GH_HOST", "GitHub.com")
	view(t, d, "api repos/o/r")
	if tokens != 1 || len(f.daemonAsked) != 1 {
		t.Fatalf("github.com: tokens=%d daemon=%v", tokens, f.daemonAsked)
	}
}

func TestGH_NoTokenSkipsTheDaemon(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "x\n"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	view(t, d, "api repos/o/r")
	if len(f.daemonAsked) != 0 || len(f.checked) != 1 {
		t.Fatalf("daemon=%v checked=%v", f.daemonAsked, f.checked)
	}
}

func TestGH_AccountsDoNotShareAnswers(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "mine\n", account: "fp-a"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	view(t, d, "issue view 44 -R o/r")
	f.account, f.out = "fp-b", "theirs\n"
	out.Reset()
	view(t, d, "issue view 44 -R o/r")
	if f.real != 2 || out.String() != "theirs\n" {
		t.Fatalf("real=%d out=%q", f.real, out.String())
	}
}

// serveDaemonPort makes h the daemon that the CLI discovers.
func serveDaemonPort(t *testing.T, h http.Handler) {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	writeDaemonPort(t, ts.Listener.Addr().(*net.TCPAddr).Port)
}

func writeDaemonPort(t *testing.T, port int) {
	t.Helper()
	if err := os.WriteFile(portFilePath(), []byte(strconv.Itoa(port)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func noStart(t *testing.T) func(context.Context) error {
	return func(context.Context) error { t.Error("started a daemon"); return nil }
}

func TestCheckViaDaemon(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(t.TempDir(), "hivemind.db"))
	checks := []ghcheck.Query{{Path: "a", ETag: `"1"`}, {Path: "b"}}
	const good = `{"results":[{"path":"a","unchanged":true},{"path":"b","etag":"\"2\""}]}`
	cases := []struct {
		name, body string
		status     int
		ok         bool
	}{
		{"answer", good, 200, true},
		{"older daemon", "Bad Request", 400, false},
		{"no such endpoint", "404", 404, false},
		{"mismatch", "token fingerprint does not match", 409, false},
		{"upstream failed", "check failed", 502, false},
		{"good body, bad status", good, 500, false},
		{"not JSON", "ok", 200, false},
		{"empty reply", "{}", 200, false},
		{"too few", `{"results":[{"path":"a","unchanged":true}]}`, 200, false},
		{"other path", `{"results":[{"path":"a","unchanged":true},{"path":"c","etag":"x"}]}`, 200, false},
		{"304 to no ETag", `{"results":[{"path":"a","unchanged":true},{"path":"b","unchanged":true}]}`, 200, false},
		{"200 without ETag", `{"results":[{"path":"a","unchanged":true},{"path":"b"}]}`, 200, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			serveDaemonPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req ghcheck.Request
				b, _ := io.ReadAll(r.Body)
				if r.Method != http.MethodPost || r.URL.Path != "/gh/check" || r.Header.Get("Origin") != "" ||
					json.Unmarshal(b, &req) != nil || req.Fingerprint != "fp" || !slices.Equal(req.Checks, checks) {
					t.Errorf("request: %s %s %s", r.Method, r.URL.Path, b)
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			}))
			res, err := checkViaDaemon(context.Background(), noStart(t), "fp", checks)
			if (err == nil) != c.ok || (c.ok && len(res) != 2) {
				t.Errorf("res=%+v err=%v", res, err)
			}
		})
	}
}

func TestCheckViaDaemon_StartsAStoppedDaemonOnce(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(t.TempDir(), "hivemind.db"))
	checks := []ghcheck.Query{{Path: "a"}}
	answer := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"results":[{"path":"a","etag":"x"}]}`)
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	for name, setup := range map[string]func(){
		"no port file":    func() { _ = os.Remove(portFilePath()) },
		"stale port file": func() { writeDaemonPort(t, dead) },
	} {
		setup()
		starts := 0
		_, err := checkViaDaemon(context.Background(), func(context.Context) error {
			starts++
			serveDaemonPort(t, answer)
			return nil
		}, "fp", checks)
		if err != nil || starts != 1 {
			t.Errorf("%s: starts=%d err=%v", name, starts, err)
		}

		setup()
		starts = 0
		_, err = checkViaDaemon(context.Background(), func(context.Context) error { starts++; return nil }, "fp", checks)
		if err == nil || starts != 1 {
			t.Errorf("%s, start did not help: starts=%d err=%v", name, starts, err)
		}

		setup()
		cause := errors.New("no hivemindd")
		_, err = checkViaDaemon(context.Background(), func(context.Context) error { return cause }, "fp", checks)
		if !errors.Is(err, cause) {
			t.Errorf("%s, cannot start: err=%v", name, err)
		}
	}
}
