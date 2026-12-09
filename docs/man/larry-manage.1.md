% LARRY-MANAGE(1)                   General Commands Manual                  %

## NAME

larry-manage - Interactive session for checking, bumping, preparing, and testing

## SYNOPSIS

**larry manage** [*cat/pkg*...] [*overlay-path*] [*flags*]

## DESCRIPTION

Opens an interactive upstream table for the overlay and runs actions on the
selected package. Every package is listed; rows that need attention sort above
up-to-date, live, deprecated, and manual rows. Discovery order is preserved
inside each group, and the cursor follows its package across refreshes, so a
bump followed by a test targets the same package.

The session opens with the previous check's cached results, persisted in the
cache directory, and refreshes them in the background; rows update in place
as new answers arrive. A failed refresh keeps the cached table with an error
line.

While an action runs the cursor stays free: **b**/**p**/**t** queue further
actions, which run one at a time in order, each through the confirmation
flow. Esc while an action runs cancels it and drops the queue.

Requires a terminal; use **larry-upstream**(1) for piped or scripted use.

## FLAGS

**-f, --fresh**
: Bypass the cache and fetch fresh versions.

**-p, --prereleases**
: Include pre-release versions in checks.

**--remote** *remote*
: Git remote name used to resolve the overlay's GitHub repository.

**--overlay** *path*
: Overlay root path.

**-h, --help**
: Help for manage.

## KEYS

**b**
: Bump the selected package (`larry bump`), with a bump/prepare/commit
  checklist. A package whose ebuilds have patches (PATCHES, epatch/eapply,
  or `*.patch`/`*.diff` under **files/**) is asked whether to run with
  `--verify-compile`: **y** bumps and compiles, **n** bumps without the
  compile check, **esc** cancels.

**p**
: Prepare the selected package (`larry prepare`), with a live step checklist.

**t**
: Choose test mode, custom phases, or USE flags, then run the test pipeline.

**R**
: Re-run the upstream check.

**enter**
: Toggle the detail pane: source URL, target, error, depth, and every ebuild
  version present in the overlay.

**x**
: Prune older ebuilds, keeping the newest and any live (9999) ebuilds.

**A**
: Toggle autoprune for the session: prune after a successful bump.

**v**
: Enter or exit visual selection (vim-style). While visual, **j**, **k**, and
  the other navigation keys extend the anchor-to-cursor range.

**?**
: Toggle full key help.

**q**, **Esc**, **Ctrl+C**
: Quit. Esc in an action cancels the child process and drops queued actions;
  in normal mode it clears the selection first.

## ACTIONS

Mutating actions ask for confirmation. Their stdout and stderr stream into
the view. A successful action refreshes the table; a failure stays visible.
Actions execute the larry binary as a child, so flags, logging, and exit
codes match the standalone commands.

The bump action shows checkpoints for bump, prepare, and commit (plus
verify-compile when the patched-package prompt confirmed it). The prepare
action appends pipeline steps as they start. The test action opens a prompt:
**c** compile, **m** merge, **d** default, **p** custom phases, **u** USE
flags, **tab** next field, **enter** run; the choice is remembered.

**b** with a non-empty selection bumps every selected package in one combined
commit. Before committing, a dialog shows the suggested message: **enter**
accepts it, **e** opens it in $EDITOR, **esc** cancels the commit and keeps
the changes uncommitted. After a successful bump, the affected rows update in
place to UP-TO-DATE without a rescan.

The package list appears before all checks finish: CURRENT and SOURCE render
immediately, while LATEST and STATUS spin until each row resolves. Overall
progress lives in the header and footer.

Actions and details share one bordered pane below the table. It shows the
running checklist and output, then keeps the completed action's result; Enter
cycles result → details → closed. The pane pins the latest error, marks a
stalled child, and redacts the overlay's absolute path from child output.

## EXAMPLES

**Open the session for the overlay resolved from git**
: larry manage

**Check one package**
: larry manage dev-util/cem

**Fresh check with prereleases**
: larry manage --fresh --prereleases

## SEE ALSO

**larry**(1), **larry-upstream**(1), **larry-bump**(1), **larry-prepare**(1), **larry-test**(1)
