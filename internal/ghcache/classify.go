// Package ghcache is the pure (stdlib-only) half of `hivemind gh`: which gh
// commands may be cached, how to check they are current, and where the saved
// answers live.
package ghcache

import (
	"regexp"
	"strings"
)

// Kind is the family of a cacheable command.
type Kind int

// The cacheable command families.
const (
	IssueView Kind = iota + 1
	API
	RunLog
)

// Command is a gh invocation that may be served from cache.
type Command struct {
	Kind     Kind
	Arg      string // issue number, run id, or API path
	Repo     string // from -R/--repo; "" if not given
	Comments bool
	// Plain is an issue view with neither --comments nor --json. Its piped
	// output also lists sub-issues and dependencies.
	Plain bool
}

// Check is one REST path whose ETag shows whether a saved answer is current.
type Check struct {
	Path string
	// SinglePage means the answer spans every page, so a response with a next
	// page cannot be validated by this one request.
	SinglePage bool
}

// NeedsRepo reports whether the checks depend on the repository.
func (c Command) NeedsRepo() bool { return c.Kind != API }

// Checks returns the REST paths to revalidate for repo ("owner/name").
func (c Command) Checks(repo string) []Check {
	switch c.Kind {
	case API:
		return []Check{{Path: c.Arg}}
	case RunLog:
		return []Check{{Path: "repos/" + repo + "/actions/runs/" + c.Arg}}
	default:
		base := "repos/" + repo + "/issues/" + c.Arg
		out := []Check{{Path: base}}
		if c.Comments {
			out = append(out, Check{Path: base + "/comments?per_page=100", SinglePage: true})
		}
		// The parent needs no check of its own: the issue carries its URL.
		if c.Plain {
			for _, list := range []string{"/dependencies/blocked_by", "/dependencies/blocking", "/sub_issues"} {
				out = append(out, Check{Path: base + list + "?per_page=100", SinglePage: true})
			}
		}
		return out
	}
}

var (
	numberRE = regexp.MustCompile(`^[0-9]+$`)
	repoRE   = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9._-]+$`)
	// placeholderRE matches the parts of an API path that gh fills in from the
	// current directory, in both the {owner} and :owner forms.
	placeholderRE = regexp.MustCompile(`\{|:(owner|repo|branch)\b`)
	// volatileRE matches the jq and template functions whose output depends on
	// the clock or the environment, so a saved copy of it goes stale.
	volatileRE = regexp.MustCompile(`\$ENV\b|\b(now|env|localtime|strflocaltime|timeago)\b`)
)

// ValidRepo reports whether s is a plain "owner/name".
func ValidRepo(s string) bool { return repoRE.MatchString(s) }

// restFields are the `issue view --json` fields that change only when the REST
// issue or its comments change.
var restFields = map[string]bool{
	"assignees": true, "author": true, "body": true, "closedAt": true,
	"comments": true, "createdAt": true, "id": true, "labels": true,
	"milestone": true, "number": true, "reactionGroups": true, "state": true,
	"stateReason": true, "title": true, "updatedAt": true, "url": true,
}

// Classify reports whether args (everything after "gh") may be cached. It
// accepts only flags it knows; anything else is not cacheable.
func Classify(args []string) (Command, bool) {
	switch {
	case len(args) >= 2 && args[0] == "issue" && args[1] == "view":
		return classifyIssue(args[2:])
	case len(args) >= 2 && args[0] == "run" && args[1] == "view":
		return classifyRun(args[2:])
	case len(args) >= 1 && args[0] == "api":
		return classifyAPI(args[1:])
	}
	return Command{}, false
}

type flagSpec map[string]bool // flag name -> takes a value

// longName maps each short flag in a flagSpec to its long spelling.
var longName = map[string]string{
	"-R": "--repo", "-X": "--method", "-c": "--comments", "-q": "--jq", "-t": "--template",
}

// parseFlags splits args into known flags and positionals. Flags are keyed by
// long name so that, as in gh, the last of -X/--method (and so on) wins. --json
// is the exception: gh appends repeats, so they are joined.
func parseFlags(args []string, spec flagSpec) (map[string]string, []string, bool) {
	flags := map[string]string{}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		name, value, hasValue := a, "", false
		if strings.HasPrefix(a, "--") {
			name, value, hasValue = strings.Cut(a, "=")
		}
		takesValue, known := spec[name]
		if !known || (!takesValue && hasValue) {
			return nil, nil, false
		}
		if takesValue && !hasValue {
			if i+1 >= len(args) {
				return nil, nil, false
			}
			i++
			value = args[i]
		}
		if long, ok := longName[name]; ok {
			name = long
		}
		if prev, repeated := flags[name]; repeated && name == "--json" {
			value = prev + "," + value
		}
		flags[name] = value
	}
	return flags, pos, true
}

// stableOutput reports whether the --jq and --template expressions, if any,
// give the same output whenever the data is the same.
func stableOutput(flags map[string]string) bool {
	return !volatileRE.MatchString(flags["--jq"]) && !volatileRE.MatchString(flags["--template"])
}

func repoFlag(flags map[string]string) (string, bool) {
	r, ok := flags["--repo"]
	if ok && !ValidRepo(r) {
		return "", false
	}
	return r, true
}

func classifyIssue(args []string) (Command, bool) {
	flags, pos, ok := parseFlags(args, flagSpec{
		"-R": true, "--repo": true, "-c": false, "--comments": false,
		"--json": true, "-q": true, "--jq": true, "-t": true, "--template": true,
	})
	if !ok || len(pos) != 1 || !numberRE.MatchString(pos[0]) || !stableOutput(flags) {
		return Command{}, false
	}
	repo, ok := repoFlag(flags)
	if !ok {
		return Command{}, false
	}
	_, comments := flags["--comments"]
	fields, hasJSON := flags["--json"]
	if hasJSON {
		for _, f := range strings.Split(fields, ",") {
			if !restFields[f] {
				return Command{}, false
			}
			comments = comments || f == "comments"
		}
	}
	return Command{Kind: IssueView, Arg: pos[0], Repo: repo, Comments: comments, Plain: !comments && !hasJSON}, true
}

func classifyRun(args []string) (Command, bool) {
	flags, pos, ok := parseFlags(args, flagSpec{
		"-R": true, "--repo": true, "--log": false, "--log-failed": false,
	})
	if !ok || len(pos) != 1 || !numberRE.MatchString(pos[0]) {
		return Command{}, false
	}
	_, all := flags["--log"]
	_, failed := flags["--log-failed"]
	repo, ok := repoFlag(flags)
	if !ok || all == failed {
		return Command{}, false
	}
	return Command{Kind: RunLog, Arg: pos[0], Repo: repo}, true
}

func classifyAPI(args []string) (Command, bool) {
	flags, pos, ok := parseFlags(args, flagSpec{
		"-X": true, "--method": true, "-q": true, "--jq": true, "-t": true, "--template": true,
	})
	if !ok || len(pos) != 1 || !stableOutput(flags) {
		return Command{}, false
	}
	if m, has := flags["--method"]; has && !strings.EqualFold(m, "GET") {
		return Command{}, false
	}
	path := strings.TrimPrefix(pos[0], "/")
	route, _, _ := strings.Cut(path, "?")
	route = strings.Trim(route, "/")
	// A path starting with "-" would be read as a flag by the revalidating call.
	if route == "" || strings.HasPrefix(strings.TrimLeft(path, "/"), "-") {
		return Command{}, false
	}
	if strings.EqualFold(route, "graphql") || placeholderRE.MatchString(path) || strings.Contains(path, "://") {
		return Command{}, false
	}
	return Command{Kind: API, Arg: path}, true
}
