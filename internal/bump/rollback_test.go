package bump

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bennypowers.dev/larry/internal/git"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func bumpTestRepo(t *testing.T, files map[string]string) (*git.Repo, string, map[string]git.FileStatus) {
	t.Helper()
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	if err != nil {
		t.Fatalf("PlainInit: %v", err)
	}
	w, err := repo.Worktree()
	if err != nil {
		t.Fatalf("Worktree: %v", err)
	}
	for path, content := range files {
		abs := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Add(path); err != nil {
			t.Fatal(err)
		}
	}
	sig := &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()}
	if _, err := w.Commit("init", &gogit.CommitOptions{Author: sig}); err != nil {
		t.Fatal(err)
	}
	opened, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	before, err := opened.Status()
	if err != nil {
		t.Fatal(err)
	}
	return opened, dir, before
}

func TestRollbackRevertsBumpChanges(t *testing.T) {
	repo, dir, before := bumpTestRepo(t, map[string]string{
		"dev-util/alpha/alpha-1.0.ebuild": "PV=1.0\n",
		"dev-util/alpha/Manifest":         "EBUILD alpha-1.0.ebuild\n",
		"dev-util/beta/beta-1.0.ebuild":   "PV=1.0\n",
		"dev-util/beta/Manifest":          "EBUILD beta-1.0.ebuild\n",
	})

	// Simulate a successful bump+prepare on dev-util/alpha: new ebuild,
	// Manifest rewritten.
	alpha := filepath.Join(dir, "dev-util/alpha")
	if err := os.WriteFile(filepath.Join(alpha, "alpha-2.0.ebuild"), []byte("PV=2.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(alpha, "Manifest"), []byte("EBUILD alpha-1.0.ebuild\nEBUILD alpha-2.0.ebuild\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := Rollback(repo, before, "dev-util/alpha"); err != nil {
		t.Fatalf("Rollback: %v", err)
	}

	if _, err := os.Stat(filepath.Join(alpha, "alpha-2.0.ebuild")); !os.IsNotExist(err) {
		t.Error("new ebuild survived rollback")
	}
	got, err := os.ReadFile(filepath.Join(alpha, "Manifest"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "EBUILD alpha-1.0.ebuild\n" {
		t.Errorf("Manifest = %q, want original", got)
	}

	// The untouched sibling package must not be affected.
	st, err := repo.Status()
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 0 {
		t.Errorf("Status after rollback = %v, want clean", st)
	}
}

func TestRollbackRestoresDeletedTrackedFile(t *testing.T) {
	repo, dir, before := bumpTestRepo(t, map[string]string{
		"dev-util/alpha/Manifest": "EBUILD alpha-1.0.ebuild\n",
	})

	if err := os.Remove(filepath.Join(dir, "dev-util/alpha/Manifest")); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(repo, before, "dev-util/alpha"); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "dev-util/alpha/Manifest"))
	if err != nil {
		t.Fatal("Manifest not restored: ", err)
	}
	if string(got) != "EBUILD alpha-1.0.ebuild\n" {
		t.Errorf("Manifest = %q", got)
	}
}

func TestRollbackLeavesPreExistingUntrackedFile(t *testing.T) {
	repo, dir, _ := bumpTestRepo(t, map[string]string{
		"dev-util/alpha/alpha-1.0.ebuild": "PV=1.0\n",
	})

	// A user file that already sat untracked in the directory before the
	// bump must survive the rollback.
	pre := filepath.Join(dir, "dev-util/alpha/scratch.txt")
	if err := os.WriteFile(pre, []byte("keep\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Snapshot after the pre-existing file so it counts as "before".
	before, err := repo.Status()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "dev-util/alpha/alpha-2.0.ebuild"), []byte("PV=2.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(repo, before, "dev-util/alpha"); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if _, err := os.Stat(pre); err != nil {
		t.Error("pre-existing untracked file removed by rollback")
	}
	if _, err := os.Stat(filepath.Join(dir, "dev-util/alpha/alpha-2.0.ebuild")); !os.IsNotExist(err) {
		t.Error("new ebuild survived rollback")
	}
}

func TestSuggestedCommitMessage(t *testing.T) {
	tests := []struct {
		name    string
		results []*BumpResult
		want    string
	}{
		{
			name: "two version bumps",
			results: []*BumpResult{
				{PackageName: "dev-util/alpha", OldVersion: "1.0.0", NewVersion: "1.1.0"},
				{PackageName: "dev-util/beta", OldVersion: "3.1", NewVersion: "3.2"},
			},
			want: "bump: dev-util/alpha 1.0.0 → 1.1.0, dev-util/beta 3.1 → 3.2",
		},
		{
			name: "version and revision mix",
			results: []*BumpResult{
				{PackageName: "dev-util/alpha", OldVersion: "1.0.0", NewVersion: "1.1.0"},
				{PackageName: "dev-util/beta", OldVersion: "2.0", NewVersion: "2.0", Revision: 3},
			},
			want: "bump: dev-util/alpha 1.0.0 → 1.1.0, dev-util/beta -r3",
		},
		{
			name: "single",
			results: []*BumpResult{
				{PackageName: "dev-util/alpha", OldVersion: "1.0", NewVersion: "1.1"},
			},
			want: "bump: dev-util/alpha 1.0 → 1.1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SuggestedCommitMessage(tt.results)
			if got != tt.want {
				t.Errorf("SuggestedCommitMessage = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSuggestedCommitMessageEmpty(t *testing.T) {
	if got := SuggestedCommitMessage(nil); got != "" {
		t.Errorf("empty = %q, want empty string", got)
	}
	if !strings.Contains(SuggestedCommitMessage([]*BumpResult{{PackageName: "a/b", OldVersion: "1", NewVersion: "2"}}), "a/b") {
		t.Error("message should name the package")
	}
}
