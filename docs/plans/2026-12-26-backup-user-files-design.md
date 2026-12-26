# Back up user files before changing them (#41)

`hivemind setup claude` and `hivemind hook install` edit the user's `CLAUDE.md`
and `settings.json`. Keep the earlier version so the user can compare and go back.

## Design

A helper, `backupAndWrite(path, data)`, is used by `installRules` and
`installHook`. Both already return early when nothing changes, so unchanged
files get no copy. `writeFileAtomic` stays a plain write.

- The copy is `<file>.hivemind-YYYYMMDD-HHMMSS.bak`, beside the path as given.
  It never overwrites a file; a clash gets a numbered suffix.
- The copy has the original's permissions.
- For a symlink, the copy holds the target's contents and sits beside the link,
  so secrets do not land in a dotfiles repository.
- A file that did not exist gets no copy.
- If the copy cannot be written, the original is left alone and the command fails.
- Both commands print the backup path and `diff -u <backup> <file>`, quoted.

## Testing

A changed file, an unchanged second run, permissions, symlinks, two copies in
the same second, and a failed copy. README mentions the backups.

## Not included

- `--dry-run`: the backup and diff already let the user see and undo a change.
- Keeping `settings.json` key order: a larger change, closer to #37.
