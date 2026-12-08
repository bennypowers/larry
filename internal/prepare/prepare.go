package prepare

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bennypowers.dev/larry/internal/ebuild"
	"bennypowers.dev/larry/internal/github"
	"bennypowers.dev/larry/internal/larryconfig"
	"bennypowers.dev/larry/internal/output"
	"bennypowers.dev/larry/internal/upstream"
)

// PrepareConfig holds configuration for the prepare command.
type PrepareConfig struct {
	DryRun                bool
	Distdir               string
	Overlay               string // overlay root path for manifest
	GitHubRepo            string // GitHub repo (owner/repo) for release operations
	UseTUI                bool
	ForceType             ebuild.PackageType
	HTTPClient            *http.Client
	CleanupOrphanedAssets bool   // removes orphaned GitHub assets on prepare failure
	RevisionBump          bool   // skip source download, only run manifest
	// CleanupOnFailure removes build artifacts (deps tarballs) that this run
	// created when the pipeline fails. `larry bump` sets it because it also
	// deletes the new ebuild, which would otherwise orphan the tarball.
	CleanupOnFailure bool
	CustomPrepareScript   string // relative path (from pkg dir) to custom prepare script; default: .larry/prepare.sh
	// Quiet suppresses subprocess streaming (manifest output and heartbeat).
	// Interactive TUI runs imply quiet: raw writes would corrupt the screen.
	Quiet bool

	// Context cancels long-running work between pipeline steps. A running
	// external command is allowed to finish.
	Context context.Context
	// Progress receives pipeline events. Nil means no reporting.
	Progress ProgressFunc

	// GitHubBaseURL is the scheme+host used to build archive URLs.
	// Empty means "https://github.com". Tests set it to an httptest server URL.
	GitHubBaseURL string
	// Runner executes external commands (go mod vendor). Nil means the real runner.
	Runner github.CmdRunner

	// Log is the logger used for structured output. When nil, prepareGeneric
	// emits warnings to stderr directly (fallback for code paths that don't
	// construct a full config). Tests inject a logger with SetOut/SetErr
	// pointing at bytes.Buffer for capture.
	Log *output.Logger
}

// Prepare handles the ebuild preparation pipeline.
func Prepare(ei *ebuild.EbuildInfo, cfg *PrepareConfig) error {
	if cfg == nil {
		cfg = &PrepareConfig{}
	}
	defer withManifestOutput(cfg)()
	if err := cfg.contextErr(); err != nil {
		return err
	}
	pkgName := ei.Category + "/" + ei.Pkg
	cfg.report(ProgressEvent{Kind: ProgressStart, Package: pkgName})

	// Version-pinned ${FILESDIR} references that do not resolve break
	// src_install — warn about them before any work happens. Resolving
	// pins stay silent: the pattern is fragile but not broken, and
	// warning on every prepare would be noise.
	raw := ei.Raw
	if raw == "" {
		if data, err := os.ReadFile(ei.Path); err == nil {
			raw = string(data)
		}
	}
	for _, w := range ebuild.CheckFilesdirPins(ei.Path, raw) {
		if w.Missing {
			warnToLogger(cfg, w.Message)
		}
	}

	// Load per-package config (reads .larry/config.yaml).
	pkgDir := filepath.Dir(ei.Path)
	pkgConfig, err := larryconfig.LoadConfig(pkgDir)
	if err != nil {
		// Non-fatal: only log in verbose mode, continue with defaults.
		output.Debugf("read config: %v", err)
	}

	// Check for custom prepare script first.
	// If it exists under .larry/ in the package dir, run it instead of
	// any built-in pipeline. This is an overlay-maintainer concern —
	// it lives outside the ebuild's files/ so it doesn't ship to end users.
	customScript := larryconfig.ResolvePrepareScript(pkgDir, pkgConfig)
	if has, _ := larryconfig.HasPrepareScript(pkgDir); has {
		return runCustomPrepare(ei, customScript, cfg)
	}

	// Detect type: CLI --type flag > .larry/config.yaml type_override > auto-detection.
	var pkgType ebuild.PackageType
	if cfg.ForceType != "" {
		pkgType = cfg.ForceType
	} else if pkgConfig != nil && pkgConfig.TypeOverride != "" {
		pkgType = ebuild.PackageType(pkgConfig.TypeOverride)
	} else {
		pkgType, err = ebuild.DetectTypeFromInfo(ei)
		if err != nil {
			return err
		}
	}

	output.Debug("detected type: " + string(pkgType))
	output.Debug("ebuild: " + ei.Path)
	cfg.report(ProgressEvent{
		Kind:    ProgressStep,
		Package: pkgName,
		Step:    "type: " + string(pkgType),
		Message: ei.Path,
	})

	// Propagate cleanup setting from .larry/config.yaml if not already
	// set via CLI.
	if !cfg.CleanupOrphanedAssets && pkgConfig != nil {
		cfg.CleanupOrphanedAssets = pkgConfig.CleanupOrphanedAssets
	}

	// Dispatch to type-specific pipeline
	// (keep this comment to preserve line numbering for existing tests)
	switch pkgType {
	case ebuild.TypeNPM:
		return npmPrepare(ei, cfg)
	case ebuild.TypeCargo:
		return PrepareCargo(ei, cfg)
	case ebuild.TypeGo:
		return PrepareGo(ei, cfg)
	case ebuild.TypeVendored:
		return PrepareVendored(ei, cfg)
	default:
		return prepareGeneric(ei, cfg)
	}
}

// PrepareFile prepares one ebuild. Tests replace it to simulate per-target failures.
var PrepareFile = PrepareFromFile

// PrepareFromFile prepares a single ebuild from file path.
// Uses the shared upstream parser for accurate multi-line value extraction.
func PrepareFromFile(path string, cfg *PrepareConfig) error {
	einfo, err := upstream.ParseEbuildInfo(path)
	if err != nil {
		return fmt.Errorf("parse ebuild info: %w", err)
	}
	if einfo == nil {
		return fmt.Errorf("parse ebuild info: no info found for %s", path)
	}
	einfo.Path = path
	return Prepare(einfo, cfg)
}

// PrepareManifestAll runs ONE bulk `pkgdev manifest -d <distdir>` from the overlay root.
// Used only by `larry prepare --all` with no positional arguments.
// It does NOT run any type-specific pipeline.
func PrepareManifestAll(overlay, distdir string) error {
	return PrepareManifestAllWithConfig(&PrepareConfig{Overlay: overlay, Distdir: distdir})
}

// PrepareManifestAllWithConfig is PrepareManifestAll with progress and
// cancellation. It runs one manifest per category/package.
func PrepareManifestAllWithConfig(cfg *PrepareConfig) error {
	if cfg == nil {
		cfg = &PrepareConfig{}
	}
	defer withManifestOutput(cfg)()
	overlay, distdir := cfg.Overlay, cfg.Distdir
	if distdir == "" {
		return fmt.Errorf("manifest: distdir is empty")
	}
	if err := cfg.contextErr(); err != nil {
		return err
	}
	// mkdir -p $DISTDIR
	if err := os.MkdirAll(distdir, 0o755); err != nil {
		return fmt.Errorf("mkdir distdir: %w", err)
	}

	// Collect all category/package directories under the overlay root
	// that contain at least one .ebuild, then run pkgdev manifest per target.
	dirs, err := collectCatPkgs(overlay)
	if err != nil {
		return fmt.Errorf("collect cat/pkg: %w", err)
	}
	cfg.report(ProgressEvent{Kind: ProgressStart, Total: len(dirs)})
	for i, cp := range dirs {
		if err := cfg.contextErr(); err != nil {
			return err
		}
		cfg.report(ProgressEvent{Kind: ProgressStep, Package: cp, Step: "manifest", Done: i, Total: len(dirs)})
		bin2, style2, err2 := findManifestRunner()
		if err2 != nil {
			return err2
		}
		args := manifestArgs(style2, distdir, cp, "")
		if err := ManifestRunner(bin2, args, overlay, append(os.Environ(), "DISTDIR="+distdir)); err != nil {
			wrapped := fmt.Errorf("manifest %s: %w", cp, err)
			cfg.report(ProgressEvent{Kind: ProgressError, Package: cp, Message: wrapped.Error(), Err: wrapped, Done: i + 1, Total: len(dirs)})
			return wrapped
		}
	}
	cfg.report(ProgressEvent{Kind: ProgressDone, Done: len(dirs), Total: len(dirs)})
	return nil
}

// collectCatPkgs returns category/package directory names under overlay root.
func collectCatPkgs(overlay string) ([]string, error) {
	entries, err := os.ReadDir(overlay)
	if err != nil {
		return nil, err
	}
	var catPkgs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		subDir := filepath.Join(overlay, e.Name())
		subEntries, err := os.ReadDir(subDir)
		if err != nil {
			continue
		}
		for _, se := range subEntries {
			if !se.IsDir() {
				continue
			}
			ebuildEntries, err2 := os.ReadDir(filepath.Join(subDir, se.Name()))
			if err2 != nil {
				continue
			}
			hasEbuild := false
			for _, ee := range ebuildEntries {
				if strings.HasSuffix(ee.Name(), ".ebuild") && !strings.HasSuffix(ee.Name(), ".ebuild.bak") {
					hasEbuild = true
					break
				}
			}
			if hasEbuild {
				catPkgs = append(catPkgs, e.Name()+"/"+se.Name())
			}
		}
	}
	return catPkgs, nil
}

// PrepareDir runs the full per-type pipeline for every *.ebuild in dir,
// counting failures instead of aborting on the first one (D9).
func PrepareDir(dir string, cfg *PrepareConfig) error {
	if cfg == nil {
		cfg = &PrepareConfig{}
	}
	if err := cfg.contextErr(); err != nil {
		return err
	}
	files, err := collectEbuilds(dir)
	if err != nil {
		return fmt.Errorf("collect ebuilds: %w", err)
	}

	cfg.report(ProgressEvent{Kind: ProgressStart, Total: len(files)})
	var failures int
	for i, f := range files {
		if err := cfg.contextErr(); err != nil {
			return err
		}
		cfg.report(ProgressEvent{Kind: ProgressStep, Package: f, Step: "prepare", Done: i, Total: len(files)})
		if err := PrepareFile(f, cfg); err != nil {
			cfg.report(ProgressEvent{
				Kind: ProgressError, Package: f, Message: err.Error(),
				Err: err, Done: i + 1, Total: len(files),
			})
			reportPrepareDirError(cfg, f, err)
			failures++
		}
	}
	if failures > 0 {
		return fmt.Errorf("%d package(s) failed", failures)
	}
	cfg.report(ProgressEvent{Kind: ProgressDone, Done: len(files), Total: len(files)})
	return nil
}

// genericManifestOnlyWarning is emitted when a package type has no pipeline
// and only the Manifest was regenerated. It points the user at the escape hatch.
const genericManifestOnlyWarning = "this package type has no pipeline; only the Manifest was regenerated — add " + larryconfig.Dir + "/" + larryconfig.PrepareScript + " to do more"

// errDistdirUnresolved is returned by every pipeline entry point when the
// distdir was never resolved. AGENTS.md: the distdir resolves once in
// internal/config and is passed as a parameter — the pipeline never sniffs
// the environment for it.
func errDistdirUnresolved(prefix string) error {
	return fmt.Errorf("%s: distdir unresolved", prefix)
}

// splitOwnerRepo splits an "owner/repo" string for the github client, which
// pins every release call with -R owner/repo.
func splitOwnerRepo(repo string) (owner, name string, err error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", fmt.Errorf("invalid GitHub repo %q (want owner/repo)", repo)
	}
	return owner, name, nil
}

// prepareGeneric runs pkgdev manifest on a generic ebuild.
func prepareGeneric(ei *ebuild.EbuildInfo, cfg *PrepareConfig) error {
	// Warn: this type has no pipeline beyond the Manifest.
	warnToLogger(cfg, genericManifestOnlyWarning)

	// In dry-run mode, skip manifest
	if cfg.DryRun {
		return nil
	}

	// D6: distdir must be set — no default fallback. Fail before any mutation.
	if cfg.Distdir == "" {
		return errDistdirUnresolved("prepare")
	}

	// Backup the ebuild
	if err := Backup(ei.Path); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer func() { _ = os.Remove(ei.Path + ".bak") }() // best-effort cleanup

	// Run manifest. The Prefetch hook dry-runs any PATCHES entries first:
	// on failure runManifest restores the Manifest, so the abort is clean.
	req := manifestRequest{
		Overlay:    cfg.Overlay,
		CatPkg:     ei.Category + "/" + ei.PN(),
		Distdir:    cfg.Distdir,
		EbuildPath: ei.Path,
		Prefetch:   patchCheckPrefetch(ei, cfg),
	}
	cfg.report(ProgressEvent{Kind: ProgressStep, Package: ei.Category + "/" + ei.Pkg, Step: "manifest"})
	if err := runManifest(req); err != nil {
		// Rollback on failure
		_ = Restore(ei.Path) // best-effort recovery after failure
		return fmt.Errorf("generic: manifest: %w", err)
	}

	return nil
}

// warnToLogger emits a warning via cfg.Log.Warn when available, falling back
// to a bare fmt.Fprintf to stderr (the old behaviour) when Log is nil.
func warnToLogger(cfg *PrepareConfig, msg string) {
	if cfg != nil && cfg.Log != nil {
		cfg.Log.Warn("%s", msg)
		return
	}
	fmt.Fprintf(os.Stderr, "*** %s\n", msg)
}

// reportPrepareDirError routes a per-package PrepareDir failure. The
// ProgressError event is always emitted by the caller; this decides the
// human-readable channel: the logger when one is configured, raw stderr
// only when no consumer exists at all and no TUI owns the screen (plan 45 —
// raw writes under a TUI corrupt the screen the events are meant to own).
func reportPrepareDirError(cfg *PrepareConfig, file string, err error) {
	if cfg.Log != nil {
		cfg.Log.Error("prepare %s: %v", file, err)
		return
	}
	if cfg.Progress != nil || cfg.UseTUI {
		return
	}
	fmt.Fprintf(os.Stderr, "prepare %s: %v\n", file, err)
}

// parsePVRaw, isLiveVersion, isRevisionBump, getEnv, verifyDistfiles, and
// extractDistfilesFromSRCURI were deleted in plan 45: dead helpers kept
// alive by tests only (PV/revision parsing lives in internal/atom).

// collectEbuilds finds all .ebuild files in a directory.
func collectEbuilds(dir string) ([]string, error) {
	var files []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		// Only include .ebuild files, not .ebuild.bak
		if strings.HasSuffix(name, ".ebuild") && !strings.HasSuffix(name, ".ebuild.bak") {
			files = append(files, filepath.Join(dir, name))
		}
	}
	return files, nil
}

// customPrepareSandboxWarning is printed once to alert users that the
// custom prepare script runs in a userspace sandbox (not a full container).
const customPrepareSandboxWarning = "custom prepare.sh runs with partial sandboxing. " +
	"Network access is NOT blocked and file writes are only policy-restricted. " +
	"For full sandboxing, use larry test --emerge or run inside a container."

// runCustomPrepare executes a per-package custom prepare script.
// If dry-run mode is enabled, it returns immediately without executing anything.
//
// Pipeline: backup → run script → manifest → restore on any failure.
// The framework owns rollback, not the script.
//
// The script runs inside a userspace sandbox modeled after Portage's sandbox:
//
//	SANDBOXED (userspace policy):
//	  - Environment is sanitized (dangerous variables unset)
//	  - PATH restricted to system directories only
//	  - Write access limited to: ebuild directory, DISTDIR
//
//	NOT SANDBOXED (limitations):
//	  - No syscall-level file access control (unlike Portage's ld.so preload)
//	  - Network access is NOT blocked
//	  - No PID or mount namespace isolation
//	  - No user/group switching
//
// To achieve true sandboxing, run larry inside a container or use --emerge.
func runCustomPrepare(ei *ebuild.EbuildInfo, scriptPath string, cfg *PrepareConfig) error {
	if cfg.DryRun {
		return nil
	}

	// Warn about sandbox limitations (quiet-suppressed)
	warnToLogger(cfg, customPrepareSandboxWarning)

	// Backup the ebuild before running the script.
	if err := Backup(ei.Path); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer func() { _ = os.Remove(ei.Path + ".bak") }() // best-effort cleanup

	// Sandbox temp dir. Created here (not inside sandboxEnv) so it stays
	// alive for the script's whole execution AND the manifest step below —
	// sandboxEnv returns before the script runs, so a temp dir created (and
	// deferred-removed) there would already be gone by the time the script
	// uses TMPDIR. The deferred cleanup fires only when runCustomPrepare
	// returns, after both steps complete.
	tmpDir, err := os.MkdirTemp("/tmp", "larry-prepare-")
	if err != nil {
		return fmt.Errorf("create sandbox temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }() // best-effort cleanup

	// Build sandboxed environment
	env := sandboxEnv(ei, cfg, tmpDir)

	// The child chdirs into the package dir before exec, so a relative
	// script path would resolve against the package dir instead of larry's
	// working directory. Absolutize against the current dir first.
	if !filepath.IsAbs(scriptPath) {
		if abs, err := filepath.Abs(scriptPath); err == nil {
			scriptPath = abs
		}
	}

	cmd := exec.Command(scriptPath)
	cmd.Env = env
	cmd.Dir = filepath.Dir(ei.Path)

	pkgName := ei.Category + "/" + ei.Pkg
	cfg.report(ProgressEvent{Kind: ProgressStep, Package: pkgName, Step: "custom script", Message: scriptPath})

	// Pipe stdout/stderr through progress events when a TUI consumes them;
	// otherwise inherit so the user sees the script's output live.
	var pipeWG sync.WaitGroup
	var closePipe func()
	if cfg.UseTUI {
		pr, pw, err := os.Pipe()
		if err != nil {
			return fmt.Errorf("custom prepare pipe: %w", err)
		}
		cmd.Stdout = pw
		cmd.Stderr = pw
		pipeWG.Add(1)
		go func() {
			defer pipeWG.Done()
			scanner := bufio.NewScanner(pr)
			scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
			for scanner.Scan() {
				cfg.report(ProgressEvent{
					Kind:    ProgressLog,
					Package: pkgName,
					Message: scanner.Text(),
				})
			}
			if err := scanner.Err(); err != nil {
				cfg.report(ProgressEvent{
					Kind:    ProgressLog,
					Package: pkgName,
					Message: "output scanner: " + err.Error(),
				})
			}
			_, _ = io.Copy(io.Discard, pr)
		}()
		closePipe = func() {
			_ = pw.Close()
			done := make(chan struct{})
			go func() {
				pipeWG.Wait()
				close(done)
			}()
			// A backgrounded grandchild inherits the write end and would keep
			// the reader at EOF forever. Give it a moment, then force close.
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = pr.Close()
				<-done
			}
		}
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	runErr := cmd.Run()
	if closePipe != nil {
		// Finish the log goroutine before reporting more progress, so the
		// callback is never invoked concurrently.
		closePipe()
	}
	if runErr != nil {
		// Rollback ebuild on script failure.
		_ = Restore(ei.Path) // best-effort recovery after failure
		return fmt.Errorf("custom prepare script %q failed: %w", scriptPath, runErr)
	}

	// Run manifest for this package (catPkg, not a file path).
	// The single-ebuild target makes pkgdev manifest merge into the
	// existing Manifest; runManifest falls back to a full package
	// regeneration when the Manifest holds stale entries.
	// Prefetch dry-runs the PATCHES (post-script ebuild content is what
	// matters for the primary source; see PatchCheck).
	req := manifestRequest{
		Overlay:    cfg.Overlay,
		CatPkg:     ei.Category + "/" + ei.PN(),
		Distdir:    cfg.Distdir,
		EbuildPath: ei.Path,
		Prefetch:   patchCheckPrefetch(ei, cfg),
	}
	cfg.report(ProgressEvent{Kind: ProgressStep, Package: pkgName, Step: "manifest"})
	if err := runManifest(req); err != nil {
		// Rollback ebuild on manifest failure.
		_ = Restore(ei.Path) // best-effort recovery after failure
		return fmt.Errorf("manifest: %w", err)
	}

	return nil
}

// sandboxInheritedEnv is the whitelist of environment names a custom
// prepare script may inherit from larry's own environment (plan 45). The
// blacklist it replaces passed everything through except a short deny list —
// new dangerous vars (and secrets like GITHUB_TOKEN or the SSH agent socket)
// were exploitable by default. gh authenticates through the config under
// HOME (~/.config/gh), so no token env var is inherited; git credential
// helpers configured under HOME keep working. Scripts that need another
// name get it added here explicitly, on the record.
var sandboxInheritedEnv = map[string]bool{
	"HOME":        true,
	"USER":        true,
	"http_proxy":  true,
	"https_proxy": true,
	"NO_PROXY":    true,
}

// sandboxEnv builds a sandboxed environment for custom prepare scripts,
// modeled after Portage's ebuild.sh environment handling. Only the
// sandboxInheritedEnv whitelist is inherited from larry's environment;
// PATH is rewritten to system directories; everything else is larry-set.
// tmpDir is the larry-owned temp dir exposed as TMPDIR/TMP/TEMP; the caller
// owns its lifetime (it must outlive the script's execution).
func sandboxEnv(ei *ebuild.EbuildInfo, cfg *PrepareConfig, tmpDir string) []string {
	// PATH is always the system dirs — never inherited.
	systemDirs := []string{
		"/usr/local/sbin", "/usr/local/bin",
		"/usr/sbin", "/usr/bin",
		"/sbin", "/bin",
	}
	systemPath := strings.Join(systemDirs, ":")

	env := make([]string, 0, 64)
	env = append(env, "PATH="+systemPath)
	for _, e := range os.Environ() {
		key := strings.SplitN(e, "=", 2)[0]
		if sandboxInheritedEnv[key] {
			env = append(env, e)
		}
	}

	// Add larry-specific env vars
	env = append(env,
		"EBUILD="+ei.Path,
		"PN="+ei.PN(),
		"PV="+ei.PV(),
		"P="+ei.P(),
		"CATEGORY="+ei.Category,
		"DISTDIR="+cfg.Distdir,
		"LARRY_PREPARE=1",
		// Sandbox policy (informational — userspace only, no syscall enforcement)
		"LARRY_SANDBOX_WRITE="+filepath.Dir(ei.Path)+":"+cfg.Distdir,
		"LARRY_SANDBOX_READ=/",
	)

	// Temp dir — restrict to a larry-owned temp dir (caller-managed lifetime)
	env = append(env,
		"TMPDIR="+tmpDir,
		"TMP="+tmpDir,
		"TEMP="+tmpDir,
	)

	return env
}
