package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bennypowers.dev/larry/internal/atom"
	"bennypowers.dev/larry/internal/ebuild"
	"bennypowers.dev/larry/internal/upstream"
	"bennypowers.dev/larry/internal/version"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// ActionKind identifies an in-session action.
type ActionKind string

const (
	ActionBump    ActionKind = "bump"
	ActionPrepare ActionKind = "prepare"
	ActionTest    ActionKind = "test"
	ActionPrune   ActionKind = "prune"
)

// ActionFunc runs one action for a package, streaming its output line by line
// and, when the child reports it, structured progress.
type ActionFunc func(ctx context.Context, pkg string, onLine func(string), onProgress func(ActionProgress)) error

// TestOptions selects how the test action invokes `larry test`.
type TestOptions struct {
	Mode   string   // "compile", "merge", "default", or "phases"
	Phases []string // used when Mode == "phases"
	Use    string   // --use value
}

// ActionStepState is the state of one action checklist entry.
type ActionStepState int

const (
	ActionStepPending ActionStepState = iota
	ActionStepRunning
	ActionStepDone
	ActionStepFailed
)

// ActionProgress is a structured progress event from a child action.
type ActionProgress struct {
	Steps   []string        // first event: ordered checklist entries
	Step    string          // entry whose state changed
	State   ActionStepState // new state
	Message string
	Done    bool
	Failed  bool
	Err     error
	// CommitMessage is set by a multi-package bump before it commits: the
	// suggested combined message. The model opens the edit dialog and the
	// child waits for the final message on its stdin.
	CommitMessage string
}

// TestActionFunc runs the test action with the chosen options.
type TestActionFunc func(ctx context.Context, pkg string, opts TestOptions,
	onLine func(string), onProgress func(ActionProgress)) error

// BumpMultiFunc runs a combined multi-package bump. When the child proposes a
// commit message, the model opens the edit dialog and writes the user's final
// choice (one line) to stdin; the child commits after reading it. EOF on
// stdin leaves the child's suggestion in place.
type BumpMultiFunc func(ctx context.Context, pkgs []string,
	onLine func(string), onProgress func(ActionProgress), stdin io.Reader) error

// UpstreamActions are the in-session actions available for the selected row.
// Nil callbacks disable the corresponding key.
type UpstreamActions struct {
	Bump      ActionFunc
	Prepare   ActionFunc
	Test      TestActionFunc
	BumpMulti BumpMultiFunc
	// BumpVerify is the bump variant that compiles the new ebuild
	// (--verify-compile). Non-nil enables the patched-package prompt: bumping
	// a package with patches in files/ asks whether to verify the compile.
	BumpVerify ActionFunc
}

func (a UpstreamActions) forKind(kind ActionKind) ActionFunc {
	switch kind {
	case ActionBump:
		return a.Bump
	case ActionPrepare:
		return a.Prepare
	default:
		return nil
	}
}

func (a UpstreamActions) enabled(kind ActionKind) bool {
	if kind == ActionTest {
		return a.Test != nil
	}
	if kind == ActionBump && a.BumpMulti != nil && a.Bump == nil {
		// A multi-capable session can bump even when only BumpMulti is wired.
		return true
	}
	return a.forKind(kind) != nil
}

// UpstreamModelOptions configures the interactive upstream table.
type UpstreamModelOptions struct {
	Context context.Context
	Fetch   func(context.Context, func(upstream.Progress)) ([]upstream.UpstreamResult, error)
	ShowAll bool
	Theme   *Theme
	Overlay string
	Cancel  context.CancelFunc
	Actions UpstreamActions
	// Animate enables the elapsed-time ticker for running actions. Tests
	// leave it off so they can drive commands synchronously.
	Animate bool
	// DryRun makes prune report intent without deleting ebuilds.
	DryRun bool
	// Suspend pauses the TUI's input handling while f runs (the commit
	// message dialog hands the terminal to $EDITOR). Nil disables the editor;
	// inline editing still works.
	Suspend func(func()) error
	// SeedResults is read once at startup and shown immediately while the
	// background check refreshes it. Nil skips seeding.
	SeedResults func() []upstream.UpstreamResult
	// SaveResults persists a completed check for the next startup. Nil skips.
	SaveResults func([]upstream.UpstreamResult)
}

type upstreamUIState int

const (
	upstreamFetching upstreamUIState = iota
	upstreamResults
	upstreamFailed
)

// upstreamProgressMsg carries one root-package progress event.
type upstreamProgressMsg upstream.Progress

// upstreamProgressClosedMsg means the progress channel closed.
type upstreamProgressClosedMsg struct{}

// upstreamDoneMsg carries the completed walk.
type upstreamDoneMsg struct {
	Results []upstream.UpstreamResult
	Err     error
}

type actionEvent struct {
	seq      uint64
	line     string
	progress *ActionProgress
	done     bool
	err      error
}

type actionEventMsg actionEvent
type actionClosedMsg struct{}

// actionTickMsg refreshes the elapsed clock and spinner while an action runs.
type actionTickMsg time.Time

type upstreamMode int

// sortMode is the table ordering. The zero value is the default: packages
// that need an update sort to the top.
type sortMode int

const (
	sortActionable sortMode = iota
	sortStatus
	sortNameAsc
	sortNameDesc
	sortModes
)

// label is the footer text for the active sort mode.
func (s sortMode) label() string {
	switch s {
	case sortActionable:
		return "actionable"
	case sortStatus:
		return "status"
	case sortNameAsc:
		return "name ↑"
	case sortNameDesc:
		return "name ↓"
	}
	return "?"
}

// statusRank orders statuses by how much a human wants to act on them,
// most urgent first. Ties keep the package name as a stable secondary key.
func statusRank(s upstream.Status) int {
	switch s {
	case upstream.StatusOutdated:
		return 0
	case upstream.StatusHasRelease:
		return 1
	case upstream.StatusCheckTag:
		return 2
	case upstream.StatusError:
		return 3
	case upstream.StatusUnknown:
		return 4
	case upstream.StatusDeprecated:
		return 5
	case upstream.StatusNewerTag:
		return 6
	case upstream.StatusAhead:
		return 7
	case upstream.StatusLive:
		return 8
	case upstream.StatusUpToDate:
		return 9
	case upstream.StatusManual:
		return 10
	}
	return 11
}

// actionStep is one checklist entry in the running-action view.
type actionStep struct {
	name  string
	state ActionStepState
}

const (
	modeBrowse upstreamMode = iota
	modeConfirm
	modeRunning
	modeTestOptions
	// modeCommitMsg shows the multi-bump commit message dialog: edit inline,
	// open $EDITOR, accept with enter, or cancel with esc.
	modeCommitMsg
)

// editorMsg is the result of one $EDITOR round trip in the commit dialog.
type editorMsg struct {
	content string
	err     error
}

// clearScreenCmd is tea.ClearScreen wrapped as a command: the editor painted
// over the alt screen, so the next frame must be a full repaint, not a diff.
func clearScreenCmd() tea.Cmd {
	return func() tea.Msg { return tea.ClearScreen() }
}

// UpstreamModel is the Bubble Tea model for `larry upstream --tui`.
type UpstreamModel struct {
	ctx    context.Context
	cancel context.CancelFunc
	fetch  func(context.Context, func(upstream.Progress)) ([]upstream.UpstreamResult, error)

	showAll bool
	theme   *Theme
	overlay string
	animate bool
	dryRun  bool

	state    upstreamUIState
	spinner  spinner.Model
	progress progress.Model
	viewport viewport.Model
	cursor   int
	offset   int
	sortBy   sortMode

	results []upstream.UpstreamResult
	visible []upstream.UpstreamResult

	// Early list: the ordered plan and its locally-known values.
	plan        []upstream.PlanEntry
	pendingRows map[string]bool
	widthsCache *[5]int
	err         error

	progressCh chan upstream.Progress

	// In-session actions.
	actions      UpstreamActions
	mode         upstreamMode
	pending      ActionKind
	actionCh     chan actionEvent
	actionSeq    uint64
	actionCancel context.CancelFunc
	actionLines  []string
	actionErr    error
	actionPkg    string
	actionView   viewport.Model
	actionSteps  []actionStep
	actionDetail string
	actionError  string
	actionStart  time.Time
	lastActivity time.Time
	bumpOld      string
	bumpNew      string

	// Test options are remembered between runs. testInput edits one field of
	// testDraft while modeTestOptions is active.
	testOptions TestOptions
	testDraft   TestOptions
	testInput   string
	testField   int

	// Multi-select: v enters vim-style visual mode; j/k (and the other
	// navigation keys) extend the anchor..cursor range; v exits keeping the
	// selection; b with a non-empty selection bumps every selected package in
	// one combined commit.
	selection    map[string]bool
	visual       bool
	visualAnchor int
	multiBump    bool // the running action is a combined multi-bump

	// Commit message dialog state (multi-bump only). commitMsgWriter is the
	// write end of the pipe wired to the child's stdin; the accepted message
	// is written there as one line, then the pipe is closed.
	commitMsgInput  textinput.Model
	commitMsgWriter io.WriteCloser

	done bool
	quit bool

	// selectedPkg survives a refresh so a bump followed by test still targets
	// the same package even after it moves down the list.
	selectedPkg string

	width, height int
	showDetail    bool
	showHelp      bool
	autoprune     bool

	// Per-package bump outcomes parsed from child output, so a multi-bump can
	// update every row in place without a rescan.
	bumpPkgName  string
	bumpNewByPkg map[string]string

	// suspend parks the TUI's input reader while an external editor runs; set
	// by the command via SetSuspend after the tea program exists.
	suspend func(func()) error

	// seeded caches the startup snapshot by package: the first plan event
	// merges these values into the new rows so the table never blanks while
	// the background check runs.
	seeded      map[string]upstream.UpstreamResult
	saveResults func([]upstream.UpstreamResult)
	// refreshErr is a background-refresh failure. Unlike err it never ends
	// the session: the previous results stay on screen.
	refreshErr error

	// verifyPrompt is set when the bump confirmation asks about
	// --verify-compile because the target package has patches in files/.
	// Confirming (y/enter) runs the BumpVerify action; n opts out and runs
	// the plain bump; esc cancels.
	verifyPrompt bool

	// actionQueue holds actions requested while another runs. They execute
	// one at a time, in order, each through the confirmation flow.
	actionQueue []queuedAction
	// actionTargetPkg pins a queued action's package, so moving the cursor
	// during its confirmation prompt cannot retarget it.
	actionTargetPkg string

	checked int
	total   int
}

// queuedAction is one action waiting for the running action to finish.
type queuedAction struct {
	kind ActionKind
	pkg  string
}

// NewUpstreamModel builds the interactive model. Fetch is optional for tests;
// the command supplies one that runs upstream.RunWithTargets.
func NewUpstreamModel(opts UpstreamModelOptions) *UpstreamModel {
	theme := opts.Theme
	if theme == nil {
		theme = NewTheme(ThemeOptions{})
	}
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	fetch := opts.Fetch
	if fetch == nil {
		fetch = func(context.Context, func(upstream.Progress)) ([]upstream.UpstreamResult, error) {
			return nil, nil
		}
	}

	sp := spinner.New(spinner.WithSpinner(spinner.Dot))
	if theme.Color {
		sp.Style = theme.Renderer.NewStyle().Foreground(lipgloss.Color("39"))
	} else {
		sp.Style = theme.Renderer.NewStyle()
	}
	pr := progress.New(progress.WithWidth(40))
	vp := viewport.New(80, 6)
	av := viewport.New(80, 10)

	m := &UpstreamModel{
		ctx:         ctx,
		cancel:      opts.Cancel,
		fetch:       fetch,
		showAll:     opts.ShowAll,
		theme:       theme,
		overlay:     opts.Overlay,
		animate:     opts.Animate,
		dryRun:      opts.DryRun,
		state:       upstreamFetching,
		spinner:     sp,
		progress:    pr,
		viewport:    vp,
		actionView:  av,
		progressCh:  make(chan upstream.Progress, 128),
		actions:     opts.Actions,
		mode:        modeBrowse,
		testOptions: TestOptions{Mode: "compile"},
		selection:   map[string]bool{},
		width:       80,
		height:      24,
	}
	if opts.Suspend != nil {
		m.suspend = opts.Suspend
	}
	m.saveResults = opts.SaveResults
	if opts.SeedResults != nil {
		if seeded := opts.SeedResults(); len(seeded) > 0 {
			m.seeded = make(map[string]upstream.UpstreamResult, len(seeded))
			for _, r := range seeded {
				m.seeded[r.Package] = r
			}
			m.results = seeded
			m.applyFilter()
		}
	}
	m.commitMsgInput = newCommitInput(theme)
	return m
}

// editorName resolves $EDITOR, falling back to $VISUAL and vi.
func editorName() string {
	if e := os.Getenv("EDITOR"); e != "" {
		return e
	}
	if v := os.Getenv("VISUAL"); v != "" {
		return v
	}
	return "vi"
}

// newCommitInput builds the commit message editor line.
func newCommitInput(theme *Theme) textinput.Model {
	ti := textinput.New()
	ti.CharLimit = 500
	ti.Prompt = ""
	ti.Cursor.Style = theme.Renderer.NewStyle()
	if theme.Color {
		ti.TextStyle = theme.Renderer.NewStyle().Foreground(lipgloss.Color("252"))
		ti.Cursor.Style = theme.Renderer.NewStyle().Foreground(lipgloss.Color("208"))
	}
	return ti
}

// Init implements tea.Model.
func (m *UpstreamModel) Init() tea.Cmd {
	return m.startFetch()
}

func (m *UpstreamModel) startFetch() tea.Cmd {
	m.state = upstreamFetching
	m.done = false
	m.err = nil
	m.refreshErr = nil
	// Keep the previous results and pane on screen until the new plan
	// arrives; clearing them here flashed a blank view during discovery.
	m.checked = 0
	m.total = 0
	m.plan = nil
	m.pendingRows = nil
	m.widthsCache = nil
	m.progressCh = make(chan upstream.Progress, 128)
	m.mode = modeBrowse
	m.visual = false
	m.selection = map[string]bool{}
	m.commitMsgWriter = nil
	return tea.Batch(m.spinner.Tick, m.waitForProgress(m.progressCh), m.fetchCmd())
}

func (m *UpstreamModel) waitForProgress(ch chan upstream.Progress) tea.Cmd {
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return upstreamProgressClosedMsg{}
		}
		return upstreamProgressMsg(p)
	}
}

func (m *UpstreamModel) fetchCmd() tea.Cmd {
	ch := m.progressCh
	return func() tea.Msg {
		results, err := m.fetch(m.ctx, func(p upstream.Progress) {
			select {
			case ch <- p:
			case <-m.ctx.Done():
			}
		})
		close(ch)
		return upstreamDoneMsg{Results: results, Err: err}
	}
}

// Update implements tea.Model.
func (m *UpstreamModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.done && m.mode != modeRunning {
			return m, nil
		}
		return m, cmd

	case upstreamProgressMsg:
		p := upstream.Progress(msg)
		m.checked = p.Done
		m.total = p.Total
		if len(p.Plan) > 0 {
			m.plan = p.Plan
			m.pendingRows = make(map[string]bool, len(p.Plan))
			m.visible = m.visible[:0]
			for _, entry := range p.Plan {
				row := upstream.UpstreamResult{
					Package: entry.Package,
					Current: entry.Current,
					Depth:   entry.Depth,
					Source:  entry.Source,
					Target:  entry.Target,
				}
				// A seeded row keeps its cached answer until the check
				// replaces it; unknown packages start pending.
				if prev, ok := m.seeded[entry.Package]; ok {
					row.Latest = prev.Latest
					row.Status = prev.Status
					row.Error = prev.Error
					if row.Source.Label == "" {
						row.Source = prev.Source
					}
				} else {
					m.pendingRows[entry.Package] = true
				}
				m.visible = append(m.visible, row)
			}
			widths := m.reservedWidths(p.Plan)
			m.widthsCache = &widths
			m.cursor = 0
			m.offset = 0
		}
		if p.Result != nil {
			for i := range m.visible {
				if m.visible[i].Package == p.Package {
					m.visible[i] = *p.Result
					delete(m.pendingRows, p.Package)
					break
				}
			}
		}
		if m.width > 8 {
			m.progress.Width = m.width - 4
		}
		return m, m.waitForProgress(m.progressCh)

	case upstreamProgressClosedMsg:
		return m, nil

	case actionEventMsg:
		ev := actionEvent(msg)
		if ev.seq != 0 && ev.seq != m.actionSeq {
			// A cancelled action's reader can still deliver one buffered
			// event. Never let it finish, refresh, or prune for the action
			// that replaced it.
			return m, nil
		}
		if ev.done {
			m.actionErr = ev.err
			m.mode = modeBrowse
			m.commitMsgWriter = nil
			if len(m.actionQueue) > 0 {
				// The next queued action takes the floor; its post-action
				// refresh waits until the queue drains.
				m.dequeueNext()
				return m, nil
			}
			if ev.err == nil {
				if m.pending == ActionBump {
					if !m.multiBump && m.autoprune && !m.dryRun {
						if removed, err := m.pruneOlder(m.actionPkg); err == nil {
							for _, name := range removed {
								m.appendActionLine("autopruned " + name)
							}
						}
					}
					// A bump's outcome is already known; a rescan here only
					// shuffles the list. The row(s) update in place instead.
					m.applyBumpResult()
					return m, nil
				}
				return m, m.startFetch()
			}
			return m, nil
		}
		if ev.progress != nil {
			// A multi-bump proposes its combined commit message before
			// committing; open the dialog and wait for the user's choice.
			if ev.progress.CommitMessage != "" && m.mode == modeRunning {
				m.commitMsgInput.SetValue(ev.progress.CommitMessage)
				m.mode = modeCommitMsg
				return m, m.waitAction(m.actionCh)
			}
			m.applyActionProgress(*ev.progress)
			return m, m.waitAction(m.actionCh)
		}
		// Blank lines are real output. Treating ev.line == "" as "nothing"
		// used to stop the reader, leaving the rest of the action (including
		// its completion) stranded in the channel.
		m.appendActionLine(ev.line)
		return m, m.waitAction(m.actionCh)

	case actionClosedMsg:
		return m, nil

	case actionTickMsg:
		if m.mode == modeRunning {
			return m, m.actionTick()
		}
		return m, nil

	case upstreamDoneMsg:
		m.done = true
		if msg.Err != nil {
			if len(m.seeded) > 0 {
				// A failed background refresh keeps the cached table on
				// screen; only a session with nothing to show may fail.
				m.refreshErr = msg.Err
				m.state = upstreamResults
				return m, nil
			}
			m.err = msg.Err
			m.state = upstreamFailed
			return m, tea.Quit
		}
		results := msg.Results
		m.results = results
		m.applyFilter()
		m.state = upstreamResults
		if m.saveResults != nil {
			m.saveResults(results)
		}
		return m, nil

	case editorMsg:
		if m.mode != modeCommitMsg {
			return m, nil
		}
		if msg.err != nil {
			m.actionError = "editor: " + msg.err.Error()
			return m, clearScreenCmd()
		}
		m.commitMsgInput.SetValue(strings.TrimSuffix(msg.content, "\n"))
		// The editor painted over the alt screen; force a full redraw.
		return m, clearScreenCmd()

	case tea.KeyMsg:
		if m.mode == modeTestOptions {
			return m.updateTestOptions(msg)
		}
		if m.mode == modeCommitMsg {
			return m.updateCommitMsg(msg)
		}
		switch msg.Type {
		case tea.KeyCtrlC:
			m.quitWithCancel()
			return m, tea.Quit
		case tea.KeyEsc:
			switch m.mode {
			case modeConfirm:
				m.mode = modeBrowse
				m.actionTargetPkg = ""
				m.verifyPrompt = false
				return m, nil
			case modeRunning:
				if m.actionCancel != nil {
					m.actionCancel()
				}
				// Invalidate the cancelled run's completion: a signal error is
				// not a failure the user needs to see after pressing esc.
				m.actionSeq++
				// Cancelling the running action drops the whole queue: the
				// user asked to stop working, not to skip one step.
				m.actionQueue = nil
				m.actionTargetPkg = ""
				m.mode = modeBrowse
				return m, nil
			}
			// In normal mode esc first exits visual mode / clears the
			// selection; a second esc (with nothing selected) quits.
			if m.mode == modeBrowse && (m.visual || len(m.selection) > 0) {
				m.visual = false
				m.selection = map[string]bool{}
				if m.showDetail {
					m.updateDetail()
				}
				return m, nil
			}
			m.quitWithCancel()
			return m, tea.Quit
		case tea.KeyEnter:
			switch m.mode {
			case modeConfirm:
				return m, m.startAction()
			case modeBrowse:
				if m.state == upstreamResults && len(m.visible) > 0 {
					if m.showDetail && (len(m.actionLines) > 0 || m.actionErr != nil) {
						// Cycle: action result -> details -> closed.
						m.showDetail = false
						m.actionLines = nil
						m.actionErr = nil
						m.actionSteps = nil
						m.actionError = ""
						m.bumpOld = ""
						m.bumpNew = ""
					} else {
						m.showDetail = !m.showDetail
						m.updateDetail()
					}
				}
			}
			return m, nil
		}
		if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
			switch msg.Runes[0] {
			case 'q':
				m.quitWithCancel()
				return m, tea.Quit
			case '?':
				if m.mode == modeBrowse {
					m.showHelp = !m.showHelp
				}
				return m, nil
			case 'y':
				if m.mode == modeConfirm {
					return m, m.startAction()
				}
			case 'n':
				if m.mode == modeConfirm {
					if m.verifyPrompt {
						// Opt out of the compile check: bump anyway, plain.
						m.verifyPrompt = false
						return m, m.startAction()
					}
					m.mode = modeBrowse
					m.actionTargetPkg = ""
					return m, nil
				}
			case 'b', 'p', 't':
				if m.mode == modeRunning && len(m.visible) > 0 {
					// An action is running: queue this one for the cursor's
					// package instead. Actions stay serial until parallelism
					// is designed in.
					var kind ActionKind
					switch msg.Runes[0] {
					case 'b':
						kind = ActionBump
					case 'p':
						kind = ActionPrepare
					case 't':
						kind = ActionTest
					}
					if m.actions.enabled(kind) {
						m.actionQueue = append(m.actionQueue,
							queuedAction{kind: kind, pkg: m.selectedPackage()})
					}
					return m, nil
				}
				if m.mode == modeBrowse && m.state == upstreamResults && len(m.visible) > 0 {
					var kind ActionKind
					switch msg.Runes[0] {
					case 'b':
						kind = ActionBump
					case 'p':
						kind = ActionPrepare
					case 't':
						kind = ActionTest
					}
					if m.actions.enabled(kind) {
						if kind == ActionTest {
							m.testDraft = m.testOptions
							m.testInput = ""
							m.testField = 0
							m.mode = modeTestOptions
						} else {
							m.pending = kind
							// A single-package bump of a package with patches in
							// files/ offers the compile check at the prompt.
							m.verifyPrompt = kind == ActionBump && len(m.selection) == 0 &&
								m.actions.BumpVerify != nil && m.pkgHasPatches(m.selectedPackage())
							m.mode = modeConfirm
						}
					}
					return m, nil
				}
			case 'v':
				if m.mode == modeBrowse && m.state == upstreamResults && len(m.visible) > 0 {
					if m.visual {
						// Second v exits visual mode; the selection is kept.
						m.visual = false
					} else {
						// Enter visual mode: the cursor row is the anchor and the
						// only selected row; j/k extend from here.
						m.visual = true
						m.visualAnchor = m.cursor
						m.selection = map[string]bool{m.selectedPackage(): true}
					}
					if m.showDetail {
						m.updateDetail()
					}
				}
				return m, nil
			case 's':
				if m.mode == modeBrowse && m.state == upstreamResults && len(m.visible) > 0 {
					m.selectedPkg = m.selectedPackage()
					m.sortBy = (m.sortBy + 1) % sortModes
					m.sortVisible()
				}
				return m, nil
			case 'R':
				if m.mode == modeBrowse && m.state == upstreamResults {
					m.selectedPkg = m.selectedPackage()
					return m, m.startFetch()
				}
			case 'x':
				if m.mode == modeBrowse && m.state == upstreamResults &&
					m.showDetail && len(m.visible) > 0 {
					m.pending = ActionPrune
					m.mode = modeConfirm
				}
				return m, nil
			case 'A':
				if m.mode == modeBrowse && m.state == upstreamResults {
					m.autoprune = !m.autoprune
					m.updateDetail()
				}
				return m, nil
			}
		}
		if (m.mode == modeBrowse || m.mode == modeRunning) &&
			(m.state == upstreamResults || m.state == upstreamFetching) {
			m.navigate(msg.String())
			// In visual mode every navigation key extends the range, like vim.
			if m.visual {
				m.extendVisualSelection()
			}
		}
		return m, nil
	}

	return m, nil
}

// updateTestOptions handles the pre-test prompt: pick a mode, edit custom
// phases or USE flags, then enter to run.
func (m *UpstreamModel) updateTestOptions(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlC:
		m.quitWithCancel()
		return m, tea.Quit
	case tea.KeyEsc:
		m.mode = modeBrowse
		m.testField = 0
		m.testInput = ""
		return m, nil
	case tea.KeyEnter:
		m.commitTestInput()
		m.testOptions = m.testDraft
		m.testField = 0
		m.testInput = ""
		m.pending = ActionTest
		return m, m.startAction()
	case tea.KeyTab:
		m.commitTestInput()
		m.testField = (m.testField + 1) % 3
		switch m.testField {
		case 1:
			m.testInput = strings.Join(m.testDraft.Phases, " ")
		case 2:
			m.testInput = m.testDraft.Use
		default:
			m.testInput = ""
		}
		return m, nil
	case tea.KeyBackspace:
		if m.testField != 0 && m.testInput != "" {
			runes := []rune(m.testInput)
			m.testInput = string(runes[:len(runes)-1])
		}
		return m, nil
	}

	if msg.Type != tea.KeyRunes || len(msg.Runes) != 1 {
		return m, nil
	}
	r := msg.Runes[0]
	if m.testField != 0 {
		m.testInput += string(r)
		return m, nil
	}
	if r == 'q' {
		m.quitWithCancel()
		return m, tea.Quit
	}
	switch r {
	case 'c':
		m.testDraft.Mode = "compile"
	case 'm':
		m.testDraft.Mode = "merge"
	case 'd':
		m.testDraft.Mode = "default"
	case 'p':
		m.testField = 1
		m.testInput = strings.Join(m.testDraft.Phases, " ")
	case 'u':
		m.testField = 2
		m.testInput = m.testDraft.Use
	}
	return m, nil
}

// commitTestInput copies the active field's buffer into the draft options.
func (m *UpstreamModel) commitTestInput() {
	switch m.testField {
	case 1:
		if phases := strings.Fields(m.testInput); len(phases) > 0 {
			m.testDraft.Mode = "phases"
			m.testDraft.Phases = phases
		}
	case 2:
		m.testDraft.Use = strings.TrimSpace(m.testInput)
	}
}

// updateCommitMsg handles the multi-bump commit message dialog: type to edit
// inline, ctrl-e for $EDITOR, enter to commit, esc to cancel.
func (m *UpstreamModel) updateCommitMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlC:
		m.cancelCommitMsg()
		return m, tea.Quit
	case tea.KeyEsc:
		m.cancelCommitMsg()
		return m, nil
	case tea.KeyEnter:
		m.sendCommitMessage(strings.TrimSpace(m.commitMsgInput.Value()))
		m.mode = modeRunning
		return m, m.waitAction(m.actionCh)
	}
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == 'e' {
		// e opens $EDITOR; it must not be typed into the message buffer.
		return m, m.editCommitMsg()
	}
	m.commitMsgInput, _ = m.commitMsgInput.Update(msg)
	return m, nil
}

// sendCommitMessage writes the accepted message to the waiting child (one
// line on its stdin) and closes the pipe so a child that keeps reading sees
// EOF.
func (m *UpstreamModel) sendCommitMessage(msg string) {
	if m.commitMsgWriter == nil {
		return
	}
	w := m.commitMsgWriter
	m.commitMsgWriter = nil
	// io.Pipe writes block until the child reads; the normal path does, but
	// if the child died first the write must not wedge the event loop.
	go func() {
		_, _ = fmt.Fprintln(w, msg)
		_ = w.Close()
	}()
}

// cancelCommitMsg aborts the commit: the child is killed after it has bumped
// and prepared, so the overlay keeps the uncommitted changes.
func (m *UpstreamModel) cancelCommitMsg() {
	if m.commitMsgWriter != nil {
		_ = m.commitMsgWriter.Close()
		m.commitMsgWriter = nil
	}
	if m.actionCancel != nil {
		m.actionCancel()
	}
	// Invalidate the killed run's completion event.
	m.actionSeq++
	m.mode = modeBrowse
	m.visual = false
	m.selection = map[string]bool{}
	m.actionErr = errors.New("commit cancelled: changes left uncommitted")
	m.actionError = "commit cancelled: changes left uncommitted (no commit was made)"
	m.appendActionLine(m.actionError)
	m.updateDetail()
}

// editCommitMsg hands the terminal to $EDITOR with the current draft and
// returns the edited content. Suspend releases the TUI's input reader and
// the terminal for the editor's duration, then restores both.
func (m *UpstreamModel) editCommitMsg() tea.Cmd {
	return func() tea.Msg {
		path := filepath.Join(os.TempDir(), fmt.Sprintf("larry-commit-msg-%d", os.Getpid()))
		if err := os.WriteFile(path, []byte(m.commitMsgInput.Value()+"\n"), 0600); err != nil {
			return editorMsg{err: fmt.Errorf("write temp file: %w", err)}
		}
		defer func() { _ = os.Remove(path) }()
		if m.suspend == nil {
			return editorMsg{err: errors.New("external editor unavailable (no terminal suspend)")}
		}
		var runErr error
		err := m.suspend(func() {
			c := exec.Command(editorName(), path)
			c.Stdin = os.Stdin
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			runErr = c.Run()
		})
		if err != nil || runErr != nil {
			if runErr != nil {
				err = runErr
			}
			return editorMsg{err: err}
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return editorMsg{err: err}
		}
		return editorMsg{content: strings.TrimSuffix(string(content), "\n")}
	}
}

func (m *UpstreamModel) quitWithCancel() {
	m.quit = true
	if m.actionCancel != nil {
		m.actionCancel()
	}
	if m.cancel != nil {
		m.cancel()
	}
}

func (m *UpstreamModel) startAction() tea.Cmd {
	if m.pending == ActionPrune {
		if len(m.visible) == 0 {
			m.mode = modeBrowse
			return nil
		}
		pkg := m.visible[m.Selected()].Package
		m.selectedPkg = pkg
		m.actionPkg = pkg
		m.actionLines = nil
		m.actionErr = nil
		if m.dryRun {
			if names := m.prunableNames(pkg); len(names) > 0 {
				m.appendActionLine("dry-run: would prune " + strings.Join(names, ", "))
			} else {
				m.appendActionLine("nothing to prune: only the newest ebuild remains")
			}
			m.mode = modeBrowse
			m.updateDetail()
			return nil
		}
		removed, err := m.pruneOlder(pkg)
		for _, name := range removed {
			m.appendActionLine("pruned " + name)
		}
		if err != nil {
			m.actionErr = err
			m.appendActionLine("!!! prune failed: " + err.Error())
		} else if len(removed) == 0 {
			m.appendActionLine("nothing to prune: only the newest ebuild remains")
		}
		m.mode = modeBrowse
		m.updateDetail()
		return nil
	}
	var fn ActionFunc
	if m.pending != ActionTest {
		fn = m.actions.forKind(m.pending)
	}
	// Confirmed at the patched-package prompt: run the compile-check bump.
	// The n (opt-out) and esc paths clear the flag before reaching here.
	verify := m.verifyPrompt
	m.verifyPrompt = false
	if verify && m.pending == ActionBump && m.actions.BumpVerify != nil {
		fn = m.actions.BumpVerify
	}
	// A non-empty multi-select turns a bump into a combined run: every
	// selected package is bumped, prepared, and committed together. Decide
	// before the availability guard: a multi-bump needs no single Bump func.
	m.multiBump = m.pending == ActionBump && len(m.selection) > 0
	if m.multiBump && m.actions.BumpMulti == nil {
		m.multiBump = false
		m.visual = false
		m.selection = map[string]bool{}
	}
	if (fn == nil && m.pending != ActionTest && !m.multiBump) || len(m.visible) == 0 {
		m.mode = modeBrowse
		return nil
	}
	testFn := m.actions.Test
	if m.pending == ActionTest && testFn == nil {
		m.mode = modeBrowse
		return nil
	}
	pkg := m.visible[m.Selected()].Package
	if m.actionTargetPkg != "" {
		// A queued action keeps the package it was queued for, even if the
		// cursor moved while its confirmation prompt was up.
		pkg = m.actionTargetPkg
	}
	m.selectedPkg = pkg
	m.actionPkg = pkg
	m.mode = modeRunning
	m.actionTargetPkg = ""
	m.actionLines = nil
	m.actionErr = nil
	m.actionSteps = nil
	m.actionDetail = ""
	m.actionError = ""
	m.bumpOld = ""
	m.bumpNew = ""
	m.bumpPkgName = ""
	m.bumpNewByPkg = nil
	m.commitMsgWriter = nil
	m.actionStart = time.Now()
	m.lastActivity = m.actionStart
	m.actionView.SetContent("")

	if m.multiBump {
		m.actionPkg = strings.Join(m.SelectedPackages(), ", ")
		return m.startMultiBump()
	}
	return m.startSingleAction(fn, testFn, pkg)
}

// dequeueNext promotes the next queued action into the confirmation flow.
// The queue is strictly serial: one action at a time, in request order.
func (m *UpstreamModel) dequeueNext() {
	if len(m.actionQueue) == 0 {
		return
	}
	q := m.actionQueue[0]
	m.actionQueue = m.actionQueue[1:]
	// Queued actions always target a single package: multi-select belongs
	// to the browse flow.
	m.visual = false
	m.selection = map[string]bool{}
	m.pending = q.kind
	m.actionTargetPkg = q.pkg
	m.selectedPkg = q.pkg
	m.restoreSelection()
	m.verifyPrompt = q.kind == ActionBump &&
		m.actions.BumpVerify != nil && m.pkgHasPatches(q.pkg)
	m.mode = modeConfirm
}

// startSingleAction runs one action (bump/prepare/test) for one package.
func (m *UpstreamModel) startSingleAction(fn ActionFunc, testFn TestActionFunc, pkg string) tea.Cmd {
	return m.launchAction(fn, testFn, pkg, nil)
}

// startMultiBump runs the combined bump for every selected package.
func (m *UpstreamModel) startMultiBump() tea.Cmd {
	pkgs := m.SelectedPackages()
	if len(pkgs) == 0 {
		m.mode = modeBrowse
		return nil
	}
	multiFn := m.actions.BumpMulti
	return m.launchAction(nil, nil, "", func(line func(string), progress func(ActionProgress),
		stdin io.Reader) error {
		return multiFn(m.ctx, pkgs, line, progress, stdin)
	})
}

// launchAction wires the child's goroutine: output and progress events flow
// through the action channel. For multi-bumps the model owns the child's
// stdin: the dialog writes the final commit message line to it.
func (m *UpstreamModel) launchAction(fn ActionFunc, testFn TestActionFunc, pkg string,
	multi func(line func(string), progress func(ActionProgress), stdin io.Reader) error) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.actionCancel = cancel
	m.actionSeq++
	seq := m.actionSeq
	ch := make(chan actionEvent, 128)
	m.actionCh = ch

	line := func(line string) {
		select {
		case ch <- actionEvent{seq: seq, line: line}:
		case <-ctx.Done():
		}
	}
	progress := func(p ActionProgress) {
		select {
		case ch <- actionEvent{seq: seq, progress: &p}:
		case <-ctx.Done():
		}
	}

	go func() {
		defer close(ch)
		var err error
		switch {
		case multi != nil:
			stdinR, stdinW := io.Pipe()
			m.commitMsgWriter = stdinW
			err = multi(line, progress, stdinR)
		case m.pending == ActionTest:
			err = testFn(ctx, pkg, m.testOptions, line, progress)
		default:
			err = fn(ctx, pkg, line, progress)
		}
		select {
		case ch <- actionEvent{seq: seq, done: true, err: err}:
		case <-ctx.Done():
		}
	}()
	if m.animate {
		return tea.Batch(m.waitAction(ch), m.spinner.Tick, m.actionTick())
	}
	return m.waitAction(ch)
}

// actionTick schedules the next elapsed-time refresh.
func (m *UpstreamModel) actionTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return actionTickMsg(t)
	})
}

// applyActionProgress folds one structured event into the checklist. Steps
// named by the child are appended on first sight, so commands that discover
// their steps as they go do not need an up-front list.
func (m *UpstreamModel) applyActionProgress(p ActionProgress) {
	m.lastActivity = time.Now()
	if p.Message != "" && p.Step == "" {
		m.actionDetail = p.Message
	}
	if len(p.Steps) > 0 {
		m.actionSteps = make([]actionStep, 0, len(p.Steps))
		for _, name := range p.Steps {
			m.actionSteps = append(m.actionSteps, actionStep{name: name})
		}
		m.advancePending()
	}
	if p.Step != "" {
		if p.State == ActionStepRunning {
			// A new step starting proves the previous one finished; the child
			// does not always send the done transition for it.
			m.settleRunning(p.Step)
		}
		for i := range m.actionSteps {
			if m.actionSteps[i].name == p.Step {
				m.actionSteps[i].state = p.State
				m.advancePending()
				return
			}
		}
		m.actionSteps = append(m.actionSteps, actionStep{name: p.Step, state: p.State})
		m.advancePending()
		return
	}
	if p.Done || p.Failed {
		state := ActionStepDone
		if p.Failed {
			state = ActionStepFailed
		}
		for i := range m.actionSteps {
			if m.actionSteps[i].state == ActionStepPending || m.actionSteps[i].state == ActionStepRunning {
				m.actionSteps[i].state = state
			}
		}
	}
}

// settleRunning marks every running step except name as done, so the
// checklist never shows two spinners at once.
func (m *UpstreamModel) settleRunning(name string) {
	for i := range m.actionSteps {
		if m.actionSteps[i].name != name && m.actionSteps[i].state == ActionStepRunning {
			m.actionSteps[i].state = ActionStepDone
		}
	}
}

// advancePending marks the next pending step running when the current one
// finishes. The child may be slow to announce the next step (or the event may
// be lost), so the checklist must never imply that nothing is happening.
func (m *UpstreamModel) advancePending() {
	for _, step := range m.actionSteps {
		if step.state == ActionStepRunning {
			return
		}
	}
	for i := range m.actionSteps {
		if m.actionSteps[i].state == ActionStepPending {
			m.actionSteps[i].state = ActionStepRunning
			return
		}
	}
}

func (m *UpstreamModel) waitAction(ch chan actionEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return actionClosedMsg{}
		}
		return actionEventMsg(ev)
	}
}

// maxActionLogLines bounds the retained child output; older lines are dropped
// so a verbose merge cannot make every Update quadratic.
const maxActionLogLines = 2000

func (m *UpstreamModel) appendActionLine(line string) {
	m.lastActivity = time.Now()
	if isActionErrorLine(line) {
		m.actionError = line
	}
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "Old version:"):
		m.bumpOld = strings.TrimSpace(strings.TrimPrefix(trimmed, "Old version:"))
		return
	case strings.HasPrefix(trimmed, "New version:"):
		m.bumpNew = strings.TrimSpace(strings.TrimPrefix(trimmed, "New version:"))
		if m.bumpOld != "" {
			m.actionDetail = m.bumpOld + " → " + m.bumpNew
		}
		// Multi-bump: remember the outcome per package so every row can be
		// updated in place when the combined run finishes.
		if m.bumpPkgName != "" {
			if m.bumpNewByPkg == nil {
				m.bumpNewByPkg = make(map[string]string)
			}
			m.bumpNewByPkg[m.bumpPkgName] = m.bumpNew
		}
		return
	case strings.HasPrefix(trimmed, "Package:"):
		m.bumpPkgName = strings.TrimSpace(strings.TrimPrefix(trimmed, "Package:"))
		return
	case strings.HasPrefix(trimmed, "Bumped:"):
		// Folded into the pane's structured summary; do not duplicate here.
		return
	}
	m.actionLines = append(m.actionLines, line)
	if len(m.actionLines) > maxActionLogLines {
		m.actionLines = m.actionLines[len(m.actionLines)-maxActionLogLines:]
	}
	m.actionView.SetContent(strings.Join(m.actionLines, "\n"))
	m.actionView.GotoBottom()
}

// isActionErrorLine recognises the logger and CLI error prefixes used by
// child commands.
func isActionErrorLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(trimmed, "!!!") ||
		strings.HasPrefix(trimmed, "larry:") ||
		strings.HasPrefix(lower, "error:")
}

func (m *UpstreamModel) applyFilter() {
	byPkg := make(map[string]upstream.UpstreamResult, len(m.results))
	for _, r := range m.results {
		byPkg[r.Package] = r
	}

	// Rows already on screen keep their position across refreshes, so a
	// bump that turns a package up to date never shuffles the list. Rows
	// unseen in the previous view are appended: actionable first, then the
	// rest, both in deterministic discovery order.
	prev := m.visible
	m.visible = m.visible[:0]
	seen := make(map[string]bool, len(prev)+len(m.results))
	for _, r := range prev {
		nr, ok := byPkg[r.Package]
		if ok && (m.showAll || nr.Status.IsSignificant()) {
			m.visible = append(m.visible, nr)
			seen[r.Package] = true
		}
	}
	for _, r := range m.results {
		if !seen[r.Package] && r.Status.IsSignificant() {
			m.visible = append(m.visible, r)
			seen[r.Package] = true
		}
	}
	if m.showAll {
		for _, r := range m.results {
			if !seen[r.Package] {
				m.visible = append(m.visible, r)
				seen[r.Package] = true
			}
		}
	}
	m.sortVisible()
	m.resize()
}

// sortVisible reorders the table by the active sort mode. The sort is stable,
// so rows inside one sort group keep their relative (discovery or previous)
// order and a refresh never shuffles a list that already satisfies the mode.
func (m *UpstreamModel) sortVisible() {
	if len(m.visible) <= 1 {
		m.restoreSelection()
		return
	}
	sort.SliceStable(m.visible, func(i, j int) bool {
		a, b := m.visible[i], m.visible[j]
		switch m.sortBy {
		case sortNameAsc:
			return a.Package < b.Package
		case sortNameDesc:
			return a.Package > b.Package
		case sortStatus:
			if ra, rb := statusRank(a.Status), statusRank(b.Status); ra != rb {
				return ra < rb
			}
			return a.Package < b.Package
		default:
			return a.Status.IsSignificant() && !b.Status.IsSignificant()
		}
	})
	m.restoreSelection()
}

// applyBumpResult folds a successful bump into the table in place: the
// bumped package's current version becomes the new one and its status is
// recomputed against the known latest, without a rescan that would shuffle
// the list the user was browsing.
func (m *UpstreamModel) applyBumpResult() {
	if m.multiBump {
		for pkg, newVer := range m.bumpNewByPkg {
			m.applyBumpToRow(pkg, newVer)
		}
		m.bumpNewByPkg = nil
		m.visual = false
		m.selection = map[string]bool{}
		if m.showDetail {
			m.updateDetail()
		}
		return
	}
	if m.bumpNew == "" || m.actionPkg == "" {
		return
	}
	m.applyBumpToRow(m.actionPkg, m.bumpNew)
	if m.showDetail {
		m.updateDetail()
	}
}

// pkgMatches reports whether a child-reported package name refers to the
// row. The bump child prints the PN while rows are keyed
// "category/package", so the PN suffix is accepted too.
func pkgMatches(row, reported string) bool {
	if row == reported {
		return true
	}
	if i := strings.LastIndex(row, "/"); i >= 0 && row[i+1:] == reported {
		return true
	}
	return false
}

// applyBumpToRow updates one package's row in place after a bump.
func (m *UpstreamModel) applyBumpToRow(pkg, newVer string) {
	for i := range m.visible {
		if !pkgMatches(m.visible[i].Package, pkg) {
			continue
		}
		r := &m.visible[i]
		r.Current = newVer
		r.Error = ""
		if r.Latest == "" {
			// No upstream version to compare against; keep the old status.
			return
		}
		// Compare, never string-equality: a bumped ebuild's version can be
		// spelled differently from the scanned tag ("1.1" vs "1.1.0") while
		// being the same release, and that is up to date.
		switch c := version.Compare(newVer, r.Latest); {
		case c == 0:
			r.Status = upstream.StatusUpToDate
		case c > 0:
			r.Status = upstream.StatusAhead
		default:
			r.Status = upstream.StatusOutdated
		}
		return
	}
}

// restoreSelection puts the cursor back on the package that survived a
// refresh, falling back to the first row.
func (m *UpstreamModel) restoreSelection() {
	m.cursor = 0
	m.offset = 0
	if m.selectedPkg != "" {
		for i, r := range m.visible {
			if r.Package == m.selectedPkg {
				m.cursor = i
				break
			}
		}
	}
	m.ensureCursorVisible()
	if m.showDetail {
		m.updateDetail()
	}
}

// extendVisualSelection replaces the selection with the anchor..cursor
// range, so moving the cursor in visual mode extends or shrinks it.
func (m *UpstreamModel) extendVisualSelection() {
	lo, hi := m.visualAnchor, m.cursor
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo < 0 {
		lo = 0
	}
	if hi >= len(m.visible) {
		hi = len(m.visible) - 1
	}
	m.selection = make(map[string]bool, hi-lo+1)
	for i := lo; i <= hi; i++ {
		m.selection[m.visible[i].Package] = true
	}
}

// navigate moves the cursor. Keeping this in the model (rather than a table
// component) lets cells carry ANSI colour without breaking width math.
func (m *UpstreamModel) navigate(key string) {
	if len(m.visible) == 0 {
		return
	}
	page := m.listHeight()
	switch key {
	case "up", "k":
		m.cursor--
	case "down", "j":
		m.cursor++
	case "pgup", "b":
		m.cursor -= page
	case "pgdown", "f":
		m.cursor += page
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(m.visible) - 1
	default:
		return
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor >= len(m.visible) {
		m.cursor = len(m.visible) - 1
	}
	m.ensureCursorVisible()
	if m.showDetail {
		m.updateDetail()
	}
}

// ensureCursorVisible scrolls the window so the cursor row stays on screen.
func (m *UpstreamModel) ensureCursorVisible() {
	height := m.listHeight()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+height {
		m.offset = m.cursor - height + 1
	}
	maxOffset := len(m.visible) - height
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.offset > maxOffset {
		m.offset = maxOffset
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

// listHeight is the number of table rows that fit between the title, header,
// detail pane, action pane, and footer at the current terminal size.
func (m *UpstreamModel) listHeight() int {
	height := m.height - 3
	if m.paneVisible() {
		height -= m.actionPaneHeight()
	}
	if m.mode == modeConfirm {
		height--
	}
	if m.mode == modeCommitMsg {
		height -= 2 // commit message label + input line
	}
	if height < 1 {
		height = 1
	}
	return height
}

// paneVisible reports whether the lower pane is on screen.
func (m *UpstreamModel) paneVisible() bool {
	return m.mode == modeRunning || m.mode == modeCommitMsg || m.showDetail ||
		len(m.actionLines) > 0 || m.actionErr != nil
}

// actionPaneHeight is the height of the shared details/action pane.
func (m *UpstreamModel) actionPaneHeight() int {
	height := m.height / 3
	if height < 7 {
		height = 7
	}
	if height > 14 {
		height = 14
	}
	return height
}

func (m *UpstreamModel) resize() {
	// Widths depend on the terminal; a plan-time cache must not lock the
	// table to the size it had when the plan arrived.
	m.widthsCache = nil
	m.viewport.Width = m.width
	m.viewport.Height = 6
	m.actionView.Width = m.width
	m.actionView.Height = 10
	m.progress.Width = m.width - 4
	m.ensureCursorVisible()
}

var upstreamColumnTitles = [5]string{"PACKAGE", "CURRENT", "LATEST", "STATUS", "SOURCE"}

// rowValues returns the plain text of each cell. ANSI is added at render time
// so column widths are measured on visible text, never on escape sequences.
func (m *UpstreamModel) rowValues(r upstream.UpstreamResult) [5]string {
	cell := m.theme.PackageCell(r)
	if m.selection[r.Package] {
		cell = "▸ " + cell
	}
	return [5]string{
		cell,
		r.Current,
		r.Latest,
		r.Status.String(),
		upstream.SourceText(r),
	}
}

// columnWidths sizes columns to their content, then gives SOURCE whatever is
// left. SOURCE is the first column to truncate; only when it hits its minimum
// do PACKAGE, STATUS, CURRENT, and LATEST give up space.
func (m *UpstreamModel) columnWidths() [5]int {
	if m.widthsCache != nil {
		return *m.widthsCache
	}
	rows := make([][5]string, 0, len(m.visible))
	for _, r := range m.visible {
		rows = append(rows, m.rowValues(r))
	}
	return m.columnWidthsFor(rows)
}

// reservedWidths sizes columns from the plan alone, reserving room for the
// status labels and typical version strings so the layout does not jump when
// results arrive.
func (m *UpstreamModel) reservedWidths(plan []upstream.PlanEntry) [5]int {
	const (
		latestReserve = 12
		statusReserve = 11 // "HAS-RELEASE"
	)
	rows := make([][5]string, 0, len(plan))
	for _, entry := range plan {
		rows = append(rows, [5]string{
			m.theme.PackageCell(upstream.UpstreamResult{Package: entry.Package, Depth: entry.Depth}),
			entry.Current,
			strings.Repeat(" ", latestReserve),
			strings.Repeat(" ", statusReserve),
			upstream.SourceText(upstream.UpstreamResult{Source: entry.Source}),
		})
	}
	return m.columnWidthsFor(rows)
}

func (m *UpstreamModel) columnWidthsFor(rows [][5]string) [5]int {
	natural := [5]int{}
	for i, title := range upstreamColumnTitles {
		natural[i] = runewidth.StringWidth(title)
	}
	for _, values := range rows {
		for i, v := range values {
			natural[i] = max(natural[i], runewidth.StringWidth(v))
		}
	}

	widths := natural
	// One space of padding on each side of every cell.
	avail := m.width - 2*len(upstreamColumnTitles)
	if avail < len(upstreamColumnTitles) {
		avail = len(upstreamColumnTitles)
	}

	sumFixed := func() int {
		return widths[0] + widths[1] + widths[2] + widths[3]
	}

	const minSource = 6
	if source := avail - sumFixed(); source < minSource {
		deficit := minSource - source

		// PACKAGE keeps at least 12 columns before it yields.
		shrink := min(deficit, max(0, widths[0]-12))
		widths[0] -= shrink
		deficit -= shrink

		// Then trim STATUS and the two version columns back to their headers.
		for _, i := range []int{3, 1, 2} {
			header := runewidth.StringWidth(upstreamColumnTitles[i])
			shrink = min(deficit, max(0, widths[i]-header))
			widths[i] -= shrink
			deficit -= shrink
		}
		if deficit > 0 {
			shrink = min(deficit, max(0, widths[0]-4))
			widths[0] -= shrink
		}
	}
	widths[4] = max(avail-sumFixed(), 1)

	if total := sumFixed() + widths[4]; total > avail {
		widths[4] -= total - avail
		if widths[4] < 1 {
			widths[4] = 1
		}
	}
	return widths
}

// renderTable draws the fixed-width header plus the visible slice of rows. It
// pads short pages so the footer stays on the last line of the screen.
func (m *UpstreamModel) renderTable() string {
	widths := m.columnWidths()
	lines := make([]string, 0, m.listHeight()+1)

	var header strings.Builder
	for i, title := range upstreamColumnTitles {
		header.WriteString(renderPaddedCell(title, widths[i], m.theme.TableHeaderCell(), "", m.theme))
	}
	lines = append(lines, header.String())

	height := m.listHeight()
	end := min(m.offset+height, len(m.visible))
	for i := m.offset; i < end; i++ {
		lines = append(lines, m.renderRow(m.visible[i], i == m.cursor, widths))
	}
	blank := strings.Repeat(" ", m.width)
	for len(lines) < height+1 {
		lines = append(lines, blank)
	}
	return strings.Join(lines, "\n")
}

func (m *UpstreamModel) renderRow(r upstream.UpstreamResult, selected bool, widths [5]int) string {
	pending := m.state == upstreamFetching && m.pendingRows[r.Package]
	values := m.rowValues(r)
	if pending {
		values[2] = m.spinnerGlyph()
		values[3] = m.spinnerGlyph()
	}
	var b strings.Builder
	for i, value := range values {
		style := m.theme.TableCell()
		switch {
		case selected:
			style = m.theme.TableSelectedCell()
		case i == 0 && m.selection[r.Package]:
			style = m.theme.TableMarkedCell()
		case i == 3 && !pending:
			style = m.theme.StatusStyle(r.Status)
		}
		url := ""
		if i == 4 && !pending && r.Status != upstream.StatusDeprecated {
			url = r.Source.URL
		}
		b.WriteString(renderPaddedCell(value, widths[i], style, url, m.theme))
	}
	return b.String()
}

// spinnerGlyph returns the current spinner frame without ANSI, so it can be
// measured and padded like any other cell.
func (m *UpstreamModel) spinnerGlyph() string {
	return ansi.Strip(m.spinner.View())
}

// renderPaddedCell truncates on visible width, pads inside the style, then
// wraps only the text in a hyperlink, so background and link stay aligned.
func renderPaddedCell(text string, width int, style lipgloss.Style, url string, theme *Theme) string {
	text = truncateToWidth(text, width)
	padding := width - runewidth.StringWidth(text)
	if padding < 0 {
		padding = 0
	}
	if url != "" {
		text = theme.Link(url, text)
	}
	return style.Render(" " + text + strings.Repeat(" ", padding) + " ")
}

// truncateToWidth shortens plain text to width cells, ending with an ellipsis.
func truncateToWidth(text string, width int) string {
	if runewidth.StringWidth(text) <= width {
		return text
	}
	if width <= 1 {
		return "…"
	}
	var b strings.Builder
	used := 0
	for _, r := range text {
		rw := runewidth.RuneWidth(r)
		if used+rw > width-1 {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	b.WriteString("…")
	return b.String()
}

func (m *UpstreamModel) updateDetail() {
	if len(m.visible) == 0 {
		m.viewport.SetContent("")
		return
	}
	r := m.visible[m.Selected()]
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", r.Package)
	fmt.Fprintf(&b, "Current: %s    Latest: %s\n", r.Current, r.Latest)
	fmt.Fprintf(&b, "Status:  %s\n", r.Status.String())
	if r.Source.URL != "" {
		fmt.Fprintf(&b, "Source:  %s\n", r.Source.URL)
	} else if r.Source.Label != "" {
		fmt.Fprintf(&b, "Source:  %s\n", r.Source.Label)
	}
	if r.Target != "" {
		fmt.Fprintf(&b, "Target:  %s\n", r.Target)
	}
	if r.Error != "" {
		fmt.Fprintf(&b, "Error:   %s\n", r.Error)
	}
	fmt.Fprintf(&b, "Depth:   %d\n", r.Depth)

	if ebuilds := m.overlayEbuilds(r.Package); len(ebuilds) > 0 {
		versions := make([]string, 0, len(ebuilds))
		for _, eb := range ebuilds {
			versions = append(versions, eb.PVR)
		}
		fmt.Fprintf(&b, "In overlay: %s\n", strings.Join(versions, "  "))
		auto := "off"
		if m.autoprune {
			auto = "on"
		}
		fmt.Fprintf(&b, "Prune: x remove %d older ebuild(s)   A: autoprune %s\n",
			m.prunableCount(ebuilds), auto)
	}
	m.viewport.SetContent(b.String())
}

// overlayEbuilds lists the package's ebuilds in the overlay, oldest first.
func (m *UpstreamModel) overlayEbuilds(pkg string) []*atom.ParsedEbuild {
	if m.overlay == "" || pkg == "" {
		return nil
	}
	ebuilds, err := atom.ListEbuilds(filepath.Join(m.overlay, pkg))
	if err != nil {
		return nil
	}
	return ebuilds
}

// pkgHasPatches reports whether any ebuild in the package references a patch:
// a PATCHES assignment, an epatch/eapply argument, or a *.patch/*.diff file
// under files/. Detection goes through the one patch-reference detector
// (internal/ebuild.DetectPatchRefs).
func (m *UpstreamModel) pkgHasPatches(pkg string) bool {
	for _, eb := range m.overlayEbuilds(pkg) {
		content, err := os.ReadFile(eb.Path)
		if err != nil {
			continue
		}
		filesDir := filepath.Join(filepath.Dir(eb.Path), "files")
		if refs, _ := ebuild.DetectPatchRefs(string(content), filesDir); len(refs) > 0 {
			return true
		}
	}
	return false
}

// verifyPromptPkg is the package the active verify-compile prompt targets:
// a queued action pins its package, otherwise the cursor's row.
func (m *UpstreamModel) verifyPromptPkg() string {
	if m.actionTargetPkg != "" {
		return m.actionTargetPkg
	}
	return m.selectedPackage()
}

// prunableCount is how many ebuilds x would remove: every non-live ebuild
// except the newest.
func (m *UpstreamModel) prunableCount(ebuilds []*atom.ParsedEbuild) int {
	newest := -1
	for i, eb := range ebuilds {
		if !eb.Live {
			newest = i
		}
	}
	count := 0
	for i, eb := range ebuilds {
		if !eb.Live && i != newest {
			count++
		}
	}
	return count
}

// prunableNames lists the ebuilds pruneOlder would delete, newest-first order.
func (m *UpstreamModel) prunableNames(pkg string) []string {
	ebuilds := m.overlayEbuilds(pkg)
	newest := -1
	for i, eb := range ebuilds {
		if !eb.Live {
			newest = i
		}
	}
	var names []string
	for i, eb := range ebuilds {
		if !eb.Live && i != newest {
			names = append(names, filepath.Base(eb.Path))
		}
	}
	return names
}

// pruneOlder removes every non-live ebuild except the newest, returning the
// removed paths. Live ebuilds are always kept.
func (m *UpstreamModel) pruneOlder(pkg string) ([]string, error) {
	ebuilds := m.overlayEbuilds(pkg)
	newest := -1
	for i, eb := range ebuilds {
		if !eb.Live {
			newest = i
		}
	}
	var removed []string
	var firstErr error
	for i, eb := range ebuilds {
		if eb.Live || i == newest {
			continue
		}
		if err := os.Remove(eb.Path); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed = append(removed, filepath.Base(eb.Path))
	}
	return removed, firstErr
}

// View implements tea.Model.
func (m *UpstreamModel) View() string {
	if m.mode == modeTestOptions {
		return m.testOptionsView()
	}
	switch m.state {
	case upstreamFetching:
		var b strings.Builder
		b.WriteString(m.theme.HeaderStyle().Render("Checking upstream packages"))
		if m.total > 0 {
			fmt.Fprintf(&b, "  %d/%d", m.checked, m.total)
		}
		b.WriteString("\n")
		b.WriteString(m.renderTable())
		b.WriteString("\n")
		if m.paneVisible() {
			b.WriteString(m.paneView())
			b.WriteString("\n")
		}
		m.progress.Width = max(m.width-16, 10)
		b.WriteString(m.progressView())
		b.WriteString("  ")
		b.WriteString(m.theme.FooterStyle().Render("q: quit"))
		return b.String()

	case upstreamFailed:
		return fmt.Sprintf("%s\n\n%s", m.theme.ErrorStyle().Render("upstream check failed: "+errText(m.err)),
			m.theme.FooterStyle().Render("q: quit"))

	default:
		return m.resultsView()
	}
}

// resultsHeader is the title line shared by the results view and the running
// action view.
func (m *UpstreamModel) resultsHeader() string {
	title := "Upstream"
	if m.overlay != "" {
		title += " — " + m.overlay
	}
	return m.theme.HeaderStyle().Render(title) +
		fmt.Sprintf("  (%d shown, %d checked)", len(m.visible), len(m.results))
}

// rule renders a full-width rule with a left label, used for the detail and
// action panes.
func (m *UpstreamModel) rule(label string) string {
	plain := "─ " + label
	fill := m.width - runewidth.StringWidth(plain) - 1
	if fill < 0 {
		fill = 0
	}
	return m.theme.HeaderStyle().Render(plain + " " + strings.Repeat("─", fill))
}

// paneView renders the single lower pane: live action, completed action, or
// the selected package's details.
func (m *UpstreamModel) paneView() string {
	height := m.actionPaneHeight()
	switch {
	case m.mode == modeRunning:
		return m.actionPaneView(height)
	case m.showDetail:
		return m.detailsPaneView(height)
	default:
		return m.actionPaneView(height)
	}
}

// detailsPaneView reuses the same bordered pane for package details.
func (m *UpstreamModel) detailsPaneView(height int) string {
	m.viewport.Width = max(m.width-2, 1)
	m.viewport.Height = max(height-1, 1)
	lines := make([]string, 0, height)
	lines = append(lines, m.rule("details"))
	lines = append(lines, strings.Split(m.theme.LogStyle().Render(m.viewport.View()), "\n")...)
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines[:height], "\n")
}

func (m *UpstreamModel) actionPaneView(paneHeight int) string {
	running := m.mode == modeRunning
	label := fmt.Sprintf("%s %s", m.pending, m.actionPkg)
	if running {
		switch {
		case !m.lastActivity.IsZero() && time.Since(m.lastActivity) > 10*time.Second:
			label += " · stalled " + time.Since(m.lastActivity).Round(time.Second).String()
		case !m.actionStart.IsZero():
			label += " · " + time.Since(m.actionStart).Round(time.Second).String()
		}
	} else {
		label = "last " + label
	}
	label = truncateToWidth(label, max(m.width-4, 1))
	lines := make([]string, 0, paneHeight)
	lines = append(lines, m.rule(label))

	var steps strings.Builder
	for i, step := range m.actionSteps {
		if i > 0 {
			steps.WriteString("   ")
		}
		glyph := stepGlyph(step.state)
		if step.state == ActionStepRunning && running && m.animate {
			glyph = m.spinnerGlyph()
		}
		fmt.Fprintf(&steps, "%s %s", glyph, step.name)
	}
	lines = append(lines, m.colorizeStepGlyphs(truncateToWidth(steps.String(), max(m.width-1, 1))))

	logHeight := paneHeight - 3
	lines = append(lines, m.actionDetailStrip())
	errLine := m.actionError
	if errLine == "" && !running && m.actionErr != nil {
		errLine = "failed: " + m.actionErr.Error()
	}
	if errLine != "" {
		lines = append(lines, m.theme.ErrorStyle().Render(
			truncateToWidth(errLine, max(m.width-1, 1))))
		logHeight--
	}
	if logHeight < 1 {
		logHeight = 1
	}

	m.actionView.Width = max(m.width-2, 1)
	m.actionView.Height = logHeight
	switch {
	case len(m.actionLines) > 0:
		for _, line := range strings.Split(m.actionView.View(), "\n") {
			lines = append(lines, m.theme.LogStyle().Render(line))
		}
	case running:
		lines = append(lines, m.spinner.View()+" running")
	}
	for len(lines) < paneHeight {
		lines = append(lines, "")
	}
	return strings.Join(lines[:paneHeight], "\n")
}

// actionDetailStrip is the package summary shared with the details pane:
// version transition (when bumping) and the ebuilds present in the overlay.
func (m *UpstreamModel) actionDetailStrip() string {
	plain := ""
	switch {
	case m.bumpOld != "" && m.bumpNew != "":
		plain = m.bumpOld + " → " + m.bumpNew
	case len(m.visible) > 0:
		r := m.visible[m.Selected()]
		plain = "current " + r.Current
		if r.Latest != "" {
			plain += " · latest " + r.Latest
		}
	}
	if plain == "" {
		return ""
	}
	plain = truncateToWidth(plain, max(m.width-2, 1))
	out := plain
	if m.theme.Color && m.bumpOld != "" && m.bumpNew != "" {
		renderer := m.theme.Renderer
		out = renderer.NewStyle().Foreground(lipgloss.Color("208")).Render(m.bumpOld) +
			renderer.NewStyle().Foreground(lipgloss.Color("240")).Render(" → ") +
			renderer.NewStyle().Foreground(lipgloss.Color("42")).Bold(true).Render(m.bumpNew)
	}
	if m.bumpNew == "" && m.actionDetail != "" {
		out += "   " + m.actionDetail
	}

	pkg := m.actionPkg
	if pkg == "" {
		pkg = m.selectedPackage()
	}
	ebuilds := m.overlayEbuilds(pkg)
	if len(ebuilds) == 0 {
		return out
	}
	versions := make([]string, 0, len(ebuilds))
	for _, eb := range ebuilds {
		versions = append(versions, eb.PVR)
	}
	suffix := "   overlay: " + strings.Join(versions, "  ")
	remaining := m.width - 1 - runewidth.StringWidth(plain)
	return out + truncateToWidth(suffix, max(remaining, 0))
}

// colorizeStepGlyphs tints checklist markers after the line has been measured
// and truncated, so ANSI never affects column width.
func (m *UpstreamModel) colorizeStepGlyphs(s string) string {
	if !m.theme.Color {
		return s
	}
	renderer := m.theme.Renderer
	replacer := strings.NewReplacer(
		stepGlyph(ActionStepDone), renderer.NewStyle().Foreground(lipgloss.Color("42")).Render(stepGlyph(ActionStepDone)),
		stepGlyph(ActionStepFailed), renderer.NewStyle().Foreground(lipgloss.Color("196")).Render(stepGlyph(ActionStepFailed)),
		stepGlyph(ActionStepPending), renderer.NewStyle().Foreground(lipgloss.Color("240")).Render(stepGlyph(ActionStepPending)),
	)
	return replacer.Replace(s)
}

// stepGlyph is the checklist marker for one step state.
func stepGlyph(state ActionStepState) string {
	switch state {
	case ActionStepRunning:
		return "▸"
	case ActionStepDone:
		return "✓"
	case ActionStepFailed:
		return "✗"
	default:
		return "○"
	}
}

// testOptionsView is the pre-test prompt. Mode keys apply immediately; p and u
// focus an editable line for custom phases or USE flags.
func (m *UpstreamModel) testOptionsView() string {
	var b strings.Builder
	b.WriteString(m.theme.HeaderStyle().Render("Test " + m.selectedPackage()))
	b.WriteString("\n\n")

	fmt.Fprintf(&b, " mode   %s\n", testModeLabel(m.testDraft.Mode, m.testDraft.Phases))
	fmt.Fprintf(&b, " phases %s\n", m.displayTestField(1, strings.Join(m.testDraft.Phases, " ")))
	fmt.Fprintf(&b, " use    %s\n", m.displayTestField(2, m.testDraft.Use))
	b.WriteString("\n")
	b.WriteString(m.theme.FooterStyle().Render(
		"c: compile  m: merge  d: default  p: phases  u: use  tab: next field  enter: run  esc: cancel"))
	return b.String()
}

// displayTestField shows the draft value, or the live input buffer when the
// field is focused.
func (m *UpstreamModel) displayTestField(field int, value string) string {
	if m.testField != field {
		if value == "" {
			return "(none)"
		}
		return value
	}
	prompt := value
	if field == 1 || field == 2 {
		prompt = m.testInput
	}
	return prompt + "█"
}

func testModeLabel(mode string, phases []string) string {
	switch mode {
	case "merge":
		return "merge (clean fetch unpack compile install)"
	case "default":
		return "default (clean fetch unpack)"
	case "phases":
		if len(phases) > 0 {
			return "custom: " + strings.Join(phases, " ")
		}
		return "custom (set phases)"
	default:
		return "compile (clean fetch unpack compile)"
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (m *UpstreamModel) progressView() string {
	percent := 0.0
	if m.total > 0 {
		percent = float64(m.checked) / float64(m.total)
	}
	if percent > 1 {
		percent = 1
	}
	if m.theme.Color {
		return m.progress.ViewAs(percent)
	}
	filled := int(percent * 20)
	return fmt.Sprintf("[%s%s] %d/%d",
		strings.Repeat("#", filled), strings.Repeat("-", 20-filled), m.checked, m.total)
}

func (m *UpstreamModel) resultsView() string {
	var b strings.Builder
	b.WriteString(m.resultsHeader())
	b.WriteString("\n")
	if m.refreshErr != nil {
		b.WriteString(m.theme.ErrorStyle().Render(
			"refresh failed: " + m.refreshErr.Error() + " — showing cached results"))
		b.WriteString("\n")
	}

	if len(m.visible) == 0 {
		b.WriteString("\nNo results to display.")
		if !m.showAll {
			b.WriteString(" Use -v to include up-to-date, live, deprecated, and manual packages.")
		}
		b.WriteString("\n\n")
	} else {
		b.WriteString(m.renderTable())
		b.WriteString("\n")
	}
	if m.paneVisible() {
		b.WriteString(m.paneView())
		b.WriteString("\n")
	}
	if m.mode == modeConfirm {
		text := fmt.Sprintf("Run %s for %s? (y/N)", m.pending, m.selectedPackage())
		if m.pending == ActionBump && len(m.selection) > 0 {
			if n := len(m.selection); n == 1 {
				text = "Run bump for the selected package? (y/N)"
			} else {
				text = fmt.Sprintf("Run bump for %d selected packages (one combined commit)? (y/N)", n)
			}
		}
		if m.verifyPrompt {
			text = fmt.Sprintf("Package %s has patches — run bump with --verify-compile? (Y/n)",
				m.verifyPromptPkg())
		}
		b.WriteString(m.theme.ErrorStyle().Render(text))
		b.WriteString("\n")
	}
	if m.mode == modeCommitMsg {
		b.WriteString(m.theme.HeaderStyle().Render("Commit message (one commit for all packages)"))
		b.WriteString("\n")
		b.WriteString(m.commitMsgInput.View())
		b.WriteString("\n")
	}
	b.WriteString(m.footer())
	return b.String()
}

func (m *UpstreamModel) selectedPackage() string {
	if len(m.visible) == 0 {
		return ""
	}
	return m.visible[m.Selected()].Package
}

func (m *UpstreamModel) footer() string {
	if m.mode == modeRunning {
		if n := len(m.actionQueue); n > 0 {
			return m.theme.FooterStyle().Render(fmt.Sprintf(
				"b/p/t: queue (%d queued)  esc: cancel action  q: quit", n))
		}
		return m.theme.FooterStyle().Render("esc: cancel action  q: quit")
	}
	if m.mode == modeCommitMsg {
		return m.theme.FooterStyle().Render(fmt.Sprintf(
			"enter: commit  e: edit in %s  esc: cancel (changes stay uncommitted)", editorName()))
	}
	short := fmt.Sprintf("↑/↓: move  enter: details  b: bump  p: prepare  t: test  R: refresh  s: sort %s  q: quit", m.sortBy.label())
	if m.showHelp {
		short = "↑/↓ or j/k: move  pgup/pgdn or b/f: page  g/G: first/last  enter: details  " +
			"b: bump  v: visual select (j/k extend, v exit)  p: prepare  t: test  R: refresh  " +
			"x: prune older  A: autoprune  s: sort  ?: help  q: quit"
	}
	if m.mode == modeConfirm {
		if m.verifyPrompt {
			short = "y: bump + verify  n: bump without  esc: cancel"
		} else {
			short = "y: confirm  n/esc: cancel"
		}
	}
	if m.visual {
		short = fmt.Sprintf("VISUAL %d selected — j/k: extend  v: exit  b: bump all  esc: cancel  │ %s",
			len(m.selection), short)
	} else if len(m.selection) > 0 {
		short = fmt.Sprintf("%d selected — b: bump all  v: visual select  esc: clear  │ %s", len(m.selection), short)
	}
	return m.theme.FooterStyle().Render(short)
}

// SetSuspend wires the input-pause hook into the model so the commit message
// dialog can hand the terminal to $EDITOR. Must be called before Run.
func (m *UpstreamModel) SetSuspend(f func(func()) error) { m.suspend = f }

// SelectedPackages returns the multi-select in table order.
func (m *UpstreamModel) SelectedPackages() []string {
	if len(m.selection) == 0 {
		return nil
	}
	out := make([]string, 0, len(m.selection))
	for _, r := range m.visible {
		if m.selection[r.Package] {
			out = append(out, r.Package)
		}
	}
	return out
}

// Quitting reports whether the model has requested exit.
func (m *UpstreamModel) Quitting() bool { return m.quit }

// Selected returns the table cursor index.
func (m *UpstreamModel) Selected() int { return m.cursor }

// Err returns the walk error, if any.
func (m *UpstreamModel) Err() error { return m.err }
