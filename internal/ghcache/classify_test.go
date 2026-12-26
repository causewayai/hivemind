package ghcache

import (
	"reflect"
	"strings"
	"testing"
)

// plainChecks are those of `issue view 44` with neither --json nor --comments.
var plainChecks = []Check{
	{Path: "repos/o/r/issues/44"},
	{Path: "repos/o/r/issues/44/dependencies/blocked_by?per_page=100", SinglePage: true},
	{Path: "repos/o/r/issues/44/dependencies/blocking?per_page=100", SinglePage: true},
	{Path: "repos/o/r/issues/44/sub_issues?per_page=100", SinglePage: true},
}

func TestClassify(t *testing.T) {
	cases := []struct {
		args string
		ok   bool
		want []Check // checks for repo o/r
	}{
		// Plain piped view also prints sub-issues and dependencies.
		{"issue view 44", true, plainChecks},
		{"issue view 44 -R o/r", true, plainChecks},
		{"issue view -R o/r 44 --comments", true, []Check{
			{Path: "repos/o/r/issues/44"},
			{Path: "repos/o/r/issues/44/comments?per_page=100", SinglePage: true},
		}},
		{"issue view 44 --json title,comments -q .title", true, []Check{
			{Path: "repos/o/r/issues/44"},
			{Path: "repos/o/r/issues/44/comments?per_page=100", SinglePage: true},
		}},
		{"issue view 44 --json=title,body", true, []Check{{Path: "repos/o/r/issues/44"}}},
		{"issue view 44 --json projectItems", false, nil},
		{"issue view 44 --web", false, nil},
		{"issue view https://github.com/o/r/issues/44", false, nil},
		{"issue view 44 -R ghe.example.com/o/r", false, nil},
		{"issue list", false, nil},
		{"issue edit 44 --add-assignee @me", false, nil},
		{"api repos/o/r/issues?state=open", true, []Check{{Path: "repos/o/r/issues?state=open"}}},
		{"api /repos/o/r/issues --jq .[].number", true, []Check{{Path: "repos/o/r/issues"}}},
		{"api -X GET repos/o/r", true, []Check{{Path: "repos/o/r"}}},
		{"api -X POST repos/o/r/issues", false, nil},
		{"api repos/o/r/issues -f title=x", false, nil},
		{"api repos/o/r/issues -ftitle=x", false, nil},
		{"api repos/o/r/issues --paginate", false, nil},
		{"api repos/o/r/issues -i", false, nil},
		{"api repos/{owner}/{repo}/issues", false, nil},
		{"api graphql", false, nil},
		{"run view 7 --log", true, []Check{{Path: "repos/o/r/actions/runs/7"}}},
		{"run view --log-failed 7", true, []Check{{Path: "repos/o/r/actions/runs/7"}}},
		{"run view 7", false, nil},
		{"run view 7 --log --job 3", false, nil},
		{"run view abc --log", false, nil},

		// Short and long spellings are one flag: the last value wins, as in gh.
		{"api -X GET --method POST repos/o/r/issues", false, nil},
		{"api --method=GET -X DELETE repos/o/r", false, nil},
		{"api -X POST --method get repos/o/r", true, []Check{{Path: "repos/o/r"}}},
		// gh appends repeated --json flags, so every one counts.
		{"issue view 44 --json comments --json title", true, []Check{
			{Path: "repos/o/r/issues/44"},
			{Path: "repos/o/r/issues/44/comments?per_page=100", SinglePage: true},
		}},
		{"issue view 44 --json projectItems --json title", false, nil},
		// gh also expands the colon form of its placeholders.
		{"api repos/:owner/:repo/issues", false, nil},
		{"api repos/o/r/branches/:branch", false, nil},
		// Expressions whose output depends on the clock or environment.
		{"api repos/o/r --jq now", false, nil},
		{"api repos/o/r -q env.HOME", false, nil},
		{"api repos/o/r --jq=$ENV.HOME", false, nil},
		{"api repos/o/r --jq .t|localtime", false, nil},
		{"api repos/o/r -q .t|strflocaltime(\"%H\")", false, nil},
		{"api repos/o/r -t {{timeago(.pushed_at)}}", false, nil},
		{"api repos/o/r --template={{timeago(.pushed_at)}}", false, nil},
		{"issue view 44 --json createdAt -q now", false, nil},
		{"issue view 44 --json createdAt --jq env.X", false, nil},
		{"issue view 44 --json createdAt -t {{timeago(.createdAt)}}", false, nil},
		// Only whole words count.
		{"api repos/o/r --jq .environment,.known,.nowhere", true, []Check{{Path: "repos/o/r"}}},
		{"api repos/o/r -t {{.environment}}", true, []Check{{Path: "repos/o/r"}}},
		{"issue view 44 --json title -q .known", true, []Check{{Path: "repos/o/r/issues/44"}}},
		// Paths that are empty or would be read as a flag.
		{"api /", false, nil},
		{"api //", false, nil},
		{"api /-XPOST", false, nil},
		{"api //-XPOST", false, nil},
		// graphql, however it is spelled.
		{"api /graphql", false, nil},
		{"api //graphql", false, nil},
		{"api graphql/", false, nil},
		{"api /graphql/?query=x", false, nil},
		{"api graphql?query=x", false, nil},
		{"issue view 44 -c", true, []Check{
			{Path: "repos/o/r/issues/44"},
			{Path: "repos/o/r/issues/44/comments?per_page=100", SinglePage: true},
		}},
	}
	for _, c := range cases {
		cmd, ok := Classify(strings.Fields(c.args))
		if ok != c.ok {
			t.Errorf("Classify(%q) ok = %v, want %v", c.args, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		if got := cmd.Checks("o/r"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Classify(%q).Checks = %+v, want %+v", c.args, got, c.want)
		}
	}
}

func TestClassifyEmptyAPIPath(t *testing.T) {
	for _, path := range []string{"", "/"} {
		if _, ok := Classify([]string{"api", path}); ok {
			t.Errorf("Classify(api %q) ok = true, want false", path)
		}
	}
}

func TestClassifyRepo(t *testing.T) {
	cases := []struct {
		args, want string
	}{
		{"issue view 44", ""},
		{"issue view 44 -R a/b", "a/b"},
		{"issue view 44 -R a/b --repo c/d", "c/d"},
		{"run view 7 --log --repo=a/b -R c/d", "c/d"},
	}
	for _, c := range cases {
		cmd, ok := Classify(strings.Fields(c.args))
		if !ok || cmd.Repo != c.want {
			t.Errorf("Classify(%q) = %q, %v; want repo %q", c.args, cmd.Repo, ok, c.want)
		}
	}
}
