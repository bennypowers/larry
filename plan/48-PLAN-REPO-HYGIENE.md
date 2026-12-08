# Plan 48 — repo hygiene: junk fixtures, stray test package, dead-export sweep

**Status:** ✅ done (2026-12 execution)
**Precondition:** run last — plans 43-47 delete most of the dead code this
plan would otherwise inventory
**Pain point:** (review 2026-12, findings #6, #23, #11-residual)

1. **Committed junk in `internal/bump/`** — four files tracked by git that
   no test references (all current tests use `t.TempDir()`):
   - `${P}.tar.gz"??MYVAR="1.0.0-locked"??src_unpack()…-2.0.0.ebuild` —
     a fossil of an old test writing to CWD with an unquoted heredoc; the
     `${P}` and embedded quotes make it a hazard for any shell tooling
     walking the repo;
   - `example-2.0.0.ebuild`, `example2.0.0.ebuild`, `my-pkg-2.0.0.ebuild`.
2. **Root-level `containerfile_test.go`** is a `package main` with no
   non-test sources at the repo root — it works, but it tests logic that
   lives in `internal/test/container.go`, sits one directory from the
   13 MB `larry` binary, and confuses tooling.
3. **Dead exported API kept alive by tests.** `staticcheck` doesn't flag
   exported symbols, so the surface grows invisibly. After plans 43-47,
   re-inventory and finish the sweep (known residuals: `ebuild.ExtractVar`
   callers, `github.Client.Runner()` test seam, any `internal/bump`
   exports with no production caller).

## Design decisions

- `git rm` the junk fixtures; no replacement needed (tests are
  self-sufficient). Check `git log` for the commit that introduced the
  `${P}` file and note it here so the pattern isn't reintroduced.
- `containerfile_test.go` moves to `internal/test/containerfile_test.go`
  (package `test`), reading the Containerfile via a path relative to the
  test (`../../Containerfile.larry-test`) or a copied `testdata/`
  fixture — prefer testdata copy so the test doesn't depend on repo
  layout.
- Dead-export sweep rule: an exported symbol with zero non-test callers
  and no documented external-consumer story is deleted, tests included.
  Test-only helpers become unexported or move to the consuming package's
  test file.
- Guard against regression: add a tiny CI step (or Makefile target) that
  runs `go test ./...` from a clean clone — the `${P}` file could only
  appear if a test writes outside `t.TempDir()`; a `TestNoStrayWrites`
  can't catch historical damage, so instead: review any new test that
  calls `os.Create`/`WriteFile` without `t.TempDir()` in review.

## Tasks

- [x] T1 `git rm` the four junk files; record the introducing commit
      hash below.
- [x] T2 Move `containerfile_test.go` into `internal/test/` with a
      `testdata/` fixture copy; root `.go` file count → 0.
- [x] T3 Dead-export inventory (post-43..47): grep every exported func/type
      in `internal/` for non-test callers; delete or unexport. Record the
      list in this file as it's processed.
- [x] T4 PLAN.md + README consistency pass (subcommand table vs
      `larry --help` output).

### T1 findings

(introducing commit: `b189996` "plan: complete 07", 2026-09-17 — the same
commit added all four fixtures, including the `${P}` fossil whose filename
came from an unquoted heredoc writing to CWD. All four `git rm`'d; current
bump tests are self-sufficient via `t.TempDir()`.)

### T2 findings

Moved to `internal/test/containerfile_test.go` (package `test`), reading
`../../Containerfile.larry-test` — **not** a `testdata/` copy. A copy would
test a snapshot that drifts from the shipped Containerfile the production
loader (`findContainerfile`) actually reads — the Phase-1 anti-pattern of
asserting on something the production path never touches. `go test` always
runs with the package directory as CWD, so the relative path is
deterministic.

### T3 inventory

Method: AST scan of every exported declaration in `internal/`, classified by
non-test references (outside-package / same-package / test-only), verified
manually symbol-by-symbol. Sweep rule applied: zero non-test callers →
deleted (tests included) or unexported when it is a test seam.

**Deleted (production + tests):**

- `ebuild`: `DetectType`, `DetectTypeForce` (path-based chain; production
  only uses `DetectTypeFromInfo` — force is handled by `prepare.ForceType`);
  the whole `portageq.go` wrapper (`PortageQ`, `NewPortageQ`, `PortageTree*`,
  `EnvVar`, `EnvVarForPkg`, `GetRepoPath`, `HasPortageq`, `HasEbuild`,
  `ValidateTools`, `ErrPortageqNotFound`, `ErrOverlayUnavailable`) — zero
  production callers; `ResolveSRCURIWithVars`, `ResolveNpmDistfile`, and the
  then-orphaned `splitSRCURI`/`resolveMirror` helpers (production resolves
  through `ParseSrcUri` + `IsNpmRegistryURL`; Portage itself resolves
  `mirror://` at fetch time)
- `git`: `Unmodified` re-export, `LatestCommit`, `CommitByTag`, `HasRemote`,
  `GetRemote`, `ResolveTag` (its only production caller was `CommitByTag`)
- `github`: `GetLatestTag` — plan 43 kept it for the providers caller; that
  caller turned out to be `FetchLatestVersionWithRepo`, itself dead, so the
  chain went with it
- `httpclient`: `NewClientForProvider`, `ParseRateHeaders`
- `larryconfig`: `HasConfig`, `ReadPrepareScript`
- `output`: `ColorHelper.Cyan/Green/Hyperlink`, `Logger.Infof`
- `provider`: the entire factory machinery — `Factory`, `RegisterFactory`,
  `ResolveFactory`, the `factories` map and `Resolve`'s factory branch
  (nothing ever registered a factory; registry tests rewritten to `Register`)
- `providers`: `ProviderTypes`, `ResolveRemoteIdFromURL`,
  `FetchLatestVersionWithRepo`, `NewGitHubProviderWithClient` (zero callers
  anywhere)
- `ratelimit`: `NewRateLimiterForProvider` + the transitively dead
  `ConfigForProvider`/`PerProviderDelay`/`ProviderDelays` chain (per-provider
  delay tuning was never wired into production — noted, not re-wired),
  `AllowPerHost`, `DoNonBlocking`, `StopAll`
- `remoteid`: `ParseRemoteId`, `FindUpstreamURL`, `HasRemoteIds`
- `test`: `StepPending` (iota renumbered so the zero value stays "unset")
- `upstream`: `ScanDependencies` + its sole-caller `discoverDependencyNodes`
  (the live dep walk in `RunWithTargets` uses `appendDependencyNodes`
  directly — this was the Phase-1 "tested helper with zero production
callers" anti-pattern); `DeprecatedInfo.IsDeprecated`
- `version`: `Less`
- `cli`: accessors `ActionLines`, `ActionSteps`, `ActionErr`,
  `SelectionCount` (test-only; tests read the fields directly)

**Unexported (test seams, same-package tests):**

- `providers`: `newGitLabProviderWithClient`, `newNpmProviderWithClient`,
  `newPyPIProviderWithClient`, `newCodebergProviderWithClient`,
  `newSourceHutProviderWithClient`
- `importcmd`: `ImportLogger.messages` (was `Messages`)

**Kept (documented external-consumer story):**

- `exit.ExitError.Unwrap` — stdlib `errors.Is/As` unwrap contract; the
  method name must stay exported
- `github.StubRunner` / `NewStubRunner` (`testutil.go`) — deliberate
  non-test-file seam for external test packages (67 test references)
- Known residuals from the review resolved before the sweep: `ebuild.ExtractVar`
  and `github.Client.Runner()` both have live production callers
  (`ebuild/info.go`, `prepare/{go,cargo}.go`); no `internal/bump` export
  lacks a production caller

### T4 findings

README command table listed bare `larry` for the interactive session; the
subcommand is `larry manage` (bare `larry` opens manage only on a TTY,
otherwise prints help — `docs/commands.md` already documents this
correctly). Table + Quick Start updated; all other rows match
`larry --help` (including `larry test sync`).

## Acceptance

- `git ls-files internal/bump` → only `bump.go`, `bump_test.go`,
  `rollback.go`, `rollback_test.go`.
- No `.go` files at the repo root.
- `go test ./... -count=1` green; lint clean.