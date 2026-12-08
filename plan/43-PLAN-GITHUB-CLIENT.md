# Plan 43 — `internal/github`: the one gh client

**Status:** done
**Precondition:** none (plan 45 T1 consumes this)
**Pain point:** (review 2026-12, findings #2, #3, #4, #7)

`internal/github/github.go` is nominally the gh CLI wrapper, but it is
mostly dead and buggy, while `internal/prepare/vendored.go` +
`internal/prepare/npm.go` hand-roll their own `gh release view/create/
upload` copies (already diverged: different `--json` flag sets).

Concrete defects in `github.Client`:

1. **`EnsureRelease` treats every failure of `gh release view` as
   "not found"** (`github.go:243-256`): auth failure, network error, or a
   missing `gh` binary falls through to `gh release create`, whose error
   masks the real cause.
2. **`UploadAsset` ignores its `clobber` parameter** — always passes
   `--clobber`; the doc comment promises skip-if-identical-SHA.
   `Asset.SHA256` is never populated (`ListReleaseAssets` even notes it
   can't get it from that call).
3. **Missing repo context:** `ListReleaseAssets` runs
   `gh release view <tag> --json assets` with no `--repo`/`-R`, so it
   resolves the repo from the *cwd* — wrong repo or hard failure whenever
   larry runs outside the target repo (its normal mode). `LatestRelease`
   (`gh api repos/...`) is fine; this one isn't.
4. Dead-or-duplicated exports: `DownloadSourceTarball` (filename hardcoded
   to `<repo>.tar.gz`), `GetTagCommit`, `EnsureRelease`, `UploadAsset`,
   `ListReleaseAssets` have zero production callers — the live code paths
   use the vendored.go copies.

## Design decisions

- `internal/github.Client` becomes the **only** place that builds `gh`
  argv. Plan 45 deletes the vendored.go/npm.go copies and calls this
  package.
- Not-found detection is one function: `ghReleaseNotFound(err)` — the
  stderr-sniffing predicate already proven in `vendored.go:225-234` moves
  here verbatim (with its test), and `EnsureRelease` only creates a
  release when that predicate matches. Any other error propagates.
- `UploadAsset` implements the documented contract: list assets with
  digests (`gh release view --json assets` returns `digest` per asset),
  compare local SHA-256 against the digest (algorithm-tagged `sha256:...`),
  skip on match, `--clobber` on mismatch, upload when absent. The
  `clobber bool` parameter is **deleted** — the contract is now automatic.
- Every method that touches a release takes `(owner, repo, tag)` and passes
  `-R owner/repo`. No cwd dependence, anywhere.
- `stripTagPrefix`/`versionStartsWithDigit` duplicated between
  `internal/github` and `internal/providers/github.go`: this plan does not
  touch them — plan 46 owns the prefix story.

## Tasks (TDD — red first)

- [x] T1 `internal/github/github_test.go` (StubRunner):
      `TestEnsureRelease_AuthErrorDoesNotCreate` — `gh release view` fails
      with an auth-flavored stderr → no `create` invoked, error returned.
      `TestEnsureRelease_NotFoundCreates` — existing happy path kept.
- [x] T2 `TestUploadAsset_DigestSkipClobber`: asset absent → upload;
      digest matches → no `upload` argv; digest differs → `--clobber`.
      `ListReleaseAssets` gains the `owner, repo` params and asserts `-R`
      in argv.
- [x] T3 Move `ghReleaseNotFound` + its table tests from `internal/prepare`
      into this package (exported as `IsNotFound`) — plan 45 re-imports.
- [x] T4 Dead-export sweep: `DownloadSourceTarball`, `GetTagCommit`,
      `GetLatestTag` — delete or wire (decide at execution; deletion is
      the default).

## Acceptance

- `go test ./internal/github/... -count=1` green; lint clean.
- `grep -rn 'exec.Command("gh"' internal cmd | grep -v _test.go` shows
  hits **only** in `internal/github` (after plan 45; before plan 45 the
  vendored copies remain — this plan alone does not remove them).