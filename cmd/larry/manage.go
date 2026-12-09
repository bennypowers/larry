package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"bennypowers.dev/larry/internal/cli"
	"bennypowers.dev/larry/internal/upstream"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
)

var (
	manageFresh       bool
	managePrereleases bool
)

// larryExecutable is replaced in tests.
var larryExecutable = os.Executable

func init() {
	rootCmd.AddCommand(&manageCmd)
	manageCmd.Flags().BoolVarP(&manageFresh, "fresh", "f", false,
		"bypass cache and fetch fresh versions")
	manageCmd.Flags().BoolVarP(&managePrereleases, "prereleases", "p", false,
		"include pre-release versions in checks")
}

var manageCmd = cobra.Command{
	Use:   "manage [cat/pkg...] [overlay-path]",
	Short: "Interactive session: check, bump, prepare, and test",
	Long: `Open an interactive upstream session for the overlay.

The selected row supports:
  b  bump the package        p  run prepare        t  run the test pipeline
  v  toggle multi-select     R  refresh the check  enter  show details
  ?  full key help           q / Esc / Ctrl+C  quit

Multi-bump: press v on several rows, then b. Every selected package is
bumped and prepared, then committed in a single commit. Before committing,
a dialog shows the suggested commit message — edit it inline, in $EDITOR
(ctrl-e), or accept it (enter). Esc clears the selection; a failed
multi-bump rolls back the packages that already succeeded.

Bumping a package whose ebuilds have patches in files/ asks whether to run
the compile check: y bumps and compiles the new ebuild (bump's
verify-compile option), n bumps without it, Esc cancels.

Mutating actions ask for confirmation. Their output streams into the view,
and a successful action refreshes the table. Actions run the larry binary as
a child, so behaviour matches the standalone commands.

The session opens with the previous check's cached results and refreshes
them in the background; rows update in place as new answers arrive.

While an action runs, the cursor stays free: press b/p/t to queue more
actions. They run one at a time, in order, each through the confirmation
flow.

Requires a terminal. For scripted or piped use, run 'larry upstream'.`,
	Example: `  larry manage
  larry manage dev-util/cem
  larry manage --fresh --prereleases
  larry manage dev-util/cem /path/to/overlay`,
	Args: cobra.ArbitraryArgs,
	RunE: runManage,
}

func runManage(cmd *cobra.Command, args []string) error {
	if !cli.IsTTY(cmd.OutOrStdout()) || !cli.IsTTY(os.Stdin) {
		return fmt.Errorf("manage requires a terminal; use 'larry upstream' for plain output")
	}

	overlayDir, targets, registry, err := resolveUpstreamArgs(args)
	if err != nil {
		return err
	}

	runOpts := upstream.RunOptions{
		OverlayDir:       overlayDir,
		Registry:         registry,
		Targets:          targets,
		AllowPrereleases: managePrereleases,
		Fresh:            manageFresh,
		CacheDir:         upstream.VersionCacheDir(cfg.ResolveCacheDir(rootFlags.CacheDir)),
		Jobs:             cfg.Jobs,
	}

	// The session shows the previous check's results immediately and
	// refreshes them in the background; the snapshot lives in the cache dir.
	snapshotPath := upstream.ResultSnapshotPath(runOpts.CacheDir, overlayDir)

	ctx, cancel := context.WithCancel(context.Background())
	m := cli.NewUpstreamModel(cli.UpstreamModelOptions{
		Suspend: nil, // wired below once the tea program exists
		Context: ctx,
		Fetch: func(ctx context.Context, progress func(upstream.Progress)) ([]upstream.UpstreamResult, error) {
			opts := runOpts
			opts.Context = ctx
			opts.Progress = progress
			return runUpstreamWithTargets(opts)
		},
		// The session is for acting on packages: show everything, with the
		// actionable rows sorted to the top by the model.
		ShowAll: true,
		Theme: cli.NewTheme(cli.ThemeOptions{
			Color:      color.Enabled(),
			Hyperlinks: color.Enabled(),
			Renderer:   lipgloss.NewRenderer(cmd.OutOrStdout()),
		}),
		Overlay: overlayDir,
		Cancel:  cancel,
		Actions: buildUpstreamActions(overlayDir, cfg.DryRun),
		Animate: true,
		DryRun:  cfg.DryRun,
		SeedResults: func() []upstream.UpstreamResult {
			return upstream.LoadResultSnapshot(snapshotPath)
		},
		SaveResults: func(results []upstream.UpstreamResult) {
			_ = upstream.SaveResultSnapshot(snapshotPath, results)
		},
	})
	// The commit message dialog can hand the terminal to $EDITOR. wireSuspend
	// releases the input reader and the terminal for the editor's duration so
	// keystrokes never split between the two.
	input := &ttySwapReader{f: os.Stdin}
	p := tea.NewProgram(m, tea.WithInput(input), tea.WithAltScreen(),
		tea.WithOutput(cmd.OutOrStdout()))
	m.SetSuspend(wireSuspend(p, input))
	_, runErr := p.Run()
	cancel()
	if runErr != nil {
		return runErr
	}
	return m.Err()
}

// wireSuspend returns the hook the commit message dialog uses to hand the
// terminal to $EDITOR. ReleaseTerminal cancels the input reader — the
// cancellable reader's Cancel interrupts the read(2) already in flight — and
// restores the terminal so the editor owns it; RestoreTerminal re-enters raw
// mode, restarts the reader, and repaints. This is the same release/restore
// pair tea.Exec runs around an external program. hold/release park any
// straggler read on platforms where cancellation is unavailable; on their own
// they cannot stop a read already blocked (the original bug: the loop kept
// racing the editor for stdin until nvim's O_NONBLOCK tty made the racing
// read return EAGAIN and bubbletea killed the program).
//
// Runs on a command goroutine while the event loop keeps processing (action
// streams, spinner ticks); the renderer is internally locked and release /
// restore are the same primitives tea.Exec drives around an external program.
func wireSuspend(p *tea.Program, input *ttySwapReader) func(func()) error {
	return func(f func()) (runErr error) {
		if err := p.ReleaseTerminal(); err != nil {
			return err
		}
		input.hold()
		// Restore even if f panics: a leaked release would leave the program
		// with no input reader and a terminal it never reclaims. The panic
		// itself keeps propagating.
		defer func() {
			input.release()
			if err := p.RestoreTerminal(); err != nil && runErr == nil {
				runErr = err
			}
		}()
		f()
		return nil
	}
}

// ttySwapReader is the tea program's input source. It must satisfy bubbletea's
// term.File (io.ReadWriteCloser + Fd) so the terminal is put in raw mode;
// a bare io.Reader wrapper silently skips raw mode and the terminal line
// discipline takes over (echoed keys, no individual keypresses).
//
// Name matters too: with it the reader satisfies cancelreader.File, so
// bubbletea's input reader uses the cancellable epoll/kqueue path and
// Cancel (via ReleaseTerminal) can interrupt a blocked read. Without it the
// fallback reader cannot cancel a read in flight.
type ttySwapReader struct {
	mu     sync.Mutex
	f      *os.File
	parkCh chan struct{} // non-nil while parked
}

func (s *ttySwapReader) Read(p []byte) (int, error) {
	s.mu.Lock()
	if s.parkCh != nil {
		ch := s.parkCh
		s.mu.Unlock()
		<-ch
		return 0, nil // nothing happened; the read loop calls Read again
	}
	f := s.f
	s.mu.Unlock()
	return f.Read(p)
}

func (s *ttySwapReader) Write(b []byte) (int, error) { return s.f.Write(b) }
func (s *ttySwapReader) Fd() uintptr                 { return s.f.Fd() }
func (s *ttySwapReader) Name() string                { return s.f.Name() }

// Close is a no-op: stdin must outlive the program.
func (s *ttySwapReader) Close() error { return nil }

func (s *ttySwapReader) hold() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parkCh == nil {
		s.parkCh = make(chan struct{})
	}
}

func (s *ttySwapReader) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parkCh != nil {
		close(s.parkCh)
		s.parkCh = nil
	}
}

// buildUpstreamActions exposes the CLI commands as in-session actions. Each
// runs the larry binary as a child so flag parsing, logging, and exit codes
// stay identical to the standalone command, with output streamed line by line.
func buildUpstreamActions(overlay string, dryRun bool) cli.UpstreamActions {
	run := func(command string, withProgress bool, extra ...string) cli.ActionFunc {
		return func(ctx context.Context, pkg string, onLine func(string), onProgress func(cli.ActionProgress)) error {
			args := childCommandArgs(command, overlay, pkg, dryRun, withProgress, extra)
			lines := func(line string) { onLine(redactOverlayPath(line, overlay)) }
			if withProgress {
				return runLarryChildWithProgress(ctx, args, lines, onProgress)
			}
			return runLarryChild(ctx, args, lines)
		}
	}
	testAction := func(ctx context.Context, pkg string, opts cli.TestOptions,
		onLine func(string), onProgress func(cli.ActionProgress)) error {
		var extra []string
		switch opts.Mode {
		case "compile":
			extra = append(extra, "--compile")
		case "merge":
			extra = append(extra, "--merge")
		case "phases":
			for _, phase := range opts.Phases {
				extra = append(extra, "--phase", phase)
			}
		}
		if opts.Use != "" {
			extra = append(extra, "--use", opts.Use)
		}
		args := childCommandArgs("test", overlay, pkg, dryRun, true, extra)
		return runLarryChildWithProgress(ctx, args,
			func(line string) { onLine(redactOverlayPath(line, overlay)) }, onProgress)
	}
	bumpMulti := func(ctx context.Context, pkgs []string, onLine func(string),
		onProgress func(cli.ActionProgress), stdin io.Reader) error {
		// Same argv shape as childCommandArgs, with every package as its own
		// argument (the child combines them into one commit). The session's
		// pipe is the child's stdin: the commit message dialog writes the
		// final message line to it before the child commits.
		args := []string{"bump", "--progress", "json", "--overlay", overlay, "--color", "never"}
		if dryRun {
			args = append(args, "--dry-run")
		}
		args = append(args, pkgs...)
		return runLarryChildFunc(ctx, args, func(line string) {
			if progress, ok := parseTestProgress(line); ok {
				if onProgress != nil {
					onProgress(progress)
				}
				return
			}
			onLine(redactOverlayPath(line, overlay))
		}, stdin)
	}
	return cli.UpstreamActions{
		Bump:       run("bump", true),
		BumpVerify: run("bump", true, "--verify-compile"),
		Prepare:    run("prepare", true),
		Test:       testAction,
		BumpMulti:  bumpMulti,
	}
}

// childCommandArgs builds the argv for one in-session action. Scenario flags
// come first, then the progress channel and global options, then the package.
func childCommandArgs(command, overlay, pkg string, dryRun, withProgress bool, extra []string) []string {
	args := []string{command}
	args = append(args, extra...)
	if withProgress {
		args = append(args, "--progress", "json")
	}
	args = append(args, "--overlay", overlay, "--color", "never")
	if dryRun {
		args = append(args, "--dry-run")
	}
	return append(args, pkg)
}

// redactOverlayPath strips the overlay's absolute root from child output so
// the pane shows repository-relative paths instead of the caller's home dir.
func redactOverlayPath(line, overlay string) string {
	if overlay == "" {
		return line
	}
	cleaned := strings.TrimSuffix(overlay, "/")
	if cleaned == "" {
		return line
	}
	line = strings.ReplaceAll(line, cleaned+"/", "")
	if line == cleaned {
		return "."
	}
	return line
}

// runLarryChild executes larry with args, forwarding stdout and stderr lines.
func runLarryChild(ctx context.Context, args []string, onLine func(string)) error {
	return runLarryChildFunc(ctx, args, onLine, nil)
}

// runLarryChildWithProgress splits structured progress lines out of the child's
// stderr before they reach the log pane.
func runLarryChildWithProgress(ctx context.Context, args []string,
	onLine func(string), onProgress func(cli.ActionProgress)) error {
	return runLarryChildFunc(ctx, args, func(line string) {

		if progress, ok := parseTestProgress(line); ok {
			if onProgress != nil {
				onProgress(progress)
			}
			return
		}
		onLine(line)
	}, nil)
}

// parseTestProgress decodes a hidden --progress=json line from the test child.
func parseTestProgress(line string) (cli.ActionProgress, bool) {
	if !strings.HasPrefix(line, progressPrefix) {
		return cli.ActionProgress{}, false
	}
	var wire actionProgressWire
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, progressPrefix)), &wire); err != nil {
		return cli.ActionProgress{}, false
	}
	progress := cli.ActionProgress{Steps: wire.Steps, Step: wire.Step, Message: wire.Message}
	switch wire.State {
	case stepRunning:
		progress.State = cli.ActionStepRunning
	case stepDone:
		progress.State = cli.ActionStepDone
	case stepFailed:
		progress.State = cli.ActionStepFailed
	default:
		progress.State = cli.ActionStepPending
	}
	switch wire.Kind {
	case progressDone:
		progress.Done = true
	case progressError:
		progress.Failed = true
		if wire.Error != "" {
			progress.Err = fmt.Errorf("%s", wire.Error)
		}
	case progressCommitMessage:
		progress.CommitMessage = wire.Message
	}
	return progress, true
}

// runLarryChildFunc executes larry with args, forwarding stdout and stderr
// lines through onLine. When stdin is non-nil it becomes the child's stdin
// (the multi-bump commit message channel); nil leaves the child with no
// stdin, in which case the child commits with its suggested message.
func runLarryChildFunc(ctx context.Context, args []string, onLine func(string),
	stdin io.Reader) error {
	exe, err := larryExecutable()
	if err != nil {
		return fmt.Errorf("resolve larry executable: %w", err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = os.Environ()
	configureProcessGroup(cmd)

	// Keep stdout and stderr apart. os.Pipe (not io.Pipe) matters: os/exec
	// does not spawn copy goroutines for *os.File writers, so cmd.Run returns
	// when the child exits even if a grandchild still holds a pipe fd.
	var stdinW *os.File
	if stdin != nil {
		if f, ok := stdin.(*os.File); ok {
			cmd.Stdin = f
			stdinW = f
		} else {
			cmd.Stdin = stdin
		}
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("stdout pipe: %w", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		return fmt.Errorf("stderr pipe: %w", err)
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	var wg sync.WaitGroup
	wg.Add(2)
	var mu sync.Mutex
	read := func(r *os.File) {
		defer wg.Done()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			mu.Lock()
			onLine(line)
			mu.Unlock()
		}
		// A scanner error (for example an over-long line) stops reads; drain
		// the pipe so the child's writer never blocks and cmd.Run can return.
		if err := scanner.Err(); err != nil && !errors.Is(err, os.ErrClosed) {
			mu.Lock()
			onLine("output scanner: " + err.Error())
			mu.Unlock()
		}
		_, _ = io.Copy(io.Discard, r)
	}
	go read(stdoutR)
	go read(stderrR)

	if err := cmd.Start(); err != nil {
		_ = stdoutW.Close()
		_ = stderrW.Close()
		_ = stdoutR.Close()
		_ = stderrR.Close()
		return fmt.Errorf("start: %w", err)
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()

	var runErr error
	select {
	case runErr = <-wait:
	case <-ctx.Done():
		// Kill the whole process group: pkgdev and podman children hold the
		// work open long after the direct child notices the signal.
		terminateProcessGroup(cmd, false)
		select {
		case runErr = <-wait:
		case <-time.After(2 * time.Second):
			terminateProcessGroup(cmd, true)
			runErr = <-wait
		}
	}
	_ = stdoutW.Close()
	_ = stderrW.Close()
	if stdinW != nil {
		_ = stdinW.Close()
	}

	// Wait returns when the child exits, but grandchildren inherit the pipe
	// write ends. If one outlives the child (an orphaned pkgdev, for example),
	// waiting for EOF would leave the action stuck forever. Close the read ends
	// after a short drain so the session always regains control.
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = stdoutR.Close()
		_ = stderrR.Close()
		<-done
	}
	return runErr
}
