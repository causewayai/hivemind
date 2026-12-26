package ghcache

import "strings"

// Rewrite returns cmd prefixed with "hivemind " when it is exactly one
// cacheable gh command. It under-matches on purpose: a missed rewrite costs a
// live fetch, a wrong one breaks or launders a command.
func Rewrite(cmd string) (string, bool) {
	// Trim only what the shell ignores. A trailing \r or non-breaking space is
	// part of the last word.
	trimmed := strings.Trim(cmd, " \t\n")
	// A literal "gh": quoting it is how a caller avoids an alias.
	if !strings.HasPrefix(trimmed, "gh ") && !strings.HasPrefix(trimmed, "gh\t") {
		return "", false
	}
	words, ok := splitSimple(trimmed)
	if !ok {
		return "", false
	}
	if _, ok := Classify(words[1:]); !ok {
		return "", false
	}
	return "hivemind " + trimmed, true
}

// splitSimple splits a single shell command into words. It refuses anything
// that bash or zsh might do more with than remove quotes and line continuations,
// so that the words are the ones the command receives.
func splitSimple(s string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	var quote, prev rune
	inWord, closed, continued := false, false, false
	for i, r := range s {
		// The shell removes an unquoted backslash-newline before anything else,
		// so it leaves the state as it was.
		if continued {
			continued = false
			continue
		}
		if r == '\\' && quote == 0 && strings.HasPrefix(s[i+1:], "\n") {
			continued = true
			continue
		}
		// closed says the previous rune ended a single-quoted string.
		afterQuote := closed
		closed = false
		switch {
		case r == 0:
			return nil, false
		case quote == '\'' && r != '\'':
			cur.WriteRune(r)
		case quote == '"' && r != '"':
			// "!" is history expansion in an interactive shell.
			if strings.ContainsRune("$`\\!", r) {
				return nil, false
			}
			cur.WriteRune(r)
		case quote != 0: // closing quote
			closed = quote == '\''
			quote = 0
		case r == '\'' || r == '"':
			// With zsh's RC_QUOTES, '' here would be a literal quote.
			if r == '\'' && afterQuote && prev == '\'' {
				return nil, false
			}
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		// zsh replaces a leading "=name" with the path of that command.
		case plain(r) && (r != '=' || safeEquals(cur.String())):
			cur.WriteRune(r)
			inWord = true
		default:
			return nil, false
		}
		prev = r
	}
	if quote != 0 {
		return nil, false
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, true
}

// safeEquals reports whether an unquoted "=" may follow word. At the start of a
// word, even after an empty quote pair, zsh replaces "=name" with the path of
// that command. With MAGIC_EQUAL_SUBST it also does so after "=" or ":".
func safeEquals(word string) bool {
	return word != "" && !strings.HasSuffix(word, "=") && !strings.HasSuffix(word, ":")
}

// plain reports whether an unquoted r is ordinary text to the shell. It is a
// list of what is allowed, so that globs, braces, tildes, comments, operators,
// expansions and other escapes are refused without naming each one.
func plain(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("-_./:=,@%+", r)
}
