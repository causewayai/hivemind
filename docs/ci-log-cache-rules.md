# `hivemind gh` — rules snippet for hookless harnesses

Paste into your harness's rules file (Cursor `.cursor/rules`, `.windsurfrules`,
`.clinerules`, etc.). Claude Code users should run `hivemind hook install`
instead — it does this transparently.

---

Read GitHub issues, API paths and CI logs through `hivemind gh`, which caches
them. Use these forms:

    hivemind gh issue view <number> [--comments] [-R owner/repo]
    hivemind gh api "repos/OWNER/REPO/issues?state=open"
    hivemind gh run view <run-id> --log [-R owner/repo]
    hivemind gh run view <run-id> --log-failed [-R owner/repo]

Output and exit code are the same as `gh`'s; a saved answer is used only after
GitHub confirms it has not changed. Use plain `gh` for everything else,
including all writes. No setup is needed beyond installing `hivemind`.
