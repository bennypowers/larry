package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"bennypowers.dev/larry/internal/atom"
	"bennypowers.dev/larry/internal/bump"
	"bennypowers.dev/larry/internal/ebuild"
	"bennypowers.dev/larry/internal/git"
	"bennypowers.dev/larry/internal/prepare"
	"bennypowers.dev/larry/internal/provider"
	"bennypowers.dev/larry/internal/providers"
	"bennypowers.dev/larry/internal/test"

	"github.com/spf13/cobra"
)

var (
	bumpRevision      bool
	bumpVersion       string
	bumpPrereleases   bool
	bumpForceType     string
	bumpProgress      string
	bumpVerifyCompile bool
	bumpFixWithPi     bool
)

var bumpCmd = cobra.Command{
	Use:   "bump [category/package]",
	Short: "Bump an ebuild to a newer version or revision",
	Long: `Bump an ebuild to a newer version or revision number.

Version bump (default):
  Finds the latest non-live ebuild in the category/package directory,
  queries the upstream provider for the latest version, and creates a new
  ebuild with the updated version. The new version must use the Gentoo
  version charset (start with a digit; letters, digits, '.', '+', '_', '-').

  larry bump dev-lang/python
  larry bump --version 3.12.0
  larry bump --prereleases

Revision bump (-r):
  Appends or increments the revision suffix on the latest ebuild.

  larry bump dev-libs/openssl -r

The new ebuild is then prepared (distfiles + Manifest) and committed.
Use the global -n/--dry-run to preview without writing anything.

With --verify-compile the new ebuild additionally goes through the local
compile phases (ebuild clean fetch unpack compile) before the commit; a
compile failure aborts the bump (the new ebuild is removed, and a
multi-package bump rolls back). Compile is expensive -- opt in
deliberately; the always-on patch dry-run inside prepare stays cheap.

On any failure the worktree is rolled back. On a terminal you are then
asked whether to hand the failure to the pi coding agent to fix it; with
--fix-with-pi the agent launches without asking (non-terminal sessions
never prompt). The agent prompt references a per-run session log under
<cache-dir>/logs with its error lines and tail. The bump error itself
always propagates unchanged.`,
	Example: `  larry bump dev-python/requests
  larry bump dev-python/requests --version 2.31.0
  larry bump dev-python/requests --prereleases
  larry bump dev-python/requests -r
  larry bump dev-python/requests --dry-run
  larry bump --type npm dev-python/requests
  larry bump /abs/path/to/category/package
  larry bump dev-util/alpha dev-util/beta`,
	Args: cobra.MinimumNArgs(1),
}

func init() {
	rootCmd.AddCommand(&bumpCmd)

	bumpCmd.Flags().BoolVarP(&bumpRevision, "revision", "r", false,
		"bump revision number instead of version")
	bumpCmd.Flags().StringVar(&bumpVersion, "version", "",
		"target version (implies version mode; mutually exclusive with --revision)")
	bumpCmd.Flags().BoolVarP(&bumpPrereleases, "prereleases", "p", false,
		"include pre-release versions in auto-version lookup")
	bumpCmd.Flags().StringVarP(&bumpForceType, "type", "t", "",
		"force package type (npm, cargo, go, vendored, generic)")
	bumpCmd.Flags().StringVar(&bumpProgress, "progress", "",
		"internal: emit NDJSON progress on stderr (json)")
	_ = bumpCmd.Flags().MarkHidden("progress")
	bumpCmd.Flags().BoolVar(&bumpVerifyCompile, "verify-compile", false,
		"after prepare, run the local compile phases on the new ebuild (expensive; aborts the bump on failure)")
	bumpCmd.Flags().BoolVar(&bumpFixWithPi, "fix-with-pi", false,
		"on failure, launch the pi coding agent to fix it without asking (a terminal session prompts otherwise)")

	bumpCmd.RunE = runBump
}

func runBump(cmd *cobra.Command, args []string) error {
	if err := validateProgressMode(bumpProgress); err != nil {
		return err
	}
	// Resolve overlay root and package path.
	var overlayRoot, pkgPath string
	var err error
	overlayRoot, err = cfg.ResolveOverlay(rootFlags.Overlay)
	if err != nil {
		return fmt.Errorf("resolving overlay: %w", err)
	}
	// Multiple packages are combined into one commit (with rollback on any
	// failure); a single package keeps the classic flow.
	if len(args) > 1 {
		return runBumpMulti(cmd, overlayRoot, args)
	}
	if len(args) > 0 {
		pkgPath = filepath.Join(overlayRoot, args[0])
	} else {
		pkgPath = overlayRoot
	}

	// Determine bump mode
	var mode bump.BumpMode
	switch {
	case bumpRevision:
		mode = bump.BumpModeRevision
	case bumpVersion != "":
		mode = bump.BumpModeVersion
	default:
		mode = bump.BumpModeAuto
	}

	// Validate arguments
	if bumpRevision && bumpVersion != "" {
		return fmt.Errorf("--revision and --version are mutually exclusive")
	}
	log.Info("Bump mode: %s (package %s)", mode, pkgPath)

	// For dry-run mode, just report what would happen.
	if cfg.DryRun {
		if cfg.Quiet {
			return nil
		}
		return runBumpDryRun(cmd.OutOrStdout(), pkgPath, mode, bumpVersion)
	}

	// Create provider registry for auto-version
	var reg *provider.ProviderRegistry
	if mode == bump.BumpModeAuto {
		reg = provider.NewProviderRegistry()
		for _, p := range providers.AllProviders() {
			reg.Register(p)
		}
	}

	// Snapshot the worktree before any mutation: every failure path below
	// rolls the package directory back against it, so a failed bump never
	// leaves a dirty worktree (plan 45 — parity with multi-bump).
	progress := newProgressEmitter(bumpProgress)
	bumpSteps := []string{"bump", "prepare", "commit"}
	if bumpVerifyCompile {
		bumpSteps = []string{"bump", "prepare", "verify-compile", "commit"}
	}
	progress.start(bumpSteps...)

	seams := cliSeamsFromCmd(cmd)
	// Session log: mirrored into every larry logger when an agent
	// fix-offer is possible; the failure prompt references it.
	logPath, closeLog := teeSessionLog(cmd, seams)
	defer closeLog()

	repo, err := git.Open(overlayRoot)
	if err != nil {
		progress.step("bump", stepFailed)
		progress.fail(err)
		return fmt.Errorf("bump: %w", err)
	}
	before, err := repo.Status()
	if err != nil {
		progress.step("bump", stepFailed)
		progress.fail(err)
		return fmt.Errorf("bump: worktree status: %w", err)
	}

	// Package directory to roll back; refined to result.PackageName once the
	// bump result exists.
	pkgName := ""
	if len(args) > 0 {
		pkgName = args[0]
	}
	var result *bump.BumpResult
	rollback := func(cause error) error {
		dir := pkgName
		if dir == "" && result != nil {
			dir = result.PackageName
		}
		if dir != "" {
			if rerr := bump.Rollback(repo, before, dir); rerr != nil {
				log.Warn("rollback %s: %v", dir, rerr)
			} else if !cfg.Quiet {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "rolled back %s\n", dir)
			}
		}
		return cause
	}
	// failWithFix rolls the worktree back and then offers the pi agent as
	// the fixer; the bump error still propagates unchanged. The pre-rollback
	// worktree state is captured first so the prompt can list exactly what
	// larry had changed.
	failWithFix := func(step string, cause error) error {
		after, serr := repo.Status()
		if serr != nil {
			log.Warn("post-failure worktree status: %v", serr)
		}
		err := rollback(cause)
		pkg := pkgName
		var newFiles []string
		if result != nil {
			if result.NewFile != "" {
				newFiles = []string{result.NewFile}
			}
			if pkg == "" {
				pkg = result.PackageName
			}
		}
		logFile, logErrs, logTail := summarizeRunLog(logPath)
		offerAgentFix(cmd, agentFixInfo{
			Package:     pkg,
			OverlayRoot: overlayRoot,
			Step:        step,
			Cause:       err.Error(),
			NewFiles:    newFiles,
			Changes:     worktreeChanges(before, after),
			LogFile:     logFile,
			LogErrors:   logErrs,
			LogTail:     logTail,
		})
		return err
	}

	// Run bump.
	progress.step("bump", stepRunning)
	result, err = bump.Bump(bump.BumpConfig{
		Dir:             pkgPath,
		Mode:            mode,
		Version:         bumpVersion,
		ProviderReg:     reg,
		AllowPrerelease: bumpPrereleases,
	})
	if err != nil {
		progress.step("bump", stepFailed)
		progress.fail(err)
		return failWithFix("bump", fmt.Errorf("bump failed: %w", err))
	}
	progress.step("bump", stepDone)

	// Print result.
	if !cfg.Quiet {
		if err := printBumpResult(cmd.OutOrStdout(), result); err != nil {
			return err
		}
	}

	// Run prepare on the new ebuild (downloads distfiles, generates Manifest).
	// Revision bumps also benefit from prepare (manifest regeneration, etc.)

	// Resolve distdir through config (override → env → config → PORTAGE_DISTDIR → cache).
	distdir := cfg.ResolveDistdir(rootFlags.Distdir)

	// Determine force type
	var forceType ebuild.PackageType
	if bumpForceType != "" {
		forceType = ebuild.PackageType(bumpForceType)
	}

	pcfg := &prepare.PrepareConfig{
		Distdir:               distdir,
		Overlay:               overlayRoot,
		ForceType:             forceType,
		Quiet:                 cfg.Quiet,
		CleanupOrphanedAssets: true,
		CleanupOnFailure:      true,
		RevisionBump:          mode == bump.BumpModeRevision,
		Log:                   log,
		// Prepare runs inside bump; forward its named steps so the pane is
		// not stuck on a single opaque "prepare" row.
		Progress: func(ev prepare.ProgressEvent) {
			mapPrepareSubstep(progress, ev)
		},
	}

	// Resolve GitHub repo for release uploads (non-fatal for non-upload types).
	if repo, err := cfg.ResolveGitHubRepo(overlayRoot, cfg.Remote); err == nil && repo != "" {
		pcfg.GitHubRepo = repo
	} else if err != nil {
		log.Warn("resolve GitHub repo: %v (uploads may fail)", err)
	}

	log.Debug("prepare distdir=%s forceType=%s", distdir, string(forceType))
	// Log output failures are unrecoverable and not meaningful in this context.
	if !cfg.Quiet {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\nPreparing %s...\n", result.NewFile)
	}
	progress.step("prepare", stepRunning)
	progress.detail("prepare: " + filepath.Base(result.NewFile))
	if err := prepare.PrepareFromFile(result.NewFile, pcfg); err != nil {
		// Delete the stale new ebuild — prepare rollback restores from backup
		// but the backup was of the new file itself, so it persists on disk.
		_ = os.Remove(result.NewFile) // best-effort cleanup on prepare failure
		progress.step("prepare", stepFailed)
		progress.fail(err)
		return failWithFix("prepare", fmt.Errorf("prepare failed: %w", err))
	}
	progress.step("prepare", stepDone)

	// Optional compile verification before the commit (expensive; opt-in).
	if bumpVerifyCompile {
		progress.step("verify-compile", stepRunning)
		progress.detail("verify-compile: " + filepath.Base(result.NewFile))
		if err := verifyCompileEbuild(result.NewFile, seams.runnerOr(test.NewCmdRunner()), pcfg); err != nil {
			_ = os.Remove(result.NewFile) // best-effort cleanup on verify failure
			progress.step("verify-compile", stepFailed)
			progress.fail(err)
			return failWithFix("verify-compile", fmt.Errorf("verify-compile failed: %w", err))
		}
		progress.step("verify-compile", stepDone)
	}

	// Commit the bump (only files in the package directory).
	if pkgName == "" {
		pkgName = result.PackageName
	}
	if pkgName != "" {
		var msg string
		if result.Revision > 0 {
			msg = fmt.Sprintf("bump(%s): revision -r%d", pkgName, result.Revision)
		} else {
			msg = fmt.Sprintf("bump(%s): %s", pkgName, result.NewVersion)
		}
		progress.step("commit", stepRunning)
		commitHash, err := seams.commitPkgDirOr(repo, msg, pkgName)
		if err != nil {
			progress.step("commit", stepFailed)
			progress.fail(err)
			return failWithFix("commit", fmt.Errorf("commit: %w", err))
		}
		progress.step("commit", stepDone)
		log.Debug("committed %s: %s", commitHash[:7], msg)
	}

	// Log output failures are unrecoverable and not meaningful in this context.
	if !cfg.Quiet {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Done.")
	}
	progress.done()
	return nil
}

// runBumpMulti bumps every given package, prepares each new ebuild, and
// commits all changes in a single commit. If any package fails, the changes
// of the packages that already succeeded are rolled back and the commit does
// not happen.
//
// When the machine progress channel is active, the suggested commit message is
// announced first and one line may be read from stdin as the final message;
// EOF leaves the suggestion in place.
func runBumpMulti(cmd *cobra.Command, overlayRoot string, args []string) error {
	if bumpRevision && bumpVersion != "" {
		return fmt.Errorf("--revision and --version are mutually exclusive")
	}
	var mode bump.BumpMode
	switch {
	case bumpRevision:
		mode = bump.BumpModeRevision
	case bumpVersion != "":
		mode = bump.BumpModeVersion
	default:
		mode = bump.BumpModeAuto
	}
	log.Info("Multi-bump: %d packages (%s)", len(args), mode)

	// Resolve each argument to a repo-relative package directory.
	pkgs := make([]string, 0, len(args))
	for _, arg := range args {
		dir := arg
		if filepath.IsAbs(dir) {
			rel, err := filepath.Rel(overlayRoot, dir)
			if err != nil || strings.HasPrefix(rel, "..") {
				return fmt.Errorf("multi-bump: %s is not inside overlay %s", arg, overlayRoot)
			}
			dir = rel
		}
		pkgs = append(pkgs, filepath.ToSlash(dir))
	}

	if cfg.DryRun {
		for _, pkg := range pkgs {
			if err := runBumpDryRun(cmd.OutOrStdout(), filepath.Join(overlayRoot, pkg), mode, bumpVersion); err != nil {
				return err
			}
		}
		return nil
	}

	var reg *provider.ProviderRegistry
	if mode == bump.BumpModeAuto {
		reg = provider.NewProviderRegistry()
		for _, p := range providers.AllProviders() {
			reg.Register(p)
		}
	}

	// Snapshot the worktree before touching anything: rollback compares
	// against it so the user's own dirt survives.
	repo, err := git.Open(overlayRoot)
	if err != nil {
		return fmt.Errorf("multi-bump: %w", err)
	}
	before, err := repo.Status()
	if err != nil {
		return fmt.Errorf("multi-bump: worktree status: %w", err)
	}

	// Resolve GitHub repo for release uploads (non-fatal for non-upload types).
	var githubRepo string
	if ghRepo, err := cfg.ResolveGitHubRepo(overlayRoot, cfg.Remote); err != nil {
		log.Warn("resolve GitHub repo: %v (uploads may fail)", err)
	} else {
		githubRepo = ghRepo
	}

	var forceType ebuild.PackageType
	if bumpForceType != "" {
		forceType = ebuild.PackageType(bumpForceType)
	}
	distdir := cfg.ResolveDistdir(rootFlags.Distdir)

	progress := newProgressEmitter(bumpProgress)
	var succeeded []string
	results := make([]*bump.BumpResult, 0, len(pkgs))

	// Session log: same as the single-package flow.
	seams := cliSeamsFromCmd(cmd)
	logPath, closeLog := teeSessionLog(cmd, seams)
	defer closeLog()

	rollback := func(step, pkg string, newFiles []string, cause error) error {
		after, serr := repo.Status()
		if serr != nil {
			log.Warn("post-failure worktree status: %v", serr)
		}
		for _, done := range succeeded {
			if rerr := bump.Rollback(repo, before, done); rerr != nil {
				log.Warn("rollback %s: %v", done, rerr)
			} else if !cfg.Quiet {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "rolled back %s\n", done)
			}
		}
		if len(succeeded) > 0 {
			log.Msg("rolled back %d completed package(s) after %s failed",
				len(succeeded), step)
		}
		err := fmt.Errorf("multi-bump failed at %s: %w", step, cause)
		progress.fail(err)
		logFile, logErrs, logTail := summarizeRunLog(logPath)
		offerAgentFix(cmd, agentFixInfo{
			Package:     pkg,
			OverlayRoot: overlayRoot,
			Step:        step,
			Cause:       err.Error(),
			NewFiles:    newFiles,
			Changes:     worktreeChanges(before, after),
			LogFile:     logFile,
			LogErrors:   logErrs,
			LogTail:     logTail,
		})
		return err
	}
	for _, pkg := range pkgs {
		pkgDir := filepath.Join(overlayRoot, pkg)
		bumpStep := "bump: " + pkg
		progress.step(bumpStep, stepRunning)
		result, err := bump.Bump(bump.BumpConfig{
			Dir:             pkgDir,
			Mode:            mode,
			Version:         bumpVersion,
			ProviderReg:     reg,
			AllowPrerelease: bumpPrereleases,
		})
		if err != nil {
			return rollback(bumpStep, pkg, nil, fmt.Errorf("bump %s: %w", pkg, err))
		}
		progress.step(bumpStep, stepDone)
		results = append(results, result)
		if !cfg.Quiet {
			if err := printBumpResult(cmd.OutOrStdout(), result); err != nil {
				return err
			}
		}

		prepStep := "prepare: " + pkg
		progress.step(prepStep, stepRunning)
		pcfg := &prepare.PrepareConfig{
			Distdir:               distdir,
			Overlay:               overlayRoot,
			ForceType:             forceType,
			Quiet:                 cfg.Quiet,
			CleanupOrphanedAssets: true,
			CleanupOnFailure:      true,
			RevisionBump:          mode == bump.BumpModeRevision,
			Log:                   log,
			GitHubRepo:            githubRepo,
			Progress: func(ev prepare.ProgressEvent) {
				mapPrepareSubstep(progress, ev)
			},
		}
		if !cfg.Quiet {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\nPreparing %s...\n", result.NewFile)
		}
		progress.detail("prepare: " + filepath.Base(result.NewFile))
		if err := prepare.PrepareFromFile(result.NewFile, pcfg); err != nil {
			// The new ebuild is untracked; delete it before the rollback so it
			// does not linger in a directory rollback already walked.
			_ = os.Remove(result.NewFile)
			return rollback(prepStep, pkg, []string{result.NewFile}, fmt.Errorf("prepare %s: %w", pkg, err))
		}
		progress.step(prepStep, stepDone)
		if bumpVerifyCompile {
			verifyStep := "verify-compile: " + pkg
			progress.step(verifyStep, stepRunning)
			progress.detail("verify-compile: " + filepath.Base(result.NewFile))
			if err := verifyCompileEbuild(result.NewFile, seams.runnerOr(test.NewCmdRunner()), pcfg); err != nil {
				_ = os.Remove(result.NewFile)
				return rollback(verifyStep, pkg, []string{result.NewFile}, fmt.Errorf("verify-compile %s: %w", pkg, err))
			}
			progress.step(verifyStep, stepDone)
		}
		succeeded = append(succeeded, pkg)
	}

	// All packages bumped and prepared: propose the combined commit message
	// and let the parent (larry manage) edit it over the progress channel.
	suggested := bump.SuggestedCommitMessage(results)
	finalMsg := suggested
	if progress.enabled && stdinIsPipe() {
		// The progress channel is only active under a parent (larry manage),
		// whose stdin is a pipe; never block a terminal user for a reply.
		progress.commitMessage(suggested)
		if line, ok := readCommitMessageLine(os.Stdin); ok && strings.TrimSpace(line) != "" {
			finalMsg = line
		}
	}

	progress.step("commit", stepRunning)
	var newFiles []string
	for _, r := range results {
		newFiles = append(newFiles, r.NewFile)
	}
	hash, err := seams.commitPkgDirsOr(repo, finalMsg, pkgs)
	if err != nil {
		return rollback("commit", strings.Join(pkgs, " "), newFiles,
			fmt.Errorf("commit: %w", err))
	}
	progress.step("commit", stepDone)
	log.Debug("committed %s: %s", hash[:7], finalMsg)

	if !cfg.Quiet {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Done.")
	}
	progress.done()
	return nil
}

// verifyCompileEbuild runs the local ebuild phases clean fetch unpack
// compile against a freshly bumped ebuild (bump --verify-compile). The
// subprocess exit code propagates unchanged via the returned ExitError.
func verifyCompileEbuild(ebuildPath string, cmdRunner test.CmdRunner, pcfg *prepare.PrepareConfig) error {
	return test.TestLocalWithConfig(ebuildPath, nil, cmdRunner, false, &test.TestLocalConfig{
		Compile: true,
		Overlay: pcfg.Overlay,
		Distdir: pcfg.Distdir,
		Cfg:     cfg,
		Log:     pcfg.Log,
	})
}

// stdinIsPipe reports whether stdin is not a terminal, i.e. the process is
// running under a parent that can answer the commit-message proposal.
func stdinIsPipe() bool {
	stat, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (stat.Mode() & os.ModeCharDevice) == 0
}

// readCommitMessageLine reads one line from the parent's stdin, the answer
// to a commitMessage proposal. It returns false on EOF; partial data before
// EOF is still returned.
func readCommitMessageLine(r io.Reader) (string, bool) {
	reader := bufio.NewReader(r)
	line, err := reader.ReadString('\n')
	return strings.TrimSpace(line), err == nil
}

func runBumpDryRun(out io.Writer, dir string, mode bump.BumpMode, version string) error {
	// Find the latest ebuild
	latest, err := atom.FindLatest(dir)
	if err != nil {
		return fmt.Errorf("dry-run: %w", err)
	}

	var newVer, action string
	switch mode {
	case bump.BumpModeRevision:
		newVer = "revision bump"
		action = "Would create revision bump"
	case bump.BumpModeVersion:
		newVer = version
		action = "Would bump to version"
	case bump.BumpModeAuto:
		action = "Would auto-version bump"
	}

	// Dry-run output; failures are unrecoverable.
	_, _ = fmt.Fprintf(out, "dry-run: %s %s -> %s\n", action, latest.Path, newVer)
	_, _ = fmt.Fprintln(out, "dry-run: would also run prepare (distfiles + manifest)")
	if bumpVerifyCompile {
		_, _ = fmt.Fprintln(out, "dry-run: would also verify-compile (clean fetch unpack compile)")
	}
	return nil
}

func printBumpResult(out io.Writer, result *bump.BumpResult) error {
	// Output writer; failures are unrecoverable.
	_, _ = fmt.Fprintf(out, "Bumped: %s\n", result.NewFile)
	_, _ = fmt.Fprintf(out, "  Package:     %s\n", result.PackageName)
	_, _ = fmt.Fprintf(out, "  Old version: %s\n", result.OldVersion)
	_, _ = fmt.Fprintf(out, "  New version: %s\n", result.NewVersion)
	if result.Revision > 0 {
		_, _ = fmt.Fprintf(out, "  Revision:    -r%d\n", result.Revision)
	}
	for _, w := range result.Warnings {
		_, _ = fmt.Fprintf(out, "  WARNING: %s\n", w)
	}
	return nil
}
