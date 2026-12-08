# Plan 47 — output plumbing: `internal/test`, `internal/git`, `cmd/larry`

**Status:** done
**Precondition:** none
**Pain point:** (review 2026-12, findings #19, #11-partial)

AGENTS.md CLI invariants: no subcommand prints with bare `fmt.Printf`
when `--quiet`/`--color` are supposed to apply. `internal/output` exists
with injectable writers precisely for this. Violations:

1. `internal/test/container.go` — dry-run "Would run: …" block and image
   freshness lines use bare `fmt.Printf` (lines 135, 410-479);
   `internal/test/local.go` uses bare `fmt.Println` for banner/summary
   spacing (262, 313, 321). Under `larry manage` (pipe mode) and
   `--quiet` these leak to the terminal / corrupt the NDJSON channel.
2. `internal/git/git.go:577-589` — `DebugReadAuthor` is a test helper that
   prints with `fmt.Printf` and has zero non-test callers. Dead code with
   side effects.
3. `cmd/larry/bump.go` correctly uses `cmd.OutOrStdout()` — keep that as
   the pattern; audit the rest of `cmd/larry` for stragglers while here.

## Design decisions

- `internal/test` functions take writers through their existing config
  structs (`ContainerConfig`, local config) — add `Stdout io.Writer` /
  `Stderr io.Writer` fields defaulting to `os.Stdout`/`os.Stderr`, rather
  than reaching for package-level globals in `internal/output`. The
  `larry test` CLI wires `cmd.OutOrStdout()`; `larry manage` wires the
  NDJSON-safe discard.
- Banner/blank-line spacing moves with the writers — no `fmt.Println()`
  left in the package.
- `DebugReadAuthor` deleted outright (its coverage, if any, moves to a
  non-printing test of `readGitAuthor`).

## Tasks (TDD — red first)

- [x] T1 `internal/test`: writer fields;
      `TestContainerPretend_WritesToConfiguredWriter` (bytes.Buffer gets
      the "Would run" block; `os.Stdout` untouched). Same for local
      banner/summary.
- [x] T2 `cmd/larry/test.go` wiring test through the existing `execCmd`
      harness: `--quiet` suppresses the pretend block.
- [x] T3 Delete `DebugReadAuthor`; `grep -rn "fmt.Print" internal/test
      internal/git cmd/larry | grep -v _test.go` → empty (or every hit
      justified in this file).

## Acceptance

- No bare `fmt.Print*` in `internal/test`, `internal/git`, `cmd/larry`
  outside `_test.go`.
- `go test ./... -count=1` green; lint clean.

## As-built notes

- `SyncImage` has no config struct, so it takes the writer as a trailing
  `out io.Writer` parameter (nil = `os.Stdout`), consistent with the
  config-struct fields elsewhere.
- Review fix: the `Stderr` field from the original design was dropped —
  nothing in the package writes to stderr (errors are returned; failure
  summaries go through the logger, which has its own injectable writer).
- CLI wiring: `testOutWriter(cmd)` in `cmd/larry/test.go` — `io.Discard`
  under `--quiet`, else `cmd.OutOrStdout()`. `larry manage` runs the child
  with piped stdout/stderr and its NDJSON progress channel on stderr, so
  child user output can no longer corrupt it.
- Existing `execCmd` tests that swapped `os.Stdout` to capture pretend
  output now read the harness buffer instead; `captureStdout` deleted.