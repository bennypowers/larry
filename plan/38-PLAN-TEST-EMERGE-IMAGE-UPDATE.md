# Plan 38 — `test --emerge` image freshness + host-repo sync + `test sync`

**Status: ✅ done (2026-02-14)** — Tier 1 green (build/vet/test/lint). Tier 3
(10.0.0.5 mirror rebuild) left to the human; see Acceptance. Implementation
notes below the original design.

## Background (triggering incident)

`larry test --emerge www-client/ladybird` failed with
`there are no ebuilds to satisfy "dev-libs/zmij"` — a real `::gentoo` package
that simply postdates the baked-in snapshot:

- `TestContainer` (`internal/test/container.go`) builds the image only when it
  is **absent** (`imageExists`); an existing image is reused indefinitely.
- The image bakes `::gentoo` at build time
  (`Containerfile.larry-test` runs `emaint sync -r gentoo` against the public
  rsync mirrors, then syncs `guru` from its git mirror).
- Both local images were stale: `larry-test` (4 months) and `larry-test-saber`
  (2 weeks) both lacked `dev-libs/zmij` (landed in `::gentoo` after both builds).
- A manual in-container `emaint sync -r gentoo` (public rsync) also failed
  (exit 1), while the **host** keeps its tree fresh via a local git mirror:
  `/var/db/repos/gentoo` origin is `git://10.0.0.5/gentoo`. The container
  should sync through the host's repo configuration to get that benefit.

## Requirement

1. `larry test --emerge` updates the container image when it is **older than
   24 h** (Gentoo netiquette: sync at most once a day).
2. The image's `::gentoo` sync uses the **host system's repository
   configuration**, so a local mirror (git or rsync) on the host is used.
3. `larry test` gains a subcommand that updates the image on demand, with an
   option to ignore the 24 h cache and sync immediately.

## Design

### 1. Freshness gate (replaces the `imageExists` check in `TestContainer`)

New in `internal/test`:

```go
const ImageMaxAge = 24 * time.Hour

// imageFresh: podman image exists → podman image inspect --format '{{.Created}}'
// (RFC3339Nano) → now - created < ImageMaxAge.
// Absent image, inspect error, or unparseable timestamp → not fresh (rebuild).
func imageFresh(name string, runner CmdRunner, now time.Time) (bool, error)
```

- `now` is passed in (injectable clock) — no `time.Now()` at package scope.
- `TestContainer`: replace the `imageExists → buildImage` block with
  `imageFresh → buildImage`. Progress step message distinguishes
  "image: building (absent)" vs "image: updating (stale, N h old)".
- Applies to custom `--image` names too (consistent behaviour).

### 2. Host repo sync detection — `internal/test/syncsource.go` (new file)

```go
type SyncSource struct{ SyncType, SyncURI string } // "" = fall back to Containerfile default

// DetectGentooSyncSource finds how the host keeps /var/db/repos/gentoo fresh.
func DetectGentooSyncSource(repoPath string, runner CmdRunner) (SyncSource, error)
```

Detection order (first hit wins):

1. **git repo**: `repoPath/.git` exists (file or dir) →
   `git -C <repoPath> remote get-url origin` via `runner` →
   `SyncType="git"`, `SyncURI=<url>`. Covers the local git-mirror case
   (`git://10.0.0.5/gentoo` on the dev workstation).
2. **repos.conf**: parse `[gentoo]` in `/etc/portage/repos.conf/gentoo.conf`
   plus `/etc/portage/repos.conf/*.conf` drop-ins for `sync-type` /
   `sync-uri` (rsync-style configs).
3. **fallback**: empty `SyncSource` — Containerfile keeps its current
   default (`emaint sync -r gentoo`, public rsync).

- `repoPath` defaults to `/var/db/repos/gentoo` (constant; no flag — keep the
  CLI surface small).
- Only `::gentoo` is detected. `guru` keeps the Containerfile's hardcoded git
  mirror (revisit if a local guru mirror appears).
- Pure detection — no side effects, no network; trivially unit-testable with a
  fake `CmdRunner` and a temp `repoPath`.

### 3. `Containerfile.larry-test` changes

```dockerfile
ARG GENTOO_SYNC_TYPE=""
ARG GENTOO_SYNC_URI=""
```

- When both args are non-empty, write `/etc/portage/repos.conf/gentoo.conf`
  (`location = /var/db/repos/gentoo`, `sync-type`, `sync-uri`) **before** the
  sync.
- Ordering change for git sync: `dev-vcs/git` is currently installed *after*
  the gentoo sync (only needed for guru). When `GENTOO_SYNC_TYPE=git`, install
  git first: `getuto && emerge -1q dev-vcs/git` moves ahead of
  `emaint sync -r gentoo`. rsync/unset path keeps today's order (rsync needs
  no git). Implement as a `RUN`-level shell conditional on `$GENTOO_SYNC_TYPE`.

### 4. `buildImage` passes the sync source

`buildImage` (or a thin wrapper) detects the sync source and appends
`--build-arg GENTOO_SYNC_TYPE=... --build-arg GENTOO_SYNC_URI=...` when
detected. Log which source was used (`image sync: git://10.0.0.5/gentoo
(host git mirror)`) so the user sees the benefit.

### 5. Subcommand: `larry test sync [--force]`

A subcommand of `test` — not a top-level command, not a flag. The image is a
test-time resource, so the operation lives under `test`; and it is an
operation (not a modifier of a package test), which is what subcommands are
for. It is the first subcommand in the larry CLI — deliberately scoped under
an existing verb, not a new group (see Notes). The parent's flat verb style
(import/bump/prepare/upstream/manage) is untouched.

New `syncCmd` child of `testCmd` in `cmd/larry/test.go`:

- `larry test sync` — sync the emerge container image (freshness check +
  rebuild of its `::gentoo` snapshot):
  absent or older than 24 h → rebuild; fresh → no-op printing `image is N h
  old — up to date (use --force to update now)`, exit 0. No package argument
  (cobra routes on the first positional token before the parent's
  "missing package argument" check; `sync` cannot collide with package
  syntax `cat/pkg` / `*.ebuild`).
- `--force` (local flag on the subcommand) — ignore the 24 h cache; rebuild
  unconditionally.
- `--image` and `--pretend` are inherited from the parent for free; declare
  only `--force` locally. `--pretend` prints the would-be build, no podman
  calls (consistent with D4).
- The subcommand does NOT inherit the parent's `FParseErrWhitelist` — it gets
  strict flag parsing (unknown flag → error), which is what we want; the
  parent's bare-phase-flag machinery (`splitPhaseFlags` over `os.Args`) never
  runs on this path.

The rebuild path is shared with `TestContainer`: extract
`EnsureImage(imageName string, force bool, overlay string, runner CmdRunner) error`
(freshness check + `buildImage`) in `internal/test` so both callers behave
identically. `TestContainer` calls it with `force=false`; the subcommand
passes `--force` through. No update-then-test composition: the subcommand
updates and exits; the user runs `larry test --emerge <pkg>` separately (the
emerge run's own 24 h gate is the safety net).

### 6. Containerfile discovery (latent blocker — must fix or auto-update dies)

`findContainerfile` searches only: cwd, `<overlay>/`, `/usr/share/larry/`.
The real file lives in the larry source repo
(`~/Projects/Developer/larry/Containerfile.larry-test`), so a rebuild
triggered from the overlay directory would fail with "containerfile not
found". Extend the search:

1. `$LARRY_CONTAINERFILE` (explicit override, wins).
2. next to the running executable: `filepath.Dir(os.Executable())`.
3. existing: cwd, `<overlay>/`, `/usr/share/larry/`.

### 7. Failure semantics

- Rebuild failure (mirror down, build error) → propagate the error; do **not**
  silently fall back to the stale image (that is exactly the bug being fixed).
- Escape hatches already available: `--image <custom-fresh-image>` on
  `test --emerge`, or a manual `podman build`. An explicit `--no-update` flag
  on `test --emerge` is **optional / open question** — decide during
  implementation (leans: no, `--image` covers it).

## Tests

- `internal/test/image_fresh_test.go` — fake runner + injected clock:
  absent image, fresh image, stale image, inspect error, malformed
  timestamp, boundary (just under / just over 24 h).
- `internal/test/syncsource_test.go` — git dir with `remote get-url` stub,
  `.git` as file (worktree), repos.conf rsync parse, drop-in precedence,
  fallback empty, missing repo path.
- `internal/test/container_test.go` — `EnsureImage`: fresh → no build call,
  stale → build with sync build-args, force → build; `TestContainer`
  rebuilds a stale image and reuses a fresh one (keep the existing D5 test
  expectations in sync); `findContainerfile` new search paths (incl.
  `$LARRY_CONTAINERFILE`, `os.Executable` dir).
- `containerfile_test.go` (existing, extends `stripComments` assertions) —
  both `ARG GENTOO_SYNC_*` present; git-first ordering conditional on
  `$GENTOO_SYNC_TYPE`; gentoo.conf written only when both args set.
- `cmd/larry/test_test.go` (extended) — subcommand routing: fresh no-op
  (exit 0 + message), stale rebuild, `--force` rebuilds a fresh image,
  inherited `--image` passthrough, `--pretend` records no podman calls,
  unknown flag on the subcommand is a hard error (strict parsing),
  `larry test cat/pkg` still routes to the parent (no subcommand collision).

## Acceptance

**Tier 1 (agent):** `go build ./...`, `go vet ./...`, `go test ./... -count=1`
green vs. baseline, `golangci-lint run ./...` 0 issues.

**Tier 3 (human, on the reference workstation with the 10.0.0.5 mirror —
NOT run by the agent):**

```sh
# 1. Fresh build picks up the host git mirror; image gains dev-libs/zmij
larry test sync --force
podman run --rm larry-test ls /var/db/repos/gentoo/dev-libs/zmij/

# 2. Immediate re-run is a no-op
larry test sync   # "up to date (use --force ...)"

# 3. The original failure now gets past dependency resolution
larry test --emerge www-client/ladybird
```

## Notes / open questions

- 24 h throttle applies to git mirrors too (they have no netiquette limit,
  but a daily floor is the right default; `--force` is the override).
- Non-standard host repo path: constant for now; add a flag/env later only
  if it's actually needed.
- No `larry container` command group and no new top-level verb. `sync` is
  the first subcommand in the CLI; if more test-resource operations appear
  (e.g. `larry test clean-cache`) they follow the same pattern. Unrelated housekeeping (cache/distfile/binpkg pruning, GitHub
  release assets) would be its own flat top-level verb (`larry clean`) —
  not a meta-category group.
- The stale error string "create with 'larry container init'" in
  `internal/test/container.go` references a command that never existed;
  reword it to name the real search paths (`$LARRY_CONTAINERFILE`, next to
  the executable, cwd, overlay, `/usr/share/larry/`).

## Implementation notes (deviations from the design)

- `imageFresh` returns `(fresh bool, age time.Duration, err error)` — the age
  is needed for the "stale, N h old" progress message and the sync no-op
  line.
- Output capture goes through a new **optional** interface
  `OutputRunner { RunCapture(name, args...) (string, error) }`, implemented
  by `realRunner` and the test stubs; `CmdRunner` is untouched. Runners
  without capture fall back to a direct `exec.Command(...).Output()`.
- `EnsureImage(imageName, overlay string, force bool, runner CmdRunner,
  progress ProgressFunc) error` — resolves the Containerfile itself via
  `findContainerfile` (the old ebuild-directory fallback in `TestContainer`
  was dead weight and is gone; the search paths are the single source of
  truth). `SyncImage(...)` is the exported entry point for the subcommand
  (fresh no-op message, `--pretend` with zero podman calls, then
  `EnsureImage`).
- `buildImage` now returns `(SyncSource, error)` so `EnsureImage` can report
  `image sync: <uri> (host git mirror)`.
- `--image` and `--pretend` were moved from `testCmd.Flags()` to
  `testCmd.PersistentFlags()` — cobra does not inherit local flags by
  subcommands; the design's "inherited for free" only holds for persistent
  flags. `--progress` stays local (internal, hidden).
- Open question resolved: **no** `--no-update` flag — `--image` covers it.
- `execCmd` test helper now resets `testImageName`, `testSyncForce` and
  `testProgress` (latent flag-state leaks).

## Tier 3 fix (2026-11-27, after first human run)

The first real `larry test sync --force` failed; three bugs found and fixed:

1. **git-first ordering was a chicken-and-egg.** stage3 has no git and
   `emerge` cannot run before the first sync (invalid profile). Fix: larry
   *donates the host's git binary* — `stageGitDonor` copies it into a temp
   build context as `host-git`, the Containerfile does
   `COPY host-git* /tmp/larry-donor/` (wildcard = no-op for rsync builds)
   and `install`s it before `emaint sync -r gentoo` when
   `GENTOO_SYNC_TYPE=git`. Portage's own git still lands afterwards
   (`getuto && emerge -1q dev-vcs/git`). The donor context replaces the
   overlay as build context for git syncs only (D6 keeps the overlay for
   rsync/default).
2. **Host PATH wrapper scripts.** `exec.LookPath("git")` returned a shell
   wrapper (`~/.local/bin/git`), which dies inside the container.
   `findGitBinary` now skips shebang files and takes the first real binary
   (symlinks followed).
3. **`--format {{.Created}}` is not RFC3339** — podman prints Go's default
   time format, so every image parsed as stale (silent rebuild loop).
   `imageFresh` now uses `podman image inspect --format json` (stable
   RFC3339Nano `Created`).
4. **Containerfile name.** The reference overlay names its test image file
   `Containerfile`, not `Containerfile.larry-test`. `findContainerfile`
   now tries both names at each location (larry-specific name first, across
   all locations, then the bare name). A missing `$LARRY_CONTAINERFILE`
   override is now fatal (no silent fallback).

Verified on the reference workstation: `test sync --force` built the image
through the 10.0.0.5 git mirror (~15 min), the image carries
`dev-libs/zmij`, a repeat `test sync` is a 90 ms no-op
("image larry-test is 9m old — up to date"), and
`larry test --emerge --pretend www-client/ladybird` works from the overlay
(finds its `Containerfile`). The full ladybird emerge is the remaining
human step.
