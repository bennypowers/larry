# Plan 40 — split ERROR out of UNKNOWN in upstream status

**Status: ✅ done**

## Background

Every `StatusUnknown` result was produced with a non-empty `Error`, collapsing
two different situations into one word:

- *static metadata gap* — no remote-id, no provider match, unparseable
  ebuild. Permanent; fix the package metadata. Retrying never helps.
- *resolution failure* — the provider was identified but fetching the latest
  version failed (Codeberg HTTP 503, GitHub API rate limit). Retry-worthy;
  may be fixed by auth (`GITHUB_TOKEN`) or by waiting for the outage.

The reason was only visible in the JSON `error` field, the interactive detail
pane, or `-v` — the STATUS column just said `UNKNOWN`. Real example from the
overlay: `games-util/joystickwake` and `sci-ml/radiance` (Codeberg 503) and
`sci-ml/magnitude` (GitHub rate limit + non-version-like tags) all read
UNKNOWN with no visible cause.

## Requirement

A distinct `ERROR` status (red, `"error"` JSON slug) for "provider identified
but version resolution failed". UNKNOWN keeps its meaning: the check could not
even be attempted. Both remain significant (shown by default).

## Design decisions

- `StatusError = 10`, appended after `StatusManual` — iota values of existing
  statuses are pinned by tests and must not shift.
- `internal/upstream/upstream.go`: only the two *runtime* failure sites flip
  to ERROR (fetch error; `could not resolve upstream version`). The static
  sites (identify failure, `no provider match`, `no remote-id found`,
  `no provider for %s`) stay UNKNOWN.
- JSON stays `schema_version: 1`: the slug is additive, and
  `StatusFromJSONName` maps unrecognized slugs to UNKNOWN, so an older larry
  reading newer output degrades gracefully.
- Colour: red (196), distinct from the UNKNOWN yellow (220). No HTTP-code
  extraction — the code already lives inside the error string
  ("…last error: HTTP 503"); colouring the status label is enough.
- `statusRank` (TUI sort): CHECK-TAG < ERROR < UNKNOWN < DEPRECATED < …
  (DEPRECATED moves below UNKNOWN — it is shown only with `-v` anyway).

## Tests (TDD — written red first)

- `output_test.go`: `TestStatusString` gains `{StatusError, "ERROR"}`;
  `TestStatusError_SignificantDistinctColour` (significant, colour ≠ UNKNOWN).
- `json_test.go`: `TestStatusJSONName` gains `{StatusError, "error"}`.
- `snapshot_test.go`: `TestStatusFromJSONNameRoundTrip` includes StatusError.
- `upstream_test.go`: iota pin `StatusError == 10`;
  `TestResolveOne_UnknownWithSource` → `TestResolveOne_ErrorWithSource`
  (fetch failure ⇒ ERROR + source populated);
  `TestResolveOne_StaticGapStaysUnknown` (no usable remote-id ⇒ UNKNOWN).
- `upstream_tui_test.go`: `TestStatusRank_ErrorUrgency` (CHECK-TAG < ERROR <
  UNKNOWN < DEPRECATED).

## Docs

- `docs/commands.md`: STATUS table row + full status table with ERROR/UNKNOWN
  semantics.
- `docs/man/larry-upstream.1.md`: OUTPUT section documents all statuses,
  ERROR vs UNKNOWN, and the JSON slugs.
- README: untouched (no status list there; keep it simple).

## Acceptance

1. `go test ./internal/upstream/ ./internal/cli/ ./cmd/...` green. (The
   pre-existing `internal/prepare` DNS failure in the sandbox is unrelated.)
2. `make lint` and `golangci-lint run` clean.
3. `larry upstream --overlay ~/Developer/gentoo-overlay --output json`:
   joystickwake/radiance/magnitude report `"status": "error"` with the
   provider error preserved in `"error"`.
4. Table output renders ERROR in red, distinct from UNKNOWN.
