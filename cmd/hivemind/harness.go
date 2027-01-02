package main

import (
	"context"
	"errors"
	"path/filepath"
)

// harness is what setup has to do for one agent tool.
type harness struct {
	// configs are the JSON files to be edited; all are read before any change.
	configs []string
	// register adds the MCP server, unless it is there.
	register func(context.Context) error
	// rules is the user-level instructions file, or "" to print the rules.
	rules string
	// hook brings the harness's hooks up to date and returns their file. Nil if
	// the harness has none.
	hook func() (string, error)
}

// harnesses finds each supported harness's files, by the name given to setup.
var harnesses = map[string]func() (harness, error){
	"claude": claudeHarness,
}

func claudeHarness() (harness, error) {
	dir := defaultClaudeDir()
	if dir == "" {
		return harness{}, errors.New("cannot locate ~/.claude; set CLAUDE_CONFIG_DIR")
	}
	settings := filepath.Join(dir, "settings.json")
	return harness{
		configs:  []string{settings},
		register: registerMCP,
		rules:    filepath.Join(dir, "CLAUDE.md"),
		hook: func() (string, error) {
			// Removal first, so the first backup is of the file as it was.
			if err := removeHook(settings, "PreToolUse", hookCommand); err != nil {
				return settings, err
			}
			return settings, installHook(settings, "SessionStart", "", sessionStartCommand)
		},
	}, nil
}
