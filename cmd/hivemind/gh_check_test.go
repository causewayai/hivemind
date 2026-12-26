package main

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestCheckETag(t *testing.T) {
	// As gh api -i prints them: the status line ends in LF, headers in CRLF.
	const (
		ok          = "HTTP/2.0 200 OK\n"
		notModified = "HTTP/2.0 304 Not Modified\n"
		end         = "\r\n"
	)
	cases := []struct {
		name, out string
		code      int
		etag      string // sent with the request
		want      checkResult
		wantErr   bool
	}{
		{name: "fresh", out: ok + "Etag: W/\"a\"\r\n" + end + "{}", want: checkResult{etag: `W/"a"`}},
		{name: "changed", out: ok + "Etag: \"c\"\r\n" + end + "{}", etag: `"a"`, want: checkResult{etag: `"c"`}},
		{name: "unchanged", out: notModified + "Etag: \"a\"\r\n" + end, code: 1, etag: `W/"a"`, want: checkResult{unchanged: true}},
		{name: "paged", out: ok + "ETag: \"b\"\r\nLink: <u>; rel=\"next\"\r\n" + end + "[]", want: checkResult{etag: `"b"`, hasNext: true}},
		{name: "last page", out: ok + "Etag: \"b\"\r\nLink: <u>; rel=\"prev\"\r\n" + end + "[]", want: checkResult{etag: `"b"`}},
		{name: "unsolicited 304", out: notModified + end, code: 1, wantErr: true},
		{name: "not found", out: "HTTP/2.0 404 Not Found\n" + end, code: 1, etag: `"a"`, wantErr: true},
		{name: "offline", code: 1, etag: `"a"`, wantErr: true},
		{name: "not a response", out: "304\n\n", code: 1, etag: `"a"`, wantErr: true},
		{name: "no etag", out: ok + end + "{}", wantErr: true},
		{name: "etag only in body", out: ok + end + "Etag: \"a\"", wantErr: true},
		{name: "200 cut off in headers", out: ok + "Etag: \"b\"\r\n", wantErr: true},
		{name: "304 cut off in headers", out: notModified, code: 1, etag: `"a"`, wantErr: true},
		{name: "200 but gh failed", out: ok + "Etag: \"b\"\r\n" + end, code: 1, wantErr: true},
		{name: "304 but gh was killed", out: notModified + end, code: -1, etag: `"a"`, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var sent []string
			run := func(_ context.Context, args ...string) (ghResult, error) {
				sent = args
				return ghResult{stdout: []byte(c.out), code: c.code}, nil
			}
			got, err := checkETag(context.Background(), run, "p", c.etag)
			if (err != nil) != c.wantErr || got != c.want {
				t.Errorf("got %+v err=%v, want %+v wantErr=%v", got, err, c.want, c.wantErr)
			}
			want := []string{"api", "-i", "p"}
			if c.etag != "" {
				want = append(want, "-H", "If-None-Match: "+c.etag)
			}
			if !slices.Equal(sent, want) {
				t.Errorf("ran gh %q, want %q", sent, want)
			}
		})
	}
}

func TestCheckETag_GHCannotRun(t *testing.T) {
	cause := errors.New("no gh")
	run := func(context.Context, ...string) (ghResult, error) { return ghResult{}, cause }
	got, err := checkETag(context.Background(), run, "p", `"a"`)
	if !errors.Is(err, cause) || got != (checkResult{}) {
		t.Errorf("got %+v err=%v", got, err)
	}
}
