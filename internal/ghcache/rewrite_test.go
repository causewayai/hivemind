package ghcache

import "testing"

func TestRewrite(t *testing.T) {
	yes := []string{
		`gh run view 42 --log -R o/r`,
		`gh run view --log-failed 42`,
		`gh issue view 44 -R o/r --comments`,
		`gh issue view 44 --json=title,body`,
		`gh api "repos/o/r/issues?state=open&labels=ready&per_page=100"`,
		`gh api repos/o/r/issues --jq '.[] | [.number, .title] | @tsv'`,
		`gh api repos/o/r/issues -q '.[] | select(.body != null) | "\(.number) $x #{}~*"'`,
		"gh api repos/o/r/issues --jq '.[]\n| .number'",
		`gh api repos/o/r/issues --jq ''`,
		"gh\tissue view 1",
		// An = after other text in the word is not zsh's "=name".
		`gh api repos/o/r --jq a''=ls`,
		// The shell removes an unquoted backslash-newline.
		"gh issue view 1 \\\n--comments",
		"gh api repos/o/r/issues \\\n  --jq '.[] | select(.state == \"open\")\n| .number'",
		"gh api \"repos/o/r/issues?labels=ready\" \\\n\t\\\n\t-q '.[].title'",
		"gh api repos/o/\\\nr/issues",
	}
	for _, in := range yes {
		if got, ok := Rewrite(in); !ok || got != "hivemind "+in {
			t.Errorf("Rewrite(%q) = %q, %v", in, got, ok)
		}
	}
	// Surrounding blank space is the only thing dropped.
	if got, ok := Rewrite(" \n gh issue view 1 \t\n"); !ok || got != "hivemind gh issue view 1" {
		t.Errorf("Rewrite with surrounding space = %q, %v", got, ok)
	}

	no := []string{
		``,
		`gh`,
		`gh issue list`,
		`echo gh issue view 1`,
		`hivemind gh issue view 1`,
		`GH_HOST=x gh issue view 1`,
		`'gh' issue view 1`,
		`g"h" issue view 1`,
		// Operators, redirections, substitutions.
		`gh issue view 1 && touch x`,
		`gh issue view 1; touch x`,
		`gh issue view 1 & touch x`,
		`gh issue view 1 | head`,
		`gh issue view 1 > f`,
		`gh issue view 1 2>&1`,
		`gh issue view 1 < f`,
		`gh issue view $N`,
		`gh api "repos/o/r/$(whoami)"`,
		"gh api \"repos/o/r/`whoami`\"",
		"gh api repos/o/r/`whoami`",
		`gh api repos/o/r <(x)`,
		"gh api repos/o/r\ntouch x",
		// Words the shell would change, so Classify would not see gh's argv.
		`gh api repos/o/r/*`,
		`gh api repos/o/r/issues?state=open`,
		`gh api repos/o/r/[ab]`,
		`gh api repos/o/r {-XDELETE,-q.}`,
		`gh issue view {1,--web}`,
		`gh issue view 1 -R o/{r,s}`,
		`gh api ~/x`,
		`gh api =ls`,
		`gh api repos/o/r --jq =ls`,
		`gh api repos/o/r^x`,
		`gh issue view 1 !!`,
		`gh api "repos/o/r/!!"`,
		`gh api $'repos/o/r'`,
		`gh api $"repos/o/r"`,
		`gh api repos/o/r\ x`,
		`gh api "repos/o/r\"; touch x; \""`,
		// Backslash-newline joins the words, or is not one.
		"gh issue view 1\\\n--comments",
		"gh issue view 1 \\\r\n--comments",
		"gh issue view 1 \\\n",
		"gh api \\\n=ls",
		"gh api repos/o/r --jq \"a\\\nb\"",
		"gh api repos/o/r --jq 'a'\\\n'b'",
		"gh api -X\\\nDELETE repos/o/r",
		// An empty quote pair does not stop zsh's "=name".
		`gh api ''=ls`,
		`gh api repos/o/r --jq ""=ls`,
		// With zsh's MAGIC_EQUAL_SUBST, "=name" also expands after = or :.
		`gh api repos/o/r --jq==ls`,
		`gh api repos/o/r --jq=a:=ls`,
		// With zsh's RC_QUOTES, '' inside single quotes is a literal quote.
		`gh api repos/o/r --jq 'a''b'`,
		// Comments.
		`gh issue view 1 # note`,
		`gh issue view 1 #`,
		// Not blank space to the shell.
		"gh issue view 1\r",
		"gh issue view 1 ",
		"gh\vissue view 1",
		"gh issue view 1\x00",
		"gh api repos/o/r --jq '\x00'",
		// Unterminated quotes.
		`gh api 'unterminated`,
		`gh api "unterminated`,
		// Writes.
		`gh api repos/o/r/issues -f title=x`,
		`gh api -X DELETE repos/o/r`,
		`gh api repos/o/r '-XDELETE'`,
	}
	for _, in := range no {
		if got, ok := Rewrite(in); ok {
			t.Errorf("Rewrite(%q) = %q, want no rewrite", in, got)
		}
	}
}
