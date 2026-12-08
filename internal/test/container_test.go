package test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// D2 — emerge argv: atom not path, no stray "="
// ---------------------------------------------------------------------------

func TestContainerArgs_EmergeCommandLine(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	stub.fail["podman image exists larry-test"] = os.ErrNotExist

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	err := TestContainer(ebuildPath, cfg, stub, false)
	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	// Find the podman run call
	var runArgs []string
	for _, c := range stub.calls {
		if c[0] == "podman" && len(c) > 1 && c[1] == "run" {
			runArgs = c
			break
		}
	}
	if len(runArgs) == 0 {
		t.Fatalf("no podman run call recorded; calls = %v", stub.calls)
	}

	// Find the emerge sub-args
	var emergeIdx int
	for i, a := range runArgs {
		if a == "emerge" {
			emergeIdx = i
			break
		}
	}
	if emergeIdx == 0 {
		t.Fatalf("no emerge in podman args; runArgs = %v", runArgs)
	}
	emergeArgs := runArgs[emergeIdx:]

	want := []string{"emerge", "-1", "--verbose", "--autounmask=y", "--autounmask-write=y", "=dev-util/javy-9.1.0"}
	if !reflect.DeepEqual(emergeArgs, want) {
		t.Errorf("emerge args = %v, want %v", emergeArgs, want)
	}
	// No element equals "=" and no element has .ebuild suffix
	for _, a := range emergeArgs {
		if a == "=" {
			t.Error("stray bare \"=\" element in emerge args")
		}
		if strings.HasSuffix(a, ".ebuild") {
			t.Errorf("element has .ebuild suffix: %q", a)
		}
	}
}

// D2 — revision suffix in ParsedEbuild.PF
func TestContainer_AtomForBareCategoryPackage(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0-r2.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	stub.fail["podman image exists larry-test"] = os.ErrNotExist

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	err := TestContainer(ebuildPath, cfg, stub, false)
	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	var runArgs []string
	for _, c := range stub.calls {
		if c[0] == "podman" && len(c) > 1 && c[1] == "run" {
			runArgs = c
			break
		}
	}
	if len(runArgs) == 0 {
		t.Fatalf("no podman run call recorded")
	}

	var emergeIdx int
	for i, a := range runArgs {
		if a == "emerge" {
			emergeIdx = i
			break
		}
	}
	if emergeIdx == 0 {
		t.Fatalf("no emerge in args")
	}
	emergeArgs := runArgs[emergeIdx:]

	want := []string{"emerge", "-1", "--verbose", "--autounmask=y", "--autounmask-write=y", "=dev-util/javy-9.1.0-r2"}
	if !reflect.DeepEqual(emergeArgs, want) {
		t.Errorf("emerge args = %v, want %v", emergeArgs, want)
	}
}

// ---------------------------------------------------------------------------
// D3 — pretend adds --pretend flag
// ---------------------------------------------------------------------------

func TestContainerArgs_PretendAddsFlag(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	stub := newRecRunner()

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	// Suppress output
	origStdout := os.Stdout
	_, w, _ := os.Pipe()
	os.Stdout = w

	err := TestContainer(ebuildPath, cfg, stub, true)
	// httptest writer; a close error cannot occur here.
	_ = w.Close()
	os.Stdout = origStdout

	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}
	if len(stub.calls) != 0 {
		t.Errorf("pretend mode recorded %d calls, expected 0; calls = %v", len(stub.calls), stub.calls)
	}
}

// ---------------------------------------------------------------------------
// D4 — pretend skips all podman operations (build, --version, etc.)
// ---------------------------------------------------------------------------

func TestContainer_PretendSkipsBuild(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	stub := newRecRunner()

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	// Suppress output
	origStdout := os.Stdout
	_, w, _ := os.Pipe()
	os.Stdout = w

	err := TestContainer(ebuildPath, cfg, stub, true)
	// httptest writer; a close error cannot occur here.
	_ = w.Close()
	os.Stdout = origStdout

	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}
	// Stub recorded zero calls — in particular no podman build and no podman --version
	if len(stub.calls) != 0 {
		t.Errorf("pretend: expected zero calls, got %d: %v", len(stub.calls), stub.calls)
	}
}

// ---------------------------------------------------------------------------
// D5 — podman image exists (not sentinel file)
// ---------------------------------------------------------------------------

func TestContainer_UsesImageFreshnessCheck(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	stub := newRecRunner()
	// Stub says the image exists AND is fresh (1 h old) → no rebuild.
	stub.markImageFresh("larry-test", time.Hour)

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	err := TestContainer(ebuildPath, cfg, stub, false)
	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	// Recorded calls must include ["podman", "image", "exists", "larry-test"]
	foundExists := false
	for _, c := range stub.calls {
		if len(c) == 4 && c[0] == "podman" && c[1] == "image" && c[2] == "exists" && c[3] == "larry-test" {
			foundExists = true
			break
		}
	}
	if !foundExists {
		t.Errorf("expected podman image exists call; calls = %v", stub.calls)
	}
	// No podman build for a fresh image
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			t.Errorf("unexpected podman build call for fresh image; calls = %v", stub.calls)
		}
	}
}

func TestContainer_RebuildsWhenImageAbsentDespiteStaleSentinel(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	// Pre-create a stale sentinel file
	sentinelFile := filepath.Join(cacheDir, "larry-test")
	if err := os.WriteFile(sentinelFile, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	// Stub says image does NOT exist (error = absent)
	stub.fail["podman image exists larry-test"] = fmt.Errorf("no such image")

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	err := TestContainer(ebuildPath, cfg, stub, false)
	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	// A podman build call IS recorded
	foundBuild := false
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			foundBuild = true
			break
		}
	}
	if !foundBuild {
		t.Errorf("expected podman build call when image absent despite stale sentinel; calls = %v", stub.calls)
	}
}

// ---------------------------------------------------------------------------
// D6 — build context is overlay, not "."
// ---------------------------------------------------------------------------

func TestContainer_BuildContextIsOverlay(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	stub.fail["podman image exists larry-test"] = os.ErrNotExist

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	err := TestContainer(ebuildPath, cfg, stub, false)
	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	// Find the build call
	var buildCall []string
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			buildCall = c
			break
		}
	}
	if len(buildCall) == 0 {
		t.Fatalf("no podman build call; calls = %v", stub.calls)
	}

	// The overlay is the context dir — it appears before --build-arg or at the end.
	// Check it's present as an argument (not "." or a flag value).
	foundOverlay := false
	for _, a := range buildCall {
		if a == overlay {
			foundOverlay = true
			break
		}
	}
	if !foundOverlay {
		t.Errorf("build call missing overlay path %q; call = %v", overlay, buildCall)
	}
	// Contains --build-arg followed by REPO=bennypowers
	foundRepo := false
	for i, a := range buildCall {
		if a == "--build-arg" && i+1 < len(buildCall) && buildCall[i+1] == "REPO=bennypowers" {
			foundRepo = true
			break
		}
	}
	if !foundRepo {
		t.Errorf("build call missing --build-arg REPO=bennypowers; call = %v", buildCall)
	}
}

// ---------------------------------------------------------------------------
// D7 — mount syntax: -v pairs, cache dirs, no --mount=, no DISTDIR/PKGDIR env
// ---------------------------------------------------------------------------

func TestContainerArgs_Mounts(t *testing.T) {
	cacheDir := "/c"
	repo := "bennypowers"

	// We need a real overlay dir for resolveRepoName to work
	tmpDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmpDir, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   tmpDir,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	mounts := getContainerMounts(cfg)
	want := []string{"-v", tmpDir + ":/var/db/repos/" + repo + ":ro", "-v", cacheDir + "/distfiles:/var/cache/distfiles", "-v", cacheDir + "/binpkgs:/var/cache/binpkgs"}
	if !reflect.DeepEqual(mounts, want) {
		t.Errorf("mounts = %v, want %v", mounts, want)
	}
}

func TestContainerArgs_NoMountTypeBindSyntax(t *testing.T) {
	cfg := &ContainerConfig{
		Overlay:   "/o",
		CacheDir:  "/c",
		ImageName: "larry-test",
	}

	mounts := getContainerMounts(cfg)
	for _, m := range mounts {
		if strings.Contains(m, "--mount=") {
			t.Errorf("mount element contains \"--mount=\": %q", m)
		}
	}
}

func TestContainerArgs_NoDistdirPkgdirEnv(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	stub := newRecRunner()
	stub.markImageFresh("larry-test", time.Hour)

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	err := TestContainer(ebuildPath, cfg, stub, false)
	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	// Find podman run call
	var runArgs []string
	for _, c := range stub.calls {
		if c[0] == "podman" && len(c) > 1 && c[1] == "run" {
			runArgs = c
			break
		}
	}

	for _, a := range runArgs {
		if a == "DISTDIR=/distfiles" || a == "PKGDIR=/binpkgs" {
			t.Errorf("found DISTDIR/PKGDIR env in args: %q", a)
		}
		if a == "-e" {
			t.Error("found \"-e\" in args (redundant with -v mounts)")
		}
	}
}

func TestContainer_CreatesCacheDirs(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "c")

	// Verify: call getContainerMounts which should mkdir
	cfg := &ContainerConfig{
		Overlay:   "/o",
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	// getContainerMounts should create cache dirs
	_ = getContainerMounts(cfg)

	if _, err := os.Stat(filepath.Join(cacheDir, "distfiles")); os.IsNotExist(err) {
		t.Error("distfiles dir not created")
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "binpkgs")); os.IsNotExist(err) {
		t.Error("binpkgs dir not created")
	}
}

// ---------------------------------------------------------------------------
// D8 — nil config guard at first statement
// ---------------------------------------------------------------------------

func TestContainer_NilConfigNoPanic(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	stub := newRecRunner()

	// Recover from panic
	panicked := false
	func() {
		defer func() {
			if r := recover(); r != nil {
				panicked = true
			}
		}()
		_ = TestContainer(ebuildPath, nil, stub, false)
	}()

	if panicked {
		t.Fatal("TestContainer panicked with nil config — should not happen")
	}
}

// ---------------------------------------------------------------------------
// D10 — GPU flags
// ---------------------------------------------------------------------------

func TestContainer_GPUFlags(t *testing.T) {
	flags := getGPUFlags()
	want := []string{"--device", "/dev/kfd", "--device", "/dev/dri", "--group-add", "video"}
	if !reflect.DeepEqual(flags, want) {
		t.Errorf("GPU flags = %v, want %v", flags, want)
	}
	for _, f := range flags {
		if strings.Contains(f, "card0") {
			t.Errorf("GPU flag contains card0: %q", f)
		}
		if strings.Contains(f, "renderD128") {
			t.Errorf("GPU flag contains renderD128: %q", f)
		}
	}
}

// ---------------------------------------------------------------------------
// D11 — checkPodmanAvailable uses its runner
// ---------------------------------------------------------------------------

func TestContainer_PodmanCheckUsesRunner(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	repo := "bennypowers"
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte(repo), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	stub := newRecRunner()
	// Stub runner fails for podman --version
	stub.fail["podman --version"] = fmt.Errorf("not found")
	// Image exists so we don't try to build
	stub.fail["podman image exists larry-test"] = nil

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	err := TestContainer(ebuildPath, cfg, stub, false)
	if err == nil {
		t.Fatal("expected error from failed podman check")
	}
	if !strings.Contains(err.Error(), "podman not found") {
		t.Errorf("error = %q, want \"podman not found\"", err.Error())
	}

	// Stub recorded the podman --version call
	foundVersion := false
	for _, c := range stub.calls {
		if len(c) == 2 && c[0] == "podman" && c[1] == "--version" {
			foundVersion = true
			break
		}
	}
	if !foundVersion {
		t.Errorf("stub did not record podman --version call; calls = %v", stub.calls)
	}
}

// ---------------------------------------------------------------------------
// Helper tests — still valid after changes
// ---------------------------------------------------------------------------

func TestContainer_RunEmergeNonTUIErrorIncludesCommand(t *testing.T) {
	// The non-TUI podman failure must include the command line (the TUI
	// branch does) so the user can see what was actually run.
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "profiles", "repo_name"), []byte("bennypowers"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// Stub podman on PATH that fails loudly.
	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	stubScript := "#!/bin/sh\necho stub podman failure >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(binDir, "podman"), []byte(stubScript), 0755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	t.Setenv("PATH", binDir)

	cfg := &ContainerConfig{
		Overlay:   tmpDir,
		CacheDir:  filepath.Join(tmpDir, "cache"),
		ImageName: "larry-test",
	}

	err := runContainerEmerge(ebuildPath, cfg, nil, false)
	if err == nil {
		t.Fatal("expected error from failing podman stub")
	}
	msg := err.Error()
	if !strings.Contains(msg, "podman run failed") {
		t.Errorf("error = %q, want prefix \"podman run failed\"", msg)
	}
	if !strings.Contains(msg, "=dev-util/javy-9.1.0") {
		t.Errorf("error = %q, want it to include the command line (emerge atom)", msg)
	}
}

func TestContainer_GetEbuildDir(t *testing.T) {
	ebuildPath := "/var/db/repos/gentoo/dev-lisp/foo/foo-1.0.0.ebuild"
	ebuildDir := getEbuildDir(ebuildPath)
	expected := "/var/db/repos/gentoo/dev-lisp/foo"
	if ebuildDir != expected {
		t.Errorf("ebuildDir = %q, want %q", ebuildDir, expected)
	}
}

func TestContainer_GetEbuildDir_Dir(t *testing.T) {
	ebuildDir := getEbuildDir("/some/dir")
	if ebuildDir != "/some/dir" {
		t.Errorf("ebuildDir = %q, want %q", ebuildDir, "/some/dir")
	}
}

func TestContainer_ImageName(t *testing.T) {
	cfg := &ContainerConfig{}
	imageName := getImageName(cfg)
	if imageName != "larry-test" {
		t.Errorf("imageName = %q, want 'larry-test'", imageName)
	}
}

func TestContainer_ImageName_Custom(t *testing.T) {
	cfg := &ContainerConfig{
		ImageName: "my-custom-image",
	}
	imageName := getImageName(cfg)
	if imageName != "my-custom-image" {
		t.Errorf("imageName = %q, want 'my-custom-image'", imageName)
	}
}

func TestContainer_CacheDir(t *testing.T) {
	tmpDir := t.TempDir()
	cacheDir := filepath.Join(tmpDir, "cache")

	cfg := &ContainerConfig{
		CacheDir: cacheDir,
	}

	result := getCacheDir(cfg)
	if result != cacheDir {
		t.Errorf("cacheDir = %q, want %q", result, cacheDir)
	}
}

func TestContainer_EbuildNotFound(t *testing.T) {
	cfg := &ContainerConfig{
		Overlay:   "/tmp/overlay",
		ImageName: "larry-test",
	}

	stub := newRecRunner()
	err := TestContainer("/nonexistent/foo-1.0.0.ebuild", cfg, stub, false)
	if err == nil {
		t.Fatal("expected error for missing ebuild")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %q, want 'not found' in message", err)
	}
}

func TestContainer_BuildImage_ContainerfileMissing(t *testing.T) {
	stub := newRecRunner()
	_, err := buildImage("/nonexistent/Containerfile", "/tmp/overlay", "larry-test", stub)
	if err == nil {
		t.Fatal("expected error for missing Containerfile")
	}
	if !strings.Contains(err.Error(), "Containerfile") {
		t.Errorf("error = %q, want 'Containerfile' in message", err)
	}
	// Plan 38: the stale "larry container init" wording is gone; the message
	// names the real search paths instead.
	if strings.Contains(err.Error(), "larry container init") {
		t.Errorf("error = %q, must not reference the non-existent 'larry container init'", err.Error())
	}
	if !strings.Contains(err.Error(), "$LARRY_CONTAINERFILE") {
		t.Errorf("error = %q, want the real search paths in the hint", err.Error())
	}
}

func TestContainer_BuildImage_EmptyContainerfile(t *testing.T) {
	stub := newRecRunner()
	_, err := buildImage("", "/tmp/overlay", "larry-test", stub)
	if err == nil {
		t.Fatal("expected error when no Containerfile was found anywhere")
	}
	if !strings.Contains(err.Error(), "$LARRY_CONTAINERFILE") {
		t.Errorf("error = %q, want the search paths in the message", err.Error())
	}
}

// ---------------------------------------------------------------------------
// Runners for testing
// ---------------------------------------------------------------------------

type recRunner struct {
	calls [][]string
	fail  map[string]error
	out   map[string]string
}

func newRecRunner() *recRunner {
	return &recRunner{fail: make(map[string]error), out: make(map[string]string)}
}

func (r *recRunner) Run(name string, args ...string) error {
	key := strings.Join(append([]string{name}, args...), " ")
	r.calls = append(r.calls, append([]string{name}, args...))
	if err := r.fail[key]; err != nil {
		return err
	}
	return nil
}

// RunCapture implements the optional OutputRunner interface used by
// imageFresh and DetectGentooSyncSource.
func (r *recRunner) RunCapture(name string, args ...string) (string, error) {
	key := strings.Join(append([]string{name}, args...), " ")
	r.calls = append(r.calls, append([]string{name}, args...))
	if err := r.fail[key]; err != nil {
		return "", err
	}
	return r.out[key], nil
}

// markImageFresh stubs `podman image inspect --format json <name>`
// to report the image as existing with the given age relative to the real
// clock (used by callers that inject no clock of their own).
func (r *recRunner) markImageFresh(name string, age time.Duration) {
	r.setImageAge(name, age, time.Now())
}

// setImageAge is markImageFresh with an explicit reference time.
func (r *recRunner) setImageAge(name string, age time.Duration, ref time.Time) {
	r.fail[strings.Join([]string{"podman", "image", "exists", name}, " ")] = nil
	key := fmt.Sprintf("podman image inspect --format json %s", name)
	r.out[key] = fmt.Sprintf(`[{"Created":%q}]`, ref.Add(-age).UTC().Format(time.RFC3339Nano))
}

// isolateHostSyncSource keeps tests from touching the host's real
// /var/db/repos/gentoo and /etc/portage/repos.conf during sync-source
// detection (plan 38).
func isolateHostSyncSource(t *testing.T) {
	t.Helper()
	oldPath := GentooRepoPath
	GentooRepoPath = filepath.Join(t.TempDir(), "no-such-repo")
	t.Cleanup(func() { GentooRepoPath = oldPath })
	withReposConfDir(t)
}

func (r *recRunner) RunWithEnv(env []string, name string, args ...string) error {
	return r.Run(name, args...)
}

// ---------------------------------------------------------------------------
// --use: USE flags reach the container as -e USE=... (commas normalized)
// ---------------------------------------------------------------------------

func TestContainerArgs_UseFlags(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte("bennypowers"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	stub.fail["podman image exists larry-test"] = os.ErrNotExist

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
		UseFlags:  "cuda,rocm",
	}

	if err := TestContainer(ebuildPath, cfg, stub, false); err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	var runArgs []string
	for _, c := range stub.calls {
		if c[0] == "podman" && len(c) > 1 && c[1] == "run" {
			runArgs = c
			break
		}
	}
	if len(runArgs) == 0 {
		t.Fatalf("no podman run call recorded; calls = %v", stub.calls)
	}

	// -e USE=cuda rocm must appear before the image name.
	envIdx := indexOf(runArgs, "-e")
	if envIdx == -1 {
		t.Fatalf("no -e in podman args; runArgs = %v", runArgs)
	}
	if envIdx+1 >= len(runArgs) || runArgs[envIdx+1] != "USE=cuda rocm" {
		t.Errorf("-e value = %v, want USE=cuda rocm", runArgs[envIdx+1:])
	}
	imageIdx := indexOf(runArgs, "larry-test")
	if imageIdx == -1 || envIdx > imageIdx {
		t.Errorf("-e USE must precede image name; runArgs = %v", runArgs)
	}
}

func TestContainerArgs_NoUseFlagsNoEnv(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	overlay := tmpDir
	cacheDir := filepath.Join(tmpDir, "cache")
	if err := os.MkdirAll(filepath.Join(overlay, "profiles"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "profiles", "repo_name"), []byte("bennypowers"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	stub.fail["podman image exists larry-test"] = os.ErrNotExist

	cf := filepath.Join(tmpDir, "Containerfile.larry-test")
	if err := os.WriteFile(cf, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := &ContainerConfig{
		Overlay:   overlay,
		CacheDir:  cacheDir,
		ImageName: "larry-test",
	}

	if err := TestContainer(ebuildPath, cfg, stub, false); err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}

	for _, c := range stub.calls {
		if c[0] == "podman" && len(c) > 1 && c[1] == "run" {
			if indexOf(c, "-e") != -1 {
				t.Errorf("unexpected -e in podman args when UseFlags unset; args = %v", c)
			}
			return
		}
	}
	t.Fatalf("no podman run call recorded")
}

func indexOf(slice []string, want string) int {
	for i, s := range slice {
		if s == want {
			return i
		}
	}
	return -1
}

func TestGetUseEnvArgs_SpaceForm(t *testing.T) {
	got := getUseEnvArgs(&ContainerConfig{UseFlags: "cuda rocm"})
	want := []string{"-e", "USE=cuda rocm"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("getUseEnvArgs space form = %v, want %v", got, want)
	}
	got = getUseEnvArgs(&ContainerConfig{UseFlags: "  cuda   rocm  "})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("getUseEnvArgs whitespace collapse = %v, want %v", got, want)
	}
	if got := getUseEnvArgs(&ContainerConfig{}); got != nil {
		t.Errorf("getUseEnvArgs empty = %v, want nil", got)
	}
	if got := getUseEnvArgs(nil); got != nil {
		t.Errorf("getUseEnvArgs nil cfg = %v, want nil", got)
	}
}

// ---------------------------------------------------------------------------
// Plan 38 — freshness gate, EnsureImage, sync build-args, containerfile search
// ---------------------------------------------------------------------------

// buildFixtureOverlay creates an overlay with repo_name and a Containerfile.
func buildFixtureOverlay(t *testing.T) string {
	t.Helper()
	isolateHostSyncSource(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "profiles", "repo_name"), []byte("test-overlay"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Containerfile.larry-test"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestEnsureImage_FreshNoBuild(t *testing.T) {
	stub := newRecRunner()
	stub.markImageFresh("larry-test", time.Hour)

	if err := EnsureImage("larry-test", buildFixtureOverlay(t), false, stub, nil); err != nil {
		t.Fatalf("EnsureImage: %v", err)
	}
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			t.Fatalf("fresh image must not be rebuilt; calls = %v", stub.calls)
		}
	}
}

func TestEnsureImage_StaleRebuilds(t *testing.T) {
	overlay := buildFixtureOverlay(t)
	stub := newRecRunner()
	stub.markImageFresh("larry-test", 48*time.Hour)

	if err := EnsureImage("larry-test", overlay, false, stub, nil); err != nil {
		t.Fatalf("EnsureImage: %v", err)
	}
	var buildCall []string
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			buildCall = c
			break
		}
	}
	if len(buildCall) == 0 {
		t.Fatalf("stale image must be rebuilt; calls = %v", stub.calls)
	}
}

func TestEnsureImage_ForceRebuildsFreshImage(t *testing.T) {
	stub := newRecRunner()
	stub.markImageFresh("larry-test", time.Minute)

	if err := EnsureImage("larry-test", buildFixtureOverlay(t), true, stub, nil); err != nil {
		t.Fatalf("EnsureImage: %v", err)
	}
	foundBuild := false
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			foundBuild = true
			break
		}
	}
	if !foundBuild {
		t.Errorf("force must rebuild a fresh image; calls = %v", stub.calls)
	}
}

func TestEnsureImage_AbsentBuilds(t *testing.T) {
	stub := newRecRunner()
	stub.fail["podman image exists larry-test"] = fmt.Errorf("no such image")

	if err := EnsureImage("larry-test", buildFixtureOverlay(t), false, stub, nil); err != nil {
		t.Fatalf("EnsureImage: %v", err)
	}
	foundBuild := false
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			foundBuild = true
			break
		}
	}
	if !foundBuild {
		t.Errorf("absent image must be built; calls = %v", stub.calls)
	}
}

func TestEnsureImage_PassesHostSyncSourceAsBuildArgs(t *testing.T) {
	// A host git mirror of ::gentoo must reach podman build as build args.
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	overlay := buildFixtureOverlay(t)
	// Point detection at the fake mirror AFTER the fixture (which isolates
	// the real host paths).
	oldPath := GentooRepoPath
	GentooRepoPath = repo
	t.Cleanup(func() { GentooRepoPath = oldPath })

	stub := newRecRunner()
	stub.markImageFresh("larry-test", 48*time.Hour)
	stub.out[fmt.Sprintf("git -C %s remote get-url origin", repo)] = "git://10.0.0.5/gentoo"

	if err := EnsureImage("larry-test", overlay, false, stub, nil); err != nil {
		t.Fatalf("EnsureImage: %v", err)
	}
	var buildCall []string
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			buildCall = c
			break
		}
	}
	if len(buildCall) == 0 {
		t.Fatalf("no build call; calls = %v", stub.calls)
	}
	for _, want := range []string{"GENTOO_SYNC_TYPE=git", "GENTOO_SYNC_URI=git://10.0.0.5/gentoo"} {
		if !contains(buildCall, want) {
			t.Errorf("build call missing %q; call = %v", want, buildCall)
		}
	}
}

func TestEnsureImage_NoSyncSourceNoBuildArgs(t *testing.T) {
	oldPath := GentooRepoPath
	GentooRepoPath = filepath.Join(t.TempDir(), "no-such-repo")
	t.Cleanup(func() { GentooRepoPath = oldPath })
	withReposConfDir(t) // empty → fallback

	overlay := buildFixtureOverlay(t)
	stub := newRecRunner()
	stub.markImageFresh("larry-test", 48*time.Hour)

	if err := EnsureImage("larry-test", overlay, false, stub, nil); err != nil {
		t.Fatalf("EnsureImage: %v", err)
	}
	var buildCall []string
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			buildCall = c
			break
		}
	}
	if len(buildCall) == 0 {
		t.Fatalf("no build call; calls = %v", stub.calls)
	}
	for _, a := range buildCall {
		if strings.HasPrefix(a, "GENTOO_SYNC_") {
			t.Errorf("unexpected sync build arg %q without a detected host source; call = %v", a, buildCall)
		}
	}
}

// TestContainer rebuilds a stale image and reuses a fresh one (plan 38).
func TestContainer_RebuildsStaleImage(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "profiles", "repo_name"), []byte("bennypowers"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "Containerfile.larry-test"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	stub.markImageFresh("larry-test", 72*time.Hour) // 3 days old → stale

	cfg := &ContainerConfig{Overlay: tmpDir, CacheDir: filepath.Join(tmpDir, "cache"), ImageName: "larry-test"}
	if err := TestContainer(ebuildPath, cfg, stub, false); err != nil {
		t.Fatalf("TestContainer: %v", err)
	}
	foundBuild, foundRun := false, false
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			foundBuild = true
		}
		if len(c) > 1 && c[0] == "podman" && c[1] == "run" {
			foundRun = true
		}
	}
	if !foundBuild {
		t.Errorf("stale image must trigger a rebuild; calls = %v", stub.calls)
	}
	if !foundRun {
		t.Errorf("emerge run must still happen; calls = %v", stub.calls)
	}
}

func TestContainer_ReusesFreshImage(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "profiles", "repo_name"), []byte("bennypowers"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "Containerfile.larry-test"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}

	isolateHostSyncSource(t)

	stub := newRecRunner()
	stub.markImageFresh("larry-test", 30*time.Minute) // fresh

	cfg := &ContainerConfig{Overlay: tmpDir, CacheDir: filepath.Join(tmpDir, "cache"), ImageName: "larry-test"}
	if err := TestContainer(ebuildPath, cfg, stub, false); err != nil {
		t.Fatalf("TestContainer: %v", err)
	}
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			t.Fatalf("fresh image must not be rebuilt; calls = %v", stub.calls)
		}
	}
}

// ---------------------------------------------------------------------------
// findContainerfile — extended search (plan 38 section 6)
// ---------------------------------------------------------------------------

func TestFindContainerfile_EnvOverrideWins(t *testing.T) {
	overlay := t.TempDir()
	if err := os.WriteFile(filepath.Join(overlay, "Containerfile.larry-test"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// A file in the overlay too — the env override must still win.
	explicit := filepath.Join(t.TempDir(), "my-containerfile")
	if err := os.WriteFile(explicit, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LARRY_CONTAINERFILE", explicit)

	if got := findContainerfile(overlay); got != explicit {
		t.Errorf("findContainerfile = %q, want env override %q", got, explicit)
	}
}

func TestFindContainerfile_NextToExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("cannot resolve test binary: %v", err)
	}
	cfPath := filepath.Join(filepath.Dir(exe), "Containerfile.larry-test")
	if _, err := os.Stat(cfPath); err == nil {
		t.Skip("test binary dir already contains a Containerfile.larry-test")
	}
	if err := os.WriteFile(cfPath, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(cfPath) })

	if got := findContainerfile(t.TempDir()); got != cfPath {
		t.Errorf("findContainerfile = %q, want next to executable %q", got, cfPath)
	}
}

func TestFindContainerfile_InOverlay(t *testing.T) {
	overlay := t.TempDir()
	want := filepath.Join(overlay, "Containerfile.larry-test")
	if err := os.WriteFile(want, []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := findContainerfile(overlay); got != want {
		t.Errorf("findContainerfile = %q, want %q", got, want)
	}
}

func TestFindContainerfile_NotFound(t *testing.T) {
	if got := findContainerfile(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Errorf("findContainerfile = %q, want empty", got)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Plan 38 (fix) — host-git donor context + bare Containerfile fallback
// ---------------------------------------------------------------------------

func TestBuildImage_GitSyncUsesDonorContext(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on the test host")
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	overlay := buildFixtureOverlay(t)
	oldPath := GentooRepoPath
	GentooRepoPath = repo
	t.Cleanup(func() { GentooRepoPath = oldPath })

	stub := newRecRunner()
	stub.out[fmt.Sprintf("git -C %s remote get-url origin", repo)] = "git://10.0.0.5/gentoo"

	src, err := buildImage(filepath.Join(overlay, "Containerfile.larry-test"), overlay, "larry-test", stub)
	if err != nil {
		t.Fatalf("buildImage: %v", err)
	}
	if src.SyncType != "git" {
		t.Fatalf("src = %+v, want git", src)
	}
	var buildCall []string
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			buildCall = c
			break
		}
	}
	if len(buildCall) == 0 {
		t.Fatalf("no build call; calls = %v", stub.calls)
	}
	// The context is the argument after '-f <containerfile>'.
	fIdx := indexOf(buildCall, "-f")
	if fIdx == -1 || fIdx+2 > len(buildCall) {
		t.Fatalf("no -f in build call; call = %v", buildCall)
	}
	contextDir := buildCall[fIdx+2]
	if contextDir == overlay {
		t.Errorf("git sync must build from the donor context, not the overlay; call = %v", buildCall)
	}
	// The sync build args were forwarded (the donor contents are covered
	// by TestStageGitDonor; the dir is cleaned up when buildImage returns).
	for _, want := range []string{"GENTOO_SYNC_TYPE=git", "GENTOO_SYNC_URI=git://10.0.0.5/gentoo"} {
		if !contains(buildCall, want) {
			t.Errorf("build call missing %q; call = %v", want, buildCall)
		}
	}
}

func TestBuildImage_GitDonorDirRemoved(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on the test host")
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	overlay := buildFixtureOverlay(t)
	oldPath := GentooRepoPath
	GentooRepoPath = repo
	t.Cleanup(func() { GentooRepoPath = oldPath })

	stub := newRecRunner()
	stub.out[fmt.Sprintf("git -C %s remote get-url origin", repo)] = "git://10.0.0.5/gentoo"

	if _, err := buildImage(filepath.Join(overlay, "Containerfile.larry-test"), overlay, "larry-test", stub); err != nil {
		t.Fatalf("buildImage: %v", err)
	}
	var contextDir string
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			fIdx := indexOf(c, "-f")
			if fIdx >= 0 && fIdx+2 <= len(c)-1 {
				contextDir = c[fIdx+2]
			}
			break
		}
	}
	if contextDir == "" {
		t.Fatalf("no build context; calls = %v", stub.calls)
	}
	if _, err := os.Stat(contextDir); !os.IsNotExist(err) {
		t.Errorf("donor dir %q must be removed after the build", contextDir)
	}
}

func TestStageGitDonor(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on the test host")
	}
	dir, err := stageGitDonor()
	if err != nil {
		t.Fatalf("stageGitDonor: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	info, err := os.Stat(filepath.Join(dir, "host-git"))
	if err != nil {
		t.Fatalf("donor dir does not carry host-git: %v", err)
	}
	if info.Mode().Perm()&0100 == 0 {
		t.Errorf("host-git must be executable, mode = %v", info.Mode())
	}
	// It must be the resolved real binary (same size).
	gitBin, err := findGitBinary()
	if err == nil {
		binInfo, err := os.Stat(gitBin)
		if err == nil && info.Size() != binInfo.Size() {
			t.Errorf("host-git size = %d, want %d (size of %s)", info.Size(), binInfo.Size(), gitBin)
		}
	}
}

func TestStageGitDonor_SkipsScriptWrappers(t *testing.T) {
	realBin, err := findGitBinary()
	if err != nil {
		t.Skip("no git binary on the test host")
	}
	// A wrapper script earlier in PATH must be skipped.
	wrapDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wrapDir, "git"),
		[]byte("#!/bin/sh\nexec /usr/bin/git \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapDir+string(os.PathListSeparator)+filepath.Dir(realBin)+string(os.PathListSeparator)+os.Getenv("PATH"))

	dir, err := stageGitDonor()
	if err != nil {
		t.Fatalf("stageGitDonor: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	data, err := os.ReadFile(filepath.Join(dir, "host-git"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(data), "#!") {
		t.Error("donor is a script wrapper — the real binary must win over PATH scripts")
	}
}

func TestFindGitBinary_NotAFound(t *testing.T) {
	// A PATH with only a script wrapper.
	wrapDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wrapDir, "git"),
		[]byte("#!/bin/sh\nexec /usr/bin/git\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", wrapDir)

	if got, err := findGitBinary(); err == nil {
		t.Errorf("findGitBinary = %q, want error (only a script wrapper on PATH)", got)
	}
}

func TestBuildImage_RsyncSyncKeepsOverlayContext(t *testing.T) {
	overlay := buildFixtureOverlay(t)
	dir := withReposConfDir(t) // after the fixture: it must win
	if err := os.WriteFile(filepath.Join(dir, "gentoo.conf"),
		[]byte("[gentoo]\nsync-type = rsync\nsync-uri = rsync://mirror.example.com/gentoo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	oldPath := GentooRepoPath
	GentooRepoPath = filepath.Join(t.TempDir(), "no-such-repo")
	t.Cleanup(func() { GentooRepoPath = oldPath })

	stub := newRecRunner()
	src, err := buildImage(filepath.Join(overlay, "Containerfile.larry-test"), overlay, "larry-test", stub)
	if err != nil {
		t.Fatalf("buildImage: %v", err)
	}
	if src.SyncType != "rsync" {
		t.Fatalf("src = %+v, want rsync", src)
	}
	var buildCall []string
	for _, c := range stub.calls {
		if len(c) > 1 && c[0] == "podman" && c[1] == "build" {
			buildCall = c
			break
		}
	}
	if len(buildCall) == 0 {
		t.Fatalf("no build call; calls = %v", stub.calls)
	}
	fIdx := indexOf(buildCall, "-f")
	if fIdx == -1 || fIdx+2 > len(buildCall)-1 {
		t.Fatalf("no -f in build call; call = %v", buildCall)
	}
	if got := buildCall[fIdx+2]; got != overlay {
		t.Errorf("rsync build context = %q, want the overlay %q (D6)", got, overlay)
	}
	// rsync sources are forwarded too (the host's rsync mirror may beat
	// the public stage3 default).
	for _, want := range []string{"GENTOO_SYNC_TYPE=rsync", "GENTOO_SYNC_URI=rsync://mirror.example.com/gentoo"} {
		if !contains(buildCall, want) {
			t.Errorf("build call missing %q; call = %v", want, buildCall)
		}
	}
}

func TestFindContainerfile_BareContainerfileFallback(t *testing.T) {
	// The reference overlay names its test image file 'Containerfile'.
	overlay := t.TempDir()
	if err := os.WriteFile(filepath.Join(overlay, "Containerfile"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got := findContainerfile(overlay)
	if got != filepath.Join(overlay, "Containerfile") {
		t.Errorf("findContainerfile = %q, want the overlay's bare Containerfile", got)
	}
}

func TestFindContainerfile_LarryNameBeatsBareContainerfile(t *testing.T) {
	// The larry-specific name wins even when a bare Containerfile sits
	// closer in the search order (cwd before overlay).
	overlay := t.TempDir()
	if err := os.WriteFile(filepath.Join(overlay, "Containerfile.larry-test"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	wd, err := os.MkdirTemp("", "larry-cwd-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(wd) }()
	if err := os.Chdir(wd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	if err := os.WriteFile(filepath.Join(wd, "Containerfile"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}

	got := findContainerfile(overlay)
	if got != filepath.Join(overlay, "Containerfile.larry-test") {
		t.Errorf("findContainerfile = %q, want the overlay's Containerfile.larry-test (name beats location)", got)
	}
}

func TestFindContainerfile_EnvOverrideMissingIsFatal(t *testing.T) {
	// An explicit override pointing at a missing file must not silently
	// fall back to some other Containerfile.
	overlay := t.TempDir()
	if err := os.WriteFile(filepath.Join(overlay, "Containerfile.larry-test"), []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LARRY_CONTAINERFILE", filepath.Join(t.TempDir(), "does-not-exist"))

	if got := findContainerfile(overlay); got != "" {
		t.Errorf("findContainerfile = %q, want empty (missing explicit override must not fall back)", got)
	}
}

// ---------------------------------------------------------------------------
// Plan 47 T1 — the pretend block writes to the configured writer, never
// bare os.Stdout.
// ---------------------------------------------------------------------------

func TestContainerPretend_WritesToConfiguredWriter(t *testing.T) {
	tmpDir := t.TempDir()
	ebuildPath := filepath.Join(tmpDir, "dev-util", "javy", "javy-9.1.0.ebuild")
	if err := os.MkdirAll(filepath.Dir(ebuildPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "profiles", "repo_name"), []byte("bennypowers"), 0644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	stub := newRecRunner()
	cfg := &ContainerConfig{
		Overlay:   tmpDir,
		CacheDir:  filepath.Join(tmpDir, "cache"),
		ImageName: "larry-test",
		Stdout:    &buf,
	}

	// Prove os.Stdout is untouched: swap in a pipe and require zero bytes.
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w

	err = TestContainer(ebuildPath, cfg, stub, true)

	_ = w.Close()
	os.Stdout = origStdout
	leaked, _ := io.ReadAll(r)

	if err != nil {
		t.Fatalf("TestContainer failed: %v", err)
	}
	if len(stub.calls) != 0 {
		t.Errorf("pretend mode recorded %d calls, expected 0; calls = %v", len(stub.calls), stub.calls)
	}
	if len(leaked) != 0 {
		t.Errorf("pretend output leaked to os.Stdout: %q", leaked)
	}
	got := buf.String()
	if !strings.Contains(got, "Would run:") {
		t.Errorf("configured writer = %q, want 'Would run:' block", got)
	}
	if !strings.Contains(got, "--pretend") {
		t.Errorf("configured writer = %q, want '--pretend' in the command", got)
	}
}
