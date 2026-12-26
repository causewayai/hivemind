// Package textsafe cleans stored text before a person or an agent reads it.
package textsafe

import (
	"strings"
	"unicode"
)

// Clean drops characters that show as nothing but are still read: controls
// other than newline and tab, format characters (bidirectional overrides,
// zero-width and tag characters), variation selectors and the like. Stored text
// can come from anywhere, and what a person reviews must be what an agent gets.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r),
			unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point),
			r >= 0xE0000 && r <= 0xE0FFF: // the tag block, including unassigned points
			return -1
		}
		return r
	}, s)
}
