package main

import (
	"context"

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
