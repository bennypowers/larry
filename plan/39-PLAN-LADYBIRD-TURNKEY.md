# Plan 39 — ladybird turn-key bumps: patch dry-run step + tag-pinned prepare script

**Status: ✅ done (2026-11-30)** — acceptance 1–3 verified; acceptance 4
(next upstream tag + `larry test --emerge`) is the standing human gate.

## Background

`www-client/ladybird` is the most complex ebuild in the overlay: 4 patches,
version-pinned `files/` names, three re-pinned variables, and two overlay-hosted
release assets (`${P}-crates.tar.xz`, `llvm-libc-<sha>-headers.tar.xz`). A manual
bump today touches ~10 things by hand. Decision made with the maintainer:

- **Tags, not commit hashes.** This is a tagged-alpha ebuild, not a nightly — the
  PV tag is the identity. `LADYBIRD_COMMIT` (tag→sha bookkeeping) is deleted; no
  tag→sha lookups anywhere in the pipeline.
- **`prepare.sh` is the right layer for pin re-derivation and asset re-hosting**
  (items 2–6 of the analysis).
- **A generic patch dry-run step belongs in larry** (item 7), not in the script:
  it benefits every patched package and runs at the one place where the primary
  source is guaranteed to be in DISTDIR.

Current larry flow for ladybird: `bump` rewrites only `PV=`/`P=` (stale pins,
dangling patch refs, `CheckFilesdirPins` warning), `prepare` runs the no-op
`.larry/prepare.sh` then `pkgdev manifest`, which 404s on the new crates asset.
`larry test --emerge` (plan 38) is the final human gate.

## Requirement

After this plan, `larry bump www-client/ladybird` on a new upstream tag:

1. creates the new ebuild (existing),
2. re-derives `LLVM_LIBC_PV` and `WUFFS_PV` from the **tag** (prepare script),
3. ensures the `${P}-crates.tar.xz` and (on pin change) `llvm-libc-<sha>-headers.tar.xz`
   release assets exist (prepare script),
4. **dry-runs every `PATCHES` entry against the unpacked primary source and
   fails the bump before commit if any patch does not apply** (new larry step),
5. fetches + manifests (existing),
6. leaves `larry test --emerge` as the only remaining manual gate.

Things that stay human, by design: rewriting a patch that no longer applies, and
`RDEPEND` drift when upstream CMake gains a dependency.

## Part A — larry: patch dry-run step

### Design

New file `internal/prepare/patchcheck.go`. The step runs as the existing
`manifestRequest.Prefetch` hook — `runManifest` already saves the Manifest
before prefetch and restores it on prefetch failure
(`internal/prepare/manifest.go:211`), so a dry-run failure has **zero
side effects**: the old Manifest is untouched, `bump` deletes the new ebuild,
`runCustomPrepare` restores the script-modified ebuild. No new rollback path.

```go
// PatchCheck dry-runs every PATCHES entry against the unpacked primary source.
// Returns nil (optionally after a warn-and-skip) or an error naming each
// non-applying patch with the first lines of the tool output.
func PatchCheck(ei *ebuild.EbuildInfo, cfg *PrepareConfig) error
```

Steps inside `PatchCheck`:

1. **Parse `PATCHES`** — new exported `ebuild.ExtractPatches(raw) []string`
   in `internal/ebuild` (home of `extractVar`, `info.go:210`). Handles
   multi-line `PATCHES=( ...)`, quoted/bare entries, comments, and expansion
   via `BuildVariableMap` + `ExpandVariables` (`${FILESDIR}` → `<pkgdir>/files`).
   Reuse the shared multi-line extraction — **no fourth copy** (AGENTS rule).
   Entry resolution: `${FILESDIR}/x` or bare name found in `files/` →
   `files/x`; otherwise treat as S-relative (will fail the dry-run loudly).
2. **Resolve the primary source** from the expanded `SRC_URI`
   (`internal/ebuild/srcuri.go`, `ParseSrcUri` from plan 22a): the first entry
   whose local name equals the expanded `${P}` (covers the
   `url -> ${P}.tar.gz` rename), else the first `*.tar.{gz,xz}` / `*.zip`.
   Unresolvable → warn + skip.
3. **Ensure it is in DISTDIR** — if missing, download with `cfg.HTTPClient`
   (shared retry/infra), stream to `<name>.part`, atomic rename. Single
   DISTDIR through the chain (AGENTS rule).
4. **Unpack** to `os.MkdirTemp` via `tar -xf` through an injectable runner
   (package-level `var`, same pattern as `ManifestRunner`).
5. **Dry-run each patch**, mirroring epatch:
   - content contains `diff --git` → `git -C <tmp> apply --check -p1 <patch>`
   - else → `patch -d <tmp> -p1 --dry-run -s --batch -r <tmp>/rejects <patch>`
   (EAPI≥6 `PATCHES` applies via epatch at `-p1`; we match.)
6. **Report** — progress step `patches` with a `4/4 apply cleanly` summary;
   on failure, one error line per bad patch + first ~15 lines of tool output.

**Skip conditions (warn, never fail):** no `PATCHES`; primary source
unresolvable; live `9999` ebuilds; `.larry/config.yaml`
`patch_check: false` (new `PatchCheck *bool` on `larryconfig.Config`,
nil = enabled — same tri-state pattern as `Upstream.Check`).

**Wiring** — set `Prefetch` at the six `manifestRequest` sites
(`prepare.go:325`, `prepare.go:567`, `cargo.go:102`, `go.go:160`,
`npm.go:212`, `vendored.go:401`). Where a pipeline already owns the hook
(cargo, npm), compose: `PatchCheck` first (fail before the expensive
crate/npm fetch), then the existing prefetch.

### Tasks

- **T1 — `ebuild.ExtractPatches`.** Red: table-driven tests — single-line,
  multi-line, quoted, bare, inline comment, `${FILESDIR}` + `${PN}-${PV}`
  expansion, empty `PATCHES=()`, absent variable → nil. Green.
- **T2 — primary source resolution.** Red: fixtures incl. the ladybird
  `-> ${P}.tar.gz` rename, plain `${P}.tar.xz`, `.zip`, no-tarball SRC_URI
  (skip). Green.
- **T3 — fetch-to-DISTDIR.** Red: `httptest` — downloads when missing, skips
  when present, `.part` + rename, 404 → error (and, via the prefetch hook,
  Manifest restored — extend one existing `runManifest` failure test). Green.
- **T4 — unpack + dry-run.** Red: fixture tarball built in-test; clean patch
  passes; modified-context patch fails with the patch named; git-format patch
  via `git apply --check`; missing patch file → error. Green.
- **T5 — wiring + opt-out + progress.** Red: `prepareGeneric` and
  runCustomPrepare run the step (fake runner, fake ManifestRunner); typed
  pipelines compose after their prefetch; `patch_check: false` skips; skip
  conditions emit exactly one warning each. Green.
- **T6 — docs.** README prepare section gains the step; man page; the
  `CheckFilesdirPins` "consider an unversioned filename" warning gains a
  cross-reference to unversioning as the turn-key fix.

**Precondition:** 29a/29b/29c (lint baseline). **No new dependencies**
(`git`/`patch`/`tar` are external commands; the host has all three).

## Part B — overlay: `www-client/ladybird`

Work happens in `~/Developer/gentoo-overlay/`, one commit per item.

- **B1 — Unversion the patches (latest ebuild only).** Copy the four active
  patch files to unversioned names: `files/{icu-version,mimalloc-v3,
  cmake-no-third-party-warnings,cmake-no-python-venv}.patch`; rewrite `PATCHES`
  and its comment in `ladybird-2026.48.1-r2.ebuild`. The three older ebuilds
  and their version-pinned files are untouched (they still need them). This is
  what makes future bumps patch-free: `bump` copies the ebuild, the
  unversioned `files/` refs keep resolving, `CheckFilesdirPins` goes quiet.
  *(Optional, out of scope: migrate the old ebuilds too and delete the 9
  superseded files.)*
- **B2 — Drop `LADYBIRD_COMMIT`.** Delete the variable and its comment;
  `src_prepare` writes `echo "${PV}" > REVISION` (tag is the identity).
  **Risk:** if Ladybird's CMake expects a sha-shaped string for build stamps,
  `test --emerge` will show it; fallback is to keep a sha *only* in REVISION
  and nowhere else.
- **B3 — Rewrite `.larry/prepare.sh`** (bash, `set -euo pipefail`, uses
  `$EBUILD/$PN/$PV/$DISTDIR`; idempotent — rewrites lines only on change,
  uploads only missing assets):
  1. `LLVM_LIBC_PV`: fetch the pin from the tag —
     `raw.githubusercontent.com/LadybirdBrowser/ladybird/${PV}/Meta/CMake/vcpkg/overlay-ports/llvm-libc/vcpkg.json`,
     field `version-string` (verified 2026.48.1: `e541694…` = ebuild value);
     rewrite the line on change.
  2. `WUFFS_PV`: same pattern from `.../overlay-ports/wuffs/vcpkg.json`, field
     `version` (verified 2026.48.1: `0.3.5`); rewrite on change.
  3. Crates: `gh release view ${PN}` — if `${P}-crates.tar.xz` is absent,
     download the tag tarball to `$TMPDIR`, vendor the crates into the
     `cargo_home/gentoo` layout (verified: the tarball's single root is
     `cargo_home/gentoo/<crate>-<ver>/...` — plain `cargo vendor` output
     renamed), `gh release upload`.
  4. llvm-libc headers: only if step 1 changed the pin — download
     `github.com/llvm/llvm-project/archive/<sha>.tar.gz`, repack the
     `llvm-project-<sha>/libc/` tree as `llvm-libc/` (verified: the tarball is
     exactly that directory, hdr/include/shared/src), `gh release
     view|create ladybird-llvm-libc-${LLVM_LIBC_PV:0:7}`, upload.
  5. hsts json + ffmpeg tarballs: plain distfiles — nothing to do.
  6. Patches: nothing to do (B1 already unversioned them).
  The script must fail non-zero on any step so larry rolls back the ebuild.

**Precondition:** `gh` authenticated with release-write scope on
`bennypowers/gentoo-overlay`. ✅ Verified 2026-11-30: both overlay-ports paths
(`Meta/CMake/vcpkg/overlay-ports/…`), both pin values, both tarball layouts,
gh login (`bennypowers`, `repo` scope).

## Acceptance

1. Tier 1: `make test build lint` + full `golangci-lint` — no **new** issues.
2. `larry prepare www-client/ladybird` on the current `-r2` ebuild: script is
   a no-op (pins unchanged, assets present), dry-run reports
   `patches: 4/4 apply cleanly`, Manifest unchanged.
3. Negative: in a scratch copy of the overlay, mutate one patch's context →
   `larry prepare` fails naming the patch, the ebuild is byte-identical to
   before, the Manifest is byte-identical to before, exit code non-zero.
4. Next upstream tag: `larry bump www-client/ladybird` end-to-end, then
   `larry test --emerge www-client/ladybird` (human, long build).

## Verification log (2026-11-30)

1. **Tier 1** — `go test ./... -count=1`, `make build`, `make lint`,
   `golangci-lint run ./...`: all green, 0 lint issues.
2. **Positive** — `larry prepare www-client/ladybird/ladybird-2026.48.1-r2.ebuild
   --overlay ~/Developer/gentoo-overlay`: script no-op (pins unchanged, assets
   present), dry-run runs (4 patches vs `ladybird-2026.48.1-r2.tar.gz`), exit 0,
   ebuild and Manifest byte-identical before/after.
3. **Negative** — scratch overlay, corrupted a `-` line of
   `icu-version.patch`: `larry prepare` exits 1 with
   `patch dry-run failed for www-client/ladybird: patch icu-version.patch does
   not apply: exit status 1: 1 out of 1 hunk FAILED`; ebuild and Manifest
   byte-identical. (Note: corrupting an edge *context* line does NOT fail the
   dry-run — GNU patch's default fuzz 2 absorbs it, same as epatch at build
   time. Deleting-line corruption is the reliable negative.)
4. **Next upstream tag** — done 2026-11-30: `larry bump www-client/ladybird`
   on tag 2026.48.2 completed end-to-end (pins re-derived, crates asset
   vendored + uploaded, primary + crates in DISTDIR, patches dry-ran clean,
   Manifest gained the 48.2 DIST entries, commit `8a3d30e`). Two field bugs
   found and fixed along the way: `cargo vendor` does not accept
   `--destination` (positional `[path]` only — overlay prepare.sh), and the
   expander lacked bash's `%`/`%%`/`#`/`##` operators (larry `30359ec`,
   triggered by `LB_TAG="${PV%-r[0-9]*}"`). `larry test --emerge` remains
   the standing human gate.

Findings recorded while verifying:

- **Thin manifests** (`thin-manifests = true` in `metadata/layout.conf`) are
  the normal format for every repo on this system: DIST lines only, no
  FILES/AUX/EBUILD/MISC. An existing Manifest with "zero FILES lines" is not
  broken.
- **pkgcore (pkgdev) drops `-rN` revisions**: `VersionedCPV` parses
  `2026.48.1-r1` as version `2026.48.1`, colliding with the base ebuild.
  `pkgdev manifest` therefore never added DIST entries for the -r1/-r2
  ebuilds (they were never manifest-processed). Portage itself handles the
  ebuilds fine (thin-manifest fetch tolerates unlisted distfiles); the gap is
  pkgcore-only. Version bumps (no `-rN`) manifest normally.
- **GNU patch single-operand heuristic**: with exactly one file operand,
  `patch` treats it as the destination and reads the patch from stdin (silent
  exit 0 on empty stdin). `dryRunPatch` pipes patch content via stdin —
  verified manually both ways.
- Per-step completion is a `ProgressStep` with a summary message, not a
  `ProgressDone` (that event is the pipeline-wide completion signal; the TUI
  and the `--progress=json` channel both end on it).
