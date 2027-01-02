package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// upgrade runs setup claude over a settings.json holding before. It returns what
// the file then holds and the contents of the backups made of it.
func upgrade(t *testing.T, before string) (settings string, after map[string]any, backups []string) {
	t.Helper()
	fakeClaude(t)
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("HIVEMIND_DATA_DIR", filepath.Join(dir, "hivemind.db"))
	settings = filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runSetup([]string{"claude"}); code != 0 {
		t.Fatalf("setup exit = %d", code)
	}
	paths, err := filepath.Glob(settings + ".hivemind-*.bak")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		backups = append(backups, string(b))
	}
	return settings, readJSON(t, settings), backups
}

func wantJSON(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		b, _ := json.Marshal(got)
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

const sessionStart = `"SessionStart":[{"hooks":[{"type":"command","command":"hivemind hook session-start"}]}]`

func TestSetup_RemovesTheOldPreToolUseHook(t *testing.T) {
	const old = `{"type":"command","command":"hivemind hook claude"}`
	const other = `{"type":"command","command":"other"}`
	for name, c := range map[string]struct{ before, after string }{
		"others kept": {
			`{"model":"sonnet","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[` + other + `,` + old + `]},{"matcher":"Read","hooks":[` + other + `]}],"Stop":[{"hooks":[` + other + `]}],` + sessionStart + `}}`,
			`{"model":"sonnet","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[` + other + `]},{"matcher":"Read","hooks":[` + other + `]}],"Stop":[{"hooks":[` + other + `]}],` + sessionStart + `}}`,
		},
		"emptied group dropped": {
			`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[` + old + `]},{"matcher":"Read","hooks":[` + other + `]}],` + sessionStart + `}}`,
			`{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[` + other + `]}],` + sessionStart + `}}`,
		},
		"emptied event dropped": {
			`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[` + old + `]}],` + sessionStart + `}}`,
			`{"hooks":{` + sessionStart + `}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			settings, after, backups := upgrade(t, c.before)
			wantJSON(t, after, c.after)
			if len(backups) != 1 || backups[0] != c.before {
				t.Errorf("backups = %q", backups)
			}

			first, err := os.ReadFile(settings)
			if err != nil {
				t.Fatal(err)
			}
			if code := runSetup([]string{"claude"}); code != 0 {
				t.Fatalf("second setup exit = %d", code)
			}
			second, err := os.ReadFile(settings)
			if err != nil {
				t.Fatal(err)
			}
			again, err := filepath.Glob(settings + ".hivemind-*.bak")
			if err != nil {
				t.Fatal(err)
			}
			if string(second) != string(first) || len(again) != 1 {
				t.Errorf("second run changed something: backups=%q\n%s", again, second)
			}
		})
	}
}

// With no SessionStart hook yet, setup changes the file for both reasons; the
// original must still be among the backups.
func TestSetup_RemovesTheOldHookFromAFileHoldingOnlyIt(t *testing.T) {
	const before = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"hivemind hook claude"}]}]}}`
	_, after, backups := upgrade(t, before)
	wantJSON(t, after, `{"hooks":{`+sessionStart+`}}`)
	if !slices.Contains(backups, before) {
		t.Errorf("backups = %q", backups)
	}
}

// The hooks object goes too when the removal leaves it empty.
func TestRemoveHook_DropsEmptiedHooksObject(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{"model":"sonnet","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"hivemind hook claude"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := removeHook(settings, "PreToolUse", hookCommand); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, readJSON(t, settings), `{"model":"sonnet"}`)
}
