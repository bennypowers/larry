package main

import (
	"context"
	"io"

	"bennypowers.dev/larry/internal/git"
	"bennypowers.dev/larry/internal/test"

	"github.com/spf13/cobra"
)

// cliSeams carries per-invocation test seams scoped to a single cobra
// command run via its context (cobra.Command.Context). There is no
// package-level mutable state: production runs always see the zero value
// (real implementations), and tests inject through execCmdWithSeams, which
// is what makes seam-using tests parallel-safe.
type cliSeams struct {
	// runner replaces test.NewCmdRunner() for `larry test` local mode and
	// bump --verify-compile (nil = the real runner).
	runner test.CmdRunner
	// commitPkgDir replaces the commit step of `larry bump` (nil =
	// repo.CommitWithDir).
	commitPkgDir func(repo *git.Repo, msg, dir string) (string, error)
	// commitPkgDirs replaces the combined commit step of a multi-package
	// `larry bump` (nil = repo.CommitWithDirs).
	commitPkgDirs func(repo *git.Repo, msg string, dirs []string) (string, error)
	// agentFix launches the coding-agent session offered after a failed
	// bump (nil = the real pi launcher in agentfix.go).
	agentFix func(dir, prompt string) error
	// openLog replaces the per-run session-log opener of `larry bump`
	// (nil = openBumpLog in agentfix.go).
	openLog func() (io.WriteCloser, string, error)
}

type seamsCtxKey struct{}

// withCliSeams returns ctx carrying seams; production code never calls it.
func withCliSeams(ctx context.Context, s cliSeams) context.Context {
	return context.WithValue(ctx, seamsCtxKey{}, s)
}

// cliSeamsFrom returns the seams stored in ctx by withCliSeams, or the zero
// value when there are none (every production run).
func cliSeamsFrom(ctx context.Context) cliSeams {
	s, _ := ctx.Value(seamsCtxKey{}).(cliSeams)
	return s
}

// cliSeamsFromCmd is cliSeamsFrom for a cobra command's context.
func cliSeamsFromCmd(cmd *cobra.Command) cliSeams {
	return cliSeamsFrom(cmd.Context())
}

// runnerOr returns the seam runner, or fallback when none was injected.
func (s cliSeams) runnerOr(fallback test.CmdRunner) test.CmdRunner {
	if s.runner != nil {
		return s.runner
	}
	return fallback
}

// commitPkgDirOr stages and commits the changes under a package directory:
// the injected seam when present, otherwise repo.CommitWithDir.
func (s cliSeams) commitPkgDirOr(repo *git.Repo, msg, dir string) (string, error) {
	if s.commitPkgDir != nil {
		return s.commitPkgDir(repo, msg, dir)
	}
	return repo.CommitWithDir(msg, dir)
}

// commitPkgDirsOr commits the changes under the given package directories:
// the injected seam when present, otherwise repo.CommitWithDirs.
func (s cliSeams) commitPkgDirsOr(repo *git.Repo, msg string, dirs []string) (string, error) {
	if s.commitPkgDirs != nil {
		return s.commitPkgDirs(repo, msg, dirs)
	}
	return repo.CommitWithDirs(msg, dirs...)
}

// agentFixOr returns the injected agent-fix seam, or the real pi launcher.
func (s cliSeams) agentFixOr() func(dir, prompt string) error {
	if s.agentFix != nil {
		return s.agentFix
	}
	return launchPiAgent
}

// openLogOr returns the injected session-log opener, or fallback.
func (s cliSeams) openLogOr(fallback func() (io.WriteCloser, string, error)) func() (io.WriteCloser, string, error) {
	if s.openLog != nil {
		return s.openLog
	}
	return fallback
}
