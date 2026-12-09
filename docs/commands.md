# Commands Reference

## `larry manage`

Open an interactive upstream session for the overlay and act on the selected
package without leaving the view.

### Synopsis

```bash
larry manage [cat/pkg...] [overlay-path] [flags]
```

### Description

`larry manage` shows every package in the overlay, with actionable rows
(outdated, newer tag, unknown, and so on) sorted above up-to-date, live,
deprecated, and manual rows. Discovery order is preserved inside each group.
After a refresh the cursor follows the package it was on, so `b` followed by
`t` acts on the same package even when it moves down the list.

The selected action runs as a child `larry` process. Because the child is the
real binary, flags, logging, and exit codes match the standalone commands.

The session opens with the previous check's cached results (persisted in the
cache directory) and refreshes them in the background; rows update in place
as new answers arrive, and a failed refresh keeps the cached table with an
error line.

While an action runs the cursor stays free: `b`/`p`/`t` queue more actions,
which run one at a time in order, each through the confirmation flow. Esc
while an action runs cancels it and drops the queue.

Requires a terminal. Running bare `larry` opens this session when stdin and
stdout are terminals; otherwise it prints help. For piped or scripted checks
use `larry upstream`.

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-f, --fresh` | `false` | Bypass cache and fetch fresh versions |
| `-p, --prereleases` | `false` | Include pre-release versions |
| `-v, --verbose` | 0 | Count: `-v` shows all statuses, `-vv` debug, `-vvv` trace |
| `-h, --help` | | Help for manage |

Overlay, cache, jobs, colour, and remote flags are the global flags below.

### Keys

| Key | Action |
|-----|--------|
| `b` | Bump the package (`larry bump`), with a bump/prepare/commit checklist; packages with patches in `files/` offer `--verify-compile` at the prompt |
| `p` | Prepare the package (`larry prepare`), with a live step checklist |
| `t` | Choose test mode/phases/USE, then run `larry test` |
| `R` | Re-run the upstream check |
| `enter` | Show the detail pane: versions in the overlay, source URL, target, error, depth |
| `x` | Prune older ebuilds, keeping the newest and any live (9999) ebuilds |
| `A` | Toggle autoprune: prune after a successful bump |
| `?` | Toggle full key help |
| `up`/`k`, `down`/`j` | Move the selection |
| `pgup`/`b`, `pgdown`/`f` | Page the table |
| `home`/`g`, `end`/`G` | Jump to the first or last row |
| `v` | Enter/exit visual selection (vim-style); in visual mode every navigation key extends the anchor-to-cursor range |
| `q` / `Esc` / `Ctrl+C` | Quit; Esc cancels a running action (and its queue) or clears the selection |

Mutating actions ask for confirmation. Their stdout and stderr stream into the
view; a successful action refreshes the table automatically. While an action
runs, `b`/`p`/`t` queue further actions for the cursor's package; the footer
shows how many are waiting.

Bumping a package whose ebuilds have patches (a `PATCHES` assignment,
`epatch`/`eapply` arguments, or `*.patch`/`*.diff` files under `files/`) asks
whether to run with `--verify-compile`: `y` bumps and compiles the new
ebuild, `n` bumps without the compile check, `esc` cancels.

`b` with a non-empty selection bumps every selected package in one combined
commit. Before committing, a dialog shows the suggested message: `enter`
accepts, `e` opens it in `$EDITOR`, `esc` cancels the commit and keeps the
uncommitted changes. After a successful bump the rows update in place to
UP-TO-DATE without a rescan.

Pressing `b` runs bump with checkpoints for bump, prepare, and commit.
Pressing `p` runs prepare and appends each pipeline step (`prepare`,
`manifest`, `custom script`, ...) as it starts. Pressing `t` opens a test
prompt: `c` compile, `m` merge, `d` default phases, `p` custom phases, `u` USE
flags, `tab` next field, `enter` run. The chosen options are remembered for the
next test.

The table appears as soon as the package list is known, not after every
check finishes. CURRENT and SOURCE are resolved locally, so they render
immediately; LATEST and STATUS show a spinner per row until that package
resolves. Overall progress sits in the header and footer, and the layout and
column widths stay fixed while results arrive.

The detail pane has the same bordered rule as the action pane. It lists the
package, current/latest/status, source, depth, every ebuild version present in
the overlay, and the prune controls. `x` asks for confirmation before removing
older ebuilds; `A` toggles autoprune for the session. A successful bump shows
the version transition (`369 → 370`) above the captured output.

Actions and details share one bordered pane below the table: while an action
runs it shows checkpoints and output, afterwards it keeps the result (last
action, checkpoints, version transition, output tail). Enter cycles
result → details → closed. Bump header lines are folded into a coloured
`old → new` strip showing the versions the package has in the overlay. The pane shows the most recent error line in red
and adds a `no output` timer when a child goes quiet for more than ten seconds.
Under a pipe (which is what the TUI provides), manifest commands announce
themselves and heartbeat every 15 seconds. Absolute paths under the overlay
root are redacted to repository-relative paths. `esc` cancels.

### Examples

```bash
# Open the session for the overlay resolved from git
larry manage

# Start with a single package selected
larry manage dev-util/cem

# Fresh check including prereleases
larry manage --fresh --prereleases
```

## `larry upstream`

Check packages in a Gentoo overlay for upstream version updates.

### Synopsis

```bash
larry upstream [cat/pkg...] [overlay-path] [flags]
```

### Description

Walks the specified overlay directory and checks each ebuild against its upstream source.
Live versions (9999) are reported separately. Packages in `acct-group/*` and `acct-user/*`
are skipped.

Providers are auto-detected from `SRC_URI`:

| SRC_URI Prefix | Provider |
|----------------|----------|
| `mirror://pypi/` | PyPI |
| `mirror://npm/`, `registry.npmjs.org/` | npm |
| `mirror://github/` | GitHub |
| `mirror://gitlab/` | GitLab |
| `mirror://codeberg/` | Codeberg |
| `mirror://sourcehut/` | SourceHut |

For Codeberg, when a repository has no formal releases (the Gitea API returns
404 or an empty list), larry falls back to the repository's tags and picks
the newest non-prerelease tag.

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-f, --fresh` | `false` | Bypass cache and fetch fresh versions |
| `-p, --prereleases` | `false` | Include pre-release versions |
| `-v, --verbose` | 0 | Count: `-v` shows all statuses, `-vv` debug, `-vvv` trace |
| `--remote` | `origin` | Git remote name for upstream resolution |
| `--overlay` | `$LARRY_OVERLAY` | Overlay root path |
| `--output` | `text` | `text` or `json` (JSON always includes every status) |
| `--jobs` | 0 | Concurrent provider workers (0 = auto-detect) |
| `-h, --help` | | Help for upstream |

### Examples

```bash
# Check the overlay resolved from the current git repository
larry upstream

# Check specific packages
larry upstream dev-python/requests dev-lisp/sbcl

# Include prereleases and show every status
larry upstream --prereleases -v

# Machine-readable output
larry upstream --output json | jq '.results[] | select(.status == "outdated")'

# Interactive session (check, bump, prepare, test)
larry manage

# Check a specific overlay
larry upstream /var/db/repos/my-overlay
```

### Batching and concurrency

Packages are resolved concurrently, up to `--jobs` workers (0 auto-detects from
the CPU count). GitHub repositories are additionally resolved in one GraphQL
query per chunk of 40, so a large overlay costs far fewer API calls. Providers
without a batch endpoint (PyPI, npm, GitLab, Codeberg, SourceHut) use the
worker pool alone.

Results keep discovery order regardless of worker count, and a failed batch
falls back to the per-repository path.

### Interactive actions

For the interactive table and in-session actions, run `larry manage` (see
above). `larry upstream` never starts a TUI, so it is safe in scripts and CI.

### Output

Results are displayed as a colored table:

| Column | Description |
|--------|-------------|
| PACKAGE | Category/package name |
| CURRENT | Installed version |
| LATEST | Latest upstream version |
| STATUS | UP-TO-DATE (green), OUTDATED (orange), LIVE (blue), ERROR (red), UNKNOWN (yellow) |
| SOURCE | Upstream source provider |

Statuses describe the outcome of the check:

| Status | Meaning |
|--------|---------|
| `UP-TO-DATE` | Current version matches the latest upstream |
| `OUTDATED` | A newer upstream version exists |
| `AHEAD` | Current version is newer than the latest upstream |
| `NEWER-TAG` | A newer tag exists but the current version is not outdated |
| `LIVE` | Live (9999) ebuild |
| `DEPRECATED` | Package is deprecated or renamed (`TARGET` column shows the successor) |
| `HAS-RELEASE` | Live ebuild, but upstream has cut a release |
| `CHECK-TAG` | Only a non-version-like tag was found; needs a human |
| `MANUAL` | Package opted out of checks (`check: false`) |
| `ERROR` | Provider identified but version resolution failed (network, API, rate limit) — worth retrying or checking auth; the `error` field (JSON) / detail pane carries the cause |
| `UNKNOWN` | The check could not even be attempted: no remote-id, no provider match, or unparseable ebuild — fix the package metadata |

### Per-package upstream rules

A package can override upstream resolution with `<cat>/<pkg>/.larry/config.yaml`:

```yaml
upstream:
  strategy: tags            # GitHub only: resolve from tags, not releases
  tag_match: '^release-(?P<V>\d+\.\d+)$'
  version_template: '${V}'
  ignore_tags: ['^nightly$']
  strip_prefixes: ['stable_']
  check: false              # vendor-only package: report MANUAL, skip lookup
```

`strategy` accepts `""`, `releases`, or `semver` (the default release-first
cascade) and `tags` (skip GitHub releases and resolve from remote tags, falling
back to dated tags). In `tags` mode, tags whose GitHub release is marked as a
prerelease are ignored unless `--prereleases` is passed. `tag_match` applies to
raw tag names and its named captures feed `version_template`.

`check: false` is for packages with no machine-readable upstream (vendor
binary drivers, firmware downloaded by hand). They report `MANUAL`, are hidden
from the default table, and link to `HOMEPAGE` with `-v`; `larry bump` refuses
auto-versioning for them.

## `larry bump`

Create a new versioned ebuild from the latest upstream version.

### Synopsis

```bash
larry bump [category/package] [flags]
```

### Description

Checks the upstream version for the specified package and creates a new ebuild
file with the updated version. Preserves the existing ebuild structure including
`SRC_URI`, `HOMEPAGE`, `LICENSE`, `DEPEND`, and `RDEPEND`.

Every bump runs a patch dry-run inside prepare: `PATCHES` entries and
`epatch`/`eapply` arguments are applied against the unpacked upstream source
in a scratch dir (`patch --dry-run` / `git apply --check`); a failure aborts
the bump before the Manifest is touched. Patch files that only exist under
`files/` are checked too, but as a warning (they may be unreferenced or
stale). Per-package opt-out: `patch_check: false` in the package's
`.larry/config.yaml`.

With `--verify-compile` the new ebuild additionally goes through the local
compile phases before the commit; a compile failure removes the new ebuild
and aborts the bump (multi-package bumps roll back).

On any failure the worktree is rolled back and you are then asked whether
to hand the failure to the [pi](https://pi.dev) coding agent to fix it;
the agent opens interactively in the overlay root with a prompt describing
the failing step, the cause, the new ebuild, the changes larry had made
before the rollback, and — from a per-run session log under
`<cache-dir>/logs/bump-*.log` — the grepped error lines and the log tail
(larry's log output is mirrored into that log; subprocess stdout/stderr
still streams to the terminal). On a terminal the offer is a `y/N` prompt;
`--fix-with-pi` skips the prompt and launches the agent immediately, and
is what enables the session log on non-terminal runs. Non-terminal
sessions never prompt.

Version-pinned `${FILESDIR}` references (`${P}`/`${PV}`/`${PF}`/`${PVR}`) are
carried over automatically: when the bumped ebuild references a file that
does not resolve, the matching old-version file under `files/` is copied to
the new name (the old copy stays so retained ebuilds keep working), and the
bump reports the carry-over. Unversioned filenames avoid the issue entirely.

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-p, --prereleases` | `false` | Include pre-release versions in lookup |
| `--version` | | Specific version to bump to |
| `-r, --revision` | `false` | Bump revision (PVR) instead of version |
| `--verify-compile` | `false` | After prepare, run the local compile phases (`clean fetch unpack compile`) on the new ebuild; aborts the bump on failure. Expensive — opt in |
| `--fix-with-pi` | `false` | On failure, launch the pi coding agent to fix it without asking (a terminal session prompts otherwise) |
| `--dry-run` | `false` | Show what would be done |
| `--overlay` | `$LARRY_OVERLAY` | Overlay root path |
| `-h, --help` | | Help for bump |

### Examples

```bash
# Auto-detect latest version
larry bump dev-python/requests

# Bump to specific version
larry bump dev-python/requests --version 2.31.0

# Bump revision number
larry bump dev-python/requests --revision

# Dry run
larry bump dev-python/requests --dry-run

# Bump and verify the new ebuild compiles before committing
larry bump dev-python/requests --verify-compile

# Bump; hand any failure to the pi agent without asking
larry bump dev-python/requests --fix-with-pi
```

### Output

Creates a new ebuild file at `category/package/package-version.ebuild` in the overlay.

## `larry prepare`

Download distfiles, generate dependency tarballs, and create manifests.

### Synopsis

```bash
larry prepare [category/package] [ebuild...] [flags]
```

### Description

Runs the appropriate pipeline based on the ebuild's `INHERIT` line:

| INHERIT | Pipeline |
|---------|----------|
| `cargo` | Download `Cargo.lock`, parse deps, update `CRATES` |
| `npm` | Download `package-lock.json`, update `NPM_DEPS` |
| `go-module` | `go mod vendor`, create vendor tarball |
| `vendor` | Download vendor tarball from SRC_URI |
| (none) | Generic: manifest only (no pipeline) |

The distdir must resolve before any pipeline runs: set `--distdir`,
`$LARRY_DISTDIR`, or the Portage/config defaults (see `larry --help`). An
unresolved distdir is a hard error — pipelines never fall back to sniffing
the environment. `--dry-run` skips the requirement.

#### Patch dry-run

For any ebuild with a `PATCHES` list, prepare dry-runs every patch against
the unpacked primary source (git-format patches via `git apply --check -p1`,
all others via `patch -p1 --dry-run`) **before** the Manifest is touched. A
non-applying patch aborts prepare with the failing patches named — so `larry
bump` fails before committing. Skipped (with a warning where relevant) when
there is no `PATCHES`, for live `9999` ebuilds, when the primary source
cannot be resolved from `SRC_URI`, or when `.larry/config.yaml` sets
`patch_check: false`.

#### Escape hatch: `.larry/prepare.sh`

Any package type can be handled by placing an executable `.larry/prepare.sh`
script in the ebuild's directory. The script runs with a sandboxed environment:
`PATH` restricted to system directories, and only an allowlist of the parent
environment is inherited (`HOME`, `USER`, `http_proxy`, `https_proxy`,
`NO_PROXY`) — secrets like `GITHUB_TOKEN` and the SSH agent socket are never
passed through; `gh` authenticates via the config under `HOME`.
The script receives `EBUILD`, `PN`, `PV`, `P`, `CATEGORY`, and `DISTDIR`
as environment variables, plus a sandbox `TMPDIR`.

Example reference script: [rpi-kernel-prepare.sh](../docs/examples/rpi-kernel-prepare.sh)
for `sys-kernel/raspberrypi-kernel` ebuilds.

If a custom script is present, it runs **instead of** any built-in pipeline.
The framework automatically regenerates the Manifest after the script succeeds,
and rolls back the ebuild on any failure.

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-a, --all` | `false` | Prepare all ebuilds in the directory |
| `-n, --dry-run` | `false` | Show what would be done |
| `-t, --type` | auto | Force type: npm, cargo, go, vendored, generic (rpi-kernel requires a custom `.larry/prepare.sh` script) |
| `--distdir` | `$LARRY_DISTDIR` | Distdir path |
| `--overlay` | `$LARRY_OVERLAY` | Overlay root path |
| `-h, --help` | | Help for prepare |

### Examples

```bash
# Prepare a specific package
larry prepare dev-python/requests

# Dry run
larry prepare dev-python/requests --dry-run

# Force type
larry prepare dev-python/requests --type npm

# Prepare all packages in a category
larry prepare dev-python/requests --all
```

## `larry import`

Import an ebuild from another overlay.

### Synopsis

```bash
larry import [category/package] [flags]
```

### Description

Copies the ebuild and `files/` directory from a source overlay to the local overlay.
Generates or merges `metadata.xml` (preserving upstream `<remote-id>` and adding
local maintainers).

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--from` | | Source overlay path (auto-detected from `--overlay` if not set) |
| `--dry-run` | `false` | Show what would be done |
| `--overlay` | | Local overlay path |
| `-h, --help` | | Help for import |

### Examples

```bash
# Import from Gentoo main tree
larry import --from /var/db/repos/gentoo dev-python/requests

# Import to a specific overlay
larry import --from /var/db/repos/gentoo --overlay /var/db/repos/my-overlay dev-python/requests

# Dry run
larry import --from /var/db/repos/gentoo dev-python/requests --dry-run
```

## `larry test`

Test-build an ebuild locally or in a container.

### Synopsis

```bash
larry test [category/package] [flags]
```

### Description

Runs ebuild phases (`clean`, `fetch`, `unpack`, `compile`, `install`, `qmerge`) 
either locally or in a Podman container with GPU passthrough.

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-e, --emerge` | `false` | Use Podman container testing |
| `--distdir` | | Distdir path |
| `-c, --compile` | `false` | Run through compile |
| `-m, --merge` | `false` | Run through install |
| `--pretend` | `false` | Print the commands without executing (no shorthand) |
| `-p, --phase` | | Run a specific phase (repeatable) |
| `--image` | `larry-test` | Container image name |
| `--use` | | USE flags for the container build |
| `--portage-tmpdir` | | Override `PORTAGE_TMPDIR` (default: `/tmp/portage-test` while it has room, else `<cache_dir>/portage-test`) |
| `--overlay` | `$LARRY_OVERLAY` | Overlay root path |
| `-h, --help` | | Help for test |

### Examples

```bash
# Local test
larry test dev-python/requests --compile

# Container test
larry test dev-python/requests --emerge

# Update the test container image (rebuild if absent or older than 24 h)
larry test sync
larry test sync --force

# Pretend mode
larry test dev-python/requests --emerge --pretend

# Specific phase
larry test dev-python/requests --phase fetch
```

## Global Flags

These flags apply to all subcommands:

| Flag | Default | Description |
|------|---------|-------------|
| `-v, --verbose` | 0 | Count: `-v` info, `-vv` debug, `-vvv` trace |
| `-q, --quiet` | `false` | Suppress informational output (errors still print) |
| `--color` | auto | Color mode: auto, always, never |
| `-n, --dry-run` | `false` | Preview bump/import/prepare without changes |
| `--cache-dir` | | Cache directory |
| `--distdir` | | Distfile directory |
| `--overlay` | | Overlay root path |
| `--jobs` | 0 | Upstream check worker count (0 = auto-detect) |
| `--github-token` | | GitHub PAT (also exported as `GITHUB_TOKEN`) |
| `--remote` | origin | Git remote name |
| `--config` | | Config file path |

`larry upstream` and `larry manage` resolve packages concurrently. GitHub
packages are also batch-resolved in as few API calls as possible (one GraphQL
query per chunk of repositories); providers without a batch API (PyPI, npm,
GitLab, Codeberg, SourceHut) rely on the worker pool.

## Configuration

Larry reads global configuration from `$XDG_CONFIG_HOME/larry/config.yaml`
(falls back to `~/.config/larry/config.yaml`). Use `--config <path>` to point
at a different file.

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
file > defaults. Every key has a corresponding `LARRY_*` environment variable
(e.g. `LARRY_DRY_RUN`, `LARRY_OVERLAY`, `LARRY_GITHUB_TOKEN`).

Global settings are per-user and apply to every package. Per-package
overrides live in `<category>/<package>/.larry/config.yaml` — see the
[`larry prepare`](#larry-prepare) section and `larry-prepare(1)` for the
supported keys.

## Shell Completion

Generate completion scripts:

```bash
# Bash
larry completion bash > /etc/bash_completion.d/larry

# Zsh
larry completion zsh > ~/.zfunc/_larry

# Fish
larry completion fish > ~/.config/fish/completions/larry.fish
```
