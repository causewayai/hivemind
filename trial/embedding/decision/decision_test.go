// Package decision checks that the written decision of issue #19 says what the
// team answered about downloading the model.
package decision

import (
	"os"
	"strings"
	"testing"
)

// read returns a document with its line wrapping removed, so that a phrase
// matches wherever its lines break.
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

func TestDecisionDownloadsTheModelOnlyAfterTheUserConfirms(t *testing.T) {
	doc := read(t, "../../../docs/plans/2027-01-01-embedding-model-decision.md")

	for _, want := range []string{
		"told which model is being fetched and has confirmed",
		"The daemon never downloads it on its own",
		"Keyword search answers until the model is there",
		"not bundled in the release archives",
		// Kept: the measurements are not of recorded misses.
		"**These are not the recorded misses.**",
		"written for this trial",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the decision does not say %q", want)
		}
	}

	design := read(t, "../../../docs/DESIGN.md")
	if want := "only after the user has confirmed"; !strings.Contains(design, want) {
		t.Errorf("DESIGN.md does not say %q", want)
	}

	for _, banned := range []string{
		"by the daemon on first use",
		"without being asked",
		"Bundling instead",
	} {
		if strings.Contains(doc, banned) {
			t.Errorf("the decision still says %q", banned)
		}
	}
}
