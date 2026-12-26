# Set up hivemind in other harnesses (#62–#68)

Status: design written 2026-12-26; no code yet. Next step is an implementation
plan (the user has not yet explicitly approved starting).

## Goal

`hivemind setup <harness>` does for Copilot CLI, Codex, Gemini CLI, OpenCode,
Cursor and Antigravity CLI what `setup claude` does for Claude Code.

## Shared part (#62)

- One rules text for every harness, asking the agent to use its own harness's
  name as `source`. Gemini CLI and Antigravity both read `~/.gemini/GEMINI.md`,
  so per-harness text would overwrite itself.
- One setup path: register MCP, write the marked rules block, install the hook,
  back up what changes (`backupAndWrite`, #61).
- `hivemind hook session-start --format <harness>`, since each expects different
  output. No flag keeps today's Claude Code output.
- From #37: `null` or an unexpected type in a config file is an error, not a
  panic or silent replacement. Decode with `UseNumber`.

## Per harness

| Issue | MCP registration | Rules | Session start |
|---|---|---|---|
| #63 Copilot CLI | edit `~/.copilot/mcp-config.json` | `~/.copilot/copilot-instructions.md` | own file in `~/.copilot/hooks/` |
| #64 Codex | `codex mcp add` | `~/.codex/AGENTS.md`, or `AGENTS.override.md` if non-empty | `~/.codex/hooks.json` |
| #65 Gemini CLI | edit `~/.gemini/settings.json` | `~/.gemini/GEMINI.md` | hook in `settings.json` |
| #66 OpenCode | `opencode mcp add --global` | `~/.config/opencode/AGENTS.md` | none |
| #67 Cursor | edit `~/.cursor/mcp.json` | printed for the user to paste | `~/.cursor/hooks.json` |
| #68 Antigravity | edit `~/.gemini/config/mcp_config.json` | `~/.gemini/GEMINI.md` | `~/.gemini/config/hooks.json` |

`COPILOT_HOME` and `CODEX_HOME` move those config directories.

## Formats from the vendors' documentation

Read 2026-12-26. "Summary" means the page was only available summarized;
recheck it before relying on it.

**Copilot CLI** (docs.github.com)
- MCP: `{"mcpServers":{"hivemind":{"type":"http","url":"…","tools":["*"]}}}`
- Hook: `{"version":1,"hooks":{"sessionStart":[{"type":"command","bash":"…","powershell":"…","timeoutSec":10}]}}`
- Hook stdin has `cwd`; output is `{"additionalContext":"…"}`

**Codex** (learn.chatgpt.com, partly summary)
- `codex mcp add hivemind --url <url>`; `codex mcp list`. `mcp get` is not documented
- Hook: `{"hooks":{"SessionStart":[{"matcher":"startup|resume","hooks":[{"type":"command","command":"…"}]}]}}`
- Output as Claude Code's (`hookSpecificOutput.additionalContext`) works
- A new or changed hook is skipped until the user trusts it with `/hooks`

**Gemini CLI** (geminicli.com)
- MCP: `{"mcpServers":{"hivemind":{"httpUrl":"…"}}}`
- Hook: `hooks.SessionStart[].hooks[]` with `type`, `command`, `timeout` (ms)
- Output: `hookSpecificOutput.additionalContext`; nothing else on stdout
- Serves Code Assist Standard/Enterprise and paid API or Vertex keys only

**Antigravity CLI** (antigravity.google/docs)
- MCP: `{"mcpServers":{"hivemind":{"serverUrl":"…"}}}` (not `httpUrl`)
- Hook: `{"hivemind":{"SessionStart":[{"type":"command","command":"…","timeout":30}]}}`
- Stdin has `cwd` and `workspacePaths`
- Output: `{"injectSteps":[{"systemMessage":{"systemMessage":"…"}}]}`

**OpenCode** (opencode.ai/docs)
- Config may be JSONC, so use the CLI: `opencode mcp add hivemind --global --url <url>`
- Without a global `AGENTS.md` it reads `~/.claude/CLAUDE.md`; creating one stops that
- Context at session start would need a TypeScript plugin; not done

**Cursor** (cursor.com/docs redirects to docs.grok.com/build/agents-window/,
which calls the product "Grok Build"; no page states a rename)
- MCP: `{"mcpServers":{"hivemind":{"url":"…"}}}`
- Hook: `{"version":1,"hooks":{"sessionStart":[{"command":"…"}]}}`
- Stdin has `workspace_roots` in the common fields (not confirmed for this event)
- Output: `{"additional_context":"…"}`
- User rules are set in the app, with no file. The terminal version is out of scope

## Testing and delivery

Unit tests per harness against the documented formats. Only Claude Code and
Copilot CLI are installed on the development machine (Copilot 0.0.414 needs
`copilot update`). The other issues stay open until tried for real.

One pull request for #62, then one stacked on it for the six harnesses, with a
commit each.
