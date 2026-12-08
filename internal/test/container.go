package test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"bennypowers.dev/larry/internal/atom"
	"bennypowers.dev/larry/internal/output"
)

// ContainerConfig holds configuration for the container test runner.
type ContainerConfig struct {
	Overlay   string       // --overlay flag
	Distdir   string       // --distdir flag
	CacheDir  string       // --cache-dir flag
	ImageName string       // --image flag (empty = default "larry-test")
	UseFlags  string       // --use flag (comma or space separated; passed to the container as USE)
	Progress  ProgressFunc // optional progress sink
	Stdout    io.Writer    // user-facing output (nil = os.Stdout)
	Runner    CmdRunner    // injectable subprocess runner (nil = the runner argument, else the real one)
}

// stdout returns the configured user-facing writer, defaulting to os.Stdout.
func (cfg *ContainerConfig) stdout() io.Writer {
	if cfg == nil || cfg.Stdout == nil {
		return os.Stdout
	}
	return cfg.Stdout
}

// ResolveImageName returns the container image name, applying the default.
func ResolveImageName(imageName string) string {
	if imageName == "" {
		return "larry-test"
	}
	return imageName
}

// getImageName returns the container image name.
func getImageName(cfg *ContainerConfig) string {
	if cfg == nil {
		return ResolveImageName("")
	}
	return ResolveImageName(cfg.ImageName)
}

// ---------------------------------------------------------------------------
// D7 — getContainerMounts returns podman argv elements, two per mount.
// Switches from --mount=type=bind to -v src:dst[:ro] form.
// ---------------------------------------------------------------------------

func getContainerMounts(cfg *ContainerConfig) []string {
	// Create cache directories first (script L834).
	cacheDir := getCacheDir(cfg)
	if err := os.MkdirAll(filepath.Join(cacheDir, "distfiles"), 0755); err != nil {
		// Best-effort; errors will surface later.
		_ = err
	}
	if err := os.MkdirAll(filepath.Join(cacheDir, "binpkgs"), 0755); err != nil {
		_ = err
	}

	// Resolve repo name from overlay.
	repo := resolveRepoName(cfg.Overlay)

	var mounts []string
	if cfg.Overlay != "" {
		mounts = append(mounts, "-v", cfg.Overlay+":/var/db/repos/"+repo+":ro")
	}
	mounts = append(mounts, "-v", filepath.Join(cacheDir, "distfiles")+":/var/cache/distfiles")
	mounts = append(mounts, "-v", filepath.Join(cacheDir, "binpkgs")+":/var/cache/binpkgs")
	return mounts
}

// ---------------------------------------------------------------------------
// D10 — getGPUFlags returns GPU passthrough flags.
// Changed from --device=/dev/kfd --device=/dev/dri/card0 etc.
// to --device /dev/kfd --device /dev/dri --group-add video
// ---------------------------------------------------------------------------

func getGPUFlags() []string {
	return []string{"--device", "/dev/kfd", "--device", "/dev/dri", "--group-add", "video"}
}

// getUseEnvArgs returns the podman -e args that set USE inside the container,
// or nil when no flags were requested. Commas are normalized to spaces.
func getUseEnvArgs(cfg *ContainerConfig) []string {
	if cfg == nil {
		return nil
	}
	normalized := strings.Join(strings.Fields(strings.ReplaceAll(cfg.UseFlags, ",", " ")), " ")
	if normalized == "" {
		return nil
	}
	return []string{"-e", "USE=" + normalized}
}

// ---------------------------------------------------------------------------
// Container run
// ---------------------------------------------------------------------------

// runContainerEmerge runs emerge inside the container.
func runContainerEmerge(ebuildPath string, cfg *ContainerConfig, runner CmdRunner, pretend bool) error {
	imageName := getImageName(cfg)

	// Resolve ebuild path and build atom target.
	pe, err := atom.ParseEbuildPath(ebuildPath)
	if err != nil {
		return fmt.Errorf("parsing ebuild path: %w", err)
	}
	atomTarget := "=" + pe.Category + "/" + pe.PF

	// Build command
	var args []string
	args = append(args, "run", "--rm")

	// Add mounts (D7).
	args = append(args, getContainerMounts(cfg)...)

	// Add GPU passthrough (D10).
	args = append(args, getGPUFlags()...)

	// Add USE flags for the build (--use).
	args = append(args, getUseEnvArgs(cfg)...)

	// Image and command.
	// No -e DISTDIR=/distfiles or -e PKGDIR=/binpkgs — image's make.conf sets both.
	args = append(args, imageName)

	// Emerage args: -1 --verbose --autounmask=y --autounmask-write=y [--pretend] <atom>
	args = append(args, "emerge", "-1", "--verbose", "--autounmask=y", "--autounmask-write=y")
	if pretend {
		args = append(args, "--pretend")
	}
	args = append(args, atomTarget)

	cmdStr := "podman " + strings.Join(args, " ")

	if pretend {
		_, _ = fmt.Fprintf(cfg.stdout(), "Would run: %s\n", cmdStr)
		return nil
	}

	// Use runner if provided
	if runner != nil {
		return runner.Run("podman", args...)
	}

	// Inherit output so the user sees emerge's progress.
	cmd := exec.Command("podman", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("podman run failed: %s\n%w", cmdStr, err)
	}

	return nil
}

// checkPodmanAvailable checks if podman is installed and accessible.
// D11: now uses the runner instead of exec.Command directly.
func checkPodmanAvailable(runner CmdRunner) error {
	if err := runner.Run("podman", "--version"); err != nil {
		return fmt.Errorf("podman not found: install podman or use 'larry test' local mode instead")
	}
	return nil
}

// findContainerfile searches for the test Containerfile.
// An explicit $LARRY_CONTAINERFILE path wins (and is the only path
// considered). Otherwise each search location — next to the running
// executable, the current directory, the overlay, /usr/share/larry/ — is
// tried for 'Containerfile.larry-test' first (the larry-specific name),
// then for a bare 'Containerfile' (the reference overlay's name).
func findContainerfile(overlay string) string {
	if p := os.Getenv("LARRY_CONTAINERFILE"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		return ""
	}

	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	dirs = append(dirs, ".", overlay, "/usr/share/larry")

	for _, name := range []string{"Containerfile.larry-test", "Containerfile"} {
		for _, dir := range dirs {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

// getCacheDir returns the cache directory.
func getCacheDir(cfg *ContainerConfig) string {
	if cfg != nil && cfg.CacheDir != "" {
		return cfg.CacheDir
	}
	// Default: $XDG_CACHE_HOME/larry
	home := os.Getenv("XDG_CACHE_HOME")
	if home == "" {
		home = os.Getenv("HOME") + "/.cache"
	}
	return filepath.Join(home, "larry")
}

// resolveRepoName resolves the repository name from the overlay directory.
// Order: <overlay>/profiles/repo_name (first line, trimmed).
func resolveRepoName(overlay string) string {
	if overlay == "" {
		return ""
	}
	repoFile := filepath.Join(overlay, "profiles", "repo_name")
	if data, err := os.ReadFile(repoFile); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}

// buildImage builds the container image from Containerfile.
// D6: build context is overlay, not ".".
// The host's ::gentoo sync source (local git mirror, rsync mirror) is
// detected and forwarded as GENTOO_SYNC_TYPE / GENTOO_SYNC_URI build args;
// the returned SyncSource tells the caller which source was used (zero
// value = the Containerfile's built-in default).
func buildImage(containerfile, overlay, imageName string, runner CmdRunner) (SyncSource, error) {
	if containerfile == "" {
		return SyncSource{}, errors.New(containerfileSearchHint())
	}
	// Check if Containerfile exists
	if _, err := os.Stat(containerfile); err != nil {
		return SyncSource{}, fmt.Errorf("containerfile not found: %s (%s)", containerfile, containerfileSearchHint())
	}

	// Resolve repo name
	repo := resolveRepoName(overlay)

	// Forward the host's ::gentoo sync source so the image syncs through
	// the host's own mirror (plan 38).
	src, err := DetectGentooSyncSource(GentooRepoPath, runner)
	if err != nil {
		return SyncSource{}, fmt.Errorf("detecting host ::gentoo sync source: %w", err)
	}

	// stage3 has no git and emerge cannot run before the first sync
	// (invalid profile), so a git sync borrows the host's git binary:
	// it is staged in a temp build context as 'host-git' and the
	// Containerfile COPYs it in. The rsync/default path keeps the overlay
	// as build context (D6).
	contextDir := overlay
	var donorDir string
	if src.SyncType == "git" {
		donorDir, err = stageGitDonor()
		if err != nil {
			return SyncSource{}, fmt.Errorf("staging host git binary for the git sync: %w", err)
		}
		defer func() { _ = os.RemoveAll(donorDir) }()
		contextDir = donorDir
	}

	// Build image: context = overlay (or the git donor dir), not ".".
	args := []string{"build", "-t", imageName, "-f", containerfile, contextDir}
	if repo != "" {
		args = append(args, "--build-arg", "REPO="+repo)
	}
	if src.SyncType != "" && src.SyncURI != "" {
		args = append(args,
			"--build-arg", "GENTOO_SYNC_TYPE="+src.SyncType,
			"--build-arg", "GENTOO_SYNC_URI="+src.SyncURI,
		)
	}

	if err := runner.Run("podman", args...); err != nil {
		return SyncSource{}, fmt.Errorf("podman build failed: %w", err)
	}
	return src, nil
}

// stageGitDonor copies the host's git binary into a fresh temp directory as
// 'host-git' — the build context for git-sync image builds. Only a real
// binary is usable inside the container, so PATH entries that are shell
// script wrappers are skipped. The caller removes the returned directory.
func stageGitDonor() (string, error) {
	gitBin, err := findGitBinary()
	if err != nil {
		return "", fmt.Errorf("git sync selected but %w", err)
	}
	data, err := os.ReadFile(gitBin)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", gitBin, err)
	}
	dir, err := os.MkdirTemp("", "larry-git-donor-")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "host-git"), data, 0755); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// findGitBinary returns the first PATH entry named 'git' that is a regular
// file and not an interpreted script (a shebang file). Symlinks are
// followed, so /usr/bin/git -> ../libexec/git-core/git resolves to the
// binary.
func findGitBinary() (string, error) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			dir = "."
		}
		candidate := filepath.Join(dir, "git")
		info, err := os.Stat(candidate) // follows symlinks
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if isScriptFile(candidate) {
			continue
		}
		return candidate, nil
	}
	return "", errors.New("no git binary found on PATH (only script wrappers)")
}

// isScriptFile reports whether the file at path starts with a shebang.
func isScriptFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	var buf [2]byte
	if _, err := io.ReadFull(f, buf[:]); err != nil {
		return false
	}
	return string(buf[:]) == "#!"
}

// containerfileSearchHint names the real search paths (replaces the stale
// "larry container init" wording).
func containerfileSearchHint() string {
	return "searched $LARRY_CONTAINERFILE, next to the larry executable, the current directory, the overlay, and /usr/share/larry/"
}

// ---------------------------------------------------------------------------
// Plan 38 — image freshness gate and shared rebuild path
// ---------------------------------------------------------------------------

// defaultContainerRunner is the production runner. Test injection goes
// through ContainerConfig.Runner or the runner parameter — never a package
// global, so tests stay parallel-safe.
func defaultContainerRunner() CmdRunner {
	return &realRunner{}
}

// EnsureImage makes sure the test container image is available: it rebuilds
// when the image is absent, older than ImageMaxAge, or force is set, and
// reuses a fresh image untouched. Rebuild failure is returned as-is — larry
// does not silently fall back to a stale image.
func EnsureImage(imageName, overlay string, force bool, runner CmdRunner, progress ProgressFunc) error {
	if runner == nil {
		runner = defaultContainerRunner()
	}
	fresh, age, err := imageFresh(imageName, runner, nowFunc())
	if err != nil {
		return err
	}
	if !force && fresh {
		return nil
	}

	reason := "image: building (absent)"
	switch {
	case fresh:
		reason = fmt.Sprintf("image: rebuilding (forced, %s old)", humanAge(age))
	case age > 0:
		reason = fmt.Sprintf("image: updating (stale, %s old)", humanAge(age))
	}

	reportProgress(progress, ProgressEvent{Kind: ProgressStep, Step: reason, State: StepRunning})
	containerfile := findContainerfile(overlay)
	src, err := buildImage(containerfile, overlay, imageName, runner)
	if err != nil {
		reportProgress(progress, ProgressEvent{Kind: ProgressError, Err: err})
		return err
	}
	if src.SyncType != "" && src.SyncURI != "" {
		how := "host " + src.SyncType + " mirror"
		reportProgress(progress, ProgressEvent{Kind: ProgressStep, Step: "image sync", Message: src.SyncURI + " (" + how + ")", State: StepDone})
	}
	reportProgress(progress, ProgressEvent{Kind: ProgressStep, Step: reason, State: StepDone})
	return nil
}

// SyncImage implements `larry test sync`: when the image is fresh (and
// force is false) it prints a no-op status and exits 0; otherwise it
// rebuilds. Pretend mode prints the would-be action without any podman
// calls (D4).
func SyncImage(imageName, overlay string, force, pretend bool, runner CmdRunner, progress ProgressFunc, out io.Writer) error {
	if runner == nil {
		runner = defaultContainerRunner()
	}
	if out == nil {
		out = os.Stdout
	}
	containerfile := findContainerfile(overlay)
	if pretend {
		if containerfile == "" {
			_, _ = fmt.Fprintf(out, "Would ensure image %s (no Containerfile.larry-test found: %s)\n", imageName, containerfileSearchHint())
		} else {
			_, _ = fmt.Fprintf(out, "Would ensure image %s from %s (rebuild if absent or older than 24h)\n", imageName, containerfile)
		}
		return nil
	}
	if !force {
		fresh, age, err := imageFresh(imageName, runner, nowFunc())
		if err != nil {
			return err
		}
		if fresh {
			_, _ = fmt.Fprintf(out, "image %s is %s old — up to date (use --force to update now)\n", imageName, humanAge(age))
			return nil
		}
	}
	return EnsureImage(imageName, overlay, true, runner, progress)
}

// ---------------------------------------------------------------------------
// TestContainer — main entry point
// ---------------------------------------------------------------------------

// TestContainer runs ebuild tests inside a container.
// D4: pretend returns before any podman operations.
// D8: nil guard is the first statement.
func TestContainer(ebuildPath string, cfg *ContainerConfig, runner CmdRunner, pretend bool) error {
	// D8: nil guard must be first statement.
	if cfg == nil {
		cfg = &ContainerConfig{}
	}

	// Runner resolution: cfg.Runner (per-run injection) wins over the
	// parameter, which wins over the real runner.
	if cfg.Runner != nil {
		runner = cfg.Runner
	}
	if runner == nil {
		runner = defaultContainerRunner()
	}

	// Check ebuild exists
	if _, err := os.Stat(ebuildPath); err != nil {
		return fmt.Errorf("ebuild not found: %s", ebuildPath)
	}

	// Resolve cache dir and image name.
	// (The Containerfile itself is resolved by EnsureImage, plan 38.)
	cacheDir := getCacheDir(cfg)
	imageName := getImageName(cfg)

	// D4: If pretending, print the command and return immediately.
	// No podman check, no image build, no container run.
	if pretend {
		// Resolve atom target for the printed command.
		pe, err := atom.ParseEbuildPath(ebuildPath)
		if err != nil {
			return fmt.Errorf("parsing ebuild path: %w", err)
		}
		atomTarget := "=" + pe.Category + "/" + pe.PF
		out := cfg.stdout()
		_, _ = fmt.Fprintf(out, "Would run: podman run --rm --device /dev/kfd --device /dev/dri --group-add video \\\n")
		_, _ = fmt.Fprintf(out, "  -v %s:/var/db/repos/%s:ro \\\n", cfg.Overlay, resolveRepoName(cfg.Overlay))
		_, _ = fmt.Fprintf(out, "  -v %s/distfiles:/var/cache/distfiles \\\n", cacheDir)
		_, _ = fmt.Fprintf(out, "  -v %s/binpkgs:/var/cache/binpkgs \\\n", cacheDir)
		if useEnv := getUseEnvArgs(cfg); useEnv != nil {
			_, _ = fmt.Fprintf(out, "  %s %s \\\n", useEnv[0], useEnv[1])
		}
		_, _ = fmt.Fprintf(out, "  %s emerge -1 --verbose --autounmask=y --autounmask-write=y --pretend %s\n", imageName, atomTarget)
		return nil
	}

	// D4: Check podman availability (now actually uses runner — D11).
	reportProgress(cfg.Progress, ProgressEvent{
		Kind:  ProgressStart,
		Steps: []string{"podman", "image", "emerge"},
	})
	reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressStep, Step: "podman", State: StepRunning})
	if err := checkPodmanAvailable(runner); err != nil {
		reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressError, Err: err})
		return err
	}
	reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressStep, Step: "podman", State: StepDone})

	// D5 (plan 38): freshness gate — build the image only when it is absent
	// or older than ImageMaxAge.
	reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressStep, Step: "image", State: StepRunning})
	if err := EnsureImage(imageName, cfg.Overlay, false, runner, cfg.Progress); err != nil {
		reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressError, Err: err})
		return err
	}
	reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressStep, Step: "image", State: StepDone})

	// Run emerge in container.
	reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressStep, Step: "emerge", State: StepRunning})
	if err := runContainerEmerge(ebuildPath, cfg, runner, false); err != nil {
		reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressError, Err: err})
		return err
	}
	reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressStep, Step: "emerge", State: StepDone})
	reportProgress(cfg.Progress, ProgressEvent{Kind: ProgressDone})
	return nil
}

// realRunner is the real CmdRunner implementation.
type realRunner struct{}

func (r *realRunner) Run(name string, args ...string) error {
	output.Tracef("exec: %s %s", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (r *realRunner) RunWithEnv(env []string, name string, args ...string) error {
	output.Tracef("exec: %s %s", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// RunCapture implements OutputRunner.
func (r *realRunner) RunCapture(name string, args ...string) (string, error) {
	output.Tracef("exec: %s %s", name, strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	out, err := cmd.Output()
	return string(out), err
}

// getEbuildDir returns the directory containing the ebuild.
func getEbuildDir(ebuildPath string) string {
	if strings.HasSuffix(ebuildPath, ".ebuild") {
		return filepath.Dir(ebuildPath)
	}
	return ebuildPath
}
