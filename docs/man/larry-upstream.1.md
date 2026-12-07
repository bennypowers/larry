% LARRY-UPSTREAM(1)                General Commands Manual               %

## NAME

larry-upstream - Check packages for upstream version updates

## SYNOPSIS

**larry upstream** [*cat/pkg*...] [*overlay-path*] [*flags*]

## DESCRIPTION

Checks packages in a Gentoo overlay for upstream version updates. Walks
the specified overlay directory and compares each ebuild's version against
its upstream source.

## FLAGS

**-f, --fresh**
: Bypass cache and fetch fresh versions

**-p, --prereleases**
: Include pre-release versions in checks

**-v, --verbose**
: Count flag. `-v` shows every status (including up-to-date, live,
  deprecated, and manual), `-vv` adds debug diagnostics, `-vvv` adds trace
  (provider resolution, cache hits, HTTP requests, subprocess argv).

**--remote** *remote*
: Git remote name for upstream resolution (default: origin)

**--overlay** *path*
: Overlay root path (default: $LARRY_OVERLAY, config file, or the git repository root)

**--output** *format*
: `text` (default) or `json`. JSON always contains every result, ignores
  the significance filter and `-v`, and includes source URL, target, error,
  and depth.

## INTERACTIVE SESSION

For the interactive table and in-session actions, use **larry-manage**(1).
`upstream` stays non-interactive so it composes in pipes and scripts.

**-h, --help**
: Help for upstream

## PROVIDERS

Providers are auto-detected from SRC_URI:

- **mirror://pypi/** → PyPI
- **mirror://npm/** → npm
- **mirror://github/** → GitHub
- **mirror://gitlab/** → GitLab
- **mirror://codeberg/** → Codeberg
- **mirror://sourcehut/** → SourceHut

## DEPENDENCY SCANNING

`larry upstream` recursively checks upstream dependencies up to 3 levels
deep. Dependency atoms are extracted from `DEPEND=` and `RDEPEND=` lines.
Dependencies are always scanned; `-v` controls whether insignificant rows
(including LIVE dependencies) are displayed.

## OUTPUT

Results are displayed as a colored table with columns: PACKAGE, CURRENT,
LATEST, STATUS, SOURCE.

The STATUS column reports one of: OUTDATED, UP-TO-DATE, AHEAD, NEWER-TAG,
LIVE, DEPRECATED, HAS-RELEASE, CHECK-TAG, MANUAL, ERROR, or UNKNOWN.
ERROR (red) means the upstream provider was identified but version
resolution failed — a network outage, API rate limit, or missing
authentication; the error detail is shown in `--output json` and in the
interactive detail pane. UNKNOWN (yellow) means the check could not be
attempted at all (no remote-id, no provider match) and the package
metadata needs fixing. In JSON output the statuses are the stable
snake_case slugs `"error"` and `"unknown"`.

## EXAMPLES

**Check all categories**
: larry upstream

**Check specific packages**
: larry upstream dev-python/requests dev-lisp/sbcl

**Include pre-releases**
: larry upstream --prereleases

**Interactive session**
: larry manage

## SEE ALSO

**larry**(1), **larry-bump**(1), **larry-prepare**(1), **larry-import**(1), **larry-test**(1)

## AUTHOR

Larry is maintained by Gentoo maintainers.
