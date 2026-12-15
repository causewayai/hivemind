package ghcheck

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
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
	// that an HTTP/1.1 connection can be used again.
	maxDrainBytes = 4 << 20
	checkTimeout  = 5 * time.Second
)

var errMismatch = errors.New("token fingerprint does not match")

// NewClient is the client for the daemon's checks: it keeps connections to
// GitHub open between commands, and notices when one has silently died.
func NewClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.IdleConnTimeout = 5 * time.Minute
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 3 * time.Second}
	return &http.Client{Transport: t}
}

type handler struct {
	source func(context.Context) (string, error)
	client http.Client

	mu    sync.Mutex
	token string
}

// NewHandler serves freshness checks using token and client. It does not follow
// redirects, whatever client would do.
func NewHandler(token func(context.Context) (string, error), client *http.Client) http.Handler {
	h := &handler{source: token, client: *client}
	h.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return h
}

// ServeHTTP answers a Request. Every failure is a bare status with a fixed
// message, after which the caller checks another way.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	token, err := h.tokenFor(r.Context(), req.Fingerprint)
	if errors.Is(err, errMismatch) {
		http.Error(w, errMismatch.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "no token", http.StatusBadGateway)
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

// tokenFor returns the token with fingerprint want, reading it again once if
// the one kept does not match.
func (h *handler) tokenFor(ctx context.Context, want string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	matches := func() bool {
		return h.token != "" && subtle.ConstantTimeCompare([]byte(Fingerprint(h.token)), []byte(want)) == 1
	}
	if matches() {
		return h.token, nil
	}
	token, err := h.source(ctx)
	if err != nil {
		return "", errors.New("no token")
	}
	h.token = token
	if !matches() {
		return "", errMismatch
	}
	return token, nil
}

func (h *handler) forget(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.token == token {
		h.token = ""
	}
}

// check makes one conditional GET. Only a 304 to the ETag sent, or a 200 with
// an ETag, is an answer.
func (h *handler) check(ctx context.Context, token string, u *url.URL, q Query) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "hivemindd")
	if q.ETag != "" {
		req.Header.Set("If-None-Match", q.ETag)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.client.CloseIdleConnections() // the next check gets a fresh one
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
