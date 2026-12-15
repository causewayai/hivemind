// Package ghcheck asks GitHub, on behalf of `hivemind gh`, whether saved
// answers are still current. hivemindd serves it so that the checks share
// kept-alive connections. It is stdlib only.
//
// The token is held in memory, sent only to https://api.github.com, and never
// put in a reply, an error or a log. GitHub's response bodies are discarded.
package ghcheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// Endpoint is where hivemindd serves the handler.
const Endpoint = "/gh/check"

// Request asks whether each check still matches its ETag.
type Request struct {
	// Fingerprint is that of the caller's token. The daemon answers only if its
	// own token has the same one.
	Fingerprint string  `json:"fingerprint"`
	Checks      []Query `json:"checks"`
}

// Query is one REST path, relative to https://api.github.com/, and the ETag of
// the saved answer, if any.
type Query struct {
	Path string `json:"path"`
	ETag string `json:"etag,omitempty"`
}

// Response has one Result per Query, in order.
type Response struct {
	Results []Result `json:"results"`
}

// Result is GitHub's answer to a Query.
type Result struct {
	Path string `json:"path"`
	// Unchanged means GitHub answered 304 to the ETag sent.
	Unchanged bool `json:"unchanged,omitempty"`
	// ETag and HasNext are set only on a 200.
	ETag    string `json:"etag,omitempty"`
	HasNext bool   `json:"hasNext,omitempty"`
}

// Fingerprint identifies a token without revealing it.
func Fingerprint(token string) string {
	s := sha256.Sum256([]byte(token))
	return hex.EncodeToString(s[:])
}

const tokenTimeout = 10 * time.Second

// GHToken returns the token gh uses for github.com. Its errors never carry
// anything gh printed.
func GHToken(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	token := strings.TrimSpace(string(out))
	if err != nil || token == "" {
		return "", errors.New("gh auth token failed")
	}
	return token, nil
}
