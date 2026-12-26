// Package memapi is the interface between `hivemind memory` and the daemon:
// the person's view of memory, across every session. It is deliberately not
// part of MCP, so no harness is offered it as a tool.
package memapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// Path is where the daemon serves the API.
	Path = "/admin/memory"
	// Header marks requests and replies. A web page cannot send it cross-origin
	// without a preflight, and a reply without it is not from this API.
	Header = "X-Hivemind-Admin"
)

// Entry is a stored memory.
type Entry struct {
	ID         string    `json:"id"`
	Content    string    `json:"content"`
	Scope      string    `json:"scope"`
	Project    string    `json:"project"`
	SessionID  string    `json:"session_id"`
	Source     string    `json:"source"`
	SourceType string    `json:"source_type"`
	ExternalID string    `json:"external_id"`
	Tags       []string  `json:"tags"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Filter narrows a listing; zero values do not filter. Text makes it a keyword
// search.
type Filter struct {
	Text    string
	Scope   string
	Project string // that project's entries plus those for all projects
	Source  string
	Tags    []string
	Limit   int
}

// Values encodes f as a query string.
func (f Filter) Values() url.Values {
	v := url.Values{}
	for k, s := range map[string]string{"q": f.Text, "scope": f.Scope, "project": f.Project, "source": f.Source} {
		if s != "" {
			v.Set(k, s)
		}
	}
	for _, t := range f.Tags {
		v.Add("tag", t)
	}
	if f.Limit > 0 {
		v.Set("limit", strconv.Itoa(f.Limit))
	}
	return v
}

// ErrOldDaemon means the daemon answering predates this API.
var ErrOldDaemon = errors.New("the running hivemindd does not support memory commands; restart it (hivemind daemon stop, or your service manager)")

// Client calls a daemon at Base, such as "http://127.0.0.1:8420".
type Client struct{ Base string }

// List returns the entries matching f.
func (c Client) List(ctx context.Context, f Filter) ([]Entry, error) {
	var out []Entry
	err := c.do(ctx, http.MethodGet, "?"+f.Values().Encode(), nil, &out)
	return out, err
}

// Get returns the entry whose id is, or uniquely starts with, id.
func (c Client) Get(ctx context.Context, id string) (Entry, error) {
	var out Entry
	err := c.do(ctx, http.MethodGet, "/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c Client) do(ctx context.Context, method, suffix string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+Path+suffix, body)
	if err != nil {
		return err
	}
	req.Header.Set(Header, "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.Header.Get(Header) == "" {
		return ErrOldDaemon
	}
	if res.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("%s", strings.TrimSpace(string(msg)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
