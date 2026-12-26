package main

import (
	"bytes"
	"flag"
	"slices"
	"strings"
	"testing"

	"github.com/causewayai/hivemind/internal/memapi"
)

func TestParseArgs_FlagsAnywhere(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	scope := fs.String("scope", "", "")
	rest, err := parseArgs(fs, []string{"release", "--scope", "user", "build"})
	if err != nil || *scope != "user" || !slices.Equal(rest, []string{"release", "build"}) {
		t.Fatalf("rest = %q, scope = %q, err = %v", rest, *scope, err)
	}
}

func TestOutput_StripsTerminalControls(t *testing.T) {
	e := memapi.Entry{ID: "abcdefgh-1", Content: "a\x1b[2Jb\nc\u202ed", Source: "s"}
	var table, full bytes.Buffer
	if err := writeTable(&table, []memapi.Entry{e}); err != nil {
		t.Fatal(err)
	}
	if err := writeEntryText(&full, e); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{table.String(), full.String()} {
		if strings.ContainsAny(out, "\x1b\u202e") {
			t.Errorf("control characters in %q", out)
		}
	}
	if !strings.Contains(table.String(), "abcdefgh ") || !strings.Contains(table.String(), "a[2Jb cd") {
		t.Errorf("table = %q", table.String())
	}
}

func TestOutput_StripsInvisibleText(t *testing.T) {
	e := memapi.Entry{ID: "abcdefgh-1", Content: "ok\U000E0041\u200b", Source: "s", Tags: []string{"t\U000E0042"}}
	var table, full, asJSON bytes.Buffer
	if err := writeTable(&table, []memapi.Entry{e}); err != nil {
		t.Fatal(err)
	}
	if err := writeEntryText(&full, e); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(&asJSON, cleanEntry(e)); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{table.String(), full.String(), asJSON.String()} {
		if strings.ContainsAny(out, "\U000E0041\U000E0042\u200b") {
			t.Errorf("hidden characters in %q", out)
		}
	}
}
