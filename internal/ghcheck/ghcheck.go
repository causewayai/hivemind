// Package ghcheck asks GitHub, on behalf of `hivemind gh`, whether saved
// answers are still current. hivemindd serves it so that the checks share
// kept-alive connections. It is stdlib only.
//
// The daemon holds the token in memory, sends it only to https://api.github.com,
// and never puts it in a reply, an error or a log. GitHub's response bodies are discarded.
package ghcheck

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// Endpoint is where hivemindd serves the handler.
const Endpoint = "/gh/check"

// The CLI and the daemon each read the token from gh. Neither sends it, or
// anything it can be recovered from: each signs what it says with a key derived
// from the token, which shows the other that it holds the same one.

// Request asks whether each check still matches its ETag.
type Request struct {
	Nonce  string  `json:"nonce"` // used once, and names the reply
	Time   int64   `json:"time"`  // Unix milliseconds
	Checks []Query `json:"checks"`
	MAC    string  `json:"mac"`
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
	MAC     string   `json:"mac"`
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

// SigningKey derives the signing key from a token. The key is never sent.
func SigningKey(token string) []byte {
	return hmacSHA256([]byte(token), []byte("hivemind gh check v1"))
}

func hmacSHA256(key, message []byte) []byte {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write(message)
	return m.Sum(nil)
}

// seal is the MAC of parts. JSON keeps them apart.
func seal(key []byte, parts ...any) string {
	b, err := json.Marshal(parts)
	if err != nil {
		return "" // strings, numbers and structs of them always marshal
	}
	return hex.EncodeToString(hmacSHA256(key, b))
}

// sealed reports whether mac is the MAC of parts. An empty one never is, so a
// failure to marshal does not match.
func sealed(key []byte, mac string, parts ...any) bool {
	return mac != "" && hmac.Equal([]byte(mac), []byte(seal(key, parts...)))
}

// NewRequest is a signed request with a fresh nonce.
func NewRequest(key []byte, checks []Query) (Request, error) {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return Request{}, err
	}
	r := Request{Nonce: hex.EncodeToString(nonce), Time: time.Now().UnixMilli(), Checks: checks}
	r.Sign(key)
	return r, nil
}

func (r Request) signedParts() []any {
	return []any{"request", "POST", Endpoint, r.Nonce, r.Time, r.Checks}
}

// Sign sets the MAC of the request.
func (r *Request) Sign(key []byte) { r.MAC = seal(key, r.signedParts()...) }

// SignedBy reports whether the request was signed with key and is unaltered.
func (r Request) SignedBy(key []byte) bool { return sealed(key, r.MAC, r.signedParts()...) }

// Sign sets the MAC of the reply to the request with nonce.
func (r *Response) Sign(key []byte, nonce string) { r.MAC = seal(key, "response", nonce, r.Results) }

// SignedBy reports whether the reply was signed with key for the request with
// nonce and is unaltered.
func (r Response) SignedBy(key []byte, nonce string) bool {
	return sealed(key, r.MAC, "response", nonce, r.Results)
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
