package main

// Plan 45 T5 — a commit-step failure must leave the worktree clean for a
// single bump: the snapshot taken before any mutation is rolled back, so
// the old ebuild is restored and the new ebuild (and any prepare mutation)
// is gone — the same treatment multi-bump already gives.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/git"
	"bennypowers.dev/larry/internal/prepare"
)

// initCommit makes the first commit in a fixture overlay so HEAD exists
// (rollback checks paths out of HEAD).
func initCommit(t *testing.T, dir string) {
	t.Helper()
	repo, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Commit("initial"); err != nil {
		t.Fatal(err)
	}
}

func TestBump_CommitFailure_RollsBackWorktree(t *testing.T) {
	// findManifestRunner resolves the manifest binary via exec.LookPath even
	// when ManifestRunner is stubbed; skip where neither is installed.
	if _, err := exec.LookPath("pkgdev"); err != nil {
		if _, err2 := exec.LookPath("ebuild"); err2 != nil {
			t.Skip("neither pkgdev nor ebuild on PATH")
		}
	}

	ov := fixtureOverlay(t, nil, map[string]string{
		"dev-util/alpha/alpha-1.0.ebuild": "EAPI=8\n",
	})
	initCommit(t, ov)

	// Stub the manifest runner: the pipeline must not exec pkgdev.
	origManifest := prepare.ManifestRunner
	prepare.ManifestRunner = func(string, []string, string, []string) error { return nil }
	t.Cleanup(func() { prepare.ManifestRunner = origManifest })

	// Inject a commit failure at the commit step (per-invocation seam —
	// no package-level mutable state).
	_, _, err := execCmdWithSeams(t, cliSeams{
		commitPkgDir: func(*git.Repo, string, string) (string, error) {
			return "", errors.New("commit exploded")
		},
	}, "bump", "dev-util/alpha",
		"--overlay", ov, "--distdir", t.TempDir(),
		"--version", "2.0", "--quiet")
	if err == nil {
		t.Fatal("expected the commit failure to propagate")
	}
	if !strings.Contains(err.Error(), "commit exploded") {
		t.Errorf("error = %v, want it to carry the commit failure", err)
	}

	// The worktree must be clean again: no leftovers under dev-util/.
	repo, err := git.Open(ov)
	if err != nil {
		t.Fatal(err)
	}
	st, err := repo.Status()
	if err != nil {
		t.Fatal(err)
	}
	for path, fileStatus := range st {
		if strings.HasPrefix(path, "dev-util/") {
			t.Errorf("worktree left dirty after commit failure: %s (%v)", path, fileStatus.Worktree)
		}
	}

	// Old ebuild restored byte-identical; new ebuild gone.
	oldPath := filepath.Join(ov, "dev-util", "alpha", "alpha-1.0.ebuild")
	data, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatalf("old ebuild not restored: %v", err)
	}
	if string(data) != "EAPI=8\n" {
		t.Errorf("old ebuild content = %q, want the committed original", data)
	}
	if _, err := os.Stat(filepath.Join(ov, "dev-util", "alpha", "alpha-2.0.ebuild")); !os.IsNotExist(err) {
		t.Error("new ebuild still present after rollback")
	}
}
