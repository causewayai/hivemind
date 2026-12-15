package ghcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeToken = "fake-token-alpha"

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fixture is a handler whose api.github.com is an httptest server.
type fixture struct {
	t       *testing.T
	handler http.Handler
	mu      sync.Mutex
	token   string
	tokens  int // token source calls
	seen    []*http.Request
	logs    bytes.Buffer
}

func newFixture(t *testing.T, github http.HandlerFunc) *fixture {
	t.Helper()
	f := &fixture{t: t, token: fakeToken}
	ts := httptest.NewServer(github)
	t.Cleanup(ts.Close)
	target, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		f.mu.Lock()
		f.seen = append(f.seen, r.Clone(context.Background()))
		f.mu.Unlock()
		out := r.Clone(r.Context())
		out.URL.Scheme, out.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(out)
	})}
	f.handler = NewHandler(func(context.Context) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.tokens++
		return f.token, nil
	}, client)
	log.SetOutput(&f.logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return f
}

// do sends a request and checks that no token shows in the reply or the logs.
func (f *fixture) do(r *http.Request) (int, Response) {
	f.t.Helper()
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	var head bytes.Buffer
	_ = w.Header().Write(&head)
	for _, s := range []string{w.Body.String(), head.String(), f.logs.String()} {
		if strings.Contains(s, "fake-token") {
			f.t.Errorf("token leaked: %q", s)
		}
	}
	var res Response
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			f.t.Fatalf("reply %q: %v", w.Body.String(), err)
		}
	}
	return w.Code, res
}

func post(t *testing.T, fingerprint string, checks ...Query) *http.Request {
	t.Helper()
	body, err := json.Marshal(Request{Fingerprint: fingerprint, Checks: checks})
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewRequest(http.MethodPost, "/gh/check", bytes.NewReader(body))
}

// etagged answers 304 to the ETag "1" and otherwise 200.
func etagged(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("ETag", `"1"`)
	if r.Header.Get("If-None-Match") == `"1"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.URL.Query().Get("per_page") != "" {
		w.Header().Set("Link", `<https://api.github.com/x?page=2>; rel="next"`)
	}
	_, _ = w.Write([]byte(`{"secret":"body"}`))
}

func TestHandler_ReportsUnchangedAndChanged(t *testing.T) {
	f := newFixture(t, etagged)
	code, res := f.do(post(t, Fingerprint(fakeToken),
		Query{Path: "repos/o/r/issues/1", ETag: `"1"`},
		Query{Path: "repos/o/r/issues/1/comments?per_page=100", ETag: `"0"`},
		Query{Path: "repos/o/r/issues/2"},
	))
	want := []Result{
		{Path: "repos/o/r/issues/1", Unchanged: true},
		{Path: "repos/o/r/issues/1/comments?per_page=100", ETag: `"1"`, HasNext: true},
		{Path: "repos/o/r/issues/2", ETag: `"1"`},
	}
	if code != http.StatusOK || len(res.Results) != 3 {
		t.Fatalf("code=%d res=%+v", code, res)
	}
	for i := range want {
		if res.Results[i] != want[i] {
			t.Errorf("result %d = %+v, want %+v", i, res.Results[i], want[i])
		}
	}
	for _, r := range f.seen {
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "api.github.com" {
			t.Errorf("sent %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer "+fakeToken || r.Header.Get("User-Agent") == "" {
			t.Errorf("headers of %s are wrong", r.URL.Path)
		}
		if _, sent := r.Header["If-None-Match"]; sent == strings.HasSuffix(r.URL.Path, "/2") {
			t.Errorf("%s: If-None-Match sent=%v", r.URL.Path, sent)
		}
	}
}

func TestHandler_RefreshesTheTokenOnce(t *testing.T) {
	f := newFixture(t, etagged)
	q := Query{Path: "a"}
	if code, _ := f.do(post(t, Fingerprint(fakeToken), q)); code != http.StatusOK || f.tokens != 1 {
		t.Fatalf("cold: code=%d tokens=%d", code, f.tokens)
	}
	if f.do(post(t, Fingerprint(fakeToken), q)); f.tokens != 1 {
		t.Fatalf("warm: tokens=%d, want the token kept", f.tokens)
	}

	f.token = "fake-token-beta" // the account changed
	if code, _ := f.do(post(t, Fingerprint(f.token), q)); code != http.StatusOK || f.tokens != 2 {
		t.Fatalf("switched: code=%d tokens=%d", code, f.tokens)
	}

	sent := len(f.seen)
	for _, fp := range []string{Fingerprint("fake-token-gamma"), "", "fake"} {
		before := f.tokens
		if code, _ := f.do(post(t, fp, q)); code != http.StatusConflict || f.tokens != before+1 {
			t.Errorf("mismatch %q: code=%d refreshes=%d", fp, code, f.tokens-before)
		}
	}
	if len(f.seen) != sent {
		t.Error("asked GitHub despite a mismatch")
	}
}

func TestHandler_ColdMismatchReadsTheTokenOnce(t *testing.T) {
	f := newFixture(t, etagged)
	if code, _ := f.do(post(t, Fingerprint("other"), Query{Path: "a"})); code != http.StatusConflict || f.tokens != 1 {
		t.Fatalf("code=%d tokens=%d", code, f.tokens)
	}
}

func TestHandler_UnauthorizedDropsTheToken(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	for i := 1; i <= 2; i++ {
		if code, _ := f.do(post(t, Fingerprint(fakeToken), Query{Path: "a", ETag: `"1"`})); code != http.StatusBadGateway {
			t.Fatalf("code=%d", code)
		}
		if f.tokens != i {
			t.Fatalf("call %d: tokens=%d", i, f.tokens)
		}
	}
}

func TestHandler_UnexpectedAnswersFail(t *testing.T) {
	cases := []struct {
		name, etag string
		status     int
		sendETag   string
	}{
		{"not found", `"1"`, http.StatusNotFound, `"2"`},
		{"rate limited", `"1"`, http.StatusForbidden, ""},
		{"server error", `"1"`, http.StatusInternalServerError, ""},
		{"200 without ETag", `"1"`, http.StatusOK, ""},
		{"304 to no ETag", "", http.StatusNotModified, `"1"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/good") {
					etagged(w, r)
					return
				}
				if c.sendETag != "" {
					w.Header().Set("ETag", c.sendETag)
				}
				w.WriteHeader(c.status)
			})
			code, _ := f.do(post(t, Fingerprint(fakeToken), Query{Path: "good"}, Query{Path: "a", ETag: c.etag}))
			if code != http.StatusBadGateway {
				t.Errorf("code=%d, want 502", code)
			}
		})
	}
}

func TestHandler_RedirectsAreNotFollowed(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/x", http.StatusMovedPermanently)
	})
	if code, _ := f.do(post(t, Fingerprint(fakeToken), Query{Path: "a"})); code != http.StatusBadGateway {
		t.Errorf("code=%d", code)
	}
	if len(f.seen) != 1 {
		t.Errorf("made %d requests", len(f.seen))
	}
}

func TestHandler_ErrorsDoNotCarryTheToken(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	leaky := errors.New("boom " + fakeToken)
	for name, h := range map[string]http.Handler{
		"token source": NewHandler(func(context.Context) (string, error) { return fakeToken, leaky }, &http.Client{}),
		"transport": NewHandler(func(context.Context) (string, error) { return fakeToken, nil },
			&http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, leaky })}),
		"token unfit for a header": NewHandler(func(context.Context) (string, error) { return fakeToken + "\n x", nil },
			&http.Client{}),
	} {
		fp := Fingerprint(fakeToken)
		if name == "token unfit for a header" {
			fp = Fingerprint(fakeToken + "\n x")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, post(t, fp, Query{Path: "a"}))
		if w.Code == http.StatusOK || strings.Contains(w.Body.String()+logs.String(), "fake-token") {
			t.Errorf("%s: code=%d body=%q logs=%q", name, w.Code, w.Body.String(), logs.String())
		}
	}
}

func TestHandler_Rejects(t *testing.T) {
	f := newFixture(t, etagged)
	fp := Fingerprint(fakeToken)

	origin := post(t, fp, Query{Path: "a"})
	origin.Header.Set("Origin", "http://127.0.0.1")
	null := post(t, fp, Query{Path: "a"})
	null.Header["Origin"] = []string{""}
	for name, c := range map[string]struct {
		r    *http.Request
		code int
	}{
		"origin":       {origin, http.StatusForbidden},
		"empty origin": {null, http.StatusForbidden},
		"GET":          {httptest.NewRequest(http.MethodGet, "/gh/check", nil), http.StatusMethodNotAllowed},
		"not JSON":     {httptest.NewRequest(http.MethodPost, "/gh/check", strings.NewReader("{")), http.StatusBadRequest},
		"huge": {httptest.NewRequest(http.MethodPost, "/gh/check",
			strings.NewReader(`{"fingerprint":"`+strings.Repeat("a", 1<<20)+`"}`)), http.StatusBadRequest},
		"no checks": {post(t, fp), http.StatusBadRequest},
		"too many":  {post(t, fp, make([]Query, 17)...), http.StatusBadRequest},
	} {
		if code, _ := f.do(c.r); code != c.code {
			t.Errorf("%s: code=%d, want %d", name, code, c.code)
		}
	}

	for _, path := range []string{
		"", "/repos/o/r", "//evil.example/x", "http://evil.example/x", "https://api.github.com/x",
		"evil.example://x", "repos/../../x", "repos/%2e%2e/x", "repos/o/r?x=..", "user@evil.example", "@evil.example",
		`\\evil.example\x`, "a b", "a\r\nHost: evil.example", "a#b", "a%zz",
	} {
		if code, _ := f.do(post(t, fp, Query{Path: "a"}, Query{Path: path})); code != http.StatusBadRequest {
			t.Errorf("path %q: code=%d, want 400", path, code)
		}
	}
	if len(f.seen) != 0 || f.tokens != 0 {
		t.Errorf("rejected requests reached GitHub %d times, read the token %d times", len(f.seen), f.tokens)
	}
}

func TestHandler_ChecksRunConcurrently(t *testing.T) {
	var arrived sync.WaitGroup
	arrived.Add(3)
	all := make(chan struct{})
	go func() { arrived.Wait(); close(all) }()
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		arrived.Done()
		select {
		case <-all:
			etagged(w, r)
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	code, _ := f.do(post(t, Fingerprint(fakeToken), Query{Path: "a"}, Query{Path: "b"}, Query{Path: "c"}))
	if code != http.StatusOK {
		t.Fatalf("code=%d", code)
	}
}
