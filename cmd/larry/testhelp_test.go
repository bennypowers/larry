package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// execCmd builds a fresh root command tree, runs it with args,
// and returns stdout, stderr and the error.
// It also sets os.Args and resets test-specific flags so that
// bare phase flag parsing (splitPhaseFlags) works correctly.
func execCmd(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return execCmdCtx(t, context.Background(), args)
}

// execCmdWithSeams runs the command with per-invocation test seams injected
// through the cobra context — no package-level mutable state, so
// seam-using tests are safe under t.Parallel (unlike execCmd itself, which
// still swaps os.Args and resets flag globals).
func execCmdWithSeams(t *testing.T, seams cliSeams, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return execCmdCtx(t, withCliSeams(context.Background(), seams), args)
}

// execCmdCtx is the shared body of execCmd/execCmdWithSeams: it resets
// process-global test state, builds a fresh root command, installs ctx on
// the whole command tree and executes.
func execCmdCtx(t *testing.T, ctx context.Context, args []string) (stdout, stderr string, err error) {
	t.Helper()

	// Set os.Args for splitPhaseFlags to parse bare --<phase> flags.
	origArgs := os.Args
	defer func() { os.Args = origArgs }()
	os.Args = append([]string{"larry"}, args...)

	// Reset test-specific flags to prevent state leakage between calls.
	testCompile = false
	testMerge = false
	testPretend = false
	testPhases = nil
	testEmerge = false
	testPortageTmpdir = ""
	testImageName = ""
	testSyncForce = false
	testProgress = ""
	upstreamFresh = false
	upstreamPrereleases = false
	upstreamOutput = "text"
	manageFresh = false
	managePrereleases = false
	prepareTUI = false
	prepareType = ""
	prepareAll = false
	// Bump flag globals: cobra resets flag values but not these package vars
	// when a flag is absent from the new args, so reset them all.
	bumpRevision = false
	bumpVersion = ""
	bumpPrereleases = false
	bumpForceType = ""
	bumpProgress = ""
	bumpVerifyCompile = false
	bumpFixWithPi = false

	// Reset root persistent flags too: pflag keeps both values and Changed
	// markers from a previous ParseFlags when a flag is absent from the new
	// args, so a leaked --overlay/--config would silently redirect later
	// commands at fixtures that t.TempDir already removed (and a leaked
	// Changed marker would clobber env-derived config with the reset value).
	rootFlags.Verbose = 0
	rootFlags.Quiet = false
	rootFlags.Color = "auto"
	rootFlags.DryRun = false
	rootFlags.CacheDir = ""
	rootFlags.Distdir = ""
	rootFlags.Jobs = 0
	rootFlags.GitHubToken = ""
	rootFlags.Remote = "origin"
	rootFlags.ConfigPath = ""
	rootFlags.Overlay = ""
	resetFlagChanges(rootCmd.Flags())
	resetFlagChanges(rootCmd.PersistentFlags())

	var outBuf, errBuf []byte
	cmd := newRootCmd()

	// Cobra caches the context it propagates to subcommands and never
	// refreshes it (Find only fills a nil ctx), so a context from an
	// earlier in-process run would leak into this one: install this run's
	// ctx on every command in the tree, not just the root.
	setCmdContexts(cmd, ctx)

	// Capture output.
	if outBuf == nil {
		outBuf = make([]byte, 0)
	}
	if errBuf == nil {
		errBuf = make([]byte, 0)
	}

	// Use a custom writer that captures to our buffers.
	cmd.SetOut(&captureWriter{buf: &outBuf})
	cmd.SetErr(&captureWriter{buf: &errBuf})
	cmd.SetArgs(args)

	err = cmd.Execute()
	return string(outBuf), string(errBuf), err
}

// captureWriter implements io.Writer, appending to a byte slice.
type captureWriter struct {
	buf *[]byte
}

// setCmdContexts installs ctx on cmd and every descendant so a stale
// context from a previous in-process command run cannot leak into this one.
func setCmdContexts(cmd *cobra.Command, ctx context.Context) {
	cmd.SetContext(ctx)
	for _, sub := range cmd.Commands() {
		setCmdContexts(sub, ctx)
	}
}

func (w *captureWriter) Write(p []byte) (n int, err error) {
	*w.buf = append(*w.buf, p...)
	return len(p), nil
}

// resetFlagChanges clears every flag's Changed marker so persistentPreRunE's
// `Flags().Changed(...)` checks reflect only the args of the current run.
func resetFlagChanges(fs *pflag.FlagSet) {
	fs.VisitAll(func(f *pflag.Flag) {
		f.Changed = false
	})
}

// fixtureOverlay creates a temp overlay containing profiles/repo_name, an
// initialised git repo with the named remotes, and the supplied ebuilds
// (key = "category/pkg/pkg-1.0.ebuild", value = file content).
// remotes maps remote name -> URL. Returns the overlay path.
func fixtureOverlay(t *testing.T, remotes map[string]string, ebuilds map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	// Create profiles/repo_name (required for Gentoo overlay).
	profilesDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profilesDir, 0755); err != nil {
		t.Fatalf("creating profiles: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profilesDir, "repo_name"), []byte("test-overlay"), 0644); err != nil {
		t.Fatalf("writing repo_name: %v", err)
	}

	// Initialise git repo.
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatalf("git init: %v", err)
	}

	// Add remotes.
	for name, url := range remotes {
		if _, err := repo.CreateRemote(&config.RemoteConfig{
			Name: name,
			URLs: []string{url},
		}); err != nil {
			t.Fatalf("creating remote %s: %v", name, err)
		}
	}

	// Write ebuilds.
	for relPath, content := range ebuilds {
		fullPath := filepath.Join(dir, relPath)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			t.Fatalf("creating ebuild dir %s: %v", filepath.Dir(fullPath), err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("writing ebuild %s: %v", relPath, err)
		}
	}

	return dir
}
