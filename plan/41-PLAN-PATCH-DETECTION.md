# Plan 41 — Patch detection beyond PATCHES + `bump --verify-compile`

**Status:** in progress
**Pain point:** bumping a package that carries patch files. Plan 39 already
dry-runs every `PATCHES=(...)` entry (tar unpack + `patch --dry-run` /
`git apply --check`, abort before Manifest). But detection is
ebuild-array-only:

1. patches applied via `epatch`/`eapply` in `src_prepare` (common EAPI≤7
   style) are never checked;
2. patch files present in `files/` but referenced only indirectly (loops,
   variables, globs) are never checked;
3. compile verification (the expensive part) has no opt-in at bump time.

## Design decisions

- **No boolean dialog.** The dry-run is cheap (the primary distfile is
  downloaded by prepare anyway) and `bump` runs headless under
  `larry manage` over the NDJSON progress channel; a prompt would break
  that. Per-package opt-out already exists (`patch_check: false` in
  `.larry/config.yaml`).
- **Compile is opt-in:** new `larry bump --verify-compile` flag runs the
  local `ebuild <new-ebuild> clean fetch unpack compile` phases after
  prepare and before commit; failure aborts the bump (ebuild removed,
  multi-bump rolls back) exactly like a prepare failure.

## Detection heuristic (one owner: `internal/ebuild`)

New `ebuild.DetectPatchRefs(content, filesDir string) (entries []string, fromFS bool)`:

1. `PATCHES=(...)` entries (existing `ExtractPatches` — the one parser);
2. patch-looking (`.patch`/`.diff`) arguments of `epatch`/`eapply` lines,
   dequoted, flags (`-*`) skipped;
3. fallback (only when 1+2 are empty): `*.patch`/`*.diff` files under
   `files/`, sorted, returned relative — `fromFS=true`.

Merge 1+2 deduped, order preserved.

## PatchCheck semantics

- Entries from 1+2 (ebuild-referenced): **fatal** on failure — unchanged
  plan-39 behaviour.
- Entries from 3 (fs heuristic): **warn-and-continue**. An unreferenced
  file may be stale; a failed dry-run or an unfetchable distfile warns
  but never aborts prepare. Progress/log messages mark the fs scan.

## Tasks (TDD — red first)

- [x] T1 `internal/ebuild`: `TestDetectPatchRefs*` → implement.
- [x] T2 `internal/prepare`: fs-fallback tests (orphan patch warns,
      referenced patch still fatal, no-refs-no-files skips silently);
      rewire `PatchCheck` to `DetectPatchRefs`.
- [x] T3 `cmd/larry`: `--verify-compile` flag; post-prepare compile via
      `test.TestLocalWithConfig` (Compile phases), abort-before-commit on
      failure; multi-bump rolls back.
- [x] T4 Docs: `docs/commands.md`, `docs/man/larry-bump.1.md`, PLAN.md.

## Acceptance

- `go test ./... -count=1` green; `golangci-lint run ./...` clean.
- `larry bump --help` shows `--verify-compile`.
- Packages whose only patches live in `files/` (no PATCHES, no epatch)
  now get the dry-run as a warning-grade check.
