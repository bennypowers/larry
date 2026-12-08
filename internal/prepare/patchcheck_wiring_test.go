package prepare

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/ebuild"
)

// Plan 39 T5 — wiring: PatchCheck runs as the Prefetch hook, before the
// Manifest is touched; opt-out and skip conditions; composition.

// fixturePatchedPkg builds:
//
//	<tmp>/<cat>/<pkg>/<pkg>-1.0.ebuild   (body with SRC_URI + PATCHES)
//	<tmp>/<cat>/<pkg>/files/fix.patch    (valid diff for hello.txt)
//	<distdir>/<pkg>-1.0.tar.gz           (tarball with hello.txt at the root)
//
// and returns a parsed EbuildInfo plus a shared seq recorder that both the
// faked patchCmdRunner and ManifestRunner append to (for ordering checks).
func fixturePatchedPkg(t *testing.T, body string) (ei *ebuild.EbuildInfo, pkgDir, distdir string, seq *[]string, cleanup func()) {
	t.Helper()
	cat := "dev-util"
	pkgDir = filepath.Join(t.TempDir(), cat, "pkg")
	distdir = t.TempDir()
	ebuildPath := filepath.Join(pkgDir, "pkg-1.0.ebuild")
	if err := os.MkdirAll(filepath.Join(pkgDir, "files"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	patchContent := []byte("--- a/hello.txt\n+++ b/hello.txt\n@@ -1 +1 @@\n-hello\n+world\n")
	if err := os.WriteFile(filepath.Join(pkgDir, "files", "fix.patch"), patchContent, 0644); err != nil {
		t.Fatal(err)
	}

	// Primary tarball: hello.txt at the tarball root.
	tarPath := filepath.Join(distdir, "pkg-1.0.tar.gz")
	if err := writeRootTarGz(t, tarPath, "hello.txt", "hello\n"); err != nil {
		t.Fatal(err)
	}

	ei = &ebuild.EbuildInfo{
		Path: ebuildPath, Category: cat, Pkg: "pkg",
		PVVal: "1.0", PVal: "pkg-1.0", Raw: body,
	}

	seqv := []string{}
	seq = &seqv
	origPatch := patchCmdRunner
	patchCmdRunner = func(name string, args []string, stdin io.Reader) (string, error) {
		*seq = append(*seq, "patchtool:"+name)
		return "", nil
	}
	t.Cleanup(func() { patchCmdRunner = origPatch })

	origManifest := ManifestRunner
	ManifestRunner = func(bin string, args []string, dir string, env []string) error {
		*seq = append(*seq, "manifest")
		_ = os.WriteFile(filepath.Join(pkgDir, "Manifest"), []byte(
			"DIST pkg-1.0.tar.gz 10 BLAKE2B aa SHA512 bb\n",
		), 0644)
		return nil
	}
	t.Cleanup(func() { ManifestRunner = origManifest })

	return ei, pkgDir, distdir, seq, func() {}
}

// writeRootTarGz builds a .tar.gz whose entries are the given files at the
// tarball root (no subdirectory prefix).
func writeRootTarGz(t *testing.T, path, name, content string) error {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	defer func() { _ = gz.Close() }()
	tw := tar.NewWriter(gz)
	defer func() { _ = tw.Close() }()
	data := []byte(content)
	hdr := &tar.Header{Name: name, Mode: 0644, Size: int64(len(data))}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = tw.Write(data)
	return err
}

const patchedBody = `EAPI=8
SRC_URI="https://example.invalid/${P}.tar.gz"
PATCHES=(
	"${FILESDIR}/fix.patch"
)
`

func TestPrepareGeneric_PatchCheckBeforeManifest(t *testing.T) {
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, patchedBody)
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}

	if err := prepareGeneric(ei, cfg); err != nil {
		t.Fatalf("prepareGeneric: %v", err)
	}

	joined := strings.Join(*seq, " ")
	tarIdx, patchIdx, manIdx := strings.Index(joined, "patchtool:tar"), strings.Index(joined, "patchtool:patch"), strings.Index(joined, "manifest")
	if tarIdx < 0 || patchIdx < 0 || manIdx < 0 {
		t.Fatalf("expected tar, patch and manifest calls, got %q", joined)
	}
	if tarIdx > patchIdx || patchIdx > manIdx {
		t.Fatalf("wrong order (want tar < patch < manifest): %q", joined)
	}
}

func TestPrepareGeneric_PatchFailureAbortsBeforeManifest(t *testing.T) {
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, patchedBody)

	origPatch := patchCmdRunner
	patchCmdRunner = func(name string, args []string, stdin io.Reader) (string, error) {
		*seq = append(*seq, "patchtool:"+name)
		if name == "patch" {
			return "", fmt.Errorf("1 out of 1 hunk FAILED")
		}
		return "", nil
	}
	t.Cleanup(func() { patchCmdRunner = origPatch })

	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}
	err := prepareGeneric(ei, cfg)
	if err == nil {
		t.Fatal("expected error when a patch fails the dry-run")
	}
	if strings.Contains(strings.Join(*seq, " "), "manifest") {
		t.Fatalf("manifest must not run after a patch failure: %q", *seq)
	}
}

func TestPrepareGeneric_NoPatchRefsSkipsSilently(t *testing.T) {
	// Plan 41: with no PATCHES and no epatch/eapply references the fs
	// fallback fires — so a truly silent skip needs the files/ directory
	// gone too. (Orphan patches in files/ are warn-checked; see
	// patchcheck_detect_test.go.)
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, "EAPI=8\nSRC_URI=\"https://example.invalid/${P}.tar.gz\"\n")
	if err := os.RemoveAll(filepath.Join(pkgDir, "files")); err != nil {
		t.Fatal(err)
	}
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}

	if err := prepareGeneric(ei, cfg); err != nil {
		t.Fatalf("prepareGeneric: %v", err)
	}
	if strings.Contains(strings.Join(*seq, " "), "patchtool:") {
		t.Fatalf("no patch refs and no files/ → no patch tool calls: %q", *seq)
	}
}

func TestRunCustomPrepare_PatchCheckRuns(t *testing.T) {
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, patchedBody)
	larryDir := filepath.Join(pkgDir, ".larry")
	if err := os.MkdirAll(larryDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(larryDir, "prepare.sh"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}

	if err := runCustomPrepare(ei, filepath.Join(larryDir, "prepare.sh"), cfg); err != nil {
		t.Fatalf("runCustomPrepare: %v", err)
	}
	joined := strings.Join(*seq, " ")
	if !strings.Contains(joined, "patchtool:patch") || !strings.HasSuffix(joined, "manifest") {
		t.Fatalf("expected patch dry-run then manifest: %q", joined)
	}
}

func TestPatchCheck_OptOut(t *testing.T) {
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, patchedBody)
	larryDir := filepath.Join(pkgDir, ".larry")
	if err := os.MkdirAll(larryDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(larryDir, "config.yaml"), []byte("patch_check: false\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}

	if err := prepareGeneric(ei, cfg); err != nil {
		t.Fatalf("prepareGeneric: %v", err)
	}
	if strings.Contains(strings.Join(*seq, " "), "patchtool:") {
		t.Fatalf("patch_check: false must skip the dry-run: %q", *seq)
	}
	if !strings.Contains(strings.Join(*seq, " "), "manifest") {
		t.Fatalf("manifest must still run: %q", *seq)
	}
}

func TestPatchCheck_LiveEbuildSkips(t *testing.T) {
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, patchedBody)
	ei.PVVal = "9999"
	ei.PVal = "pkg-9999"
	ei.Raw = patchedBody
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}

	if err := prepareGeneric(ei, cfg); err != nil {
		t.Fatalf("prepareGeneric: %v", err)
	}
	if strings.Contains(strings.Join(*seq, " "), "patchtool:") {
		t.Fatalf("live ebuild must skip the dry-run: %q", *seq)
	}
}

func TestPatchCheck_UnresolvablePrimarySkips(t *testing.T) {
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, "EAPI=8\nSRC_URI=\"https://example.invalid/data.json\"\nPATCHES=( \"${FILESDIR}/fix.patch\" )\n")
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}

	if err := prepareGeneric(ei, cfg); err != nil {
		t.Fatalf("prepareGeneric: %v", err)
	}
	if strings.Contains(strings.Join(*seq, " "), "patchtool:") {
		t.Fatalf("unresolvable primary must skip the dry-run: %q", *seq)
	}
}

func TestPatchCheck_ManifestRestoredOnFailure(t *testing.T) {
	ei, pkgDir, distdir, _, _ := fixturePatchedPkg(t, patchedBody)

	origPatch := patchCmdRunner
	patchCmdRunner = func(name string, args []string, stdin io.Reader) (string, error) {
		if name == "patch" {
			return "", fmt.Errorf("hunk FAILED")
		}
		return "", nil
	}
	t.Cleanup(func() { patchCmdRunner = origPatch })

	manifestPath := filepath.Join(pkgDir, "Manifest")
	original := []byte("DIST old-1.0.tar.gz 10 BLAKE2B aa SHA512 bb\n")
	if err := os.WriteFile(manifestPath, original, 0644); err != nil {
		t.Fatal(err)
	}
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir))}

	if err := prepareGeneric(ei, cfg); err == nil {
		t.Fatal("expected error")
	}
	got, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("Manifest missing after failure: %v", err)
	}
	if string(got) != string(original) {
		t.Errorf("Manifest not restored: got %q", got)
	}
}

func TestResolvePatchRoot(t *testing.T) {
	t.Run("single_top_dir_descends", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "ladybird-2026.48.1", "AK"), 0755); err != nil {
			t.Fatal(err)
		}
		got, err := resolvePatchRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got != filepath.Join(dir, "ladybird-2026.48.1") {
			t.Errorf("got %q", got)
		}
	})

	t.Run("flat_tree_unchanged", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0755); err != nil {
			t.Fatal(err)
		}
		got, err := resolvePatchRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got != dir {
			t.Errorf("got %q, want %q", got, dir)
		}
	})
}

func TestComposePrefetch(t *testing.T) {
	var seq []string
	first := func(a, b string) error { seq = append(seq, "first"); return nil }
	second := func(a, b string) error { seq = append(seq, "second"); return nil }
	if err := composePrefetch(first, second)("p", "d"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(seq, ",") != "first,second" {
		t.Errorf("order = %v", seq)
	}

	seq = nil
	failing := func(a, b string) error { seq = append(seq, "first"); return fmt.Errorf("nope") }
	if err := composePrefetch(failing, second)("p", "d"); err == nil {
		t.Fatal("expected error")
	}
	if len(seq) != 1 || seq[0] != "first" {
		t.Errorf("second must be skipped when first fails: %v", seq)
	}
}

func TestPatchCheck_SuccessEventIsStepNotDone(t *testing.T) {
	ei, pkgDir, distdir, _, _ := fixturePatchedPkg(t, patchedBody)
	var events []ProgressEvent
	cfg := &PrepareConfig{
		Distdir:  distdir,
		Overlay:  filepath.Dir(filepath.Dir(pkgDir)),
		Progress: func(ev ProgressEvent) { events = append(events, ev) },
	}

	if err := PatchCheck(ei, cfg, pkgDir, distdir); err != nil {
		t.Fatalf("PatchCheck: %v", err)
	}

	var summary bool
	for _, ev := range events {
		if ev.Kind == ProgressDone {
			t.Fatalf("per-step success must not report ProgressDone (reserved for pipeline-wide completion): %+v", ev)
		}
		if ev.Kind == ProgressStep && ev.Step == "patches" && strings.Contains(ev.Message, "1/1 apply cleanly") {
			summary = true
		}
	}
	if !summary {
		t.Fatalf("expected ProgressStep patches with apply-cleanly summary, got: %+v", events)
	}
}
