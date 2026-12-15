package ghcheck

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	apiRoot = "https://api.github.com/"

	maxRequestBytes = 64 << 10
	maxChecks       = 16
	// maxDrainBytes is how much of a response body is read and thrown away so
	// that the connection can be used again.
	maxDrainBytes = 4 << 20

	checkTimeout = 5 * time.Second
	// healthTimeout is how long a connection has to answer before it is taken
	// to have died and the check is made again on a new one.
	healthTimeout = 2 * time.Second

	// maxSkew is how old a request may be. Nonces are kept for longer.
	maxSkew         = 30 * time.Second
	minNonce        = 32
	maxNonce        = 64
	maxNonces       = 10000
	refreshInterval = 5 * time.Second
)

var (
	errMismatch = errors.New("request is not signed with the daemon's token")
	errNoToken  = errors.New("no token")
)

// NewClient is the client for the daemon's checks: it keeps connections to
// GitHub open between commands.
//
// It speaks HTTP/1.1 only. With GODEBUG=http2debug, which an autostarted daemon
// inherits, Go's HTTP/2 client logs every header, Authorization included. The
// transport is built from nothing because a clone of the default one still
// offers HTTP/2 in its TLS settings.
func NewClient() *http.Client {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Client{Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		Protocols:           protocols,
		MaxIdleConnsPerHost: maxChecks, // the checks of a command run together
		IdleConnTimeout:     5 * time.Minute,
		TLSHandshakeTimeout: checkTimeout,
	}}
}

type handler struct {
	source  func(context.Context) (string, error)
	client  http.Client
	now     func() time.Time
	started time.Time

	mu       sync.Mutex // guards the fields below; never held during a read
	token    string
	nextRead time.Time            // no token is read before this
	nonces   map[string]time.Time // seen, and when each may be forgotten

	reading sync.Mutex // one read of the token at a time
}

// NewHandler serves freshness checks using token and client. It does not follow
// redirects, whatever client would do.
func NewHandler(token func(context.Context) (string, error), client *http.Client) http.Handler {
	h := &handler{source: token, client: *client, now: time.Now, started: time.Now(), nonces: map[string]time.Time{}}
	h.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return h
}

// loopbackHost reports whether a Host header names this machine, which one from
// a page that has rebound its own name to 127.0.0.1 does not.
func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// ServeHTTP answers a Request. Every failure is a bare status with a fixed
// message, after which the caller checks another way.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !loopbackHost(r.Host) {
		http.Error(w, "host not allowed", http.StatusForbidden)
		return
	}
	// Browsers send Origin with a cross-origin POST; hivemind never does.
	if _, ok := r.Header["Origin"]; ok {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req Request
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes)).Decode(&req)
	if err != nil || len(req.Checks) == 0 || len(req.Checks) > maxChecks {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	urls := make([]*url.URL, len(req.Checks))
	for i, q := range req.Checks {
		if urls[i], err = apiURL(q.Path); err != nil {
			http.Error(w, "path not allowed", http.StatusBadRequest)
			return
		}
	}
	// The age is checked first, so that a stale request costs nothing.
	sent := time.UnixMilli(req.Time)
	if age := h.now().Sub(sent); age > maxSkew || age < -maxSkew || req.Time < h.started.UnixMilli() ||
		len(req.Nonce) < minNonce || len(req.Nonce) > maxNonce {
		http.Error(w, "request is stale or malformed", http.StatusUnauthorized)
		return
	}
	token, err := h.tokenFor(r.Context(), req)
	if errors.Is(err, errMismatch) {
		http.Error(w, errMismatch.Error(), http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, errNoToken.Error(), http.StatusBadGateway)
		return
	}
	// Only now, so that nobody without the token can fill the list.
	if !h.firstUse(req.Nonce) {
		http.Error(w, "nonce already used", http.StatusUnauthorized)
		return
	}

	res := Response{Results: make([]Result, len(req.Checks))}
	failed := make([]bool, len(req.Checks))
	var wg sync.WaitGroup
	for i, q := range req.Checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			res.Results[i], err = h.check(r.Context(), token, urls[i], q)
			failed[i] = err != nil
		}()
	}
	wg.Wait()
	for _, f := range failed {
		if f {
			http.Error(w, "check failed", http.StatusBadGateway)
			return
		}
	}
	res.Sign(SigningKey(token), req.Nonce)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// apiURL resolves a relative path under apiRoot, refusing anything that could
// name another host or climb out of the path.
func apiURL(path string) (*url.URL, error) {
	bad := errors.New("path not allowed")
	if path == "" || strings.HasPrefix(path, "/") || strings.Contains(path, "://") ||
		strings.ContainsAny(path, `@\#`) || strings.Contains(path, "..") ||
		strings.ContainsFunc(path, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return nil, bad
	}
	u, err := url.Parse(apiRoot + path)
	if err != nil || u.Scheme != "https" || u.Host != "api.github.com" || u.User != nil ||
		strings.Contains(u.Path, "..") { // u.Path is decoded, so this covers %2e
		return nil, bad
	}
	return u, nil
}

// kept returns the token in memory if req is signed with it.
func (h *handler) kept(req Request) (string, bool) {
	h.mu.Lock()
	token := h.token
	h.mu.Unlock()
	return token, token != "" && req.SignedBy(SigningKey(token))
}

// tokenFor returns the token that req is signed with, reading it again if the
// one kept does not fit. Requests that fit the kept one never wait for a read,
// and reads that others can provoke are at least refreshInterval apart.
func (h *handler) tokenFor(ctx context.Context, req Request) (string, error) {
	if token, ok := h.kept(req); ok {
		return token, nil
	}
	h.reading.Lock()
	defer h.reading.Unlock()
	if token, ok := h.kept(req); ok { // read while we waited
		return token, nil
	}
	h.mu.Lock()
	had, next := h.token != "", h.nextRead
	h.mu.Unlock()
	if h.now().Before(next) {
		return "", errMismatch
	}
	// A caller that hangs up must not waste the read.
	token, err := h.source(context.WithoutCancel(ctx))
	h.mu.Lock()
	if err == nil {
		h.token = token
	}
	if had || err != nil {
		h.nextRead = h.now().Add(refreshInterval)
	}
	h.mu.Unlock()
	if err != nil {
		return "", errNoToken
	}
	if !req.SignedBy(SigningKey(token)) {
		return "", errMismatch
	}
	return token, nil
}

// forget drops a token GitHub no longer takes, so that the next request reads
// it again.
func (h *handler) forget(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.token == token {
		h.token, h.nextRead = "", time.Time{}
	}
}

// firstUse records nonce, and reports false if it has been seen. A nonce is
// kept while a request carrying it could still pass the age check.
func (h *handler) firstUse(nonce string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	for n, expires := range h.nonces {
		if now.After(expires) {
			delete(h.nonces, n)
		}
	}
	if _, seen := h.nonces[nonce]; seen || len(h.nonces) >= maxNonces {
		return false
	}
	h.nonces[nonce] = now.Add(2 * maxSkew)
	return true
}

// check makes one conditional GET. Only a 304 to the ETag sent, or a 200 with
// an ETag, is an answer.
func (h *handler) check(ctx context.Context, token string, u *url.URL, q Query) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	healthy, stop := context.WithTimeout(ctx, healthTimeout)
	defer stop()
	resp, err := h.get(healthy, token, u, q.ETag)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		h.client.CloseIdleConnections() // the others may have died with it
		resp, err = h.get(ctx, token, u, q.ETag)
	}
	if err != nil {
		h.client.CloseIdleConnections()
		return Result{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))
		_ = resp.Body.Close()
	}()

	switch {
	case resp.StatusCode == http.StatusNotModified && q.ETag != "":
		return Result{Path: q.Path, Unchanged: true}, nil
	case resp.StatusCode == http.StatusUnauthorized:
		h.forget(token)
	case resp.StatusCode == http.StatusOK && resp.Header.Get("ETag") != "":
		return Result{
			Path:    q.Path,
			ETag:    resp.Header.Get("ETag"),
			HasNext: strings.Contains(strings.Join(resp.Header.Values("Link"), ","), `rel="next"`),
		}, nil
	}
	return Result{}, errors.New("unexpected answer from GitHub")
}

func (h *handler) get(ctx context.Context, token string, u *url.URL, etag string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "hivemindd")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	return h.client.Do(req)
}
