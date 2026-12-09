package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bennypowers.dev/larry/internal/upstream"

	tea "github.com/charmbracelet/bubbletea"
)

func newModelForTest(t *testing.T, showAll bool) (*UpstreamModel, *bytes.Buffer) {
	t.Helper()
	theme, _ := themeForTest(false, false)
	m := NewUpstreamModel(UpstreamModelOptions{
		Context: context.Background(),
		Fetch: func(context.Context, func(upstream.Progress)) ([]upstream.UpstreamResult, error) {
			return nil, nil
		},
		ShowAll: showAll,
		Theme:   theme,
		Overlay: "/tmp/overlay",
	})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m, nil
}

func sampleResults() []upstream.UpstreamResult {
	return []upstream.UpstreamResult{
		{
			Package: "dev-util/alpha", Current: "1.0.0", Latest: "1.1.0",
			Status: upstream.StatusOutdated,
			Source: upstream.SourceInfo{Label: "GitHub:acme/alpha", URL: "https://github.com/acme/alpha"},
		},
		{
			Package: "dev-util/dep", Current: "2.0.0", Latest: "2.0.0",
			Status: upstream.StatusUpToDate, Depth: 1,
			Source: upstream.SourceInfo{Label: "GitHub:acme/dep", URL: "https://github.com/acme/dep"},
		},
		{
			Package: "dev-util/broken", Current: "3.0.0",
			Status: upstream.StatusUnknown,
			Source: upstream.SourceInfo{},
			Error:  "no provider match",
		},
	}
}

// TestStatusRank_ErrorUrgency — ERROR sorts above UNKNOWN (it means a check
// was attempted and failed: retry or fix auth) and below CHECK-TAG, matching
// how much a human wants to act on each status.
func TestStatusRank_ErrorUrgency(t *testing.T) {
	if statusRank(upstream.StatusCheckTag) >= statusRank(upstream.StatusError) {
		t.Error("CHECK-TAG must rank above ERROR")
	}
	if statusRank(upstream.StatusError) >= statusRank(upstream.StatusUnknown) {
		t.Error("ERROR must rank above UNKNOWN")
	}
	if statusRank(upstream.StatusUnknown) >= statusRank(upstream.StatusDeprecated) {
		t.Error("UNKNOWN must rank above DEPRECATED")
	}
}

func TestUpstreamModel_InitialViewShowsSpinner(t *testing.T) {
	m, _ := newModelForTest(t, false)
	view := m.View()
	if !strings.Contains(view, "Checking upstream") {
		t.Errorf("initial view = %q, want a checking message", view)
	}
}

func TestUpstreamModel_InitReturnsCommand(t *testing.T) {
	m, _ := newModelForTest(t, false)
	if m.Init() == nil {
		t.Error("Init() = nil, want a batch command")
	}
}

func TestUpstreamModel_DoneRendersTable(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	view := m.View()
	for _, want := range []string{"dev-util/alpha", "dev-util/dep", "OUTDATED", "UP-TO-DATE", "  dev-util/dep"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
}

func TestUpstreamModel_ShowAllFilter(t *testing.T) {
	m, _ := newModelForTest(t, false)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	view := m.View()
	if strings.Contains(view, "dev-util/dep") {
		t.Errorf("default view showed an UP-TO-DATE row:\n%s", view)
	}
	if !strings.Contains(view, "dev-util/alpha") {
		t.Errorf("default view hid the significant row:\n%s", view)
	}

	mAll, _ := newModelForTest(t, true)
	mAll.Update(upstreamDoneMsg{Results: sampleResults()})
	if !strings.Contains(mAll.View(), "dev-util/dep") {
		t.Errorf("ShowAll view hid the UP-TO-DATE row:\n%s", mAll.View())
	}
}

func TestUpstreamModel_DoneError(t *testing.T) {
	m, _ := newModelForTest(t, false)
	m.Update(upstreamDoneMsg{Err: errors.New("walk exploded")})
	if m.Err() == nil || !strings.Contains(m.Err().Error(), "walk exploded") {
		t.Errorf("Err() = %v", m.Err())
	}
	if !strings.Contains(m.View(), "walk exploded") {
		t.Errorf("view does not show the error:\n%s", m.View())
	}
}

func TestUpstreamModel_Keybindings_Quit(t *testing.T) {
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'q'}},
		{Type: tea.KeyEsc},
		{Type: tea.KeyCtrlC},
	} {
		m, _ := newModelForTest(t, false)
		m.Update(key)
		if !m.Quitting() {
			t.Errorf("%v did not quit", key)
		}
	}
}

func TestUpstreamModel_Keybindings_Navigate(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if got := m.Selected(); got != 1 {
		t.Errorf("after down Selected() = %d, want 1", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if got := m.Selected(); got != 2 {
		t.Errorf("after j Selected() = %d, want 2", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if got := m.Selected(); got != 1 {
		t.Errorf("after up Selected() = %d, want 1", got)
	}
}

func TestUpstreamModel_ScrollToBottom(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if got, want := m.Selected(), len(sampleResults())-1; got != want {
		t.Errorf("after end Selected() = %d, want %d", got, want)
	}
}

func TestUpstreamModel_DetailToggle(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	if strings.Contains(m.View(), "https://github.com/acme/alpha") {
		t.Fatal("detail visible before toggling")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	view := m.View()
	if !strings.Contains(view, "https://github.com/acme/alpha") {
		t.Errorf("detail toggle did not show the source URL:\n%s", view)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if strings.Contains(m.View(), "https://github.com/acme/alpha") {
		t.Errorf("detail did not hide on second toggle:\n%s", m.View())
	}
}

func TestUpstreamModel_FetchingShowsPlanAndSpinners(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamProgressMsg(upstream.Progress{
		Total: 2,
		Plan: []upstream.PlanEntry{
			{
				Package: "app-shells/alpha", Current: "1.0.0",
				Source: upstream.SourceInfo{Label: "GitHub:acme/alpha", URL: "https://github.com/acme/alpha"},
			},
			{Package: "app-shells/dep", Current: "2.0.0", Depth: 1},
		},
	}))
	view := m.View()
	for _, want := range []string{"Checking upstream packages", "0/2", "PACKAGE", "app-shells/alpha", "1.0.0", "  app-shells/dep"} {
		if !strings.Contains(view, want) {
			t.Errorf("fetching view missing %q:\n%s", want, view)
		}
	}
	if lines := strings.Split(view, "\n"); len(lines) != 30 {
		t.Errorf("fetching view has %d lines, want 30", len(lines))
	}

	m.Update(upstreamProgressMsg(upstream.Progress{
		Package: "app-shells/alpha",
		Done:    1,
		Total:   2,
		Result: &upstream.UpstreamResult{
			Package: "app-shells/alpha", Current: "1.0.0", Latest: "2.0.0",
			Status: upstream.StatusOutdated,
		},
	}))
	view = m.View()
	if !strings.Contains(view, "OUTDATED") || !strings.Contains(view, "1/2") {
		t.Errorf("live row missing after result:\n%s", view)
	}
}

func TestUpstreamModel_ProgressMessage(t *testing.T) {
	m, _ := newModelForTest(t, false)
	m.Update(upstreamProgressMsg(upstream.Progress{Package: "dev-util/alpha", Done: 1, Total: 3}))
	if !strings.Contains(m.View(), "1/3") {
		t.Errorf("view = %q, want checked 1/3", m.View())
	}
}

func TestUpstreamModel_WindowResize(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	for _, size := range []tea.WindowSizeMsg{{Width: 120, Height: 40}, {Width: 20, Height: 6}} {
		m.Update(size)
		_ = m.View()
	}
}

func TestUpstreamModel_ActionableRowsSortFirst(t *testing.T) {
	results := []upstream.UpstreamResult{
		{Package: "app/uptodate", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/outdated", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
		{Package: "app/live", Current: "9999 (live)", Status: upstream.StatusLive},
		{Package: "app/newer", Current: "3.0.0", Latest: "3.1.0", Status: upstream.StatusNewerTag},
	}
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: results})

	want := []string{"app/outdated", "app/newer", "app/uptodate", "app/live"}
	if len(m.visible) != len(want) {
		t.Fatalf("visible rows = %d, want %d", len(m.visible), len(want))
	}
	for i, pkg := range want {
		if m.visible[i].Package != pkg {
			t.Errorf("visible[%d] = %q, want %q", i, m.visible[i].Package, pkg)
		}
	}
	if got := m.visible[m.Selected()].Package; got != "app/outdated" {
		t.Errorf("cursor starts on %q, want the first actionable row", got)
	}
}

func TestUpstreamModel_RefreshKeepsSelectedPackage(t *testing.T) {
	first := []upstream.UpstreamResult{
		{Package: "app/alpha", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
		{Package: "app/beta", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
	}
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: first})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if got := m.selectedPackage(); got != "app/beta" {
		t.Fatalf("cursor on %q, want app/beta", got)
	}

	// Refresh; beta is now up to date and sorts below the remaining actionable
	// row, but the cursor must follow the package, not the index.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	m.Update(upstreamDoneMsg{Results: []upstream.UpstreamResult{
		{Package: "app/beta", Current: "2.0.0", Latest: "2.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/alpha", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
	}})
	if got := m.selectedPackage(); got != "app/beta" {
		t.Errorf("after refresh cursor on %q, want app/beta", got)
	}
}

func TestUpstreamModel_NoRescanAfterSuccessfulBump(t *testing.T) {
	m := actionModel(t, UpstreamActions{Bump: func(context.Context, string, func(string), func(ActionProgress)) error {
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)

	if m.state == upstreamFetching {
		t.Error("successful bump started a rescan; the table should stay put")
	}
	view := m.View()
	if strings.Contains(view, "Checking upstream") {
		t.Errorf("view after successful bump is rescanning:\n%s", view)
	}
	if !strings.Contains(view, "dev-util/alpha") {
		t.Errorf("table disappeared after successful bump:\n%s", view)
	}
}

func TestUpstreamModel_StableOrderWhenRowBecomesDone(t *testing.T) {
	m, _ := newModelForTest(t, true)
	first := []upstream.UpstreamResult{
		{Package: "app/alpha", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/beta", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
		{Package: "app/gamma", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
	}
	m.Update(upstreamDoneMsg{Results: first})
	// showAll: actionable rows first, discovery order within each block.
	want := []string{"app/beta", "app/alpha", "app/gamma"}
	for i, pkg := range want {
		if m.visible[i].Package != pkg {
			t.Fatalf("initial visible[%d] = %q, want %q", i, m.visible[i].Package, pkg)
		}
	}

	// beta was bumped and is now up to date; it must keep its position
	// instead of shuffling into the trailing block.
	m.Update(upstreamDoneMsg{Results: []upstream.UpstreamResult{
		{Package: "app/alpha", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/beta", Current: "2.0.0", Latest: "2.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/gamma", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
	}})
	for i, pkg := range want {
		if m.visible[i].Package != pkg {
			t.Errorf("after refresh visible[%d] = %q, want %q (order must be stable)", i, m.visible[i].Package, pkg)
		}
	}
}

func TestUpstreamModel_ColumnsFitContent(t *testing.T) {
	results := []upstream.UpstreamResult{{
		Package: "dev-util/alpha", Current: "0.11.0", Latest: "0.11.3",
		Status: upstream.StatusOutdated,
		Source: upstream.SourceInfo{Label: "GitHub:bennypowers/a-very-long-repository-name"},
	}}
	m, _ := newModelForTest(t, true)
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 30})
	m.Update(upstreamDoneMsg{Results: results})
	view := m.View()
	if !strings.Contains(view, "OUTDATED") {
		t.Errorf("status column truncated:\n%s", view)
	}
	if strings.Contains(view, "bennypowers/a-very-long-repository-name") {
		t.Errorf("source should truncate before other columns:\n%s", view)
	}
	if !strings.Contains(view, "…") {
		t.Errorf("source was not truncated with an ellipsis:\n%s", view)
	}
}

func TestUpstreamModel_FooterSitsOnLastLine(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	lines := strings.Split(m.View(), "\n")
	if len(lines) != 30 {
		t.Errorf("view has %d lines, want 30 (terminal height):\n%s", len(lines), m.View())
	}
	last := lines[len(lines)-1]
	if !strings.Contains(last, "q: quit") {
		t.Errorf("last line = %q, want the key help footer", last)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // open the detail pane
	lines = strings.Split(m.View(), "\n")
	if len(lines) != 30 {
		t.Errorf("with detail, view has %d lines, want 30", len(lines))
	}
	if !strings.Contains(lines[len(lines)-1], "q: quit") {
		t.Errorf("with detail, last line = %q, want the footer", lines[len(lines)-1])
	}
}

func TestUpstreamModel_ColorDisabledNoANSI(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	if view := m.View(); strings.Contains(view, "\x1b[") {
		t.Errorf("colour-disabled model emitted ANSI:\n%q", view)
	}
}

func actionModel(t *testing.T, actions UpstreamActions) *UpstreamModel {
	t.Helper()
	theme, _ := themeForTest(false, false)
	m := NewUpstreamModel(UpstreamModelOptions{
		Context: context.Background(),
		Fetch: func(context.Context, func(upstream.Progress)) ([]upstream.UpstreamResult, error) {
			return nil, nil
		},
		ShowAll: true,
		Theme:   theme,
		Overlay: "/tmp/overlay",
		Actions: actions,
	})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	return m
}

func drainCmd(t *testing.T, m *UpstreamModel, cmd tea.Cmd) {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		if msg == nil {
			return
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			return // batch commands are not executed by direct model tests
		}
		_, next := m.Update(msg)
		cmd = next
	}
}

func TestUpstreamModel_ActionConfirmation(t *testing.T) {
	called := false
	m := actionModel(t, UpstreamActions{Bump: func(context.Context, string, func(string), func(ActionProgress)) error {
		called = true
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	if view := m.View(); !strings.Contains(view, "Run bump") {
		t.Errorf("view missing confirmation prompt:\n%s", view)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if called {
		t.Error("action ran after declining confirmation")
	}
	if strings.Contains(m.View(), "Run bump") {
		t.Error("confirmation prompt stayed after declining")
	}
}

func TestUpstreamModel_RunsAction(t *testing.T) {
	var calledPkg string
	var lines []string
	m := actionModel(t, UpstreamActions{Prepare: func(_ context.Context, pkg string, onLine func(string), _ func(ActionProgress)) error {
		calledPkg = pkg
		onLine("prepared " + pkg)
		onLine("committed")
		return nil
	}})

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)

	if calledPkg != "dev-util/alpha" {
		t.Errorf("action ran for %q, want dev-util/alpha", calledPkg)
	}
	lines = m.actionLines
	if len(lines) != 2 || !strings.Contains(lines[0], "prepared dev-util/alpha") {
		t.Errorf("action lines = %v", lines)
	}
	// A successful non-bump action refreshes the table.
	if !strings.Contains(m.View(), "Checking upstream") {
		t.Errorf("view after successful action:\n%s", m.View())
	}
}

func TestUpstreamModel_ActionError(t *testing.T) {
	m := actionModel(t, UpstreamActions{Test: func(context.Context, string, TestOptions,
		func(string), func(ActionProgress)) error {
		return errors.New("test failed")
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(t, m, cmd)
	if m.actionErr == nil || !strings.Contains(m.actionErr.Error(), "test failed") {
		t.Errorf("ActionErr() = %v", m.actionErr)
	}
	if !strings.Contains(m.View(), "test failed") {
		t.Errorf("view does not show the action error:\n%s", m.View())
	}
}

func TestUpstreamModel_TestOptionsPrompt(t *testing.T) {
	var got TestOptions
	m := actionModel(t, UpstreamActions{Test: func(_ context.Context, _ string, opts TestOptions,
		_ func(string), _ func(ActionProgress)) error {
		got = opts
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	view := m.View()
	for _, want := range []string{"Test dev-util/alpha", "compile", "phases", "use"} {
		if !strings.Contains(view, want) {
			t.Errorf("test options view missing %q:\n%s", want, view)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	for _, r := range "fetch unpack" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(t, m, cmd)
	if got.Mode != "phases" {
		t.Errorf("Mode = %q, want phases", got.Mode)
	}
	if strings.Join(got.Phases, " ") != "fetch unpack" {
		t.Errorf("Phases = %v, want fetch unpack", got.Phases)
	}
}

func TestUpstreamModel_ProgressAppendsUnknownSteps(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.applyActionProgress(ActionProgress{Step: "prepare", State: ActionStepRunning})
	m.applyActionProgress(ActionProgress{Step: "manifest", State: ActionStepRunning})
	m.applyActionProgress(ActionProgress{Done: true})

	steps := m.actionSteps
	if len(steps) != 2 {
		t.Fatalf("steps = %+v, want prepare and manifest", steps)
	}
	for _, step := range steps {
		if step.state != ActionStepDone {
			t.Errorf("%s state = %v, want done on overall completion", step.name, step.state)
		}
	}
}

func TestUpstreamModel_RunningActionKeepsTableVisible(t *testing.T) {
	release := make(chan struct{})
	m := actionModel(t, UpstreamActions{Bump: func(_ context.Context, _ string,
		_ func(string), _ func(ActionProgress)) error {
		<-release
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	defer func() {
		close(release)
		_ = cmd
	}()

	m.applyActionProgress(ActionProgress{Steps: []string{"bump", "prepare", "commit"}})
	m.applyActionProgress(ActionProgress{Step: "bump", State: ActionStepDone})
	m.applyActionProgress(ActionProgress{Message: "manifest"})

	view := m.View()
	for _, want := range []string{"PACKAGE", "dev-util/alpha", "✓ bump", "▸ prepare", "manifest", "────", "esc: cancel action"} {
		if !strings.Contains(view, want) {
			t.Errorf("running view missing %q:\n%s", want, view)
		}
	}
	if lines := strings.Split(view, "\n"); len(lines) != 30 {
		t.Errorf("running view has %d lines, want 30", len(lines))
	}

	m.appendActionLine("working")
	m.appendActionLine("!!! prepare failed: network unreachable")
	view = m.View()
	if !strings.Contains(view, "!!! prepare failed: network unreachable") {
		t.Errorf("error line not surfaced in the pane:\n%s", view)
	}
	if lines := strings.Split(view, "\n"); len(lines) != 30 {
		t.Errorf("view with error has %d lines, want 30", len(lines))
	}
}

func TestUpstreamModel_BumpOutputFoldedIntoSummary(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.actionLines = nil
	m.appendActionLine("Bumped: dev-util/foo/foo-2.0.ebuild")
	m.appendActionLine("  Package:     foo")
	m.appendActionLine("  Old version: 1.0")
	m.appendActionLine("  New version: 2.0")

	if len(m.actionLines) != 0 {
		t.Errorf("bump header lines leaked into the log: %v", m.actionLines)
	}
	if m.actionDetail != "1.0 → 2.0" {
		t.Errorf("actionDetail = %q, want 1.0 → 2.0", m.actionDetail)
	}
	strip := m.actionDetailStrip()
	if !strings.Contains(strip, "1.0") || !strings.Contains(strip, "2.0") {
		t.Errorf("detail strip = %q, want the version transition", strip)
	}
}

func TestUpstreamModel_DetailShowsOverlayVersionsAndPrune(t *testing.T) {
	overlay := t.TempDir()
	pkgDir := filepath.Join(overlay, "app-shells", "alpha")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0", "1.1.0", "9999"} {
		if err := os.WriteFile(filepath.Join(pkgDir, "alpha-"+v+".ebuild"), []byte("EAPI=8\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m, _ := newModelForTest(t, true)
	m.overlay = overlay
	m.Update(upstreamDoneMsg{Results: []upstream.UpstreamResult{{
		Package: "app-shells/alpha", Current: "1.1.0", Latest: "1.2.0",
		Status: upstream.StatusOutdated,
	}}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	view := m.View()
	for _, want := range []string{"details", "In overlay:", "1.1.0", "9999", "autoprune off", "x remove 1 older"} {
		if !strings.Contains(view, want) {
			t.Errorf("detail view missing %q:\n%s", want, view)
		}
	}
	if lines := strings.Split(view, "\n"); len(lines) != 30 {
		t.Errorf("detail view has %d lines, want 30", len(lines))
	}
}

func TestUpstreamModel_PruneOlderKeepsNewestAndLive(t *testing.T) {
	overlay := t.TempDir()
	pkgDir := filepath.Join(overlay, "app-shells", "alpha")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0", "1.1.0", "9999"} {
		if err := os.WriteFile(filepath.Join(pkgDir, "alpha-"+v+".ebuild"), []byte("EAPI=8\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m, _ := newModelForTest(t, true)
	m.overlay = overlay
	if got := m.prunableCount(m.overlayEbuilds("app-shells/alpha")); got != 1 {
		t.Errorf("prunableCount = %d, want 1", got)
	}

	removed, err := m.pruneOlder("app-shells/alpha")
	if err != nil {
		t.Fatalf("pruneOlder: %v", err)
	}
	if len(removed) != 1 || removed[0] != "alpha-1.0.0.ebuild" {
		t.Errorf("removed = %v, want alpha-1.0.0.ebuild", removed)
	}
	remaining := m.overlayEbuilds("app-shells/alpha")
	var names []string
	for _, eb := range remaining {
		names = append(names, eb.PVR)
	}
	if strings.Join(names, ",") != "1.1.0,9999" {
		t.Errorf("remaining = %v, want 1.1.0 and 9999", names)
	}
}

func TestUpstreamModel_BumpSummary(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.actionPkg = "app-admin/cockpit"
	m.appendActionLine("  Old version: 369")
	m.appendActionLine("  New version: 370")

	if m.bumpOld != "369" || m.bumpNew != "370" {
		t.Errorf("parsed bump = %q -> %q", m.bumpOld, m.bumpNew)
	}
	strip := m.actionDetailStrip()
	if !strings.Contains(strip, "369") || !strings.Contains(strip, "370") || !strings.Contains(strip, "→") {
		t.Errorf("detail strip = %q", strip)
	}
}

func TestUpstreamModel_StalledHeader(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	m.mode = modeRunning
	m.actionPkg = "app-admin/cockpit"
	m.actionStart = time.Now().Add(-20 * time.Second)
	m.lastActivity = time.Now().Add(-15 * time.Second)
	m.Update(actionTickMsg(time.Now()))
	view := m.View()
	if !strings.Contains(view, "stalled 15s") {
		t.Errorf("view missing a stalled indicator:\n%s", view)
	}
}

func TestUpstreamModel_BlankOutputLineDoesNotStallAction(t *testing.T) {
	m := actionModel(t, UpstreamActions{Bump: func(_ context.Context, _ string,
		onLine func(string), _ func(ActionProgress)) error {
		onLine("")
		onLine("Preparing foo...")
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)

	if m.mode == modeRunning {
		t.Error("blank output line left the action running")
	}
	if lines := m.actionLines; len(lines) != 2 || lines[1] != "Preparing foo..." {
		t.Errorf("completion was stranded after a blank line: %v", lines)
	}
}

func TestUpstreamModel_RefreshKeepsTableAndPane(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	m.pending = ActionBump
	m.actionPkg = "dev-util/alpha"
	m.appendActionLine("Preparing foo...")

	m.startFetch()
	view := m.View()
	for _, want := range []string{"Checking upstream packages", "PACKAGE", "dev-util/alpha", "─ last bump"} {
		if !strings.Contains(view, want) {
			t.Errorf("refresh view missing %q (blank flash):\n%s", want, view)
		}
	}
	if lines := strings.Split(view, "\n"); len(lines) != 30 {
		t.Errorf("refresh view has %d lines, want 30", len(lines))
	}
}

func TestUpstreamModel_ResizeRecomputesColumnWidths(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamProgressMsg(upstream.Progress{
		Total: 1,
		Plan: []upstream.PlanEntry{{
			Package: "dev-util/some-rather-long-package-name", Current: "1.0.0",
			Source: upstream.SourceInfo{Label: "GitHub:acme/some-repository"},
		}},
	}))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 30})

	widths := m.columnWidths()
	total := 0
	for _, w := range widths {
		total += w
	}
	// Five cells, each with one space of padding per side.
	if total+2*len(widths) > 40 {
		t.Errorf("columns total %d cells at width 40: %v", total+2*len(widths), widths)
	}
}

func TestUpstreamModel_TestOptionsCtrlCQuits(t *testing.T) {
	m := actionModel(t, UpstreamActions{Test: func(context.Context, string, TestOptions,
		func(string), func(ActionProgress)) error {
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !m.Quitting() {
		t.Error("ctrl+c did not quit the test-options prompt")
	}
}

func TestUpstreamModel_CompletedActionReusesPane(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	m.pending = ActionBump
	m.actionPkg = "dev-util/alpha"
	m.actionSteps = []actionStep{{name: "bump", state: ActionStepDone}}
	m.appendActionLine("Preparing foo...")

	view := m.View()
	for _, want := range []string{"─ last bump dev-util/alpha", "✓ bump", "Preparing foo..."} {
		if !strings.Contains(view, want) {
			t.Errorf("completed action pane missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "last action output") {
		t.Errorf("borderless action block still present:\n%s", view)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "─ details") {
		t.Errorf("enter did not switch the pane to details:\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if strings.Contains(m.View(), "─ details") || strings.Contains(m.View(), "─ last bump") {
		t.Errorf("second enter did not close the pane:\n%s", m.View())
	}
}

func TestUpstreamModel_TestProgressChecklist(t *testing.T) {
	m := actionModel(t, UpstreamActions{Test: func(_ context.Context, _ string, _ TestOptions,
		_ func(string), onProgress func(ActionProgress)) error {
		onProgress(ActionProgress{Steps: []string{"podman", "image", "emerge"}})
		onProgress(ActionProgress{Step: "podman", State: ActionStepRunning})
		onProgress(ActionProgress{Step: "podman", State: ActionStepDone})
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(t, m, cmd)

	steps := m.actionSteps
	if len(steps) != 3 {
		t.Fatalf("steps = %v, want 3 entries", steps)
	}
	if steps[0].name != "podman" || steps[0].state != ActionStepDone {
		t.Errorf("first step = %+v, want podman done", steps[0])
	}
	if steps[1].state != ActionStepRunning || steps[2].state != ActionStepPending {
		t.Errorf("after podman done, want image running and emerge pending: %+v", steps)
	}
}

func TestUpstreamModel_DropsStaleActionEvent(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.mode = modeRunning
	m.actionSeq = 7
	m.actionPkg = "dev-util/alpha"

	stale := errors.New("stale action failed")
	m.Update(actionEventMsg(actionEvent{seq: 6, done: true, err: stale}))

	if m.mode != modeRunning {
		t.Errorf("mode = %v, want modeRunning; a stale event must not finish the action", m.mode)
	}
	if m.actionErr != nil {
		t.Errorf("ActionErr = %v, want nil after dropping a stale event", m.actionErr)
	}
}

func TestUpstreamModel_AcceptsCurrentActionEvent(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.mode = modeRunning
	m.actionSeq = 7
	m.actionPkg = "dev-util/alpha"

	want := errors.New("current action failed")
	m.Update(actionEventMsg(actionEvent{seq: 7, done: true, err: want}))

	if m.mode != modeBrowse {
		t.Errorf("mode = %v, want modeBrowse", m.mode)
	}
	if !errors.Is(m.actionErr, want) {
		t.Errorf("ActionErr = %v, want %v", m.actionErr, want)
	}
}

func TestUpstreamModel_StartingStepFinishesPrevious(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.mode = modeRunning
	m.actionSeq = 1
	m.actionCh = make(chan actionEvent, 8)

	m.Update(actionEventMsg(actionEvent{seq: 1, progress: &ActionProgress{
		Steps: []string{"bump", "prepare", "commit"},
	}}))
	m.Update(actionEventMsg(actionEvent{seq: 1, progress: &ActionProgress{
		Step: "bump", State: ActionStepRunning,
	}}))
	m.Update(actionEventMsg(actionEvent{seq: 1, progress: &ActionProgress{
		Step: "prepare", State: ActionStepRunning,
	}}))

	states := map[string]ActionStepState{}
	for _, step := range m.actionSteps {
		states[step.name] = step.state
	}
	if states["bump"] != ActionStepDone {
		t.Errorf("bump = %v, want done once prepare starts", states["bump"])
	}
	if states["prepare"] != ActionStepRunning {
		t.Errorf("prepare = %v, want running", states["prepare"])
	}
	if states["commit"] != ActionStepPending {
		t.Errorf("commit = %v, want pending", states["commit"])
	}
}

func TestUpstreamModel_EscCancelDropsCompletion(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.mode = modeRunning
	m.actionSeq = 3
	m.actionCancel = func() {}

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeBrowse {
		t.Fatalf("mode = %v, want modeBrowse after esc", m.mode)
	}

	m.Update(actionEventMsg(actionEvent{seq: 3, done: true, err: errors.New("signal: terminated")}))
	if m.actionErr != nil {
		t.Errorf("ActionErr = %v, want nil after a user-initiated cancel", m.actionErr)
	}
}

// planFor builds the discovery plan that fetch progress messages carry.
func planFor(results []upstream.UpstreamResult) []upstream.PlanEntry {
	plan := make([]upstream.PlanEntry, 0, len(results))
	for _, r := range results {
		plan = append(plan, upstream.PlanEntry{
			Package: r.Package, Current: r.Current, Depth: r.Depth,
			Source: r.Source, Target: r.Target,
		})
	}
	return plan
}

func assertOrder(t *testing.T, m *UpstreamModel, want []string) {
	t.Helper()
	if len(m.visible) != len(want) {
		t.Fatalf("visible rows = %d, want %d", len(m.visible), len(want))
	}
	for i, pkg := range want {
		if m.visible[i].Package != pkg {
			t.Errorf("visible[%d] = %q, want %q (order: %v)", i, m.visible[i].Package, pkg,
				packagesOf(m.visible))
		}
	}
}

func packagesOf(rows []upstream.UpstreamResult) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Package
	}
	return out
}

func TestUpstreamModel_StartupSortsNeedsUpdateFirst(t *testing.T) {
	// Production event order: the plan arrives first and pre-fills the list
	// in discovery order, so a needs-update row buried mid-plan must still
	// surface at the top when the walk completes.
	results := []upstream.UpstreamResult{
		{Package: "app/uptodate", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/outdated", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
		{Package: "app/live", Current: "9999 (live)", Status: upstream.StatusLive},
		{Package: "app/newer", Current: "3.0.0", Latest: "3.1.0", Status: upstream.StatusNewerTag},
	}
	m, _ := newModelForTest(t, true)
	m.Update(upstreamProgressMsg(upstream.Progress{Total: 4, Plan: planFor(results)}))
	m.Update(upstreamDoneMsg{Results: results})

	assertOrder(t, m, []string{"app/outdated", "app/newer", "app/uptodate", "app/live"})
	if got := m.selectedPackage(); got != "app/outdated" {
		t.Errorf("cursor on %q, want the first actionable row", got)
	}
}

func TestUpstreamModel_SortKeyCycles(t *testing.T) {
	results := []upstream.UpstreamResult{
		{Package: "app/zeta", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/mid", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
		{Package: "app/alpha", Current: "9999 (live)", Status: upstream.StatusLive},
	}
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: results})
	assertOrder(t, m, []string{"app/mid", "app/zeta", "app/alpha"}) // actionable first

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	assertOrder(t, m, []string{"app/mid", "app/alpha", "app/zeta"}) // status rank

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	assertOrder(t, m, []string{"app/alpha", "app/mid", "app/zeta"}) // name asc

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	assertOrder(t, m, []string{"app/zeta", "app/mid", "app/alpha"}) // name desc

	// The cursor follows the package across re-sorts.
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // app/mid
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // app/alpha
	if got := m.selectedPackage(); got != "app/alpha" {
		t.Fatalf("cursor on %q, want app/alpha", got)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	assertOrder(t, m, []string{"app/mid", "app/zeta", "app/alpha"}) // back to actionable
	if got := m.selectedPackage(); got != "app/alpha" {
		t.Errorf("after re-sort cursor on %q, want app/alpha", got)
	}
}

func TestUpstreamModel_SortFooterShowsMode(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	if !strings.Contains(m.View(), "s: sort actionable") {
		t.Errorf("footer missing default sort mode:\n%s", m.View())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if !strings.Contains(m.View(), "s: sort status") {
		t.Errorf("footer missing status sort mode:\n%s", m.View())
	}
}

func TestUpstreamModel_RefreshKeepsChosenSort(t *testing.T) {
	m, _ := newModelForTest(t, true)
	m.Update(upstreamDoneMsg{Results: []upstream.UpstreamResult{
		{Package: "app/zeta", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/mid", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
	}})
	for range 2 { // name ascending
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	}
	assertOrder(t, m, []string{"app/mid", "app/zeta"})

	// Refresh arrives in a different discovery order; the chosen sort holds.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	m.Update(upstreamDoneMsg{Results: []upstream.UpstreamResult{
		{Package: "app/zeta", Current: "1.0.0", Latest: "1.0.0", Status: upstream.StatusUpToDate},
		{Package: "app/mid", Current: "1.0.0", Latest: "2.0.0", Status: upstream.StatusOutdated},
	}})
	assertOrder(t, m, []string{"app/mid", "app/zeta"})
}

func TestUpstreamModel_BumpUpdatesStatusInPlace(t *testing.T) {
	m := actionModel(t, UpstreamActions{Bump: func(_ context.Context, _ string, onLine func(string), _ func(ActionProgress)) error {
		onLine("Bumped: dev-util/alpha/alpha-1.1.0.ebuild")
		onLine("  Old version: 1.0.0")
		onLine("  New version: 1.1.0")
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)

	if m.state == upstreamFetching {
		t.Fatal("bump triggered a rescan; the row should update in place")
	}
	row := m.visible[m.Selected()]
	if row.Package != "dev-util/alpha" {
		t.Fatalf("cursor on %q, want dev-util/alpha", row.Package)
	}
	if row.Current != "1.1.0" {
		t.Errorf("Current = %q, want 1.1.0", row.Current)
	}
	if row.Status != upstream.StatusUpToDate {
		t.Errorf("Status = %v, want UP-TO-DATE", row.Status)
	}
	if view := m.View(); !strings.Contains(view, "UP-TO-DATE") {
		t.Errorf("view does not show the updated status:\n%s", view)
	}
	// The other rows are untouched and keep their positions.
	if got := packagesOf(m.visible); got[1] != "dev-util/broken" || got[2] != "dev-util/dep" {
		t.Errorf("other rows moved: %v", got)
	}
}

func TestUpstreamModel_BumpToOlderVersionStaysOutdated(t *testing.T) {
	m := actionModel(t, UpstreamActions{Bump: func(_ context.Context, _ string, onLine func(string), _ func(ActionProgress)) error {
		onLine("  Old version: 1.0.0")
		onLine("  New version: 1.0.5")
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)

	row := m.visible[m.Selected()]
	if row.Current != "1.0.5" {
		t.Errorf("Current = %q, want 1.0.5", row.Current)
	}
	if row.Status != upstream.StatusOutdated {
		t.Errorf("Status = %v, want OUTDATED (1.0.5 < latest 1.1.0)", row.Status)
	}
}

func TestUpstreamModel_BumpWithoutVersionLinesLeavesRowAlone(t *testing.T) {
	m := actionModel(t, UpstreamActions{Bump: func(context.Context, string, func(string), func(ActionProgress)) error {
		return nil
	}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)

	row := m.visible[m.Selected()]
	if row.Current != "1.0.0" || row.Status != upstream.StatusOutdated {
		t.Errorf("row changed without a reported new version: %q %v", row.Current, row.Status)
	}
}

func key(t *testing.T, m *UpstreamModel, r rune) {
	t.Helper()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
}

// TestUpstreamModel_VisualMode: v enters visual selection, j/k move the
// cursor and extend (or shrink) the anchor..cursor range, v exits keeping
// the selection, esc clears it.
func TestUpstreamModel_VisualMode(t *testing.T) {
	m := actionModel(t, UpstreamActions{})
	key(t, m, 'v')
	if !m.visual {
		t.Fatal("v did not enter visual mode")
	}
	if len(m.selection) != 1 {
		t.Fatalf("after v: SelectionCount = %d, want 1", len(m.selection))
	}
	view := m.View()
	if !strings.Contains(view, "▸") {
		t.Errorf("view missing selection marker:\n%s", view)
	}
	if !strings.Contains(view, "VISUAL") {
		t.Errorf("footer missing visual-mode indicator:\n%s", view)
	}
	// j/k move the cursor and extend the range.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if len(m.selection) != 2 {
		t.Fatalf("after j: SelectionCount = %d, want 2", len(m.selection))
	}
	got := m.SelectedPackages()
	want := []string{"dev-util/alpha", "dev-util/broken"} // actionable rows sort first
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("SelectedPackages = %v, want %v", got, want)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if len(m.selection) != 3 {
		t.Fatalf("after second j: SelectionCount = %d, want 3", len(m.selection))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if len(m.selection) != 2 {
		t.Errorf("after k: SelectionCount = %d, want 2", len(m.selection))
	}
	// v exits visual mode but keeps the selection.
	key(t, m, 'v')
	if m.visual {
		t.Error("second v did not exit visual mode")
	}
	if len(m.selection) != 2 {
		t.Errorf("selection lost on exit: %d, want 2", len(m.selection))
	}
}

func TestUpstreamModel_VisualModeGKeyExtends(t *testing.T) {
	m := actionModel(t, UpstreamActions{})
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // cursor on row 1
	key(t, m, 'v')
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}}) // to last row
	if len(m.selection) != 2 {
		t.Fatalf("after G: SelectionCount = %d, want 2 (rows 1..2)", len(m.selection))
	}
	if !m.visual {
		t.Error("visual mode ended unexpectedly")
	}
}

func TestUpstreamModel_EscClearsSelectionThenQuits(t *testing.T) {
	m := actionModel(t, UpstreamActions{})
	key(t, m, 'v')
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.selection) != 0 {
		t.Errorf("esc kept the selection: %d", len(m.selection))
	}
	if m.Quitting() {
		t.Error("esc with a selection quit the session")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.Quitting() {
		t.Error("second esc did not quit")
	}
}

// multiBumpFake is a BumpMulti stub: it reports per-package version lines,
// proposes a commit message, then waits for the final message on stdin.
func multiBumpFake(t *testing.T, replyCh chan<- string) UpstreamActions {
	t.Helper()
	return UpstreamActions{
		BumpMulti: func(_ context.Context, pkgs []string, onLine func(string),
			onProgress func(ActionProgress), stdin io.Reader) error {
			onLine("  Package:     dev-util/alpha")
			onLine("  Old version: 1.0.0")
			onLine("  New version: 1.1.0")
			onLine("  Package:     dev-util/broken")
			onLine("  Old version: 3.0.0")
			onLine("  New version: 3.1.0")
			onProgress(ActionProgress{CommitMessage: "bump: dev-util/alpha 1.0.0 → 1.1.0, dev-util/broken 3.0.0 → 3.1.0"})
			line, _ := bufio.NewReader(stdin).ReadString('\n')
			if replyCh != nil {
				replyCh <- strings.TrimSpace(line)
			}
			return nil
		},
	}
}

func TestUpstreamModel_MultiBumpFlow(t *testing.T) {
	replied := make(chan string, 1)
	m := actionModel(t, multiBumpFake(t, replied))
	// Select rows 0 (alpha) and 2 (broken).
	key(t, m, 'v') // enter visual on row 0
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	key(t, m, 'v') // exit visual, keep rows 0..2
	if len(m.selection) != 3 {
		t.Fatalf("SelectionCount = %d, want 3", len(m.selection))
	}

	key(t, m, 'b')
	view := m.View()
	if !strings.Contains(view, "Run bump for 3 selected packages") {
		t.Fatalf("confirm prompt:\n%s", view)
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	// Drive events until the commit message dialog appears.
	for m.View() == "" || !strings.Contains(m.View(), "Commit message") {
		msg := cmd()
		if msg == nil {
			t.Fatal("action ended before the commit dialog")
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			t.Fatal("batch command in dialog phase")
		}
		_, cmd = m.Update(msg)
	}
	if !strings.Contains(m.View(), "bump: dev-util/alpha 1.0.0 → 1.1.0") {
		t.Errorf("dialog missing suggested message:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "esc: cancel") {
		t.Errorf("dialog missing keys:\n%s", m.View())
	}

	// Accept a custom message.
	m.commitMsgInput.SetValue("custom: both bumped")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(t, m, cmd)

	select {
	case got := <-replied:
		if got != "custom: both bumped" {
			t.Errorf("child received %q, want the edited message", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("child never received the commit message")
	}
	if len(m.selection) != 0 {
		t.Errorf("selection survived a successful multi-bump: %d", len(m.selection))
	}
	// Both rows update in place without a rescan.
	byPkg := map[string]upstream.UpstreamResult{}
	for _, r := range m.visible {
		byPkg[r.Package] = r
	}
	if got := byPkg["dev-util/alpha"]; got.Current != "1.1.0" || got.Status != upstream.StatusUpToDate {
		t.Errorf("alpha row = %q %v, want 1.1.0 UP-TO-DATE", got.Current, got.Status)
	}
	// broken has no known latest, so its status is kept; only the version moves.
	if got := byPkg["dev-util/broken"]; got.Current != "3.1.0" || got.Status != upstream.StatusUnknown {
		t.Errorf("broken row = %q %v, want 3.1.0 UNKNOWN (no latest)", got.Current, got.Status)
	}
}

// TestApplyBumpToRow_VersionSpelling: a bumped ebuild whose version is
// spelled differently from the scanned tag is still the same release and
// must read UP-TO-DATE, not OUTDATED.
func TestApplyBumpToRow_VersionSpelling(t *testing.T) {
	m := actionModel(t, UpstreamActions{})
	m.Update(upstreamDoneMsg{Results: []upstream.UpstreamResult{
		{Package: "dev-util/alpha", Current: "1.0.0", Latest: "1.1", Status: upstream.StatusOutdated},
	}})

	m.applyBumpToRow("dev-util/alpha", "1.1.0")
	if got := m.visible[0].Status; got != upstream.StatusUpToDate {
		t.Errorf("1.1.0 vs latest 1.1 = %v, want UP-TO-DATE", got)
	}
	m.applyBumpToRow("dev-util/alpha", "1.2.0")
	if got := m.visible[0].Status; got != upstream.StatusAhead {
		t.Errorf("1.2.0 vs latest 1.1 = %v, want AHEAD", got)
	}
	m.applyBumpToRow("dev-util/alpha", "1.0.5")
	if got := m.visible[0].Status; got != upstream.StatusOutdated {
		t.Errorf("1.0.5 vs latest 1.1 = %v, want OUTDATED", got)
	}
}

// TestUpstreamModel_MultiBumpDoneSetsUpToDate drives the full combined-bump
// flow and checks the bumped rows read UP-TO-DATE when the run finishes,
// even though the ebuild's version spelling differs from the scanned tag.
func TestUpstreamModel_MultiBumpDoneSetsUpToDate(t *testing.T) {
	m := actionModel(t, multiBumpFake(t, nil))
	m.Update(upstreamDoneMsg{Results: []upstream.UpstreamResult{
		{Package: "dev-util/alpha", Current: "1.0.0", Latest: "1.1", Status: upstream.StatusOutdated},
		{Package: "dev-util/broken", Current: "3.0.0", Status: upstream.StatusUnknown},
	}})
	key(t, m, 'v')
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	for !strings.Contains(m.View(), "Commit message") {
		msg := cmd()
		if msg == nil {
			t.Fatal("action ended before the commit dialog")
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			t.Fatal("batch command in dialog phase")
		}
		_, cmd = m.Update(msg)
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // accept the suggestion
	drainCmd(t, m, cmd)

	for _, r := range m.visible {
		if r.Package == "dev-util/alpha" && r.Status != upstream.StatusUpToDate {
			t.Errorf("alpha after Done = %v, want UP-TO-DATE", r.Status)
		}
	}
}

// TestUpstreamModel_CommitMsgEKeyEdits: in the commit dialog 'e' hands the
// message to $EDITOR instead of being typed into the buffer.
func TestUpstreamModel_CommitMsgEKeyEdits(t *testing.T) {
	m := actionModel(t, multiBumpFake(t, nil))
	key(t, m, 'v')
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	for !strings.Contains(m.View(), "Commit message") {
		msg := cmd()
		if msg == nil {
			t.Fatal("action ended before the commit dialog")
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			t.Fatal("batch command in dialog phase")
		}
		_, cmd = m.Update(msg)
	}
	if !strings.Contains(m.View(), "e: edit in") {
		t.Errorf("dialog footer missing the e key:\n%s", m.View())
	}
	before := m.commitMsgInput.Value()
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	drainCmd(t, m, cmd)
	if got := m.commitMsgInput.Value(); got != before {
		t.Errorf("'e' was typed into the message: %q", got)
	}
	if !strings.Contains(m.actionError, "editor") {
		t.Errorf("actionError = %q, want the editor round-trip error", m.actionError)
	}
}

// TestUpstreamModel_MultiBumpPNSuffixMatch: the real bump child prints the PN
// (no category) in its "Package:" line while rows are keyed
// "category/package". The in-place update after the combined commit must
// still find the rows and mark them UP-TO-DATE, not leave them OUTDATED.
func TestUpstreamModel_MultiBumpPNSuffixMatch(t *testing.T) {
	m := actionModel(t, UpstreamActions{
		BumpMulti: func(_ context.Context, pkgs []string, onLine func(string),
			onProgress func(ActionProgress), stdin io.Reader) error {
			onLine("  Package:     alpha")
			onLine("  Old version: 1.0.0")
			onLine("  New version: 1.1.0")
			onProgress(ActionProgress{CommitMessage: "bump: alpha 1.0.0 → 1.1.0"})
			_, _ = bufio.NewReader(stdin).ReadString('\n')
			return nil
		},
	})
	key(t, m, 'v')
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	for !strings.Contains(m.View(), "Commit message") {
		msg := cmd()
		if msg == nil {
			t.Fatal("action ended before the commit dialog")
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			t.Fatal("batch command in dialog phase")
		}
		_, cmd = m.Update(msg)
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // accept the suggestion
	drainCmd(t, m, cmd)

	row := m.visible[m.Selected()]
	if row.Package != "dev-util/alpha" {
		t.Fatalf("cursor on %q, want dev-util/alpha", row.Package)
	}
	if row.Current != "1.1.0" || row.Status != upstream.StatusUpToDate {
		t.Errorf("alpha row = %q %v, want 1.1.0 UP-TO-DATE", row.Current, row.Status)
	}
	if view := m.View(); strings.Contains(view, "OUTDATED") {
		t.Errorf("view still shows OUTDATED for the bumped row:\n%s", view)
	}
}

// TestUpstreamModel_VisualModeResetAfterMultiBump: visual mode ends when the
// combined bump finishes, so later j/k presses navigate without silently
// reselecting rows.
func TestUpstreamModel_VisualModeResetAfterMultiBump(t *testing.T) {
	m := actionModel(t, multiBumpFake(t, nil))
	key(t, m, 'v')
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if !m.visual {
		t.Fatal("visual mode not active during the run-up")
	}
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	for !strings.Contains(m.View(), "Commit message") {
		msg := cmd()
		if msg == nil {
			t.Fatal("action ended before the commit dialog")
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			t.Fatal("batch command in dialog phase")
		}
		_, cmd = m.Update(msg)
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter}) // accept the suggestion
	drainCmd(t, m, cmd)
	if m.visual {
		t.Error("visual mode survived the multi-bump")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if len(m.selection) != 0 {
		t.Errorf("selection grew on j after the bump: %d", len(m.selection))
	}
}

func TestUpstreamModel_CommitMsgEscCancels(t *testing.T) {
	m := actionModel(t, multiBumpFake(t, nil))
	key(t, m, 'v')
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	for !strings.Contains(m.View(), "Commit message") {
		msg := cmd()
		if msg == nil {
			t.Fatal("action ended before the commit dialog")
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			t.Fatal("batch command in dialog phase")
		}
		_, cmd = m.Update(msg)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.actionErr == nil || !strings.Contains(m.actionErr.Error(), "commit cancelled") {
		t.Errorf("ActionErr = %v, want a cancelled commit", m.actionErr)
	}
	if !strings.Contains(m.View(), "uncommitted") {
		t.Errorf("view missing the uncommitted notice:\n%s", m.View())
	}
	if len(m.selection) != 0 {
		t.Errorf("selection survived the cancel: %d", len(m.selection))
	}
	if m.Quitting() {
		t.Error("cancelling the commit quit the session")
	}
}

// ---- Seeded launch: cached results shown immediately ----

func seededModel(t *testing.T, opts UpstreamModelOptions) *UpstreamModel {
	t.Helper()
	theme, _ := themeForTest(false, false)
	opts.Context = context.Background()
	if opts.Fetch == nil {
		opts.Fetch = func(context.Context, func(upstream.Progress)) ([]upstream.UpstreamResult, error) {
			return nil, nil
		}
	}
	if opts.Theme == nil {
		opts.Theme = theme
	}
	opts.ShowAll = true
	opts.Overlay = "/tmp/overlay"
	m := NewUpstreamModel(opts)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m
}

func TestUpstreamModel_SeedResultsShownImmediately(t *testing.T) {
	m := seededModel(t, UpstreamModelOptions{
		SeedResults: func() []upstream.UpstreamResult { return sampleResults() },
	})
	view := m.View()
	for _, want := range []string{"dev-util/alpha", "OUTDATED", "dev-util/dep"} {
		if !strings.Contains(view, want) {
			t.Errorf("seeded launch view missing %q:\n%s", want, view)
		}
	}
}

// The first plan event must keep the cached Latest/Status for packages it
// already knows, instead of blanking every row until the check completes.
func TestUpstreamModel_PlanMergesSeededValues(t *testing.T) {
	m := seededModel(t, UpstreamModelOptions{
		SeedResults: func() []upstream.UpstreamResult { return sampleResults() },
	})
	m.Update(upstreamProgressMsg(upstream.Progress{
		Total: 2,
		Plan: []upstream.PlanEntry{
			{
				Package: "dev-util/alpha", Current: "1.0.0",
				Source: upstream.SourceInfo{Label: "GitHub:acme/alpha"},
			},
			{Package: "dev-util/newcomer", Current: "0.1"},
		},
	}))
	view := m.View()
	if !strings.Contains(view, "1.1.0") || !strings.Contains(view, "OUTDATED") {
		t.Errorf("plan event dropped the cached values:\n%s", view)
	}
	if !strings.Contains(view, "dev-util/newcomer") {
		t.Errorf("plan event missing the unseeded package:\n%s", view)
	}
	// A fresh result replaces the cached row.
	m.Update(upstreamProgressMsg(upstream.Progress{
		Package: "dev-util/alpha",
		Result: &upstream.UpstreamResult{
			Package: "dev-util/alpha", Current: "1.0.0", Latest: "1.2.0",
			Status: upstream.StatusOutdated,
		},
	}))
	if !strings.Contains(m.View(), "1.2.0") {
		t.Errorf("fresh result did not replace the cached row:\n%s", m.View())
	}
}

func TestUpstreamModel_DoneSavesSnapshot(t *testing.T) {
	var saved []upstream.UpstreamResult
	m := seededModel(t, UpstreamModelOptions{
		SaveResults: func(results []upstream.UpstreamResult) { saved = results },
	})
	m.Update(upstreamDoneMsg{Results: sampleResults()})
	if len(saved) != 3 {
		t.Errorf("saved %d results, want the completed check", len(saved))
	}
}

// A failed background refresh must not tear down a session that already has
// cached results on screen.
func TestUpstreamModel_SeededRefreshErrorKeepsResults(t *testing.T) {
	m := seededModel(t, UpstreamModelOptions{
		SeedResults: func() []upstream.UpstreamResult { return sampleResults() },
	})
	m.Update(upstreamDoneMsg{Err: errors.New("network down")})
	view := m.View()
	if !strings.Contains(view, "dev-util/alpha") {
		t.Errorf("refresh error discarded the cached table:\n%s", view)
	}
	if !strings.Contains(view, "network down") {
		t.Errorf("refresh error is not surfaced:\n%s", view)
	}
	if m.Err() != nil {
		t.Errorf("Err() = %v, want nil: a failed refresh is not a fatal error", m.Err())
	}
}

// ---- Actions queue while another runs; cursor stays unblocked ----

func TestUpstreamModel_NavigateWhileActionRunning(t *testing.T) {
	release := make(chan struct{})
	m := actionModel(t, UpstreamActions{Bump: func(context.Context, string,
		func(string), func(ActionProgress)) error {
		<-release
		return nil
	}})
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	key(t, m, 'j')
	if m.Selected() != 1 {
		t.Errorf("cursor = %d while an action runs, want 1", m.Selected())
	}
	key(t, m, 'k')
	if m.Selected() != 0 {
		t.Errorf("cursor = %d after k, want 0", m.Selected())
	}
	close(release)
	if cmd != nil {
		_ = cmd() // deliver the done event; not under test here
	}
}

func TestUpstreamModel_QueuesActionWhileRunning(t *testing.T) {
	release := make(chan struct{})
	var preparedPkg string
	m := actionModel(t, UpstreamActions{
		Bump: func(context.Context, string, func(string), func(ActionProgress)) error {
			<-release
			return nil
		},
		Prepare: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			preparedPkg = pkg
			return nil
		},
	})
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	// Queue a prepare for the second row while the bump runs; the cursor
	// moves there, proving navigation is unblocked.
	key(t, m, 'j')
	key(t, m, 'p')
	if !strings.Contains(m.View(), "1 queued") {
		t.Errorf("footer missing the queue indicator:\n%s", m.View())
	}

	close(release)
	if cmd != nil {
		_, _ = m.Update(cmd()) // deliver the bump's done event
	}
	// The bump is done; the queued prepare takes the floor through the
	// confirmation flow, targeted at the package queued. One j lands on the
	// second actionable row (sampleResults sorts alpha, broken, dep).
	view := m.View()
	if !strings.Contains(view, "Run prepare for dev-util/broken") {
		t.Errorf("queued action did not reach confirmation:\n%s", view)
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	for cmd != nil {
		msg := cmd()
		if msg == nil {
			break
		}
		if _, batch := msg.(tea.BatchMsg); batch {
			break
		}
		_, cmd = m.Update(msg)
	}
	if preparedPkg != "dev-util/broken" {
		t.Errorf("queued prepare ran for %q, want dev-util/broken", preparedPkg)
	}
}

// Cancelling the running action drops the whole queue.
func TestUpstreamModel_EscCancelWhileRunningDropsQueue(t *testing.T) {
	release := make(chan struct{})
	m := actionModel(t, UpstreamActions{
		Bump: func(context.Context, string, func(string), func(ActionProgress)) error {
			<-release
			return nil
		},
		Prepare: func(context.Context, string, func(string), func(ActionProgress)) error {
			t.Error("queued prepare ran after the running action was cancelled")
			return nil
		},
	})
	key(t, m, 'b')
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	key(t, m, 'p') // queue
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	close(release)
	if cmd != nil {
		// The cancelled run's events are invalid (actionSeq bumped); the
		// queue must be empty, so nothing new may start.
		_ = cmd()
	}
	if strings.Contains(m.View(), "Run prepare") {
		t.Errorf("queue survived the cancel:\n%s", m.View())
	}
}

// patchedOverlay writes a temp overlay whose dev-util/alpha references a
// patch under files/.
func patchedOverlay(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "dev-util", "alpha")
	if err := os.MkdirAll(filepath.Join(pkgDir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	eb := "EAPI=8\nPATCHES=( \"${FILESDIR}/fix.patch\" )\n"
	if err := os.WriteFile(filepath.Join(pkgDir, "alpha-1.0.0.ebuild"), []byte(eb), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "files", "fix.patch"), []byte("--- a\n+++ b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A package with patches in files/ offers --verify-compile at the confirm
// prompt; y runs the verify variant, not the plain bump.
func TestUpstreamModel_PatchedBumpOffersVerifyCompile(t *testing.T) {
	var bumped, verified string
	m := actionModel(t, UpstreamActions{
		Bump: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			bumped = pkg
			return nil
		},
		BumpVerify: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			verified = pkg
			return nil
		},
	})
	m.overlay = patchedOverlay(t)

	key(t, m, 'b')
	view := m.View()
	if !strings.Contains(view, "verify-compile") {
		t.Fatalf("confirm prompt missing the verify-compile offer:\n%s", view)
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)
	if verified != "dev-util/alpha" {
		t.Errorf("verify bump ran for %q, want dev-util/alpha", verified)
	}
	if bumped != "" {
		t.Errorf("plain bump also ran: %q", bumped)
	}
}

// n at the verify prompt opts out: the bump still runs, without the compile
// check.
func TestUpstreamModel_PatchedBumpNOptsOutOfVerify(t *testing.T) {
	var bumped, verified string
	m := actionModel(t, UpstreamActions{
		Bump: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			bumped = pkg
			return nil
		},
		BumpVerify: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			verified = pkg
			return nil
		},
	})
	m.overlay = patchedOverlay(t)

	key(t, m, 'b')
	if !strings.Contains(m.View(), "verify-compile") {
		t.Fatalf("confirm prompt missing the verify-compile offer:\n%s", m.View())
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	drainCmd(t, m, cmd)
	if bumped != "dev-util/alpha" {
		t.Errorf("opt-out bump ran for %q, want dev-util/alpha", bumped)
	}
	if verified != "" {
		t.Errorf("verify bump ran despite opting out: %q", verified)
	}
}

// esc at the verify prompt cancels the bump entirely.
func TestUpstreamModel_PatchedBumpEscCancels(t *testing.T) {
	var bumped, verified string
	m := actionModel(t, UpstreamActions{
		Bump: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			bumped = pkg
			return nil
		},
		BumpVerify: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			verified = pkg
			return nil
		},
	})
	m.overlay = patchedOverlay(t)

	key(t, m, 'b')
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if bumped != "" || verified != "" {
		t.Errorf("esc ran an action: bump=%q verify=%q", bumped, verified)
	}
	if strings.Contains(m.View(), "verify-compile") {
		t.Errorf("esc left the confirm prompt up:\n%s", m.View())
	}
}

// A package without patches keeps the plain confirm prompt, even when the
// verify variant is wired.
func TestUpstreamModel_UnpatchedBumpKeepsPlainConfirm(t *testing.T) {
	var bumped, verified string
	m := actionModel(t, UpstreamActions{
		Bump: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			bumped = pkg
			return nil
		},
		BumpVerify: func(_ context.Context, pkg string, _ func(string), _ func(ActionProgress)) error {
			verified = pkg
			return nil
		},
	})
	m.overlay = t.TempDir()

	key(t, m, 'b')
	view := m.View()
	if strings.Contains(view, "verify-compile") {
		t.Errorf("unpatched package got the verify prompt:\n%s", view)
	}
	if !strings.Contains(view, "Run bump") {
		t.Errorf("plain confirm prompt missing:\n%s", view)
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	drainCmd(t, m, cmd)
	if bumped != "dev-util/alpha" {
		t.Errorf("bump ran for %q, want dev-util/alpha", bumped)
	}
	if verified != "" {
		t.Errorf("verify bump ran for an unpatched package: %q", verified)
	}
}
