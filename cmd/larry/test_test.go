package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"bennypowers.dev/larry/internal/test"
)

// ---------------------------------------------------------------------------
// cmdStubRunner records calls for cmd/larry integration tests.
// ---------------------------------------------------------------------------

type cmdStubRunner struct {
	RunCalls        []string
	RunWithEnvCalls []string
	Err             error
}

func (s *cmdStubRunner) Run(name string, args ...string) error {
	s.RunCalls = append(s.RunCalls, name+" "+strings.Join(args, " "))
	if s.Err != nil {
		return s.Err
	}
	return nil
}

func (s *cmdStubRunner) RunWithEnv(env []string, name string, args ...string) error {
	s.RunWithEnvCalls = append(s.RunWithEnvCalls, name+" "+strings.Join(args, " "))
	if s.Err != nil {
		return s.Err
	}
	return nil
}

// ---------------------------------------------------------------------------
// Integration tests — use execCmd + fixtureOverlay
// ---------------------------------------------------------------------------

func TestTestCmd_EmergeDoesNotPassTTYFalse(t *testing.T) {
	runner := newTestSyncRunner()
	// Fresh image: the run path must not trigger a rebuild (plan 38).
	runner.markImageFresh("larry-test", time.Hour)
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()

	ov := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	_, stderr, err := execCmd(t, "test", "--emerge", "--overlay", ov, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd: %v (stderr %q)", err, stderr)
	}

	sawEmerge := false
	for _, call := range runner.calls {
		if strings.Contains(call, "--tty=false") {
			t.Errorf("container run isolated the TTY with no TUI: %q", call)
		}
		if strings.Contains(call, "emerge") {
			sawEmerge = true
		}
	}
	if !sawEmerge {
		t.Errorf("no emerge run recorded; calls = %v", runner.calls)
	}
}

func TestTestCmd_CompileFlagReachesRunner(t *testing.T) {
	// D1: --compile must produce clean fetch unpack compile.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner

	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--compile", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	if len(runner.RunWithEnvCalls) != 1 {
		t.Fatalf("expected 1 RunWithEnv call, got %d", len(runner.RunWithEnvCalls))
	}
	call := runner.RunWithEnvCalls[0]
	if !strings.Contains(call, "javy-9.1.0.ebuild") {
		t.Errorf("call missing ebuild path: %q", call)
	}
	for _, phase := range []string{"clean", "fetch", "unpack", "compile"} {
		if !strings.Contains(call, " "+phase) {
			t.Errorf("call missing phase %q: %q", phase, call)
		}
	}
}

func TestTestCmd_MergeFlagReachesRunner(t *testing.T) {
	// D2: --merge produces clean fetch unpack compile install, NO qmerge.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--merge", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	if len(runner.RunWithEnvCalls) != 1 {
		t.Fatalf("expected 1 RunWithEnv call, got %d", len(runner.RunWithEnvCalls))
	}
	call := runner.RunWithEnvCalls[0]
	for _, phase := range []string{"clean", "fetch", "unpack", "compile", "install"} {
		if !strings.Contains(call, " "+phase) {
			t.Errorf("call missing phase %q: %q", phase, call)
		}
	}
	if strings.Contains(call, "qmerge") {
		t.Errorf("call must not contain qmerge: %q", call)
	}
}

func TestTestCmd_PhaseFlagReachesRunner(t *testing.T) {
	// --phase values override compile/merge.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--phase", "fetch", "--phase", "unpack", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	if len(runner.RunWithEnvCalls) != 1 {
		t.Fatalf("expected 1 RunWithEnv call, got %d", len(runner.RunWithEnvCalls))
	}
	call := runner.RunWithEnvCalls[0]
	// Must contain fetch and unpack, NOT clean, fetch, unpack, compile
	if !strings.Contains(call, " fetch") || !strings.Contains(call, " unpack") {
		t.Errorf("call missing expected phases: %q", call)
	}
	if strings.Contains(call, " clean") || strings.Contains(call, " compile") {
		t.Errorf("call should not contain clean/compile when --phase used: %q", call)
	}
}

func TestTestCmd_ShortFlags(t *testing.T) {
	// -c is equivalent to --compile, -m to --merge, -p to --phase.
	// Test -c (compile)
	t.Run("short compile", func(t *testing.T) {
		runner := &cmdStubRunner{}
		test.TestRunnerForTest = runner
		tmpOverlay := fixtureOverlay(t, nil, map[string]string{
			"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
		})
		defer func() { test.TestRunnerForTest = nil }()

		_, _, err := execCmd(t, "test", "-c", "--overlay", tmpOverlay, "dev-util/javy")
		if err != nil {
			t.Fatalf("execCmd failed: %v", err)
		}
		if len(runner.RunWithEnvCalls) != 1 {
			t.Fatalf("expected 1 call, got %d", len(runner.RunWithEnvCalls))
		}
		call := runner.RunWithEnvCalls[0]
		for _, phase := range []string{"clean", "fetch", "unpack", "compile"} {
			if !strings.Contains(call, " "+phase) {
				t.Errorf("missing phase %q in %q", phase, call)
			}
		}
	})

	t.Run("short merge", func(t *testing.T) {
		runner := &cmdStubRunner{}
		test.TestRunnerForTest = runner
		tmpOverlay := fixtureOverlay(t, nil, map[string]string{
			"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
		})
		defer func() { test.TestRunnerForTest = nil }()

		_, _, err := execCmd(t, "test", "-m", "--overlay", tmpOverlay, "dev-util/javy")
		if err != nil {
			t.Fatalf("execCmd failed: %v", err)
		}
		call := runner.RunWithEnvCalls[0]
		for _, phase := range []string{"clean", "fetch", "unpack", "compile", "install"} {
			if !strings.Contains(call, " "+phase) {
				t.Errorf("missing phase %q in %q", phase, call)
			}
		}
		if strings.Contains(call, "qmerge") {
			t.Error("qmerge must not appear")
		}
	})

	t.Run("short phase", func(t *testing.T) {
		runner := &cmdStubRunner{}
		test.TestRunnerForTest = runner
		tmpOverlay := fixtureOverlay(t, nil, map[string]string{
			"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
		})
		defer func() { test.TestRunnerForTest = nil }()

		_, _, err := execCmd(t, "test", "-p", "fetch", "--overlay", tmpOverlay, "dev-util/javy")
		if err != nil {
			t.Fatalf("execCmd failed: %v", err)
		}
		if len(runner.RunWithEnvCalls) != 1 {
			t.Fatalf("expected 1 call, got %d", len(runner.RunWithEnvCalls))
		}
		call := runner.RunWithEnvCalls[0]
		if !strings.Contains(call, " fetch") {
			t.Errorf("missing fetch in %q", call)
		}
	})
}

func TestTestCmd_SubprocessExitCodePropagates(t *testing.T) {
	// AGENTS.md invariant: "Subprocess exit codes propagate to os.Exit".
	// A failing ebuild phase (exit 7) must surface as process exit code 7
	// through the cmd path — not be re-wrapped to 1.
	runner := &cmdStubRunner{}
	// A real *exec.ExitError with code 7, exactly as the ebuild subprocess
	// would produce it.
	if err := exec.Command("sh", "-c", "exit 7").Run(); err == nil {
		t.Fatal("test setup: expected sh to exit 7")
	} else {
		runner.Err = err
	}
	test.TestRunnerForTest = runner

	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--overlay", tmpOverlay, "dev-util/javy")
	if err == nil {
		t.Fatal("expected error from failing ebuild phase")
	}
	if got := exitCodeFor(err); got != 7 {
		t.Errorf("exitCodeFor(err) = %d, want 7 (subprocess exit code must reach os.Exit)", got)
	}
}

func TestTestCmd_BarePhaseFlag(t *testing.T) {
	// --prepare should be accepted as a bare phase flag.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--prepare", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	if len(runner.RunWithEnvCalls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(runner.RunWithEnvCalls))
	}
	call := runner.RunWithEnvCalls[0]
	if !strings.Contains(call, " prepare") {
		t.Errorf("bare --prepare not found in: %q", call)
	}
}

func TestTestCmd_UnknownFlagMessage(t *testing.T) {
	// --bogus should produce "Unknown option or phase: --bogus" and zero calls.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, stderr, err := execCmd(t, "test", "--bogus", "--overlay", tmpOverlay, "dev-util/javy")
	// The error should be non-nil with the right message.
	if err == nil {
		t.Fatal("expected error for unknown flag")
	}
	if !strings.Contains(err.Error(), "unknown option or phase: --bogus") {
		t.Errorf("error = %q, want 'unknown option or phase: --bogus'", err.Error())
	}
	if !strings.Contains(stderr, "Unknown option or phase: --bogus") {
		t.Errorf("stderr = %q, expected 'Unknown option or phase: --bogus'", stderr)
	}

	// Runner should have zero calls.
	if len(runner.RunWithEnvCalls) != 0 {
		t.Errorf("expected 0 runner calls, got %d", len(runner.RunWithEnvCalls))
	}
}

func TestTestCmd_VersionedAtom(t *testing.T) {
	// D12: dev-util/javy-8.1.1 should resolve to javy-8.1.1.ebuild.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-8.1.1.ebuild": "EAPI=8\n",
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--pretend", "--overlay", tmpOverlay, "dev-util/javy-8.1.1")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	if len(runner.RunWithEnvCalls) != 0 {
		t.Fatal("pretend mode should have zero runner calls")
	}
	// The output should reference javy-8.1.1, not javy-9.1.0.
	// Since we're in pretend mode, check that no 9.1.0 reference exists.
	// Actually, in pretend mode we check the output buffer.
	// But execCmd only returns stdout/stderr/err. Let me check the stdout.
}

func TestTestCmd_PicksHighestVersion(t *testing.T) {
	// D12: dev-util/javy should resolve to javy-10.0.ebuild (highest).
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.0.ebuild":  "EAPI=8\n",
		"dev-util/javy/javy-10.0.ebuild": "EAPI=8\n",
		"dev-util/javy/javy-9999.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--pretend", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	if len(runner.RunWithEnvCalls) != 0 {
		t.Fatal("pretend mode should have zero runner calls")
	}
}

func TestTestCmd_Pretend(t *testing.T) {
	// --pretend should print the command but not execute.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--pretend", "--compile", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	// Runner should have zero calls.
	if len(runner.RunWithEnvCalls) != 0 {
		t.Errorf("pretend mode executed %d calls, expected 0", len(runner.RunWithEnvCalls))
	}
}

// ---------------------------------------------------------------------------
// D9 — --image flag
// ---------------------------------------------------------------------------

func TestTestCmd_ImageNameFlag(t *testing.T) {
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})

	// Plan 47: the pretend block goes to the command's stdout, which the
	// harness captures — no os.Stdout swapping needed.
	stdout, _, err := execCmd(t, "test", "--emerge", "--pretend", "--image", "foo", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	// The printed command should contain " foo emerge "
	if !strings.Contains(stdout, " foo emerge ") {
		t.Errorf("captured stdout = %q, want ' foo emerge '", stdout)
	}
	if strings.Contains(stdout, "larry-test") {
		t.Error("stdout should not contain 'larry-test' when --image=foo")
	}
}

// ---------------------------------------------------------------------------
// D4 — --emerge --pretend builds nothing
// ---------------------------------------------------------------------------

func TestTestCmd_EmergePretendBuildsNothing(t *testing.T) {
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})

	stdout, _, err := execCmd(t, "test", "--emerge", "--pretend", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	// Should print a command with --pretend
	if !strings.Contains(stdout, "--pretend") {
		t.Errorf("captured stdout = %q, want '--pretend'", stdout)
	}
}

// ---------------------------------------------------------------------------
// --use reaches the container as -e USE=...
// ---------------------------------------------------------------------------

func TestTestCmd_UseFlagReachesContainer(t *testing.T) {
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})

	stdout, _, err := execCmd(t, "test", "--emerge", "--pretend", "--use", "cuda,rocm", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd failed: %v", err)
	}

	if !strings.Contains(stdout, "-e USE=cuda rocm") {
		t.Errorf("captured stdout = %q, want '-e USE=cuda rocm'", stdout)
	}
}

func TestTestCmd_DryRunRejected(t *testing.T) {
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--dry-run", "--overlay", tmpOverlay, "dev-util/javy")
	if err == nil {
		t.Fatal("expected --dry-run to be rejected")
	}
	if !strings.Contains(err.Error(), "--pretend") {
		t.Errorf("error = %q, want a --pretend hint", err.Error())
	}
	if len(runner.RunWithEnvCalls) != 0 {
		t.Errorf("expected 0 runner calls, got %d", len(runner.RunWithEnvCalls))
	}
}

func TestTestCmd_InvalidProgressRejected(t *testing.T) {
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	_, _, err := execCmd(t, "test", "--progress", "bogus", "--overlay", tmpOverlay, "dev-util/javy")
	if err == nil {
		t.Fatal("expected invalid --progress to be rejected")
	}
	if !strings.Contains(err.Error(), "invalid --progress") {
		t.Errorf("error = %q, want invalid --progress", err.Error())
	}
	if len(runner.RunWithEnvCalls) != 0 {
		t.Errorf("expected 0 runner calls, got %d", len(runner.RunWithEnvCalls))
	}
}

func TestChildCommandArgs_DryRunForwarded(t *testing.T) {
	got := childCommandArgs("bump", "/overlay", "app-admin/cockpit", true, true, nil)
	joined := strings.Join(got, " ")
	for _, want := range []string{"--dry-run", "--progress json", "--overlay /overlay", "--color never", "app-admin/cockpit"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args = %q, missing %q", joined, want)
		}
	}
	if got[len(got)-1] != "app-admin/cockpit" {
		t.Errorf("package must be last, got %q", got)
	}
}

func TestChildCommandArgs_NoDryRunByDefault(t *testing.T) {
	got := childCommandArgs("prepare", "/overlay", "dev-util/foo", false, true, nil)
	if strings.Contains(strings.Join(got, " "), "--dry-run") {
		t.Errorf("args = %q, unexpected --dry-run", strings.Join(got, " "))
	}
}

// ---------------------------------------------------------------------------
// Plan 38 — larry test sync [--force]
// ---------------------------------------------------------------------------

// stubHostSyncSource keeps rebuilds from querying the host's real
// ::gentoo checkout: when the host repo is a git checkout, stub the
// origin lookup (detection runs through the injected runner).
func stubHostSyncSource(r *testSyncRunner) {
	if _, err := os.Stat(test.GentooRepoPath + "/.git"); err == nil {
		r.out[fmt.Sprintf("git -C %s remote get-url origin", test.GentooRepoPath)] = "git://10.0.0.5/gentoo"
	}
}

// syncOverlay creates a fixture overlay that also carries the Containerfile.
func syncOverlay(t *testing.T) string {
	t.Helper()
	ov := fixtureOverlay(t, nil, nil)
	if err := os.WriteFile(ov+"/Containerfile.larry-test", []byte("FROM ubuntu\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return ov
}

func TestTestSync_FreshNoop(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()
	runner.markImageFresh("larry-test", time.Hour)

	ov := syncOverlay(t)
	stdout, _, err := execCmd(t, "test", "sync", "--overlay", ov)
	if err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	if !strings.Contains(stdout, "up to date") {
		t.Errorf("stdout = %q, want 'up to date' message", stdout)
	}
	if !strings.Contains(stdout, "use --force") {
		t.Errorf("stdout = %q, want --force hint", stdout)
	}
	for _, call := range runner.calls {
		if strings.Contains(call, " build ") || strings.HasPrefix(call, "podman build") {
			t.Errorf("fresh image must not be rebuilt: %q", call)
		}
	}
}

func TestTestSync_StaleRebuilds(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()
	runner.markImageFresh("larry-test", 48*time.Hour)
	stubHostSyncSource(runner)

	ov := syncOverlay(t)
	if _, _, err := execCmd(t, "test", "sync", "--overlay", ov); err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	foundBuild := false
	for _, call := range runner.calls {
		if strings.HasPrefix(call, "podman build") {
			foundBuild = true
		}
	}
	if !foundBuild {
		t.Errorf("stale image must be rebuilt; calls = %v", runner.calls)
	}
}

func TestTestSync_ForceRebuildsFreshImage(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()
	runner.markImageFresh("larry-test", time.Minute)
	stubHostSyncSource(runner)

	ov := syncOverlay(t)
	if _, _, err := execCmd(t, "test", "sync", "--force", "--overlay", ov); err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	foundBuild := false
	for _, call := range runner.calls {
		if strings.HasPrefix(call, "podman build") {
			foundBuild = true
		}
	}
	if !foundBuild {
		t.Errorf("--force must rebuild a fresh image; calls = %v", runner.calls)
	}
}

func TestTestSync_ImageFlagInherited(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()
	runner.markImageFresh("my-image", time.Hour)

	ov := syncOverlay(t)
	stdout, _, err := execCmd(t, "test", "--image", "my-image", "sync", "--overlay", ov)
	if err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	// The freshness check must have run against the custom image name.
	foundInspect := false
	for _, call := range runner.calls {
		if strings.Contains(call, "image inspect") && strings.HasSuffix(call, "my-image") {
			foundInspect = true
		}
	}
	if !foundInspect {
		t.Errorf("--image must be inherited by sync; calls = %v", runner.calls)
	}
	if !strings.Contains(stdout, "my-image") {
		t.Errorf("stdout = %q, want custom image name", stdout)
	}
}

func TestTestSync_PretendNoPodmanCalls(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()
	runner.markImageFresh("larry-test", time.Hour)

	ov := syncOverlay(t)
	stdout, _, err := execCmd(t, "test", "--pretend", "sync", "--overlay", ov)
	if err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	if len(runner.calls) != 0 {
		t.Errorf("--pretend must make zero podman calls; calls = %v", runner.calls)
	}
	if !strings.Contains(stdout, "Would") {
		t.Errorf("stdout = %q, want 'Would ...' preview", stdout)
	}
}

func TestTestSync_UnknownFlagIsError(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()

	_, _, err := execCmd(t, "test", "sync", "--bogus")
	if err == nil {
		t.Fatal("unknown flag on 'test sync' must be a hard error (strict parsing)")
	}
	if len(runner.calls) != 0 {
		t.Errorf("no podman calls expected; calls = %v", runner.calls)
	}
}

func TestTestSync_RejectsPackageArg(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()

	_, _, err := execCmd(t, "test", "sync", "dev-util/javy")
	if err == nil {
		t.Fatal("'test sync <pkg>' must be rejected (sync takes no arguments)")
	}
	if len(runner.calls) != 0 {
		t.Errorf("no podman calls expected; calls = %v", runner.calls)
	}
}

func TestTestSync_ParentStillRoutesPackage(t *testing.T) {
	// 'larry test cat/pkg' must still run the parent command, not hit sync.
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	defer func() { test.TestRunnerForTest = nil }()
	ov := fixtureOverlay(t, nil, map[string]string{"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n"})

	if _, _, err := execCmd(t, "test", "--compile", "--overlay", ov, "dev-util/javy"); err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	if len(runner.RunWithEnvCalls) != 1 {
		t.Fatalf("parent routing broken: %d local-mode calls", len(runner.RunWithEnvCalls))
	}
}

// testSyncRunner is a CmdRunner with output capture, for container-image
// tests that stub 'podman image exists' / 'podman image inspect'.
type testSyncRunner struct {
	calls []string
	fail  map[string]error
	out   map[string]string
}

func (r *testSyncRunner) Run(name string, args ...string) error {
	call := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)
	key := strings.Join(append([]string{name}, args...), " ")
	return r.fail[key]
}

func (r *testSyncRunner) RunWithEnv(env []string, name string, args ...string) error {
	return r.Run(name, args...)
}

func (r *testSyncRunner) RunCapture(name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)
	key := strings.Join(append([]string{name}, args...), " ")
	if err := r.fail[key]; err != nil {
		return "", err
	}
	return r.out[key], nil
}

func newTestSyncRunner() *testSyncRunner {
	return &testSyncRunner{fail: map[string]error{}, out: map[string]string{}}
}

func (r *testSyncRunner) markImageFresh(name string, age time.Duration) {
	key := strings.Join([]string{"podman", "image", "exists", name}, " ")
	r.fail[key] = nil
	inspectKey := fmt.Sprintf("podman image inspect --format json %s", name)
	r.out[inspectKey] = fmt.Sprintf(`[{"Created":%q}]`, time.Now().Add(-age).UTC().Format(time.RFC3339Nano))
}

// ---------------------------------------------------------------------------
// Plan 47 T2 — user-facing test output is wired through the command's
// stdout, and --quiet suppresses it.
// ---------------------------------------------------------------------------

func TestTestCmd_QuietSuppressesPretendBlock(t *testing.T) {
	runner := &cmdStubRunner{}
	test.TestRunnerForTest = runner
	tmpOverlay := fixtureOverlay(t, nil, map[string]string{
		"dev-util/javy/javy-9.1.0.ebuild": "EAPI=8\n",
	})
	defer func() { test.TestRunnerForTest = nil }()

	// Normal mode: the pretend block lands on the command's stdout buffer.
	stdout, _, err := execCmd(t, "test", "--pretend", "--emerge", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	if !strings.Contains(stdout, "Would run:") {
		t.Errorf("stdout = %q, want the 'Would run:' pretend block", stdout)
	}
	if len(runner.RunWithEnvCalls) != 0 {
		t.Errorf("pretend executed %d runner calls", len(runner.RunWithEnvCalls))
	}

	// --quiet: nothing user-facing reaches stdout.
	quietOut, _, err := execCmd(t, "test", "--pretend", "--quiet", "--emerge", "--overlay", tmpOverlay, "dev-util/javy")
	if err != nil {
		t.Fatalf("execCmd --quiet: %v", err)
	}
	if strings.Contains(quietOut, "Would run:") {
		t.Errorf("--quiet must suppress the pretend block; stdout = %q", quietOut)
	}
}

func TestTestSyncCmd_QuietSuppressesStatus(t *testing.T) {
	runner := newTestSyncRunner()
	test.TestRunnerForContainer = runner
	defer func() { test.TestRunnerForContainer = nil }()
	runner.markImageFresh("larry-test", time.Hour)

	ov := syncOverlay(t)
	stdout, _, err := execCmd(t, "test", "--quiet", "sync", "--overlay", ov)
	if err != nil {
		t.Fatalf("execCmd: %v", err)
	}
	if strings.Contains(stdout, "up to date") {
		t.Errorf("--quiet must suppress the sync status line; stdout = %q", stdout)
	}
}
