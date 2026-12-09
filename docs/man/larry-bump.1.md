% LARRY-BUMP(1)                    General Commands Manual                    %

## NAME

larry-bump - Create a new versioned ebuild from the latest

## SYNOPSIS

**larry bump** [*category/package*] [*flags*]

## DESCRIPTION

Checks the upstream version for the specified package and creates a new
ebuild file with the updated version. Preserves existing ebuild structure
including SRC_URI, HOMEPAGE, LICENSE, DEPEND, and RDEPEND.

Every bump dry-runs the package's patches inside prepare: PATCHES entries
and epatch/eapply arguments are checked against the unpacked upstream
source (patch --dry-run / git apply --check); a failure aborts the bump
before the Manifest is touched. Patch files present only under files/ are
checked as a warning (they may be unreferenced or stale). Opt out per
package with `patch_check: false` in the package's .larry/config.yaml.

With **--verify-compile** the new ebuild additionally goes through the
local compile phases before the commit; a compile failure removes the new
ebuild and aborts the bump (multi-package bumps roll back).

On any failure the worktree is rolled back and you are then asked whether
to hand the failure to the pi coding agent to fix it; the agent opens
interactively in the overlay root with a prompt describing the failing
step, the cause, the new ebuild, the pre-rollback changes, and excerpts
(session log path, grepped error lines, tail) from a per-run session log
under *cache-dir/logs/bump-\*.log*. On a terminal the offer is a *y/N*
prompt; with **--fix-with-pi** the agent launches immediately and the
session log is enabled even on non-terminal runs. Non-terminal sessions
never prompt.

Version-pinned **${FILESDIR}** references are carried over automatically:
a missing file is copied from its old-version name under **files/** to the
new name (the old copy stays for retained ebuilds), and the carry-over is
reported. Unversioned filenames avoid the issue entirely.

## FLAGS

**-p, --prereleases**
: Include pre-release versions in lookup

**--version** *version*
: Specific version to bump to

**-r, --revision**
: Bump revision (PVR) instead of version

**-t, --type** *type*
: Force package type (npm, cargo, go, vendored, generic).

**--verify-compile**
: After prepare, run the local compile phases (clean fetch unpack
  compile) on the new ebuild; aborts the bump on failure. Expensive —
  opt in deliberately.

**--fix-with-pi**
: On failure, launch the pi coding agent to fix it without asking (a
  terminal session prompts otherwise).

**--dry-run**
: Show what would be done without making changes (global `-n`).

**--overlay** *path*
: Overlay root path (default: $LARRY_OVERLAY)

**-h, --help**
: Help for bump

## OUTPUT

Creates a new ebuild file at *category/package/package-version.ebuild*

## EXAMPLES

**Auto-detect latest version**
: larry bump dev-python/requests

**Bump to specific version**
: larry bump dev-python/requests --version 2.31.0

**Bump revision**
: larry bump dev-python/requests --revision

**Dry run**
: larry bump dev-python/requests --dry-run

**Bump and verify compile**
: larry bump dev-python/requests --verify-compile

**Hand any failure to the pi agent**
: larry bump dev-python/requests --fix-with-pi

## SEE ALSO

**larry**(1), **larry-upstream**(1), **larry-prepare**(1), **larry-import**(1), **larry-test**(1)

## AUTHOR

Larry is maintained by Benny Powers.
