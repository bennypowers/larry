# 36 — Upstream TUI: sort key, startup ordering, in-place bump status

**Status:** ✅ complete (implemented, tested, lint-clean)

## What

`larry upstream --tui` (`internal/cli/upstream_tui.go`):

1. **Startup sort** — when the walk completes, `applyFilter` reorders the list
   by the active sort mode. Previously rows kept discovery order when the
   early plan list had pre-filled `visible`, so needs-update packages were
   buried mid-list.
2. **In-place bump status** — a successful bump no longer triggers anything;
   `applyBumpResult()` sets the bumped row's `Current` to the reported new
   version and recomputes its status against the known `Latest`
   (`internal/version.Compare`): equal → UP-TO-DATE, newer → AHEAD,
   lower → OUTDATED, no latest → unchanged. No rescan, no list shuffle.
3. **`s` sort keybinding** — cycles the table order:
   actionable (needs-update first, default) → status (urgency rank,
   name tiebreak) → name ↑ → name ↓. The cursor follows the selected
   package across re-sorts; the footer shows the active mode.

## Tests

`internal/cli/upstream_tui_test.go`:

- `TestUpstreamModel_StartupSortsNeedsUpdateFirst`
- `TestUpstreamModel_SortKeyCycles`
- `TestUpstreamModel_SortFooterShowsMode`
- `TestUpstreamModel_RefreshKeepsChosenSort`
- `TestUpstreamModel_BumpUpdatesStatusInPlace`
- `TestUpstreamModel_BumpToOlderVersionStaysOutdated`
- `TestUpstreamModel_BumpWithoutVersionLinesLeavesRowAlone`

Pre-existing stability tests still pass: a refresh is a stable sort, so a
list already satisfying the mode never shuffles.

## Verification

- `go test ./... -count=1` — clean
- `go vet ./internal/cli/` — clean
- `golangci-lint run ./internal/cli/` — 0 issues
