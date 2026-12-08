package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/prepare"
	"bennypowers.dev/larry/internal/test"
)

// Plan 41 T3 — bump --verify-compile: after prepare, run the local compile
// phases on the new ebuild; a failure aborts the bump before commit.

func TestVerifyCompileEbuild_RunsCompilePhases(t *testing.T) {
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	t.Cleanup(func() { test.TestRunnerForTest = nil })

	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "dev-util", "javy")
	if err := os.MkdirAll(pkgDir, 0755); err != nil {
		t.Fatal(err)
	}
	ebuildPath := filepath.Join(pkgDir, "javy-9.2.0.ebuild")
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatal(err)
	}

	pcfg := &prepare.PrepareConfig{
		Distdir: t.TempDir(),
		Overlay: dir,
	}
	if err := verifyCompileEbuild(ebuildPath, pcfg); err != nil {
		t.Fatalf("verifyCompileEbuild: %v", err)
	}

	if len(runner.RunWithEnvCalls) != 1 {
		t.Fatalf("expected 1 ebuild run, got %d (%v)", len(runner.RunWithEnvCalls), runner.RunCalls)
	}
	call := runner.RunWithEnvCalls[0]
	if !strings.Contains(call, "javy-9.2.0.ebuild") {
		t.Errorf("call missing ebuild path: %q", call)
	}
	for _, phase := range []string{"clean", "fetch", "unpack", "compile"} {
		if !strings.Contains(call, " "+phase) {
			t.Errorf("call missing phase %q: %q", phase, call)
		}
	}
	if strings.Contains(call, "install") {
		t.Errorf("verify-compile must not install: %q", call)
	}
}

func TestVerifyCompileEbuild_PropagatesFailure(t *testing.T) {
	boom := fmt.Errorf("compile exploded")
	runner := &cmdStubRunner{Err: boom}
	test.TestRunnerForTest = runner
	t.Cleanup(func() { test.TestRunnerForTest = nil })

	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "dev-util", "javy")
	if err := os.MkdirAll(pkgDir, 0755); err != nil {
		t.Fatal(err)
	}
	ebuildPath := filepath.Join(pkgDir, "javy-9.2.0.ebuild")
	if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
		t.Fatal(err)
	}

	pcfg := &prepare.PrepareConfig{Distdir: t.TempDir(), Overlay: dir}
	err := verifyCompileEbuild(ebuildPath, pcfg)
	if err == nil {
		t.Fatal("expected the compile failure to propagate")
	}
	if !strings.Contains(err.Error(), "compile exploded") {
		t.Errorf("error lost the runner failure: %v", err)
	}
}

func TestBumpVerifyCompileFlagRegistered(t *testing.T) {
	// Inspect the flagset directly: running `bump --help` through execCmd
	// would leak cobra's help flag value into later in-process tests.
	f := bumpCmd.Flags().Lookup("verify-compile")
	if f == nil {
		t.Fatal("bump has no --verify-compile flag")
	}
	if f.Value.Type() != "bool" {
		t.Errorf("--verify-compile type = %q, want bool", f.Value.Type())
	}
}
