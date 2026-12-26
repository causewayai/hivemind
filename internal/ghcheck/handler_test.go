package ghcheck

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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
	ahead   time.Duration // how far the handler's clock is ahead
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
	f.handler.(*handler).now = func() time.Time { return time.Now().Add(f.ahead) }
	log.SetOutput(&f.logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return f
}

// do sends a request and checks that no token shows in the reply or the logs,
// and that a good reply is signed with the token for this request.
func (f *fixture) do(r *http.Request) (int, Response) {
	f.t.Helper()
	sent, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(sent))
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
		var req Request
		if err := json.Unmarshal(sent, &req); err != nil || !res.SignedBy(SigningKey(f.token), req.Nonce) {
			f.t.Errorf("reply is not signed for the request: %q", w.Body.String())
		}
	}
	return w.Code, res
}

// signed is a request from the holder of token.
func signed(t *testing.T, token string, checks ...Query) Request {
	t.Helper()
	req, err := NewRequest(SigningKey(token), checks)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func send(t *testing.T, req Request) *http.Request {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/gh/check", bytes.NewReader(body))
	r.Host = "127.0.0.1:8420"
	return r
}

func post(t *testing.T, token string, checks ...Query) *http.Request {
	t.Helper()
	return send(t, signed(t, token, checks...))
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
	code, res := f.do(post(t, fakeToken,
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
	if code, _ := f.do(post(t, fakeToken, q)); code != http.StatusOK || f.tokens != 1 {
		t.Fatalf("cold: code=%d tokens=%d", code, f.tokens)
	}
	if f.do(post(t, fakeToken, q)); f.tokens != 1 {
		t.Fatalf("warm: tokens=%d, want the token kept", f.tokens)
	}

	f.token = "fake-token-beta" // the account changed
	if code, _ := f.do(post(t, f.token, q)); code != http.StatusOK || f.tokens != 2 {
		t.Fatalf("switched: code=%d tokens=%d", code, f.tokens)
	}

	sent := len(f.seen)
	f.ahead = refreshInterval
	if code, _ := f.do(post(t, "fake-token-gamma", q)); code != http.StatusUnauthorized || f.tokens != 3 {
		t.Errorf("mismatch: code=%d tokens=%d", code, f.tokens)
	}
	if len(f.seen) != sent {
		t.Error("asked GitHub despite a mismatch")
	}
}

func TestHandler_ColdMismatchReadsTheTokenOnce(t *testing.T) {
	f := newFixture(t, etagged)
	if code, _ := f.do(post(t, "other", Query{Path: "a"})); code != http.StatusUnauthorized || f.tokens != 1 {
		t.Fatalf("code=%d tokens=%d", code, f.tokens)
	}
}

func TestHandler_MismatchesCannotKeepRereadingTheToken(t *testing.T) {
	f := newFixture(t, etagged)
	q := Query{Path: "a"}
	f.do(post(t, fakeToken, q))
	for range 20 {
		f.do(post(t, "wrong", q))
	}
	if f.tokens != 2 {
		t.Fatalf("20 mismatches: tokens=%d, want one more read", f.tokens)
	}
	if code, _ := f.do(post(t, fakeToken, q)); code != http.StatusOK {
		t.Errorf("real request after them: code=%d", code)
	}
	f.ahead = refreshInterval
	f.do(post(t, "wrong", q))
	if f.tokens != 3 {
		t.Errorf("after the interval: tokens=%d", f.tokens)
	}
}

func TestHandler_AFailingTokenSourceIsNotRetriedAtOnce(t *testing.T) {
	reads := 0
	h := NewHandler(func(context.Context) (string, error) {
		reads++
		return "", errors.New("no gh")
	}, &http.Client{})
	for range 5 {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, post(t, fakeToken, Query{Path: "a"}))
		if w.Code == http.StatusOK {
			t.Fatalf("code=%d", w.Code)
		}
	}
	if reads != 1 {
		t.Errorf("reads=%d", reads)
	}
}

// Reading the token again for one caller must not hold up those whose token is
// already known.
func TestHandler_ASlowRefreshDoesNotStallRealRequests(t *testing.T) {
	var reads atomic.Int32
	release := make(chan struct{})
	reading := make(chan struct{})
	h := NewHandler(func(context.Context) (string, error) {
		if reads.Add(1) > 1 {
			close(reading)
			<-release
		}
		return fakeToken, nil
	}, &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Etag": {"x"}}, Body: http.NoBody}, nil
	})})
	serve := func(token string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, post(t, token, Query{Path: "a"}))
		return w.Code
	}
	serve(fakeToken)

	done := make(chan struct{})
	go func() { defer close(done); serve("wrong") }()
	<-reading
	real := make(chan int)
	go func() { real <- serve(fakeToken) }()
	select {
	case code := <-real:
		if code != http.StatusOK {
			t.Errorf("code=%d", code)
		}
	case <-time.After(2 * time.Second):
		t.Error("a real request waited for the refresh")
		defer func() { <-real }()
	}
	close(release)
	<-done
}

func TestHandler_RefusesAReplay(t *testing.T) {
	f := newFixture(t, etagged)
	req := signed(t, fakeToken, Query{Path: "a"})
	if code, _ := f.do(send(t, req)); code != http.StatusOK {
		t.Fatalf("first: code=%d", code)
	}
	sent := len(f.seen)
	for _, ahead := range []time.Duration{0, maxSkew - time.Second, maxSkew + time.Second} {
		f.ahead = ahead
		if code, _ := f.do(send(t, req)); code != http.StatusUnauthorized {
			t.Errorf("replay %s later: code=%d", ahead, code)
		}
	}
	if len(f.seen) != sent {
		t.Error("a replay reached GitHub")
	}
}

func TestHandler_RefusesForgedRequests(t *testing.T) {
	f := newFixture(t, etagged)
	checks := []Query{{Path: "a", ETag: `"1"`}}
	for name, change := range map[string]func(*Request){
		"unsigned":      func(r *Request) { r.MAC = "" },
		"other path":    func(r *Request) { r.Checks = []Query{{Path: "b", ETag: `"1"`}} },
		"other ETag":    func(r *Request) { r.Checks = []Query{{Path: "a", ETag: `"2"`}} },
		"another nonce": func(r *Request) { r.Nonce = strings.Repeat("0", len(r.Nonce)) },
		"another time":  func(r *Request) { r.Time++ },
		"short nonce":   func(r *Request) { r.Nonce = "1"; r.Sign(SigningKey(fakeToken)) },
		"stale": func(r *Request) {
			r.Time -= (maxSkew + time.Second).Milliseconds()
			r.Sign(SigningKey(fakeToken))
		},
		"from the future": func(r *Request) {
			r.Time += (maxSkew + time.Second).Milliseconds()
			r.Sign(SigningKey(fakeToken))
		},
		// Nonces are forgotten on restart, so nothing older is taken.
		"from before the daemon started": func(r *Request) {
			r.Time -= 2000
			r.Sign(SigningKey(fakeToken))
		},
	} {
		req := signed(t, fakeToken, checks...)
		change(&req)
		if code, _ := f.do(send(t, req)); code != http.StatusUnauthorized {
			t.Errorf("%s: code=%d, want 401", name, code)
		}
	}
	if len(f.seen) != 0 {
		t.Error("a forged request reached GitHub")
	}
}

func TestSigning(t *testing.T) {
	key := SigningKey(fakeToken)
	req := signed(t, fakeToken, Query{Path: "a"})
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range [][]byte{[]byte("fake-token"), key, []byte(hex.EncodeToString(key)),
		[]byte(base64.StdEncoding.EncodeToString(key))} {
		if bytes.Contains(body, secret) {
			t.Errorf("request carries a secret: %s", body)
		}
	}
	if again := signed(t, fakeToken, Query{Path: "a"}); again.Nonce == req.Nonce {
		t.Error("nonce reused")
	}

	res := Response{Results: []Result{{Path: "a", Unchanged: true}}}
	res.Sign(key, req.Nonce)
	if !res.SignedBy(key, req.Nonce) {
		t.Fatal("good reply refused")
	}
	if res.SignedBy(SigningKey("other"), req.Nonce) || res.SignedBy(key, "other nonce") {
		t.Error("reply taken for another key or request")
	}
	res.Results[0].Path = "b"
	if res.SignedBy(key, req.Nonce) {
		t.Error("tampered reply taken")
	}
	if (Response{}).SignedBy(key, req.Nonce) {
		t.Error("unsigned reply taken")
	}
}

func TestHandler_OnlyAnswersTheLoopbackHost(t *testing.T) {
	f := newFixture(t, etagged)
	for host, want := range map[string]int{
		"127.0.0.1:8420": http.StatusOK, "localhost:8420": http.StatusOK, "[::1]:8420": http.StatusOK,
		"evil.example:8420": http.StatusForbidden, "evil.example": http.StatusForbidden,
		"192.168.1.2:8420": http.StatusForbidden, "127.0.0.1.evil.example:80": http.StatusForbidden,
		"": http.StatusForbidden,
	} {
		r := post(t, fakeToken, Query{Path: "a"})
		r.Host = host
		if code, _ := f.do(r); code != want {
			t.Errorf("Host %q: code=%d, want %d", host, code, want)
		}
	}
}

// A connection that has silently died answers nothing: the check is made again
// on a new one, well inside its own time limit.
func TestHandler_RetriesAHungConnection(t *testing.T) {
	var calls atomic.Int32
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			<-r.Context().Done()
			return
		}
		etagged(w, r)
	})
	start := time.Now()
	code, _ := f.do(post(t, fakeToken, Query{Path: "a"}))
	if took := time.Since(start); code != http.StatusOK || calls.Load() != 2 || took > checkTimeout-time.Second {
		t.Errorf("code=%d calls=%d took=%s", code, calls.Load(), took)
	}
}

func TestHandler_UnauthorizedDropsTheToken(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	for i := 1; i <= 2; i++ {
		if code, _ := f.do(post(t, fakeToken, Query{Path: "a", ETag: `"1"`})); code != http.StatusBadGateway {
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
			code, _ := f.do(post(t, fakeToken, Query{Path: "good"}, Query{Path: "a", ETag: c.etag}))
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
	if code, _ := f.do(post(t, fakeToken, Query{Path: "a"})); code != http.StatusBadGateway {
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
	const unfit = fakeToken + "\n x"
	for name, h := range map[string]http.Handler{
		"token source": NewHandler(func(context.Context) (string, error) { return fakeToken, leaky }, &http.Client{}),
		"transport": NewHandler(func(context.Context) (string, error) { return fakeToken, nil },
			&http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, leaky })}),
		"token unfit for a header": NewHandler(func(context.Context) (string, error) { return unfit, nil },
			&http.Client{}),
	} {
		token := fakeToken
		if name == "token unfit for a header" {
			token = unfit
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, post(t, token, Query{Path: "a"}))
		if w.Code == http.StatusOK || strings.Contains(w.Body.String()+logs.String(), "fake-token") {
			t.Errorf("%s: code=%d body=%q logs=%q", name, w.Code, w.Body.String(), logs.String())
		}
	}
}

func TestHandler_Rejects(t *testing.T) {
	f := newFixture(t, etagged)

	origin := post(t, fakeToken, Query{Path: "a"})
	origin.Header.Set("Origin", "http://127.0.0.1")
	null := post(t, fakeToken, Query{Path: "a"})
	null.Header["Origin"] = []string{""}
	local := func(method, body string) *http.Request {
		r := httptest.NewRequest(method, "/gh/check", strings.NewReader(body))
		r.Host = "127.0.0.1:8420"
		return r
	}
	for name, c := range map[string]struct {
		r    *http.Request
		code int
	}{
		"origin":       {origin, http.StatusForbidden},
		"empty origin": {null, http.StatusForbidden},
		"GET":          {local(http.MethodGet, ""), http.StatusMethodNotAllowed},
		"not JSON":     {local(http.MethodPost, "{"), http.StatusBadRequest},
		"huge":         {local(http.MethodPost, `{"nonce":"`+strings.Repeat("a", 1<<20)+`"}`), http.StatusBadRequest},
		"no checks":    {post(t, fakeToken), http.StatusBadRequest},
		"too many":     {post(t, fakeToken, make([]Query, 17)...), http.StatusBadRequest},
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
		if code, _ := f.do(post(t, fakeToken, Query{Path: "a"}, Query{Path: path})); code != http.StatusBadRequest {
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
	code, _ := f.do(post(t, fakeToken, Query{Path: "a"}, Query{Path: "b"}, Query{Path: "c"}))
	if code != http.StatusOK {
		t.Fatalf("code=%d", code)
	}
}
