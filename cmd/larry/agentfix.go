package main

// Agent fix-offer for failed bumps: when `larry bump` fails (and the
// rollback has restored the worktree), the terminal user is asked whether
// to hand the failure to the pi coding agent; --fix-with-pi launches the
// agent without asking. Non-terminal sessions (progress channel under
// `larry manage`, CI, pipes) never block on the prompt.
//
// The prompt handed to the agent is rendered from the embedded
// agentfix_prompt.tmpl template. When an agent fix-offer is possible, the
// run also gets a per-run session log under <cache-dir>/logs that is
// mirrored into every larry logger; the prompt references its path, the
// lines that look like errors, and its tail.

import (
	"bufio"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"bennypowers.dev/larry/internal/git"
	"bennypowers.dev/larry/internal/output"
)

//go:embed agentfix_prompt.tmpl
var agentFixPromptTmpl string

var agentFixTemplate = template.Must(template.New("agentfix").Parse(agentFixPromptTmpl))

// logTailLines is how many trailing session-log lines the prompt quotes.
const logTailLines = 40

// logErrorLines is how many grepped error lines the prompt quotes.
const logErrorLines = 15

// maxRunLogs is how many per-run session logs are kept in <cache-dir>/logs;
// older ones are pruned on every new run.
const maxRunLogs = 10

// logErrorPattern flags session-log lines that look like failures. The
// words are anchored so path fragments (failover/, errors.go) do not match.
var logErrorPattern = regexp.MustCompile(`(?i)\b(error|fail\w*|fatal|panic|cannot|denied|no such file|not found|exit status|conflicts?|refus\w*)\b`)

// agentFixInfo is everything the prompt template knows about one failure.
// Package may be empty (multi-bump passes the list); Changes lists the
// worktree modifications larry made before the rollback, as
// "path (status-code)" lines; NewFiles lists the new ebuilds; the Log*
// fields reference the per-run session log and excerpts taken from it.
type agentFixInfo struct {
	Package     string
	OverlayRoot string
	Step        string
	Cause       string
	NewFiles    []string
	Changes     []string
	LogFile     string
	LogErrors   string
	LogTail     string
}

// agentFixPrompt renders the embedded template for info.
func agentFixPrompt(info agentFixInfo) (string, error) {
	var b strings.Builder
	if err := agentFixTemplate.Execute(&b, info); err != nil {
		return "", fmt.Errorf("render agent-fix prompt: %w", err)
	}
	return b.String(), nil
}

// summarizeLog returns the last tailLines lines of path plus the last
// logErrorLines of those that look like errors. Only the tail window is
// held in memory, never the whole file. A missing or unreadable log yields
// two empty strings: the log is supplementary context, never fatal.
func summarizeLog(path string, tailLines int) (tail string, errs string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer func() { _ = f.Close() }()
	ring := make([]string, 0, tailLines)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if len(ring) < tailLines {
			ring = append(ring, line)
		} else {
			ring = append(ring[1:], line)
		}
	}
	scanErr := sc.Err()
	tail = strings.Join(ring, "\n")
	if scanErr != nil {
		return tail, "" // best-effort: keep the tail, drop the error grep
	}
	var errLines []string
	for _, line := range ring {
		if logErrorPattern.MatchString(line) {
			errLines = append(errLines, line)
		}
	}
	if len(errLines) > logErrorLines {
		errLines = errLines[len(errLines)-logErrorLines:]
	}
	return tail, strings.Join(errLines, "\n")
}

// summarizeRunLog fills the log excerpt fields of a failure prompt from
// the per-run session log; an empty logPath yields three empty strings.
func summarizeRunLog(logPath string) (file, errs, tail string) {
	if logPath == "" {
		return "", "", ""
	}
	tail, errs = summarizeLog(logPath, logTailLines)
	return logPath, errs, tail
}

// worktreeChanges lists the paths larry dirtied: entries of after whose
// status differs from before (the pre-bump snapshot), plus entries that
// vanished from after, formatted as "path (status-code)". Only status
// codes are compared — a file the user already had Modified that larry
// modifies further is indistinguishable from go-git's status and drops
// out of the list; that trade-off is acceptable for prompt context.
func worktreeChanges(before, after map[string]git.FileStatus) []string {
	var out []string
	for path, fs := range after {
		if prev, ok := before[path]; ok && prev == fs {
			continue
		}
		out = append(out, fmt.Sprintf("%s (%s)", path, string(fs.Worktree)))
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			out = append(out, fmt.Sprintf("%s (%s)", path, string(git.Deleted)))
		}
	}
	sort.Strings(out)
	return out
}

// openBumpLog creates the per-run session log under
// <cache-dir>/logs/bump-<timestamp>-<pid>.log, pruning everything older
// than maxRunLogs. The cache dir honours the usual priority chain (flag,
// env, config, $XDG_CACHE_HOME/larry).
func openBumpLog() (io.WriteCloser, string, error) {
	dir := filepath.Join(cfg.ResolveCacheDir(rootFlags.CacheDir), "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", fmt.Errorf("create log dir: %w", err)
	}
	pruneRunLogs(dir)
	name := fmt.Sprintf("bump-%s-%d.log", time.Now().Format("20060102-150405"), os.Getpid())
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		return nil, "", fmt.Errorf("create session log: %w", err)
	}
	return f, f.Name(), nil
}

// pruneRunLogs keeps only the newest maxRunLogs session logs in dir.
// Names sort chronologically: bump-YYYYMMDD-HHMMSS-pid.log.
func pruneRunLogs(dir string) {
	matches, err := filepath.Glob(filepath.Join(dir, "bump-*.log"))
	if err != nil || len(matches) <= maxRunLogs {
		return
	}
	sort.Strings(matches)
	for _, old := range matches[:len(matches)-maxRunLogs] {
		_ = os.Remove(old)
	}
}

// teeSessionLog opens the per-run session log when an agent fix-offer is
// possible (a terminal session or --fix-with-pi) and mirrors both larry
// loggers plus the shared diagnostics into it. Subprocess stdout/stderr
// still streams to the terminal unchanged. closeLog closes the file and
// restores the writers persistentPreRunE installed, so the mutation never
// outlives the run. Failures to open the log are warnings, never fatal.
func teeSessionLog(cmd *cobra.Command, seams cliSeams) (path string, closeLog func()) {
	closeLog = func() {}
	if !bumpFixWithPi && !terminalSession() {
		return "", closeLog
	}
	f, p, err := seams.openLogOr(openBumpLog)()
	if err != nil {
		log.Warn("session log: %v", err)
		return "", closeLog
	}
	log.SetOut(io.MultiWriter(cmd.OutOrStdout(), f))
	log.SetErr(io.MultiWriter(cmd.ErrOrStderr(), f))
	output.SetOutput(io.MultiWriter(cmd.ErrOrStderr(), f))
	return p, func() {
		_ = f.Close()
		log.SetOut(cmd.OutOrStdout())
		log.SetErr(cmd.ErrOrStderr())
		output.SetOutput(cmd.ErrOrStderr())
	}
}

// confirmAgentFix reads one line from r and reports whether it is a yes
// answer. EOF, an empty line, or anything else is a no.
func confirmAgentFix(r io.Reader) bool {
	line, _ := bufio.NewReader(r).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// terminalSession reports whether both stdin and stdout are terminals,
// i.e. an interactive prompt would actually reach the user.
func terminalSession() bool {
	in, err := os.Stdin.Stat()
	if err != nil || in.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	return term.IsTerminal(int(os.Stdout.Fd()))
}

// launchPiAgent runs pi interactively in dir with prompt as the initial
// message, inheriting the terminal.
func launchPiAgent(dir, prompt string) error {
	cmd := exec.Command("pi", prompt)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// offerAgentFix is called after a failed bump's rollback. With
// --fix-with-pi the agent launches immediately; otherwise the user is only
// asked on a terminal session. The original bump error is returned
// unchanged either way; agent-launch and template failures are logged,
// never fatal.
func offerAgentFix(cmd *cobra.Command, info agentFixInfo) {
	prompt, err := agentFixPrompt(info)
	if err != nil {
		log.Warn("%v", err)
		return
	}
	if !bumpFixWithPi {
		if !terminalSession() {
			return
		}
		out := cmd.OutOrStdout()
		_, _ = fmt.Fprintf(out, "\nFix this failure with the pi agent? [y/N] ")
		if !confirmAgentFix(cmd.InOrStdin()) {
			return
		}
		_, _ = fmt.Fprintln(out)
	}
	if err := cliSeamsFromCmd(cmd).agentFixOr()(info.OverlayRoot, prompt); err != nil {
		log.Warn("pi agent fix failed: %v", err)
	}
}
