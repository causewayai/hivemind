package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/causewayai/hivemind/internal/ghcache"
	"github.com/causewayai/hivemind/internal/ghcheck"
)

// ghDaemon has hivemindd check queries using the token with fingerprint.
type ghDaemon func(ctx context.Context, fingerprint string, queries []ghcheck.Query) ([]ghcheck.Result, error)

const (
	daemonCheckTimeout = 8 * time.Second
	maxReplyBytes      = 64 << 10
)

// onGitHubCom reports whether gh asks github.com, the only host whose token the
// daemon uses.
func onGitHubCom() bool {
	host := os.Getenv("GH_HOST")
	return host == "" || strings.EqualFold(host, "github.com")
}

// ghFingerprint identifies the github.com account gh uses here, or is "" if gh
// has no token for it. The token itself goes no further than this function.
func ghFingerprint(ctx context.Context) string {
	token, err := ghcheck.GHToken(ctx)
	if err != nil {
		return ""
	}
	return ghcheck.Fingerprint(token)
}

// daemonCheck asks the running daemon, starting it if there is none.
func daemonCheck(ctx context.Context, fingerprint string, queries []ghcheck.Query) ([]ghcheck.Result, error) {
	return checkViaDaemon(ctx, func(ctx context.Context) error {
		sess, err := ensureDaemon(ctx)
		if err != nil {
			return err
		}
		return sess.Close()
	}, fingerprint, queries)
}

// checkViaDaemon posts queries to the daemon. If nothing is listening it calls
// start and tries once more. It never restarts a daemon that answers: one that
// is older than this endpoint just fails the check.
func checkViaDaemon(ctx context.Context, start func(context.Context) error,
	fingerprint string, queries []ghcheck.Query) ([]ghcheck.Result, error) {
	res, err := postCheck(ctx, fingerprint, queries)
	if !notListening(err) {
		return res, err
	}
	if err := start(ctx); err != nil {
		return nil, err
	}
	return postCheck(ctx, fingerprint, queries)
}

// notListening reports whether err means no daemon took the request: it has not
// advertised a port, or nothing accepts connections there.
func notListening(err error) bool {
	var op *net.OpError
	return errors.Is(err, os.ErrNotExist) || (errors.As(err, &op) && op.Op == "dial")
}

func postCheck(ctx context.Context, fingerprint string, queries []ghcheck.Query) ([]ghcheck.Result, error) {
	port, err := readDaemonPort()
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(ghcheck.Request{Fingerprint: fingerprint, Checks: queries})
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
	return reply.Results, answersMatch(queries, reply.Results)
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
func revalidateViaDaemon(ctx context.Context, daemon ghDaemon, fingerprint string, checks []ghcache.Check,
	saved ghcache.Entry, hit bool) (etags map[string]string, current, ok bool, err error) {
	ask := func(queries []ghcheck.Query) ([]ghcheck.Result, error) {
		res, err := daemon(ctx, fingerprint, queries)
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
func checkFreshness(ctx context.Context, d ghDeps, fingerprint string, checks []ghcache.Check,
	saved ghcache.Entry, hit bool) (etags map[string]string, current, ok bool) {
	if fingerprint != "" {
		etags, current, ok, err := revalidateViaDaemon(ctx, d.daemon, fingerprint, checks, saved, hit)
		if err == nil {
			return etags, current, ok
		}
		if os.Getenv("HIVEMIND_DEBUG") != "" {
			_, _ = fmt.Fprintf(d.stderr, "hivemind: checking through gh: %v\n", err)
		}
	}
	return revalidate(ctx, d.capture, checks, saved, hit)
}
