# Plan 44 — `internal/ebuild` + `internal/upstream`: one parser, one variable map

**Status:** done
**Precondition:** none
**Pain point:** (review 2026-12, findings #8, #9, #21, #22, #11-partial)

AGENTS.md: *"One parser, in `internal/atom`. One variable expander,
`internal/ebuild.ExpandVariables`."* Today there are **three** ebuild-info
extractors and **two** assignment scanners:

1. `internal/ebuild/info.go` `ParseEbuildInfo` — shells out to
   `ebuild <path> info`, parses `KEY=value` output with `keyLineRe`, then
   merges with `ParseEbuildFromFile` because `ebuild info` truncates
   multi-line `SRC_URI`.
2. `internal/ebuild.ParseEbuildFromFile` — the native file parser.
3. `internal/upstream.ParseEbuildInfo` — a *fourth* field extractor
   (`extractVar` at `upstream.go:217`, multiline-aware) plus its own
   `expandVar` (`upstream.go:258`) that handles exactly four hardcoded
   `${PN…}` patterns instead of calling the shared expander.

Variable maps: `internal/upstream.npmVarMap` (`upstream.go:1359`, marked
`TODO(plan 20)`) rescans assignments with `npmAssignRe`, which requires the
closing quote at end-of-line — so it **disagrees** with
`ebuild.BuildVariableMap`'s `assignRe` on any line with trailing content.
This is precisely the "two maps silently leak literal `${...}`" failure
mode AGENTS.md forbids.

Also in this package pair:

- `srcuri.go:486` `splitSRCURI`: `strings.ReplaceAll(uri, "\\\\n", " ")`
  replaces a literal backslash-backslash-`n` — a sequence that appears in
  no real ebuild. Either a mangled intent or dead weight.
- `resolveMirror` (`srcuri.go:459-478`) mappings look wrong for two of
  five schemes: `mirror://pypi/` → `files.pythonhosted.org/packages/…`
  (the real mirror layout is `packages/source/…`) and `mirror://kernel/`
  → `https://kernel.org/` (Portage uses
  `https://www.kernel.org/pub/linux/kernel/…`).
- `SRCURIVars` and `ResolveSRCURI` have zero production callers.

## Design decisions

- **Native parsing wins.** `ebuild.ParseEbuildFromFile` becomes the single
  implementation. The `ebuild <path> info` subprocess and `parseInfoOutput`
  are deleted: PN/PV/PF/Category already come from `atom.ParseEbuildPath`
  (the filename is the source of truth per AGENTS.md), and the merge logic
  exists only to paper over `ebuild info`'s truncation. This also removes
  a subprocess dependency from every `prepare`/`upstream` run.
- `upstream.ParseEbuildInfo` becomes a thin alias delegating to
  `ebuild.ParseEbuildFromFile` (kept exported — `prepare.PrepareFromFile`
  and tests call it through this package). `extractVar`, `expandVar`, and
  the DEPEND-expansion block move into the ebuild package if not already
  covered by its tests; the four-pattern `expandVar` dies —
  `ebuild.ExpandVariables` is a superset.
- `npmVarMap` and `npmAssignRe` deleted; call sites use
  `ebuild.BuildVariableMap`. Where the end-of-line anchor mattered (it
  shouldn't), the shared `assignRe` behavior is the corrected behavior;
  any golden that changes gets re-blessed with a comment.
- `splitSRCURI`: drop the `\\\\n` line unless a fixture justifies it
  (grep `testdata/` first). Keep the `\\\n` continuation join.
- `resolveMirror`: fix pypi and kernel against Portage's actual mirror
  definitions (`gentoo-overlay` reference + `mirror://gentoo` docs), one
  table-driven test per scheme. If a scheme can't be verified, it returns
  an error instead of a guessed URL — a wrong mirror URL 404s silently
  downstream.
- Delete `SRCURIVars` + `ResolveSRCURI` (+ tests). `ResolveSRCURIWithVars`
  survives if it has callers; verify.

## Tasks (TDD — red first)

- [x] T1 `internal/ebuild/info_test.go`: port the existing upstream
      parser tests (`multi-line SRC_URI`, `MY_P` refs) onto
      `ParseEbuildFromFile`; implement delegation; delete `ebuild info`
      exec + `parseInfoOutput` + `keyLineRe`.
- [x] T2 `internal/upstream`: `npmVarMap` deletion; `extractNpmNameFromSRCURI`
      switched to `ebuild.BuildVariableMap`; upstream goldens re-blessed.
- [x] T3 `TestSplitSRCURI`: `\\\\n` behavior pinned or removed.
- [x] T4 `TestResolveMirror` table: npm, pypi (source path), sourceforge,
      kernel, unknown-scheme error. Verify pypi/kernel URLs against the
      reference overlay's fetches before locking them in.
- [x] T5 Dead-export deletion (`SRCURIVars`, `ResolveSRCURI`,
      `expandVar`, `extractVar`) + their tests.

## Acceptance

- `grep -rn "exec.Command(\"ebuild\"" internal | grep -v _test.go` → only
  `internal/prepare` patch-check / `internal/test` phase runs (the
  `ebuild info` call is gone).
- One `ParseEbuildInfo`-shaped API surface; `go test ./... -count=1`
  green; lint clean.