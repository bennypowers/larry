# Plan 37 — TUI multi-select bump (`v`) + combined commit with editable message

**Status: ✅ done (Tier 1 green; Tier 3 manual verification listed below)**

## Requirement

In the `larry manage` TUI:

1. `v` toggles a row into a multi-select. `esc` in normal mode clears the
   selection and returns to normal browsing (a second `esc` quits).
2. `b` with a non-empty selection bumps **every selected package** in one run:
   each package is bumped and prepared, and all changes are combined into a
   **single commit**.
3. If any one package fails, the changes of the packages that already
   succeeded are **rolled back** and no commit is made.
4. Before the combined commit, a dialog shows the **suggested commit message**
   and asks the user to edit it — inline (charmbracelet `bubbles/textinput`)
   or in `$EDITOR` (ctrl-e) — or accept it (enter). Esc cancels the commit
   (the child is killed; the changes are left uncommitted, no commit is made).

## Design

### CLI child protocol (`cmd/larry/bump.go`)

`larry bump pkg1 pkg2 ...` now accepts any number of packages
(`cobra.MinimumNArgs(1)`). Single-package behaviour is unchanged.

`runBumpMulti`:

1. Resolves each arg to a repo-relative directory (abs paths must be inside
   the overlay).
2. Snapshots the worktree (`git.Repo.Status()`) before touching anything.
3. For each package: `bump.Bump` (dynamic progress step `bump: <pkg>`) then
   `prepare.PrepareFromFile` (step `prepare: <pkg>`).
4. On any failure: `bump.Rollback(repo, before, dir)` for every package that
   already succeeded, then the error propagates. No commit.
5. On success: `bump.SuggestedCommitMessage(results)` →
   `bump: cat/one 1.0.0 → 1.1.0, cat/two -r2`. When the hidden
   `--progress json` channel is active **and stdin is not a terminal**, the
   message is emitted as a new wire event
   (`kind = int(test.ProgressCommitMessage)`, `message`) and one line is read
   from stdin as the final message; EOF/empty keeps the suggestion.
6. One combined commit via `git.Repo.CommitWithDirs(msg, dirs...)` — only the
   bumped directories are staged, so unrelated dirt stays out.

### Rollback (`internal/bump/rollback.go`)

`Rollback(repo, before, dir)` compares the current worktree status with the
snapshot under `dir`:

- untracked files not present in the snapshot → removed (new ebuilds);
- tracked files whose status changed → `git.Repo.CheckoutPath` (blob from
  HEAD written back; go-git has no per-path checkout);
- tracked files deleted from the worktree → restored;
- pre-existing dirt (same status as the snapshot) and pre-existing untracked
  files are left alone.

New `internal/git` helpers: `Status()`, `CheckoutPath()`, `CommitWithDirs()`,
`RootPath()`, plus `FileStatus`/status-code aliases so `internal/bump` need
not import go-git.

### TUI (`internal/cli/upstream_tui.go`)

- `selection map[string]bool`; `v` toggles the cursor row (marker `▸` in the
  PACKAGE cell, `TableMarkedCell` style, footer shows `N selected`).
- `esc` in `modeBrowse` clears the selection first; only with an empty
  selection does it quit.
- `b` with a selection routes through the new `UpstreamActions.BumpMulti`
  (`BumpMultiFunc`); the confirm prompt reads
  `Run bump for N selected packages (one combined commit)? (y/N)`.
- The child proposes its commit message via
  `ActionProgress{CommitMessage}`; the model switches to `modeCommitMsg`:
  the message preloaded into a `textinput`, `enter` accepts, `ctrl-e` opens
  `$EDITOR` (fallback `$VISUAL`, then `vi`) on a temp file, `esc` cancels
  (child killed, `actionErr` = "commit cancelled: changes left uncommitted").
- The model owns an `io.Pipe`; the read end is the child's stdin
  (`BumpMulti`'s `stdin io.Reader` parameter), the dialog writes the final
  message line to it and closes the pipe.
- Successful multi-bump updates **every** bumped row in place (per-package
  `Package:`/`New version:` lines are parsed into `bumpNewByPkg`), clears the
  selection, and does not rescan.

### `$EDITOR` under bubbletea v1 (no v2 `Suspend`)

`cmd/larry/manage.go` feeds the tea program through a `ttySwapReader`:
while the editor runs, `hold()` parks the program's input read loop (it
returns `0, nil` until `release()`), so keystrokes go to the editor, not the
TUI. The editor runs with the real stdio; after it exits, `tea.ClearScreen`
forces a full repaint of the alt screen.

### Wire format

`actionProgressWire` gains no fields — the commit message rides the existing
`message` field with the new `kind` value
(`ProgressCommitMessage`, appended to the enum so nothing renumbers).

## Tests

- `internal/git/rollback_test.go` — status snapshot, modified/deleted restore,
  multi-dir commit isolation (unrelated dirt not committed).
- `internal/bump/rollback_test.go` — new-ebuild removal, Manifest restore,
  deleted-file restore, pre-existing untracked file survives,
  `SuggestedCommitMessage` table (version/revision mix, single, empty).
- `internal/cli/upstream_tui_test.go` — `v` toggling + footer, `esc`
  clear-then-quit, full multi-bump flow (confirm → dialog → edited message →
  per-row in-place update → selection cleared), `esc` cancel in the dialog.
- `cmd/larry/bump_multi_test.go` — commit-message wire parse, real
  child-protocol round trip (stub larry: propose → read stdin → reply),
  EOF fallback, `readCommitMessageLine`, multi-arg acceptance.

## Acceptance

**Tier 1 (done):** `go build ./...`, `go vet ./...`, `go test ./... -count=1`
(all green vs. baseline), `golangci-lint run ./...` (0 issues).

**Tier 3 (human to run on the reference overlay — NOT run by the agent):**

```sh
# Two-package multi-bump with the commit dialog (edit inline / ^e / enter / esc)
larry manage

# Equivalent standalone (no dialog; suggested message is used)
larry bump dev-util/<pkg-a> dev-util/<pkg-b>

# Failure rollback: second package's prepare must fail, first must revert
larry bump dev-util/<pkg-a> dev-util/<pkg-b>
git -C ~/Developer/gentoo-overlay status   # expect clean (or pre-existing dirt only)
```
