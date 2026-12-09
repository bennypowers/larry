package main

// A failed bump must offer the pi coding agent as the fixer: with
// --fix-with-pi the agent launches without asking; without the flag the
// prompt only happens on a terminal (never under pipes/CI), so the seam
// must stay untouched in non-TTY test runs.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/git"
	"bennypowers.dev/larry/internal/prepare"
)

// stubManifestRunnerNoPkgdev stubs the manifest pipeline so the fixture
// never execs pkgdev; skips when neither pkgdev nor ebuild is installed.
func stubManifestRunnerNoPkgdev(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pkgdev"); err != nil {
		if _, err2 := exec.LookPath("ebuild"); err2 != nil {
			t.Skip("neither pkgdev nor ebuild on PATH")
		}
	}
	origManifest := prepare.ManifestRunner
	prepare.ManifestRunner = func(string, []string, string, []string) error { return nil }
	t.Cleanup(func() { prepare.ManifestRunner = origManifest })
}

func TestBump_FixWithPi_LaunchesAgentOnFailure(t *testing.T) {
	stubManifestRunnerNoPkgdev(t)
	ov := fixtureOverlay(t, nil, map[string]string{
		"dev-util/alpha/alpha-1.0.ebuild": "EAPI=8\n",
	})
	initCommit(t, ov)

	cacheDir := t.TempDir()
	var fixDirs []string
	var fixPrompts []string
	_, _, err := execCmdWithSeams(t, cliSeams{
		commitPkgDir: func(*git.Repo, string, string) (string, error) {
			return "", errors.New("commit exploded")
		},
		agentFix: func(dir, prompt string) error {
			fixDirs = append(fixDirs, dir)
			fixPrompts = append(fixPrompts, prompt)
			return nil
		},
	}, "bump", "dev-util/alpha",
		"--overlay", ov, "--distdir", t.TempDir(), "--cache-dir", cacheDir,
		"--version", "2.0", "--fix-with-pi", "--quiet")
	if err == nil {
		t.Fatal("expected the commit failure to propagate")
	}
	if !strings.Contains(err.Error(), "commit exploded") {
		t.Errorf("error = %v, want it to carry the commit failure", err)
	}

	if len(fixDirs) != 1 {
		t.Fatalf("agent fix launched %d times, want 1", len(fixDirs))
	}
	if fixDirs[0] != ov {
		t.Errorf("agent fix dir = %q, want the overlay root %q", fixDirs[0], ov)
	}
	prompt := fixPrompts[0]
	if !strings.Contains(prompt, "dev-util/alpha") {
		t.Errorf("prompt does not name the package: %q", prompt)
	}
	if !strings.Contains(prompt, "commit exploded") {
		t.Errorf("prompt does not carry the cause: %q", prompt)
	}
	if !strings.Contains(prompt, "commit") {
		t.Errorf("prompt does not name the failing step: %q", prompt)
	}
	if !strings.Contains(prompt, "alpha-2.0.ebuild") {
		t.Errorf("prompt does not mention the new ebuild: %q", prompt)
	}
	// The worktree larry dirtied before the rollback must be listed.
	if !strings.Contains(prompt, "dev-util/alpha") ||
		!strings.Contains(prompt, "Changes") {
		t.Errorf("prompt does not list the pre-rollback changes: %q", prompt)
	}
	// The session log must be referenced, and the grepped cause must appear.
	if !strings.Contains(prompt, "Session log:") ||
		!strings.Contains(prompt, "commit exploded") {
		t.Errorf("prompt does not reference the session log: %q", prompt)
	}
	if !strings.Contains(prompt, filepath.Join(cacheDir, "logs")) {
		t.Errorf("session log is not under the cache dir %q:\n%s", cacheDir, prompt)
	}
	// The log file must actually exist on disk.
	matches, _ := filepath.Glob(filepath.Join(cacheDir, "logs", "bump-*.log"))
	if len(matches) != 1 {
		t.Errorf("session logs = %v, want exactly 1 under %q", matches, cacheDir)
	}
}

func TestBump_WithoutFixFlag_NoAgentLaunch(t *testing.T) {
	stubManifestRunnerNoPkgdev(t)
	ov := fixtureOverlay(t, nil, map[string]string{
		"dev-util/alpha/alpha-1.0.ebuild": "EAPI=8\n",
	})
	initCommit(t, ov)

	launched := false
	_, _, err := execCmdWithSeams(t, cliSeams{
		commitPkgDir: func(*git.Repo, string, string) (string, error) {
			return "", errors.New("commit exploded")
		},
		agentFix: func(string, string) error {
			launched = true
			return nil
		},
	}, "bump", "dev-util/alpha",
		"--overlay", ov, "--distdir", t.TempDir(),
		"--version", "2.0", "--quiet")
	if err == nil {
		t.Fatal("expected the commit failure to propagate")
	}
	if launched {
		t.Error("agent fix launched without --fix-with-pi on a non-terminal session")
	}
}

func TestBumpMulti_CommitFailure_OffersAgentFix(t *testing.T) {
	stubManifestRunnerNoPkgdev(t)
	ov := fixtureOverlay(t, nil, map[string]string{
		"dev-util/alpha/alpha-1.0.ebuild": "EAPI=8\n",
		"dev-util/beta/beta-1.0.ebuild":   "EAPI=8\n",
	})
	initCommit(t, ov)

	cacheDir := t.TempDir()
	var fixPrompts []string
	_, _, err := execCmdWithSeams(t, cliSeams{
		commitPkgDirs: func(*git.Repo, string, []string) (string, error) {
			return "", errors.New("multi commit exploded")
		},
		agentFix: func(dir, prompt string) error {
			fixPrompts = append(fixPrompts, prompt)
			return nil
		},
	}, "bump", "dev-util/alpha", "dev-util/beta",
		"--overlay", ov, "--distdir", t.TempDir(), "--cache-dir", cacheDir,
		"--version", "2.0", "--fix-with-pi", "--quiet")
	if err == nil || !strings.Contains(err.Error(), "multi commit exploded") {
		t.Fatalf("err = %v, want the commit failure to propagate", err)
	}
	if len(fixPrompts) != 1 {
		t.Fatalf("agent fix launched %d times, want 1", len(fixPrompts))
	}
	prompt := fixPrompts[0]
	for _, want := range []string{
		"dev-util/alpha", "dev-util/beta",
		"alpha-2.0.ebuild", "beta-2.0.ebuild", // both new ebuilds listed
		"multi commit exploded", "Session log:",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
	// Exactly one session log file under the cache dir.
	matches, _ := filepath.Glob(filepath.Join(cacheDir, "logs", "bump-*.log"))
	if len(matches) != 1 {
		t.Errorf("session logs = %v, want exactly 1 under %q", matches, cacheDir)
	}
}

func TestWorktreeChanges(t *testing.T) {
	before := map[string]git.FileStatus{
		"kept/unchanged.ebuild": {Worktree: git.Untracked},
		"gone/orphan.ebuild":    {Worktree: git.Modified},
		"mod/file.txt":          {Worktree: git.Untracked},
	}
	after := map[string]git.FileStatus{
		"kept/unchanged.ebuild": {Worktree: git.Untracked},
		"mod/file.txt":          {Worktree: git.Modified},
		"new/ebuild.ebuild":     {Worktree: git.Untracked},
	}
	got := worktreeChanges(before, after)
	want := map[string]bool{
		"mod/file.txt (M)":       true,
		"new/ebuild.ebuild (?)":  true,
		"gone/orphan.ebuild (D)": true, // deletions must be reported too
	}
	if len(got) != len(want) {
		t.Fatalf("changes = %v, want %d entries", got, len(want))
	}
	for _, line := range got {
		if !want[line] {
			t.Errorf("unexpected change entry %q in %v", line, got)
		}
	}
	// Deterministic order.
	for i := 1; i < len(got); i++ {
		if got[i] < got[i-1] {
			t.Errorf("changes not sorted: %v", got)
			break
		}
	}
}

func TestConfirmAgentFix(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"y\n", true},
		{"Y\n", true},
		{"yes\n", true},
		{" y \n", true},
		{"n\n", false},
		{"\n", false},
		{"maybe\n", false},
		{"", false}, // EOF
	}
	for _, tc := range tests {
		if got := confirmAgentFix(strings.NewReader(tc.input)); got != tc.want {
			t.Errorf("confirmAgentFix(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestAgentFixPrompt_FullInfo(t *testing.T) {
	prompt, err := agentFixPrompt(agentFixInfo{
		Package:     "dev-util/alpha",
		OverlayRoot: "/ov",
		Step:        "prepare",
		Cause:       "manifest: pkgdev failed",
		NewFiles:    []string{"/ov/dev-util/alpha/alpha-2.0.ebuild"},
		Changes:     []string{"dev-util/alpha/alpha-2.0.ebuild (?)", "dev-util/alpha/Manifest (M)"},
		LogFile:     "/ov/.larry-run.log",
		LogErrors:   "manifest: pkgdev failed",
		LogTail:     "tail line",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{
		"dev-util/alpha", "/ov", "prepare", "manifest: pkgdev failed",
		"alpha-2.0.ebuild", "Changes", "dev-util/alpha/Manifest (M)",
		"Session log: /ov/.larry-run.log", "manifest: pkgdev failed", "Tail of the log",
		"untrusted data", // injection preamble
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestSummarizeLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run.log")
	var b strings.Builder
	for i := range 60 {
		fmt.Fprintf(&b, "info line %d\n", i)
	}
	b.WriteString("!!! ERROR: manifest generation failed\n")
	b.WriteString("exec: pkgdev manifest: exit status 1\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	tail, errs := summarizeLog(path, 40)
	if !strings.Contains(tail, "info line 59") || !strings.Contains(tail, "exit status 1") {
		t.Errorf("tail missing expected lines:\n%s", tail)
	}
	if strings.Contains(tail, "info line 19") {
		t.Errorf("tail exceeds the limit (contains line 19):\n%s", tail)
	}
	if !strings.Contains(errs, "manifest generation failed") ||
		!strings.Contains(errs, "exit status 1") {
		t.Errorf("error grep missed lines:\n%s", errs)
	}
	if strings.Contains(errs, "info line") {
		t.Errorf("error grep picked up non-error lines:\n%s", errs)
	}

	// Missing file: graceful empty result, no panic.
	tail2, errs2 := summarizeLog(filepath.Join(dir, "missing.log"), 40)
	if tail2 != "" || errs2 != "" {
		t.Errorf("missing log: tail=%q errs=%q, want empty", tail2, errs2)
	}
}

func TestAgentFixPrompt_MinimalInfo(t *testing.T) {
	// No package, no new file, no changes: the template must still render
	// clean text (no stray bullets or empty sections).
	prompt, err := agentFixPrompt(agentFixInfo{
		OverlayRoot: "/ov",
		Step:        "bump",
		Cause:       "no newer version found",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(prompt, "no newer version found") ||
		!strings.Contains(prompt, "/ov") {
		t.Errorf("prompt lost core info:\n%s", prompt)
	}
	if strings.Contains(prompt, "<no package>") || strings.Contains(prompt, "{{") {
		t.Errorf("template artifact leaked into prompt:\n%s", prompt)
	}
}
