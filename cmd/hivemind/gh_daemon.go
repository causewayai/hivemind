package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/causewayai/hivemind/internal/ghcache"
	"github.com/causewayai/hivemind/internal/ghcheck"
)

// ghDaemon has hivemindd check queries, and accepts only an answer signed with
// key.
type ghDaemon func(ctx context.Context, key []byte, queries []ghcheck.Query) ([]ghcheck.Result, error)

const (
	daemonCheckTimeout = 8 * time.Second
	// daemonStartTimeout is how long a command waits for a daemon it starts
	// before checking through gh. The daemon carries on for the next one.
	daemonStartTimeout = 2 * time.Second
	maxReplyBytes      = 64 << 10
)

// onGitHubCom reports whether gh asks github.com, the only host whose token the
// daemon uses. It reads the environment and gh's hosts file and runs nothing.
// Any doubt is a no.
//
// As gh chooses: GH_HOST, else the only configured host, else github.com. Here
// a hosts file that does not list github.com at all is enough to say no.
func onGitHubCom() bool {
	if host := os.Getenv("GH_HOST"); host != "" {
		return strings.EqualFold(host, "github.com")
	}
	b, err := os.ReadFile(filepath.Join(ghConfigDir(), "hosts.yml"))
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	hosts := 0
	for _, line := range strings.Split(string(b), "\n") {
		// Hosts are the unindented keys.
		if strings.TrimSpace(line) == "" || strings.ContainsAny(line[:1], " \t#") || strings.HasPrefix(line, "---") {
			continue
		}
		name, _, _ := strings.Cut(line, ":")
		if strings.EqualFold(strings.Trim(name, `"' `), "github.com") {
			return true
		}
		hosts++
	}
	return hosts == 0
}

// ghConfigDir is where gh keeps its configuration.
func ghConfigDir() string {
	if dir := os.Getenv("GH_CONFIG_DIR"); dir != "" {
		return dir
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "gh")
	}
	if dir := os.Getenv("AppData"); dir != "" && runtime.GOOS == "windows" {
		return filepath.Join(dir, "GitHub CLI")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "gh")
}

// ghSigningKey derives the daemon signing key from the github.com token gh uses
// here, or is nil if gh has none. The token goes no further than this function.
func ghSigningKey(ctx context.Context) []byte {
	token, err := ghcheck.GHToken(ctx)
	if err != nil {
		return nil
	}
	return ghcheck.SigningKey(token)
}

// accountID names the account of a signing key in cache keys, so that one
// account's answers are never another's. It stays in the CLI.
func accountID(key []byte) string {
	if len(key) == 0 {
		return ""
	}
	sum := sha256.Sum256(append([]byte("hivemind gh cache\x00"), key...))
	return hex.EncodeToString(sum[:])
}

// daemonCheck asks the running daemon, starting it if there is none.
func daemonCheck(ctx context.Context, key []byte, queries []ghcheck.Query) ([]ghcheck.Result, error) {
	return checkViaDaemon(ctx, func(ctx context.Context) error {
		sess, err := ensureDaemon(ctx)
		if err != nil {
			return err
		}
		return sess.Close()
	}, key, queries)
}

// checkViaDaemon posts queries to the daemon. If nothing is listening it calls
// start, waiting daemonStartTimeout at most, and tries once more. It never restarts a daemon that answers: one that
// is older than this endpoint just fails the check.
func checkViaDaemon(ctx context.Context, start func(context.Context) error,
	key []byte, queries []ghcheck.Query) ([]ghcheck.Result, error) {
	res, err := postCheck(ctx, key, queries)
	if !notListening(err) {
		return res, err
	}
	if err := startWithin(ctx, daemonStartTimeout, start); err != nil {
		return nil, err
	}
	return postCheck(ctx, key, queries)
}

// startWithin runs start but gives up waiting after limit, even if start does
// not heed its context: the lock it takes cannot be interrupted.
func startWithin(ctx context.Context, limit time.Duration, start func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- start(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// notListening reports whether err means no daemon took the request: it has not
// advertised a port, or nothing accepts connections there.
func notListening(err error) bool {
	var op *net.OpError
	return errors.Is(err, os.ErrNotExist) || (errors.As(err, &op) && op.Op == "dial")
}

func postCheck(ctx context.Context, key []byte, queries []ghcheck.Query) ([]ghcheck.Result, error) {
	port, err := readDaemonPort()
	if err != nil {
		return nil, err
	}
	request, err := ghcheck.NewRequest(key, queries)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d%s", port, ghcheck.Endpoint), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Timeout:       daemonCheckTimeout,
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true}, // loopback, one request
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("daemon answered %s", resp.Status)
	}
	var reply ghcheck.Response
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReplyBytes)).Decode(&reply); err != nil {
		return nil, err
	}
	// Whatever holds the port, only the holder of the token can say this.
	if !reply.SignedBy(key, request.Nonce) {
		return nil, errors.New("daemon reply is not signed for this request")
	}
	if err := answersMatch(queries, reply.Results); err != nil {
		return nil, err
	}
	return reply.Results, nil
}

// answersMatch reports whether results really answer queries: unchanged only
// for an ETag that was sent, and otherwise a new ETag.
func answersMatch(queries []ghcheck.Query, results []ghcheck.Result) error {
	bad := errors.New("daemon reply does not answer the request")
	if len(results) != len(queries) {
		return bad
	}
	for i, r := range results {
		q := queries[i]
		if r.Path != q.Path || (r.Unchanged && q.ETag == "") || (!r.Unchanged && r.ETag == "") {
			return bad
		}
	}
	return nil
}

// revalidateViaDaemon is revalidate with the checks made by the daemon, all in
// one request. err means the daemon gave no answer, and the checks are still to
// be made.
//
// Which lists to ask for in full depends on the first check, whose answer is not
// known until the request returns. So if it has changed, the lists that came
// back unchanged are asked for again without their ETags.
func revalidateViaDaemon(ctx context.Context, daemon ghDaemon, key []byte, checks []ghcache.Check,
	saved ghcache.Entry, hit bool) (etags map[string]string, current, ok bool, err error) {
	ask := func(queries []ghcheck.Query) ([]ghcheck.Result, error) {
		res, err := daemon(ctx, key, queries)
		if err != nil {
			return nil, err
		}
		return res, answersMatch(queries, res)
	}
	queries := make([]ghcheck.Query, len(checks))
	for i, c := range checks {
		queries[i] = ghcheck.Query{Path: c.Path, ETag: saved.ETags[c.Path]}
	}
	results, err := ask(queries)
	if err != nil {
		return nil, false, false, err
	}
	current = hit
	for _, r := range results {
		current = current && r.Unchanged
	}

	if !results[0].Unchanged {
		var again []ghcheck.Query
		var at []int
		for i, c := range checks {
			if c.SinglePage && results[i].Unchanged {
				again, at = append(again, ghcheck.Query{Path: c.Path}), append(at, i)
			}
		}
		if len(again) > 0 {
			full, err := ask(again)
			if err != nil {
				return nil, false, false, err
			}
			for j, r := range full {
				results[at[j]] = r
			}
		}
	}

	etags = map[string]string{}
	for i, r := range results {
		switch {
		case checks[i].SinglePage && r.HasNext:
			return nil, false, false, nil
		case r.Unchanged:
			etags[r.Path] = queries[i].ETag
		default:
			etags[r.Path] = r.ETag
		}
	}
	return etags, current, true, nil
}

// checkFreshness is revalidate by way of the daemon, or through gh api if the
// daemon cannot answer for any reason.
func checkFreshness(ctx context.Context, d ghDeps, key []byte, checks []ghcache.Check,
	saved ghcache.Entry, hit bool) (etags map[string]string, current, ok bool) {
	if len(key) > 0 {
		etags, current, ok, err := revalidateViaDaemon(ctx, d.daemon, key, checks, saved, hit)
		if err == nil {
			return etags, current, ok
		}
		if os.Getenv("HIVEMIND_DEBUG") != "" {
			_, _ = fmt.Fprintf(d.stderr, "hivemind: checking through gh: %v\n", err)
		}
	}
	return revalidate(ctx, d.capture, checks, saved, hit)
}
