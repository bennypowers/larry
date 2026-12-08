# Plan 45 — `internal/prepare` (+ `cmd/larry/bump`): hardening

**Status:** ✅ done (2026-12)
**Precondition:** plan 43 (gh client consolidation) — done
**Pain point:** (review 2026-12, findings #7, #11, #12, #13, #14, #18, #20)

Seven separate defects in the prepare pipeline and its bump integration:

1. **gh duplication** — `vendored.go:238-290` (`ghReleaseViewExists`,
   `ghReleaseCreate`, `ghUploadAsset`) and `npm.go` re-implement
   `internal/github`'s release client with diverged flags. Plan 43 builds
   the one client; this plan deletes the copies.
2. **distdir bypass** — `npm.go:64-68` falls back to
   `getEnv("PORTAGE_DISTDIR")` when `cfg.Distdir == ""`, duplicating step
   4 of `config.ResolveDistdir` and skipping 1–3 and the never-empty
   guarantee. AGENTS.md: resolve once in `internal/config`, pass as a
   parameter.
3. **Single-ebuild manifest rule vs AGENTS.md** — `manifest.go`
   deliberately targets a single ebuild path (merge mode preserves sibling
   Manifest entries; staleness/missing-FILES fallbacks force full
   regeneration), while AGENTS.md says "never a single ebuild path". One
   of the two is stale.
4. **Sandbox env is a blacklist** — `sandboxEnv` strips ~11 dangerous vars
   and passes everything else through, including `GITHUB_TOKEN` and SSH
   agent sockets, to overlay `prepare.sh` scripts. New dangerous vars are
   exploitable by default.
5. **`.bak` collision** — `Backup` overwrites an existing `.bak`
   unconditionally; a crash mid-run plus a retry destroys the true
   original ebuild.
6. **Commit-failure leaves a dirty worktree** — `cmd/larry/bump.go`: if
   the final `CommitWithDir` fails, prepare's Manifest/ebuild mutations
   stay in the worktree (single-bump has no rollback; multi-bump does).
7. **`PrepareDir` double-reports** — writes errors to raw `os.Stderr`
   (`prepare.go:265`) *and* emits progress events; under a TUI this
   corrupts the screen the events are meant to own.

Plus dead helpers kept alive by tests only: `parsePVRaw` (recompiles its
regex per call), `isLiveVersion`, `isRevisionBump`, `verifyDistfiles`,
`extractDistfilesFromSRCURI`, `getEnv`, `BackupDir`.

## Design decisions

- gh copies deleted; `vendored.go`/`npm.go`/`go.go` call
  `github.Client` (plan 43). The `CmdRunner` seam stays — it's already
  injected via `PrepareConfig.Runner`.
- Empty `cfg.Distdir` in any pipeline entry point is a **hard error**
  (`fmt.Errorf("distdir unresolved")`). Callers in `cmd/larry` already
  resolve; tests set it explicitly. No env sniffing in the pipeline.
- **AGENTS.md is amended, not the code.** The single-ebuild merge path is
  load-bearing (sibling-version safety) and covered by tests; the AGENTS.md
  bullet predates it. Rewrite the bullet to state the current contract:
  target `category/package` for full runs; single-ebuild targeting is
  allowed only with the staleness/FILES fallbacks intact; `rm Manifest`
  happens only on the full-package path.
- `sandboxEnv` flips to a **whitelist**: `PATH` (system dirs), `HOME`,
  `USER`, `TMPDIR`/`TMP`/`TEMP`, `PN`/`PV`/`P`/`CATEGORY`/`EBUILD`/
  `DISTDIR`, `LARRY_*`, plus `http_proxy`/`https_proxy`/`NO_PROXY` and
  `GIT_*` credential helpers are the only inherited names. Existing
  overlay scripts (`gentoo-overlay/.larry/prepare.sh`, ladybird) are
  re-verified against the whitelist as the acceptance gate — a script
  that needs more gets it added explicitly, on the record.
- `Backup` refuses to clobber: if `<path>.bak` exists, return an error
  naming it (a stale `.bak` means a previous run died; the user decides).
- Single bump takes the same `before`-snapshot + `bump.Rollback` treatment
  as multi-bump: snapshot before prepare, roll back on prepare/verify/
  commit failure. `cmd/larry/bump.go` gains the snapshot; `internal/bump`
  needs no change.
- `PrepareDir` stderr write becomes logger-routed: `cfg.Log` when set,
  progress event always, raw stderr only when neither exists **and** not
  `UseTUI`.

## Tasks (TDD — red first)

- [x] T1 Delete `ghReleaseViewExists`/`ghReleaseCreate`/`ghUploadAsset`/
      `npmUploadAsset` wrappers; rewire `vendored.go`, `npm.go`, `go.go`
      to `github.Client`. Existing pipeline tests pass (recRunner adapted
      to the client's probe semantics; wrapper-argv tests deleted).
      `ListReleaseAssets` now reads empty `release view` output as "no
      assets reported" so stub runners keep working.
- [x] T2 `TestNpmPrepare_EmptyDistdirErrors` (+ same guard test for
      cargo/go/vendored/generic entry points); deleted the
      `PORTAGE_DISTDIR` fallback and `getEnv`. Message unified:
      `<pkg>: distdir unresolved`; dry-run stays exempt.
- [x] T3 `TestBackup_RefusesClobber` ✅, `TestBackup_Rollback` unchanged.
- [x] T4 `TestSandboxEnv_Whitelist`: injected secret (`GITHUB_TOKEN`,
      `SSH_AUTH_SOCK`) absent; whitelist names present. `larry prepare`
      re-run on the reference overlay's ladybird package: script no-op,
      ebuild+Manifest byte-identical (acceptance 2 of plan 39).
      Deviation (stricter): the plan listed "GIT_* credential helpers" as
      inheritable; no git credential helper is configured via an env var,
      and GIT_* (GIT_SSH_COMMAND, GIT_ASKPASS, GIT_CONFIG_*) enables
      arbitrary execution / config injection — none are inherited. Helpers
      configured under HOME (inherited) keep working; gh authenticates via
      ~/.config/gh.
- [x] T5 `cmd/larry/bump_rollback_test.go`: commit-step failure → worktree
      clean (Manifest + ebuild restored) for single bump. runBump now takes
      the before-snapshot before any mutation (parity with multi-bump) and
      rolls back on bump/prepare/verify/commit failure; commit goes through
      the `commitPkgDir` seam.
- [x] T6 `PrepareDir` routing test (TUI mode → no raw stderr) ✅ plus
      Log-routed and bare-CLI fallback cases; `reportPrepareDirError`.
- [x] T7 Deleted dead helpers (`parsePVRaw`, `isLiveVersion`,
      `isRevisionBump`, `verifyDistfiles`, `extractDistfilesFromSRCURI`,
      `getEnv`, `BackupDir`) + their tests-only coverage.
- [x] T8 Docs: AGENTS.md manifest bullet rewritten to the current contract;
      `docs/commands.md` prepare section notes the distdir requirement and
      the sandbox allowlist.

## Acceptance

- [x] `grep -rn 'exec.Command("gh"' internal cmd | grep -v _test.go` →
      only `internal/github/github.go` (the one client) remains; zero
      copies in `internal/prepare`.
- [x] `grep -rn "PORTAGE_DISTDIR" internal/prepare` → empty.
- [x] `go test ./... -count=1` green; `make lint` + `golangci-lint run ./...`
      clean; reference-overlay prepare still passes — ladybird script no-op,
      ebuild and Manifest byte-identical before/after, no `.bak` left,
      exit 0 (plan 39 acceptance 2).

## Verification log (2026-12)

1. Red first: all new tests failed against the old code (guard messages,
   clobber, whitelist secrets, raw-stderr-under-TUI, missing
   `commitPkgDir` seam, empty-assets parse error).
2. `go test ./... -count=1` — all packages green.
3. `make lint`, `golangci-lint run ./...` — 0 issues.
4. `./larry prepare www-client/ladybird/ladybird-2026.49.2.ebuild
   --overlay ~/Developer/gentoo-overlay` — exit 0; sha256 of ebuild and
   Manifest unchanged; `git status` clean; no `.bak` residue. gh ran
   authenticated through ~/.config/gh with no token env in the sandbox.