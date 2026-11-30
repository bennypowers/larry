package prepare

import (
	"bufio"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bennypowers.dev/larry/internal/output"
)

// manifestSilent suppresses live manifest subprocess output for --quiet and
// interactive TUI runs. Prepare runs are single-flight per process, so the
// package-level switch cannot race with another pipeline.
var manifestSilent bool

// withManifestOutput applies cfg's output policy for the duration of a prepare
// run and returns the restore function (defer it).
func withManifestOutput(cfg *PrepareConfig) func() {
	prev := manifestSilent
	manifestSilent = cfg.Quiet || cfg.UseTUI
	return func() { manifestSilent = prev }
}

// manifestWriters returns the streams for the manifest subprocess. Quiet and
// TUI runs discard them; output is still captured for trace logging.
func manifestWriters() (io.Writer, io.Writer) {
	if manifestSilent {
		return io.Discard, io.Discard
	}
	return os.Stdout, os.Stderr
}

// ManifestRunner executes the resolved manifest subprocess. Tests replace it.
var ManifestRunner = func(bin string, args []string, dir string, env []string) error {
	output.Tracef("exec: %s %s (dir=%s)", bin, strings.Join(args, " "), dir)
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr strings.Builder
	// Stream live so long manifest runs (distfile downloads, digesting) show
	// progress instead of going silent until the process exits.
	outW, errW := manifestWriters()
	cmd.Stdout = io.MultiWriter(outW, &stdout)
	cmd.Stderr = io.MultiWriter(errW, &stderr)

	// Under a pipe (larry manage) there is no terminal progress bar, so portage
	// can be silent for minutes. Announce the command and heartbeat.
	interactive := false
	if !manifestSilent {
		if fi, statErr := os.Stdout.Stat(); statErr == nil {
			interactive = fi.Mode()&os.ModeCharDevice != 0
		}
	}
	done := make(chan struct{})
	if !interactive && !manifestSilent {
		_, _ = fmt.Fprintf(os.Stdout, ">>> %s %s\n", bin, strings.Join(args, " "))
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			start := time.Now()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					_, _ = fmt.Fprintf(os.Stdout, ">>> still running (%s)\n",
						time.Since(start).Round(time.Second))
				}
			}
		}()
	}

	err := cmd.Run()
	close(done)
	if err != nil {
		return err
	}
	output.Debug("stdout:\n" + stdout.String())
	output.Debug("stderr:\n" + stderr.String())
	return nil
}

// manifestStyle selects the manifest generation tool and argument format.
type manifestStyle int

const (
	stylePkgdev       manifestStyle = iota // pkgdev manifest -d <distdir> <cat/pkg>, cwd = overlay
	styleEbuildDigest                      // <ebuild path> digest, cwd = overlay
)

// manifestRequest is the input to runManifest.
type manifestRequest struct {
	Overlay    string                             // overlay root; becomes cmd.Dir
	CatPkg     string                             // "dev-util/fish-lsp" — NEVER a file path
	Distdir    string                             // must be non-empty
	Distfiles  []string                           // distfile basenames the caller expects; may be nil
	EbuildPath string                             // ebuild file path; used to target a single ebuild instead of the whole cat/pkg
	Prefetch   func(pkgDir, distdir string) error // runs before Manifest removal; may be nil
}

// findManifestRunner finds the manifest runner binary and returns its style.
func findManifestRunner() (bin string, style manifestStyle, err error) {
	if path, err := exec.LookPath("pkgdev"); err == nil {
		output.Debug("using pkgdev: " + path)
		return path, stylePkgdev, nil
	}
	if path, err := exec.LookPath("ebuild"); err == nil {
		output.Debug("using ebuild: " + path)
		return path, styleEbuildDigest, nil
	}
	return "", 0, fmt.Errorf("manifest runner not found: try installing portage (pkgdev or ebuild)")
}

// manifestArgs builds the command arguments for manifest.
// When ebuildPath is non-empty, it is passed to pkgdev manifest to target
// only that specific ebuild (avoids fetching distfiles for sibling ebuilds).
func manifestArgs(style manifestStyle, distdir, catPkg, ebuildPath string) []string {
	target := catPkg
	if ebuildPath != "" {
		target = ebuildPath
	}
	switch style {
	case stylePkgdev:
		return []string{"manifest", "-d", distdir, target}
	case styleEbuildDigest:
		return []string{target, "digest"}
	default:
		return nil
	}
}

// manifestEntriesStale reports whether any DIST entry in the Manifest no
// longer matches the corresponding file in distdir. Entries whose file is
// missing from distdir are ignored: pkgdev manifest fetches those itself.
func manifestEntriesStale(manifestPath, distdir string) bool {
	f, err := os.Open(manifestPath)
	if err != nil {
		return false // no Manifest yet — nothing can be stale
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 || fields[0] != "DIST" {
			continue
		}
		name, size := fields[1], fields[2]
		path := filepath.Join(distdir, name)

		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if strconv.Itoa(int(info.Size())) != size {
			return true
		}

		want := manifestFieldAfter(fields, "SHA512")
		if want == "" {
			continue
		}
		got, err := fileSHA512Hex(path)
		if err != nil {
			continue
		}
		if got != want {
			return true
		}
	}
	return false
}

// manifestFieldAfter returns the value following the given key in the
// whitespace-separated fields of a DIST line, lowercased.
func manifestFieldAfter(fields []string, key string) string {
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == key {
			return strings.ToLower(fields[i+1])
		}
	}
	return ""
}

// fileSHA512Hex returns the hex-encoded SHA512 digest of the file at path.
func fileSHA512Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// manifestLacksFilesEntry reports whether an EXISTING Manifest has no FILES
// line for the target ebuild. pkgdev's freshness check treats such an
// ebuild as "up to date" and silently does nothing (observed with pkgdev
// 0.2.19: a Manifest with zero FILES lines passes its own check), so larry
// must detect the condition and force a full package regeneration. A missing
// Manifest is NOT a trigger: pkgdev creates a fresh one correctly.
func manifestLacksFilesEntry(manifestPath, ebuildPath string) bool {
	name := filepath.Base(ebuildPath)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return false // no Manifest — pkgdev will create one for the target
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "FILES" && fields[1] == name {
			return false
		}
	}
	return true
}

// runManifest executes pkgdev manifest (or ebuild digest) for a category/package target.
func runManifest(req manifestRequest) error {
	if req.Distdir == "" {
		return fmt.Errorf("manifest: distdir is empty")
	}

	// mkdir -p $DISTDIR
	if err := os.MkdirAll(req.Distdir, 0o755); err != nil {
		return fmt.Errorf("mkdir distdir: %w", err)
	}

	pkgDir := filepath.Join(req.Overlay, req.CatPkg)

	// Prefetch runs BEFORE Manifest removal
	// Save Manifest before prefetch so we can restore it on any failure.
	manifestPath := filepath.Join(pkgDir, "Manifest")
	var manifestData []byte
	if data, err := os.ReadFile(manifestPath); err == nil {
		manifestData = data
	}

	if req.Prefetch != nil {
		if err := req.Prefetch(pkgDir, req.Distdir); err != nil {
			// Restore Manifest on prefetch failure so it's not left deleted.
			if manifestData != nil {
				_ = os.WriteFile(manifestPath, manifestData, 0644)
			}
			return err
		}
	}

	// When targeting a single ebuild path, preserve the existing Manifest so
	// pkgdev manifest can merge in the new ebuild's entries without clobbering
	// entries from sibling ebuilds. But merge mode never re-hashes, so a stale
	// entry (distfile regenerated with a different hash) survives and breaks
	// fetches later; -f is no help either, as it verifies against the stale
	// entries first. Fall back to a full package regeneration, which drops the
	// Manifest first — pkgdev then rebuilds it from all ebuilds in the package.
	if req.EbuildPath != "" && manifestEntriesStale(manifestPath, req.Distdir) {
		output.Debug("manifest: stale entries for target ebuild, forcing full package regeneration")
		req.EbuildPath = ""
	}

	// A target ebuild with no FILES entry is a no-op for pkgdev (see
	// manifestLacksFilesEntry) — same remedy: full package regeneration.
	if req.EbuildPath != "" && manifestLacksFilesEntry(manifestPath, req.EbuildPath) {
		output.Debug("manifest: no FILES entry for target ebuild, forcing full package regeneration")
		req.EbuildPath = ""
	}

	if req.EbuildPath == "" {
		_ = os.Remove(manifestPath)
	}

	// Resolve runner
	bin, style, err := findManifestRunner()
	if err != nil {
		return err
	}
	args := manifestArgs(style, req.Distdir, req.CatPkg, req.EbuildPath)

	env := os.Environ()
	env = append(env, "DISTDIR="+req.Distdir)
	// No GENTOO_MIRRORS — do not set it at all.

	if err := ManifestRunner(bin, args, req.Overlay, env); err != nil {
		// Manifest generation failed — restore the old Manifest if we had one.
		if manifestData != nil {
			_ = os.WriteFile(manifestPath, manifestData, 0644)
		}
		return err
	}

	// Verify manifest validity
	return verifyManifestValid(pkgDir, req.Distfiles)
}

// verifyManifestValid checks <pkgDir>/Manifest.
// expectedDistfiles may be empty, which means "no DIST lines required".
// When distfiles are expected, every one of them must have a valid DIST
// entry — a present-but-incomplete Manifest is an error.
func verifyManifestValid(pkgDir string, expectedDistfiles []string) error {
	manifestPath := filepath.Join(pkgDir, "Manifest")

	// Check Manifest file exists — only an error if distfiles were expected.
	if _, err := os.Stat(manifestPath); os.IsNotExist(err) {
		if len(expectedDistfiles) > 0 {
			return fmt.Errorf("manifest file not found: %s", manifestPath)
		}
		return nil
	}

	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}

	// Valid DIST line: DIST <name> <size> <algo> <hash1> <algo2> <hash2>
	// Size must be [1-9]\d*, hashes must be non-empty \S+
	distRe := regexp.MustCompile(`^DIST\s+\S+\s+[1-9]\d*\s+\S+\s+\S+`)

	entries := 0
	present := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := scanner.Text()
		if distRe.MatchString(line) {
			entries++
			if fields := strings.Fields(line); len(fields) >= 2 {
				present[fields[1]] = true
			}
		}
	}

	// Zero matching DIST lines is an error only if distfiles were expected.
	if entries == 0 && len(expectedDistfiles) > 0 {
		return fmt.Errorf("manifest has no valid DIST entries (expected %d distfile(s))", len(expectedDistfiles))
	}

	// Every expected distfile must have an entry.
	var missing []string
	for _, want := range expectedDistfiles {
		if !present[want] {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("manifest has no DIST entry for: %s", strings.Join(missing, ", "))
	}

	return nil
}
