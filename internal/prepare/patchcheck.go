package prepare

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bennypowers.dev/larry/internal/atom"
	"bennypowers.dev/larry/internal/ebuild"
	"bennypowers.dev/larry/internal/httpclient"
	"bennypowers.dev/larry/internal/larryconfig"
)

// patchCmdRunner executes one external command (tar/patch/git) with an
// optional stdin and returns its combined output. Tests replace it to assert
// argv.
var patchCmdRunner = func(name string, args []string, stdin io.Reader) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = stdin
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// patchFetchTimeout bounds a single primary-source download.
const patchFetchTimeout = 10 * time.Minute

// resolvePrimarySource picks the SRC_URI entry that provides the primary
// source tree (the one S points at). Preference: an unconditional entry whose
// distfile name is ${P} (covers "url -> ${P}.tar.gz" renames); fallback: the
// first unconditional tarball/zip, then any tarball/zip. ok=false when
// nothing plausible exists.
func resolvePrimarySource(raw, p string, vars ebuild.VariableMap) (url, name string, ok bool) {
	srcURI := ebuild.ExtractVar(raw, "SRC_URI")
	entries, err := ebuild.ParseSrcUri(srcURI, vars)
	if err != nil || len(entries) == 0 {
		return "", "", false
	}

	isTarball := func(n string) bool {
		return strings.HasSuffix(n, ".tar.gz") || strings.HasSuffix(n, ".tar.xz") ||
			strings.HasSuffix(n, ".tar.bz2") || strings.HasSuffix(n, ".zip")
	}
	matchesP := func(n string) bool {
		return n == p || strings.HasPrefix(n, p+".") || strings.HasPrefix(n, p+"-")
	}

	// Pass 1: unconditional entry named after ${P}.
	for _, e := range entries {
		if e.UseFlag == "" && matchesP(e.Filename) {
			return e.URL, e.Filename, true
		}
	}
	// Pass 2: first unconditional tarball.
	for _, e := range entries {
		if e.UseFlag == "" && isTarball(e.Filename) {
			return e.URL, e.Filename, true
		}
	}
	// Pass 3: any tarball.
	for _, e := range entries {
		if isTarball(e.Filename) {
			return e.URL, e.Filename, true
		}
	}
	return "", "", false
}

// ensureDistfile makes sure <distdir>/<name> exists, downloading it from url
// when it does not (streamed to <name>.part, then renamed). client may be
// nil, meaning http.DefaultClient.
// A nil client means http.DefaultClient. The parameter is *http.Client, not
// an interface: a nil *http.Client wrapped in an interface fails `== nil`
// and panics at Do.
func ensureDistfile(distdir, url, name string, client *http.Client) error {
	if client == nil {
		client = http.DefaultClient
	}
	finalPath := filepath.Join(distdir, name)
	if _, err := os.Stat(finalPath); err == nil {
		return nil
	}

	if err := os.MkdirAll(distdir, 0o755); err != nil {
		return fmt.Errorf("mkdir distdir: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), patchFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", httpclient.UserAgent())
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("fetch %s: HTTP %d", name, resp.StatusCode)
	}

	partPath := finalPath + ".part"
	part, err := os.Create(partPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, resp.Body); err != nil {
		_ = part.Close()
		_ = os.Remove(partPath)
		return fmt.Errorf("write %s: %w", name, err)
	}
	if err := part.Close(); err != nil {
		_ = os.Remove(partPath)
		return err
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return err
	}
	return nil
}

// unpackPrimarySource extracts a source tarball into dest via the system tar.
func unpackPrimarySource(tarPath, dest string) error {
	out, err := patchCmdRunner("tar", []string{"-xf", tarPath, "-C", dest}, nil)
	if err != nil {
		return fmt.Errorf("unpack %s: %v: %s", filepath.Base(tarPath), err, trimOutput(out))
	}
	return nil
}

// dryRunPatch checks that one patch applies to srcDir without modifying it,
// mirroring epatch: git-format patches use `git apply --check -p1`,
// everything else `patch -p1 --dry-run`. The returned error names the patch
// and carries the tool output.
func dryRunPatch(patchPath, srcDir, rejectsDir string) error {
	base := filepath.Base(patchPath)
	gitFormat := false
	if data, err := os.ReadFile(patchPath); err == nil {
		head := data
		if len(head) > 4096 {
			head = head[:4096]
		}
		gitFormat = strings.Contains(string(head), "diff --git")
	}

	var out string
	var err error
	if gitFormat {
		out, err = patchCmdRunner("git", []string{"-C", srcDir, "apply", "--check", "-p1", patchPath}, nil)
	} else {
		// Pipe the patch on stdin, as epatch does. A single positional
		// argument is ambiguous to GNU patch: an existing file in the cwd is
		// treated as the destination, not the patch data (silent exit 0).
		f, openErr := os.Open(patchPath)
		if openErr != nil {
			return openErr
		}
		defer func() { _ = f.Close() }()
		out, err = patchCmdRunner("patch", []string{"-d", srcDir, "-p1", "--dry-run", "-s", "--batch",
			"-r", rejectsDir}, f)
	}
	if err != nil {
		return fmt.Errorf("patch %s does not apply: %v: %s", base, err, trimOutput(out))
	}
	return nil
}

// resolvePatchRoot descends into a single top-level directory: source
// tarballs (GitHub tag archives, dist.kde.org, …) usually wrap the tree in
// one root directory, and patches with a/ b/ headers expect to be applied
// from the tree root (as epatch applies them relative to S).
func resolvePatchRoot(extractDir string) (string, error) {
	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return "", err
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(extractDir, entries[0].Name()), nil
	}
	return extractDir, nil
}

// trimOutput keeps the first 15 non-empty lines of tool output for error
// messages.
func trimOutput(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		lines = append(lines, l)
		if len(lines) >= 15 {
			break
		}
	}
	return strings.Join(lines, "\n")
}

// patchCheckPrefetch adapts PatchCheck to the manifestRequest.Prefetch hook.
// Running before Manifest removal means a failure leaves the existing
// Manifest untouched (runManifest restores it).
func patchCheckPrefetch(ei *ebuild.EbuildInfo, cfg *PrepareConfig) func(pkgDir, distdir string) error {
	return func(pkgDir, distdir string) error {
		return PatchCheck(ei, cfg, pkgDir, distdir)
	}
}

// composePrefetch runs first, then second; second is skipped when first
// fails. Used to prepend the patch check to pipelines that already own the
// Prefetch hook (cargo, npm).
func composePrefetch(first, second func(string, string) error) func(string, string) error {
	return func(pkgDir, distdir string) error {
		if err := first(pkgDir, distdir); err != nil {
			return err
		}
		return second(pkgDir, distdir)
	}
}

// PatchCheck dry-runs every patch reference against the unpacked primary
// source. It is a prepare-pipeline step (wired as the Prefetch hook): a
// failure aborts prepare before the Manifest is touched.
//
// Patch references come from ebuild.DetectPatchRefs: PATCHES entries and
// epatch/eapply arguments are fatal on failure; the files/ fs fallback is a
// heuristic (the file may be unreferenced or stale), so its failures — and
// fetch/unpack failures — only warn.
//
// Warn-and-skip (never fail): no patch references, live 9999 ebuilds,
// `patch_check: false` in .larry/config.yaml, and an unresolvable primary
// source.
func PatchCheck(ei *ebuild.EbuildInfo, cfg *PrepareConfig, pkgDir, distdir string) error {
	entries, fromFS := ebuild.DetectPatchRefs(ei.Raw, filepath.Join(pkgDir, "files"))
	if len(entries) == 0 {
		return nil
	}

	if pkgConfig, err := larryconfig.LoadConfig(pkgDir); err == nil &&
		pkgConfig.PatchCheck != nil && !*pkgConfig.PatchCheck {
		return nil
	}

	pkgName := ei.Category + "/" + ei.Pkg
	if ei.PV() == "9999" {
		warnToLogger(cfg, fmt.Sprintf("%s: live ebuild — patch dry-run skipped", pkgName))
		return nil
	}

	pe, _ := atom.ParseEbuildPath(ei.Path)
	vars := ebuild.BuildVariableMap(ei.Raw, pe)
	if ei.P() != "" {
		vars["P"] = ei.P()
	}
	url, name, ok := resolvePrimarySource(ei.Raw, ei.P(), vars)
	if !ok {
		warnToLogger(cfg, fmt.Sprintf("%s: patch dry-run skipped — primary source not resolvable from SRC_URI", pkgName))
		return nil
	}

	scanNote := ""
	if fromFS {
		scanNote = " (files/ scan — heuristic)"
	}
	cfg.report(ProgressEvent{
		Kind: ProgressStep, Package: pkgName, Step: "patches",
		Message: fmt.Sprintf("%d patch(es)%s against %s", len(entries), scanNote, name),
	})

	tarPath := filepath.Join(distdir, name)
	if _, err := os.Stat(tarPath); os.IsNotExist(err) {
		if err := ensureDistfile(distdir, url, name, cfg.HTTPClient); err != nil {
			if fromFS {
				warnToLogger(cfg, fmt.Sprintf("%s: patch dry-run skipped — distfile unavailable: %v%s", pkgName, err, scanNote))
				return nil
			}
			return err
		}
	}

	workDir, err := os.MkdirTemp("", "larry-patchcheck-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	srcDir := filepath.Join(workDir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		return err
	}
	rejectsDir := filepath.Join(workDir, "rejects")
	if err := os.MkdirAll(rejectsDir, 0o755); err != nil {
		return err
	}
	if err := unpackPrimarySource(tarPath, srcDir); err != nil {
		if fromFS {
			warnToLogger(cfg, fmt.Sprintf("%s: patch dry-run skipped — %v%s", pkgName, err, scanNote))
			return nil
		}
		return err
	}
	srcDir, err = resolvePatchRoot(srcDir)
	if err != nil {
		return err
	}

	var failures []string
	applied := 0
	for _, entry := range entries {
		patchPath, err := resolvePatchPath(entry, vars, pkgDir, srcDir)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if err := dryRunPatch(patchPath, srcDir, rejectsDir); err != nil {
			failures = append(failures, err.Error())
			continue
		}
		applied++
	}

	if len(failures) > 0 {
		msg := strings.Join(failures, "; ")
		if fromFS {
			warnToLogger(cfg, fmt.Sprintf("%s: patch dry-run warning%s: %s", pkgName, scanNote, msg))
			return nil
		}
		cfg.report(ProgressEvent{
			Kind: ProgressError, Package: pkgName, Step: "patches",
			Message: msg, Err: fmt.Errorf("patch dry-run: %s", msg),
		})
		return fmt.Errorf("patch dry-run failed for %s: %s", pkgName, msg)
	}

	// ProgressStep, not ProgressDone: ProgressDone is the pipeline-wide
	// completion signal (the TUI and the machine channel end on it); the
	// patches step stays running until the next step (manifest) reports.
	cfg.report(ProgressEvent{
		Kind: ProgressStep, Package: pkgName, Step: "patches",
		Message: fmt.Sprintf("patches%s: %d/%d apply cleanly", scanNote, applied, len(entries)),
	})
	return nil
}

// resolvePatchPath turns one PATCHES entry into an absolute path:
// ${FILESDIR}/x → <pkgdir>/files/x, absolute paths pass through, bare names
// resolve against files/ first and then against the unpacked source root
// (S-relative, as epatch does).
func resolvePatchPath(entry string, vars ebuild.VariableMap, pkgDir, srcDir string) (string, error) {
	expanded := ebuild.ExpandVariables(entry, vars)

	if strings.HasPrefix(expanded, "${FILESDIR}/") {
		rest := ebuild.ExpandVariables(expanded[len("${FILESDIR}/"):], vars)
		p := filepath.Join(pkgDir, "files", rest)
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("patch %s not found (files/%s)", entry, rest)
		}
		return p, nil
	}
	if filepath.IsAbs(expanded) {
		if _, err := os.Stat(expanded); err != nil {
			return "", fmt.Errorf("patch %s not found (%s)", entry, expanded)
		}
		return expanded, nil
	}
	if p := filepath.Join(pkgDir, "files", expanded); fileExists(p) {
		return p, nil
	}
	if p := filepath.Join(srcDir, expanded); fileExists(p) {
		return p, nil
	}
	return "", fmt.Errorf("patch %s not found (looked in files/ and the source root)", entry)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
