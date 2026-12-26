package textsafe

import "testing"

func TestClean(t *testing.T) {
	hidden := "\x1b\x00\r\u202e\u200b\u200d\u2060\ufeff\ufe0f\u3164\U000E0001\U000E0041\U000E007F\U000E0100"
	if got := Clean("a" + hidden + "b\n\tc é 漢 🚀"); got != "ab\n\tc é 漢 🚀" {
		t.Errorf("Clean = %q", got)
	}
}
