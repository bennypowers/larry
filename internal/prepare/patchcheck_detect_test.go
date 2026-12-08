package prepare

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/output"
)

// Plan 41 T2 — detection beyond PATCHES: files/ fallback (warn-grade) and
// epatch/eapply references (fatal-grade). PatchCheck must consume
// ebuild.DetectPatchRefs, not ExtractPatches alone.

// fixtureLogger builds a logger writing into buf.
func fixtureLogger(t *testing.T) (*output.Logger, *bytes.Buffer) {
	t.Helper()
	lg, err := output.NewLogger(0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	lg.SetErr(&buf)
	return lg, &buf
}

// TestPatchCheck_OrphanPatchWarnsAndContinues: a *.patch in files/ that the
// ebuild never references is checked (fs heuristic) but a failing dry-run
// must only warn — prepare and manifest proceed.
func TestPatchCheck_OrphanPatchWarnsAndContinues(t *testing.T) {
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, "EAPI=8\nSRC_URI=\"https://example.invalid/${P}.tar.gz\"\n")
	lg, logBuf := fixtureLogger(t)
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir)), Log: lg}

	origPatch := patchCmdRunner
	defer func() { patchCmdRunner = origPatch }()
	// Extend the fixture's recorder with a failing patch tool.
	patchCmdRunner = func(name string, args []string, stdin io.Reader) (string, error) {
		*seq = append(*seq, "patchtool:"+name)
		if name == "patch" {
			return "", fmt.Errorf("1 out of 1 hunk FAILED")
		}
		return "", nil
	}

	if err := prepareGeneric(ei, cfg); err != nil {
		t.Fatalf("orphan patch failure must not abort prepare: %v", err)
	}
	if !strings.Contains(strings.Join(*seq, " "), "patchtool:patch") {
		t.Fatalf("fs fallback must still dry-run the orphan patch: %q", *seq)
	}
	if !strings.Contains(strings.Join(*seq, " "), "manifest") {
		t.Fatalf("manifest must still run: %q", *seq)
	}
	if !strings.Contains(logBuf.String(), "fix.patch") {
		t.Errorf("expected a warning naming fix.patch, got %q", logBuf.String())
	}
}

// TestPatchCheck_OrphanPatchUnfetchableWarns: with no distfile available and
// an unfetchable SRC_URI, the fs-heuristic check must warn-and-skip rather
// than fail prepare (referenced patches keep the fatal fetch behaviour).
func TestPatchCheck_OrphanPatchUnfetchableWarns(t *testing.T) {
	ei, pkgDir, _, seq, _ := fixturePatchedPkg(t, "EAPI=8\nSRC_URI=\"https://example.invalid/${P}.tar.gz\"\n")
	// Empty distdir: the fixture tarball is gone, and example.invalid can
	// never be fetched.
	emptyDist := t.TempDir()
	lg, logBuf := fixtureLogger(t)
	cfg := &PrepareConfig{Distdir: emptyDist, Overlay: filepath.Dir(filepath.Dir(pkgDir)), Log: lg}

	if err := prepareGeneric(ei, cfg); err != nil {
		t.Fatalf("unfetchable distfile must not abort prepare for fs-fallback patches: %v", err)
	}
	if strings.Contains(strings.Join(*seq, " "), "patchtool:") {
		t.Fatalf("no unpack/dry-run without a distfile: %q", *seq)
	}
	if !strings.Contains(logBuf.String(), "patch") {
		t.Errorf("expected a skip warning, got %q", logBuf.String())
	}
}

// TestPatchCheck_EpatchRefIsFatal: a patch referenced via epatch in
// src_prepare (no PATCHES array) is checked with fatal semantics — a
// failing dry-run aborts before the manifest, like a PATCHES entry.
func TestPatchCheck_EpatchRefIsFatal(t *testing.T) {
	body := "EAPI=7\nSRC_URI=\"https://example.invalid/${P}.tar.gz\"\n" +
		"src_prepare() {\n\tepatch \"${FILESDIR}/fix.patch\"\n}\n"
	ei, pkgDir, distdir, seq, _ := fixturePatchedPkg(t, body)
	lg, _ := fixtureLogger(t)
	cfg := &PrepareConfig{Distdir: distdir, Overlay: filepath.Dir(filepath.Dir(pkgDir)), Log: lg}

	origPatch := patchCmdRunner
	patchCmdRunner = func(name string, args []string, stdin io.Reader) (string, error) {
		*seq = append(*seq, "patchtool:"+name)
		if name == "patch" {
			return "", fmt.Errorf("1 out of 1 hunk FAILED")
		}
		return "", nil
	}
	t.Cleanup(func() { patchCmdRunner = origPatch })

	err := prepareGeneric(ei, cfg)
	if err == nil {
		t.Fatal("epatch-referenced patch failure must abort prepare")
	}
	if strings.Contains(strings.Join(*seq, " "), "manifest") {
		t.Fatalf("manifest must not run after a patch failure: %q", *seq)
	}
}

// TestPatchCheck_FSFallbackProgressMarker: the fs-scan heuristic is visible
// in the progress stream so a human/TUI can tell it is a heuristic.
func TestPatchCheck_FSFallbackProgressMarker(t *testing.T) {
	ei, pkgDir, distdir, _, _ := fixturePatchedPkg(t, "EAPI=8\nSRC_URI=\"https://example.invalid/${P}.tar.gz\"\n")
	var events []ProgressEvent
	cfg := &PrepareConfig{
		Distdir:  distdir,
		Overlay:  filepath.Dir(filepath.Dir(pkgDir)),
		Progress: func(ev ProgressEvent) { events = append(events, ev) },
	}
	if err := PatchCheck(ei, cfg, pkgDir, distdir); err != nil {
		t.Fatalf("PatchCheck: %v", err)
	}
	found := false
	for _, ev := range events {
		if ev.Step == "patches" && strings.Contains(ev.Message, "files/") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a patches progress event marked as a files/ scan: %+v", events)
	}
}
