package main

import (
	"context"
	"fmt"
	"strings"
)

// ghResult is the captured outcome of one gh process.
type ghResult struct {
	stdout, stderr []byte
	code           int
}

// ghCapture runs gh and captures it. err is set only if gh could not run.
type ghCapture func(ctx context.Context, args ...string) (ghResult, error)

type checkResult struct {
	unchanged bool
	// etag and hasNext are set only on a 200. A 304 carries no Link header, so
	// hasNext == false then means unknown, not no next page.
	etag    string
	hasNext bool
}

// checkETag asks GitHub whether path still matches etag. Any answer other than
// a complete 200 with an ETag, or a complete 304 to the ETag sent, is an error.
func checkETag(ctx context.Context, run ghCapture, path, etag string) (checkResult, error) {
	args := []string{"api", "-i", path}
	if etag != "" {
		args = append(args, "-H", "If-None-Match: "+etag)
	}
	res, err := run(ctx, args...)
	if err != nil {
		return checkResult{}, err
	}
	// gh ends the status line with LF and each header with CRLF.
	head, _, complete := strings.Cut(strings.ReplaceAll(string(res.stdout), "\r\n", "\n"), "\n\n")
	if !complete {
		return checkResult{}, fmt.Errorf("gh api %s: no complete response headers (exit %d)", path, res.code)
	}
	lines := strings.Split(head, "\n")
	status := strings.Fields(lines[0])
	if len(status) < 2 || !strings.HasPrefix(status[0], "HTTP/") {
		return checkResult{}, fmt.Errorf("no HTTP status from gh api %s", path)
	}
	switch {
	// gh exits 1 on a 304. Other codes mean something else went wrong.
	case status[1] == "304" && etag != "" && (res.code == 0 || res.code == 1):
		return checkResult{unchanged: true}, nil
	case status[1] != "200" || res.code != 0:
		return checkResult{}, fmt.Errorf("gh api %s: HTTP %s (exit %d)", path, status[1], res.code)
	}
	var out checkResult
	for _, l := range lines[1:] {
		name, value, _ := strings.Cut(l, ":")
		switch strings.ToLower(name) {
		case "etag":
			out.etag = strings.TrimSpace(value)
		case "link":
			out.hasNext = strings.Contains(value, `rel="next"`)
		}
	}
	if out.etag == "" {
		return checkResult{}, fmt.Errorf("gh api %s: no ETag", path)
	}
	return out, nil
}
