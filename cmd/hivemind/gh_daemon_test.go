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
	"time"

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
		d.daemon = func(_ context.Context, _ []byte, checks []ghcheck.Query) ([]ghcheck.Result, error) {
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
			d.daemon = func(_ context.Context, _ []byte, checks []ghcheck.Query) ([]ghcheck.Result, error) {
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
			d.daemon = func(_ context.Context, _ []byte, checks []ghcheck.Query) ([]ghcheck.Result, error) {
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
	d.signingKey = func(context.Context) []byte { tokens++; return []byte("fp-a") }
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

// daemonReply answers any request with results, after sign has had its way.
func daemonReply(results []ghcheck.Result, sign func(*ghcheck.Response, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req ghcheck.Request
		_ = json.NewDecoder(r.Body).Decode(&req)
		res := ghcheck.Response{Results: slices.Clone(results)}
		sign(&res, req.Nonce)
		_ = json.NewEncoder(w).Encode(res)
	}
}

func signedBy(key []byte) func(*ghcheck.Response, string) {
	return func(r *ghcheck.Response, nonce string) { r.Sign(key, nonce) }
}

func TestCheckViaDaemon(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(t.TempDir(), "hivemind.db"))
	key := ghcheck.SigningKey("fake-token-alpha")
	checks := []ghcheck.Query{{Path: "a", ETag: `"1"`}, {Path: "b"}}
	good := []ghcheck.Result{{Path: "a", Unchanged: true}, {Path: "b", ETag: `"2"`}}
	status := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	answer := func(results ...ghcheck.Result) http.HandlerFunc { return daemonReply(results, signedBy(key)) }
	cases := []struct {
		name  string
		reply http.HandlerFunc
		ok    bool
	}{
		{"answer", daemonReply(good, signedBy(key)), true},
		{"unsigned", daemonReply(good, func(*ghcheck.Response, string) {}), false},
		{"signed with another key", daemonReply(good, signedBy(ghcheck.SigningKey("fake-token-beta"))), false},
		{"signed for another request", daemonReply(good, func(r *ghcheck.Response, _ string) { r.Sign(key, "old") }), false},
		{"tampered", daemonReply([]ghcheck.Result{good[0], {Path: "b", ETag: `"3"`}}, func(r *ghcheck.Response, n string) {
			r.Sign(key, n)
			r.Results[1] = ghcheck.Result{Path: "b", Unchanged: true}
		}), false},
		{"older daemon", status(400, "Bad Request"), false},
		{"no such endpoint", status(404, "404"), false},
		{"refused", status(401, "no"), false},
		{"upstream failed", status(502, "check failed"), false},
		{"not JSON", status(200, "ok"), false},
		{"empty reply", status(200, "{}"), false},
		{"too few", answer(good[0]), false},
		{"other path", answer(good[0], ghcheck.Result{Path: "c", ETag: "x"}), false},
		{"304 to no ETag", answer(good[0], ghcheck.Result{Path: "b", Unchanged: true}), false},
		{"200 without ETag", answer(good[0], ghcheck.Result{Path: "b"}), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			serveDaemonPort(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req ghcheck.Request
				b, _ := io.ReadAll(r.Body)
				if r.Method != http.MethodPost || r.URL.Path != "/gh/check" || r.Header.Get("Origin") != "" ||
					json.Unmarshal(b, &req) != nil || !req.SignedBy(key) || !slices.Equal(req.Checks, checks) ||
					bytes.Contains(b, []byte("fake-token")) {
					t.Errorf("request: %s %s %s", r.Method, r.URL.Path, b)
				}
				r.Body = io.NopCloser(bytes.NewReader(b))
				c.reply(w, r)
			}))
			res, err := checkViaDaemon(context.Background(), noStart(t), key, checks)
			if (err == nil) != c.ok || (c.ok && len(res) != 2) || (!c.ok && res != nil) {
				t.Errorf("res=%+v err=%v", res, err)
			}
		})
	}
}

// Something else listening on the daemon's old port cannot make a saved answer
// look current.
func TestGH_ForgedReplyIsIgnored(t *testing.T) {
	f := &fakeGH{etag: `"1"`, out: "x\n", account: "fp-a"}
	var out, errOut bytes.Buffer
	d := f.deps(t, &out, &errOut)
	view(t, d, "api repos/o/r")

	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(t.TempDir(), "hivemind.db"))
	serveDaemonPort(t, daemonReply([]ghcheck.Result{{Path: "repos/o/r", Unchanged: true}},
		func(*ghcheck.Response, string) {}))
	d.daemon = func(ctx context.Context, key []byte, q []ghcheck.Query) ([]ghcheck.Result, error) {
		return checkViaDaemon(ctx, noStart(t), key, q)
	}
	f.etag, f.out = `"2"`, "y\n"
	out.Reset()
	view(t, d, "api repos/o/r")
	if out.String() != "y\n" || len(f.checked) != 1 {
		t.Errorf("out=%q gh checks=%v", out.String(), f.checked)
	}
}

func TestCheckViaDaemon_StartsAStoppedDaemonOnce(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(t.TempDir(), "hivemind.db"))
	key := []byte("k")
	checks := []ghcheck.Query{{Path: "a"}}
	answer := daemonReply([]ghcheck.Result{{Path: "a", ETag: "x"}}, signedBy(key))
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
		}, key, checks)
		if err != nil || starts != 1 {
			t.Errorf("%s: starts=%d err=%v", name, starts, err)
		}

		setup()
		starts = 0
		_, err = checkViaDaemon(context.Background(), func(context.Context) error { starts++; return nil }, key, checks)
		if err == nil || starts != 1 {
			t.Errorf("%s, start did not help: starts=%d err=%v", name, starts, err)
		}

		setup()
		cause := errors.New("no hivemindd")
		_, err = checkViaDaemon(context.Background(), func(context.Context) error { return cause }, key, checks)
		if !errors.Is(err, cause) {
			t.Errorf("%s, cannot start: err=%v", name, err)
		}
	}
}

// Starting may block, on the lock file for one; the command must not.
func TestCheckViaDaemon_DoesNotWaitLongForAStart(t *testing.T) {
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(t.TempDir(), "hivemind.db"))
	release := make(chan struct{})
	defer close(release)
	began := time.Now()
	_, err := checkViaDaemon(context.Background(), func(context.Context) error {
		<-release // ignores its context
		return nil
	}, []byte("k"), []ghcheck.Query{{Path: "a"}})
	if took := time.Since(began); !errors.Is(err, context.DeadlineExceeded) || took > daemonStartTimeout+time.Second {
		t.Errorf("took=%s err=%v", took, err)
	}
}

func TestOnGitHubCom(t *testing.T) {
	cases := []struct {
		name, host, hosts string
		want              bool
	}{
		{name: "no hosts file", want: true},
		{name: "empty hosts file", hosts: "\n", want: true},
		{name: "github.com", hosts: "github.com:\n    user: a\n", want: true},
		{name: "both", hosts: "# c\nghe.example.com:\n    user: a\n\"github.com\":\n    user: b\n", want: true},
		// gh then asks that host, whatever token it has for github.com.
		{name: "only another", hosts: "ghe.example.com:\n    user: a\n"},
		{name: "github.com only as a value", hosts: "ghe.example.com:\n    github.com:\n"},
		{name: "unrecognized form", hosts: "{ghe.example.com: {}}\n"},
		{name: "GH_HOST elsewhere", host: "ghe.example.com", hosts: "github.com:\n"},
		{name: "GH_HOST github.com", host: "GitHub.com", hosts: "ghe.example.com:\n", want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			isolateGH(t)
			t.Setenv("GH_HOST", c.host)
			if c.hosts != "" {
				path := filepath.Join(os.Getenv("GH_CONFIG_DIR"), "hosts.yml")
				if err := os.WriteFile(path, []byte(c.hosts), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := onGitHubCom(); got != c.want {
				t.Errorf("onGitHubCom() = %v", got)
			}
		})
	}
}

// The hosts file is looked for where gh looks for it.
func TestGHConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	t.Setenv("AppData", "")
	t.Setenv("GH_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if got, want := ghConfigDir(), filepath.Join(home, ".config", "gh"); got != want {
		t.Errorf("default: %q, want %q", got, want)
	}
	t.Setenv("XDG_CONFIG_HOME", "/x")
	if got, want := ghConfigDir(), filepath.Join("/x", "gh"); got != want {
		t.Errorf("XDG: %q, want %q", got, want)
	}
	t.Setenv("GH_CONFIG_DIR", "/g")
	if got := ghConfigDir(); got != "/g" {
		t.Errorf("GH_CONFIG_DIR: %q", got)
	}
}
