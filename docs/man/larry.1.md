% LARRY(1)                        General Commands Manual                        %

## NAME

larry - CLI tool for managing a Gentoo overlay repository

## SYNOPSIS

**larry** [*subcommand*] [*global flags*]

## DESCRIPTION

Larry helps Gentoo maintainers check for upstream version updates, prepare
ebuild bumps, and manage the ebuild lifecycle with provider-specific
pipelines.

Bare **larry** on a terminal opens the interactive session (equivalent to
**larry manage**); piped or redirected invocations print help.

## SUBCOMMANDS

**larry-manage**(1)
: Interactive session: check, bump, prepare, test

**larry-upstream**(1)
: Check packages for upstream version updates

**larry-bump**(1)
: Create a new versioned ebuild from the latest upstream release

**larry-prepare**(1)
: Download distfiles, generate deps tarballs, upload, manifest

**larry-import**(1)
: Import an ebuild from another overlay

**larry-test**(1)
: Test-build an ebuild locally or in a podman container

## GLOBAL FLAGS

**larry -h, --help**
: Show help for the command

**larry -v, --verbose**
: Increase verbosity: `-v` info, `-vv` debug, `-vvv` trace

**larry -q, --quiet**
: Suppress informational output (errors are still printed)

**larry --color** *mode*
: Color mode: auto, always, never

**larry -n, --dry-run**
: Preview bump/import/prepare without making changes

**larry --cache-dir** *path*
: Cache directory for version queries

**larry --distdir** *path*
: Distdir path for source downloads

**larry --jobs** *n*
: Upstream check worker count (0 = auto-detect)

**larry --github-token** *token*
: GitHub personal access token (also exported as GITHUB_TOKEN for gh)

**larry --remote** *name*
: Git remote name for upstream resolution (default: origin)

**larry --config** *path*
: Config file path (default: $XDG_CONFIG_HOME/larry/config.yaml)

**larry --overlay** *path*
: Overlay root path (default: $LARRY_OVERLAY, config file, or git CWD)

## CONFIGURATION

Larry reads global configuration from `$XDG_CONFIG_HOME/larry/config.yaml`
(falling back to `~/.config/larry/config.yaml`). `--config` points at an
alternate file.

```yaml
color: auto            # auto, always, never
quiet: false           # suppress informational output
dry_run: false         # preview bump/import/prepare without changes
verbose: 0             # 0=results, 1=info, 2=debug, 3=trace
overlay:               # default overlay path
distdir:               # distfile directory
cache_dir:             # version query cache directory
portage_tmpdir:              # PORTAGE_TMPDIR override; unset = prefer /tmp/portage-test while /tmp has room (see portage_tmpdir_min_free), else <cache_dir>/portage-test
portage_tmpdir_min_free: 8G  # free space /tmp must have to be preferred as PORTAGE_TMPDIR
jobs: 0                # upstream check workers (0 = auto-detect)
github_token:          # GitHub PAT (also exported as GITHUB_TOKEN)
github_repo:           # upload target for deps tarballs
remote: origin         # git remote for upstream resolution
maintainer:
  name:                # maintainer name for generated ebuilds
  email:               # maintainer email for generated ebuilds
```

Precedence: command-line flags > `LARRY_*` environment variables > config
file > defaults. Every key has a corresponding environment variable:
`LARRY_VERBOSE`, `LARRY_COLOR`, `LARRY_DRY_RUN`, `LARRY_CACHE_DIR`,
`LARRY_PORTAGE_TMPDIR`, `LARRY_DISTDIR`, `LARRY_JOBS`,
`LARRY_GITHUB_TOKEN`, `LARRY_GITHUB_REPO`, `LARRY_REMOTE`,
`LARRY_OVERLAY`, `LARRY_QUIET`, `LARRY_MAINTAINER_NAME`,
`LARRY_MAINTAINER_EMAIL`.

Global settings are per-user (or per-invocation); they never override
per-package settings. Package-level overrides live in
`<category>/<package>/.larry/config.yaml` — see **larry-prepare**(1) for the
supported keys.

## SEE ALSO

**larry-manage**(1), **larry-upstream**(1), **larry-bump**(1), **larry-prepare**(1), **larry-import**(1), **larry-test**(1)

## AUTHOR

Larry is maintained by Benny Powers.
