package prepare

// Plan 45 — prepare hardening. Red tests for:
//   T2 distdir hard-error at every pipeline entry point
//   T3 Backup refuses to clobber an existing .bak
//   T4 sandboxEnv whitelist (secrets absent, whitelisted names present)
//   T6 PrepareDir failure routing (logger / progress / no raw stderr under TUI)

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/ebuild"
	"bennypowers.dev/larry/internal/output"
)

// ---------------------------------------------------------------------------
// T2 — empty distdir is a hard error at every entry point (no env sniffing)
// ---------------------------------------------------------------------------

func writeEbuildFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNpmPrepare_EmptyDistdirErrors(t *testing.T) {
	// AGENTS.md: DISTDIR resolves once in internal/config and is passed as a
	// parameter. An empty Distdir here is a hard error — never an env fallback.
	dir := t.TempDir()
	ebuildPath := writeEbuildFile(t, dir, "my-pkg-1.0.0.ebuild", `EAPI=8
SRC_URI="mirror://npm/pkg/pkg-1.0.0.tgz"
`)
	ei := &ebuild.EbuildInfo{
		Path:     ebuildPath,
		Category: "test",
		Pkg:      "my-pkg",
		PVVal:    "1.0.0",
		PVal:     "my-pkg-1.0.0",
		SRC_URI:  "mirror://npm/pkg/pkg-1.0.0.tgz",
		Raw:      "SRC_URI=\"mirror://npm/pkg/pkg-1.0.0.tgz\"",
	}
	err := npmPrepare(ei, &PrepareConfig{Distdir: ""})
	if err == nil {
		t.Fatal("npmPrepare with empty distdir must error")
	}
	if !strings.Contains(err.Error(), "distdir unresolved") {
		t.Errorf("error = %v, want it to say the distdir is unresolved", err)
	}
}

func TestPrepareCargo_EmptyDistdirErrors(t *testing.T) {
	dir := t.TempDir()
	ebuildPath := writeEbuildFile(t, dir, "rust-cli-0.1.0.ebuild", `EAPI=8
SRC_URI="mirror://crates.io/rust-cli-0.1.0.crate"
`)
	ei := &ebuild.EbuildInfo{
		Path:     ebuildPath,
		Category: "dev-rust",
		Pkg:      "rust-cli",
		PVVal:    "0.1.0",
		PVal:     "rust-cli-0.1.0",
		SRC_URI:  "mirror://crates.io/rust-cli-0.1.0.crate",
		Raw:      "SRC_URI=\"mirror://crates.io/rust-cli-0.1.0.crate\"",
		Inherit:  []string{"cargo"},
	}
	err := PrepareCargo(ei, &PrepareConfig{Distdir: ""})
	if err == nil {
		t.Fatal("PrepareCargo with empty distdir must error")
	}
	if !strings.Contains(err.Error(), "distdir unresolved") {
		t.Errorf("error = %v, want it to say the distdir is unresolved", err)
	}
}

func TestPrepareGo_EmptyDistdirErrors(t *testing.T) {
	dir := t.TempDir()
	ebuildPath := writeEbuildFile(t, dir, "proj-1.0.0.ebuild", `EAPI=8
HOMEPAGE="https://github.com/acme/proj"
SRC_URI="https://github.com/acme/proj/archive/refs/tags/v1.0.0.tar.gz"
`)
	ei := &ebuild.EbuildInfo{
		Path:     ebuildPath,
		Category: "dev-util",
		Pkg:      "proj",
		PVVal:    "1.0.0",
		PVal:     "proj-1.0.0",
		SRC_URI:  "https://github.com/acme/proj/archive/refs/tags/v1.0.0.tar.gz",
		Raw:      "HOMEPAGE=\"https://github.com/acme/proj\"",
		HOMEPAGE: "https://github.com/acme/proj",
		Inherit:  []string{"go-module"},
	}
	err := PrepareGo(ei, &PrepareConfig{Distdir: ""})
	if err == nil {
		t.Fatal("PrepareGo with empty distdir must error")
	}
	if !strings.Contains(err.Error(), "distdir unresolved") {
		t.Errorf("error = %v, want it to say the distdir is unresolved", err)
	}
}

func TestPrepareVendored_EmptyDistdirErrors(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pkg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ebuildPath := writeEbuildFile(t, dir, "pkg-1.0.0.ebuild", `EAPI=8
SRC_URI="https://example.com/pkg-1.0.0.tar.gz"
`)
	ei := &ebuild.EbuildInfo{
		Path:     ebuildPath,
		Category: "test",
		Pkg:      "pkg",
		PVVal:    "1.0.0",
		PVal:     "pkg-1.0.0",
		SRC_URI:  "https://example.com/pkg-1.0.0.tar.gz",
		Raw:      "SRC_URI=\"https://example.com/pkg-1.0.0.tar.gz\"",
	}
	err := PrepareVendored(ei, &PrepareConfig{Distdir: ""})
	if err == nil {
		t.Fatal("PrepareVendored with empty distdir must error")
	}
	if !strings.Contains(err.Error(), "distdir unresolved") {
		t.Errorf("error = %v, want it to say the distdir is unresolved", err)
	}
}

func TestPrepareGeneric_EmptyDistdirErrors(t *testing.T) {
	// The generic pipeline must fail before it touches anything (no backup,
	// no .bak) when the distdir was never resolved.
	dir := t.TempDir()
	ebuildPath := writeEbuildFile(t, dir, "plain-1.0.0.ebuild", `EAPI=8
SRC_URI="https://example.com/plain-1.0.0.tar.gz"
`)
	ei := &ebuild.EbuildInfo{
		Path:     ebuildPath,
		Category: "app-misc",
		Pkg:      "plain",
		PVVal:    "1.0.0",
		PVal:     "plain-1.0.0",
		SRC_URI:  "https://example.com/plain-1.0.0.tar.gz",
		Raw:      "SRC_URI=\"https://example.com/plain-1.0.0.tar.gz\"",
	}
	err := prepareGeneric(ei, &PrepareConfig{Distdir: ""})
	if err == nil {
		t.Fatal("prepareGeneric with empty distdir must error")
	}
	if !strings.Contains(err.Error(), "distdir unresolved") {
		t.Errorf("error = %v, want it to say the distdir is unresolved", err)
	}
	if _, statErr := os.Stat(ebuildPath + ".bak"); !os.IsNotExist(statErr) {
		t.Error("generic pipeline backed up the ebuild before failing on the distdir")
	}
}

// ---------------------------------------------------------------------------
// T3 — Backup refuses to clobber an existing .bak
// ---------------------------------------------------------------------------

func TestBackup_RefusesClobber(t *testing.T) {
	// A stale .bak means a previous run died mid-flight. Overwriting it
	// destroys the true original ebuild; Backup must refuse and name the file.
	dir := t.TempDir()
	path := filepath.Join(dir, "foo-1.0.ebuild")
	original := []byte("EAPI=8\n# true original\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	staleBak := []byte("EAPI=8\n# from a crashed run\n")
	if err := os.WriteFile(path+".bak", staleBak, 0o644); err != nil {
		t.Fatal(err)
	}

	// The ebuild moves on since the crashed run.
	modified := []byte("EAPI=8\n# edited after the crash\n")
	if err := os.WriteFile(path, modified, 0o644); err != nil {
		t.Fatal(err)
	}

	err := Backup(path)
	if err == nil {
		t.Fatal("Backup must refuse to clobber an existing .bak")
	}
	if !strings.Contains(err.Error(), ".bak") {
		t.Errorf("error = %v, want it to name the stale .bak", err)
	}

	// The stale .bak must be untouched.
	data, readErr := os.ReadFile(path + ".bak")
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(data, staleBak) {
		t.Errorf(".bak was modified: %q, want %q", data, staleBak)
	}
}

// ---------------------------------------------------------------------------
// T4 — sandboxEnv whitelist
// ---------------------------------------------------------------------------

func TestSandboxEnv_Whitelist(t *testing.T) {
	// Injected secrets must never reach an overlay prepare.sh; only the
	// whitelist is inherited. gh authenticates via the config under HOME.
	t.Setenv("GITHUB_TOKEN", "ghp_secrettoken")
	t.Setenv("GH_TOKEN", "gho_secrettoken")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/ssh-agent-secrets.sock")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "aws_secret")
	t.Setenv("BASH_ENV", "/evil/bash-env.sh")
	t.Setenv("HOME", "/home/tester")
	t.Setenv("USER", "tester")
	t.Setenv("https_proxy", "http://proxy.invalid:3128")
	t.Setenv("NO_PROXY", "localhost")

	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "foo", "foo-1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0o755); err != nil {
		t.Fatal(err)
	}
	ei := &ebuild.EbuildInfo{
		Path:     ebuildPath,
		Category: "dev-util",
		Pkg:      "foo",
		PVVal:    "1.0",
		PVal:     "foo-1.0",
	}
	cfg := &PrepareConfig{Distdir: "/dist/dir"}
	sandboxTmp := filepath.Join(t.TempDir(), "larry-prepare-x")
	if err := os.MkdirAll(sandboxTmp, 0o755); err != nil {
		t.Fatal(err)
	}

	env := sandboxEnv(ei, cfg, sandboxTmp)

	got := make(map[string]string, len(env))
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		got[k] = v
	}

	for _, secret := range []string{
		"GITHUB_TOKEN", "GH_TOKEN", "SSH_AUTH_SOCK",
		"AWS_SECRET_ACCESS_KEY", "BASH_ENV",
	} {
		if _, ok := got[secret]; ok {
			t.Errorf("sandbox env inherits secret/dangerous var %s", secret)
		}
	}

	for name, want := range map[string]string{
		"HOME":        "/home/tester",
		"USER":        "tester",
		"https_proxy": "http://proxy.invalid:3128",
		"NO_PROXY":    "localhost",
	} {
		if gotVal, ok := got[name]; !ok {
			t.Errorf("sandbox env missing whitelisted var %s", name)
		} else if gotVal != want {
			t.Errorf("%s = %q, want %q", name, gotVal, want)
		}
	}
}

// ---------------------------------------------------------------------------
// T6 — PrepareDir failure routing
// ---------------------------------------------------------------------------

// captureStderr (vendored_test.go) swaps os.Stderr for a pipe and returns
// what fn wrote to it. Tests using it must not run in parallel.

func failingPrepareDirFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeEbuildFile(t, dir, "bad-1.0.ebuild", "EAPI=8\n")

	orig := PrepareFile
	PrepareFile = func(string, *PrepareConfig) error {
		return io.ErrUnexpectedEOF
	}
	t.Cleanup(func() { PrepareFile = orig })
	return dir
}

func TestPrepareDir_FailureUnderTUI_NoRawStderr(t *testing.T) {
	dir := failingPrepareDirFixture(t)
	var out = captureStderr(t, func() {
		_ = PrepareDir(dir, &PrepareConfig{UseTUI: true})
	})
	if out != "" {
		t.Errorf("TUI mode wrote raw stderr %q; the event stream owns the screen", out)
	}
}

func TestPrepareDir_FailureWithProgress_NoRawStderr(t *testing.T) {
	dir := failingPrepareDirFixture(t)
	var events []ProgressEvent
	progress := func(ev ProgressEvent) { events = append(events, ev) }
	var out = captureStderr(t, func() {
		_ = PrepareDir(dir, &PrepareConfig{Progress: progress})
	})
	if out != "" {
		t.Errorf("with a Progress consumer, wrote raw stderr %q", out)
	}
	if len(events) == 0 {
		t.Error("progress event missing — events are the primary channel")
	}
}

func TestPrepareDir_FailureWithLog_RoutesToLogger(t *testing.T) {
	dir := failingPrepareDirFixture(t)
	lgr, err := output.NewLogger(0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var errBuf bytes.Buffer
	lgr.SetErr(&errBuf)
	var out = captureStderr(t, func() {
		_ = PrepareDir(dir, &PrepareConfig{Log: lgr})
	})
	if out != "" {
		t.Errorf("with a Log, wrote raw stderr %q", out)
	}
	if !strings.Contains(errBuf.String(), "bad-1.0.ebuild") {
		t.Errorf("logger err output = %q, want it to name the failing ebuild", errBuf.String())
	}
}

func TestPrepareDir_FailureBare_StillWritesStderr(t *testing.T) {
	dir := failingPrepareDirFixture(t)
	var out = captureStderr(t, func() {
		_ = PrepareDir(dir, &PrepareConfig{})
	})
	if !strings.Contains(out, "bad-1.0.ebuild") {
		t.Errorf("bare config stderr = %q, want the failure named (CLI fallback)", out)
	}
}

// TestPrepareVendored_MissingGitHubRepoNamesKey: the vendored pipeline needs
// owner/repo for its dependency uploads. An empty cfg.GitHubRepo must fail
// with an error that names the config key, not the generic
// `invalid GitHub repo ""` from splitOwnerRepo.
func TestPrepareVendored_MissingGitHubRepoNamesKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pkg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ebuildPath := writeEbuildFile(t, dir, "pkg-1.0.0.ebuild", `EAPI=8
SRC_URI="https://github.com/o/pkg/releases/download/v1.0.0/pkg-deps.tar.xz"
`)
	ei := &ebuild.EbuildInfo{
		Path:     ebuildPath,
		Category: "test",
		Pkg:      "pkg",
		PVVal:    "1.0.0",
		PVal:     "pkg-1.0.0",
		SRC_URI:  "https://github.com/o/pkg/releases/download/v1.0.0/pkg-deps.tar.xz",
		Raw:      "SRC_URI=\"https://github.com/o/pkg/releases/download/v1.0.0/pkg-deps.tar.xz\"",
	}
	err := PrepareVendored(ei, &PrepareConfig{Distdir: t.TempDir(), GitHubRepo: ""})
	if err == nil {
		t.Fatal("PrepareVendored without a GitHub repo must error")
	}
	if !strings.Contains(err.Error(), "github_repo") {
		t.Errorf("error = %v, want it to name the github_repo config key", err)
	}
}
