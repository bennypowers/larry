package git

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// initTestRepo creates a temp git repo with an initial commit containing the
// given files (repo-relative path -> content) and opens it.
func initTestRepo(t *testing.T, files map[string]string) (*Repo, string) {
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
			t.Fatalf("MkdirAll %s: %v", path, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0644); err != nil {
			t.Fatalf("WriteFile %s: %v", path, err)
		}
		if _, err := w.Add(path); err != nil {
			t.Fatalf("Add %s: %v", path, err)
		}
	}
	sig := &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()}
	if _, err := w.Commit("init", &gogit.CommitOptions{Author: sig}); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	opened, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return opened, dir
}

func TestStatusTracksChanges(t *testing.T) {
	repo, dir := initTestRepo(t, map[string]string{"cat/pkg/old.ebuild": "PV=1.0\n"})

	before, err := repo.Status()
	if err != nil {
		t.Fatalf("Status(): %v", err)
	}
	if len(before) != 0 {
		t.Fatalf("initial Status = %v, want clean", before)
	}

	if err := os.WriteFile(filepath.Join(dir, "cat/pkg/old.ebuild"), []byte("PV=2.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cat/pkg/new.ebuild"), []byte("PV=2.0\n"), 0644); err != nil {
		t.Fatal(err)
	}

	after, err := repo.Status()
	if err != nil {
		t.Fatalf("Status(): %v", err)
	}
	if st, ok := after["cat/pkg/old.ebuild"]; !ok || st.Worktree != gogit.Modified {
		t.Errorf("old.ebuild status = %v, want Modified", st)
	}
	if st, ok := after["cat/pkg/new.ebuild"]; !ok || st.Worktree != gogit.Untracked {
		t.Errorf("new.ebuild status = %v, want Untracked", st)
	}
}

func TestCheckoutPathRestoresModifiedAndDeleted(t *testing.T) {
	repo, dir := initTestRepo(t, map[string]string{
		"cat/pkg/old.ebuild": "PV=1.0\n",
		"cat/pkg/Manifest":   "DIST old.ebuild\n",
	})

	modified := filepath.Join(dir, "cat/pkg/old.ebuild")
	if err := os.WriteFile(modified, []byte("PV=2.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "cat/pkg/Manifest")); err != nil {
		t.Fatal(err)
	}

	if err := repo.CheckoutPath("cat/pkg/old.ebuild"); err != nil {
		t.Fatalf("CheckoutPath(modified): %v", err)
	}
	got, err := os.ReadFile(modified)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "PV=1.0\n" {
		t.Errorf("old.ebuild = %q, want restored content", got)
	}

	if err := repo.CheckoutPath("cat/pkg/Manifest"); err != nil {
		t.Fatalf("CheckoutPath(deleted): %v", err)
	}
	got, err = os.ReadFile(filepath.Join(dir, "cat/pkg/Manifest"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "DIST old.ebuild\n" {
		t.Errorf("Manifest = %q, want restored content", got)
	}

	st, err := repo.Status()
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 0 {
		t.Errorf("Status after restore = %v, want clean", st)
	}
}

func TestCommitWithDirsMakesOneCommit(t *testing.T) {
	repo, dir := initTestRepo(t, map[string]string{
		"cat/one/one-1.0.ebuild": "PV=1.0\n",
		"cat/two/two-1.0.ebuild": "PV=1.0\n",
		"unrelated/note.txt":     "leave me alone\n",
	})

	for _, p := range []string{"cat/one/two-2.0.ebuild", "cat/two/three-2.0.ebuild"} {
		_ = os.WriteFile(filepath.Join(dir, p), []byte("PV=2.0\n"), 0644)
	}
	// A change outside the bumped directories must stay out of the commit.
	if err := os.WriteFile(filepath.Join(dir, "unrelated/note.txt"), []byte("dirty\n"), 0644); err != nil {
		t.Fatal(err)
	}

	hash, err := repo.CommitWithDirs("bump: both", "cat/one", "cat/two")
	if err != nil {
		t.Fatalf("CommitWithDirs: %v", err)
	}
	if hash == "" {
		t.Fatal("CommitWithDirs returned empty hash")
	}

	opened, err := gogit.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	commitHash := plumbing.NewHash(hash)
	commit, err := opened.CommitObject(commitHash)
	if err != nil {
		t.Fatal(err)
	}
	if commit.Message != "bump: both" {
		t.Errorf("commit message = %q", commit.Message)
	}
	tree, err := commit.Tree()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cat/one/two-2.0.ebuild", "cat/two/three-2.0.ebuild"} {
		if _, err := tree.File(name); err != nil {
			t.Errorf("commit missing %s: %v", name, err)
		}
	}
	// The file itself exists since init; the uncommitted edit must not have
	// leaked in.
	if f, err := tree.File("unrelated/note.txt"); err == nil {
		content, err := f.Contents()
		if err != nil {
			t.Fatal(err)
		}
		if content != "leave me alone\n" {
			t.Errorf("unrelated change committed: %q", content)
		}
	}
}
