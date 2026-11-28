package test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// ---------------------------------------------------------------------------
// DetectGentooSyncSource — host ::gentoo sync detection (plan 38)
// ---------------------------------------------------------------------------

// withReposConfDir points reposConfDir at a temp dir for the duration of a test.
func withReposConfDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := reposConfDir
	reposConfDir = dir
	t.Cleanup(func() { reposConfDir = old })
	return dir
}

func TestDetectGentooSyncSource_GitDir(t *testing.T) {
	withReposConfDir(t) // must be ignored when the git repo wins

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}

	stub := newRecRunner()
	stub.out[fmt.Sprintf("git -C %s remote get-url origin", repo)] = "git://10.0.0.5/gentoo"

	src, err := DetectGentooSyncSource(repo, stub)
	if err != nil {
		t.Fatalf("DetectGentooSyncSource: %v", err)
	}
	want := SyncSource{SyncType: "git", SyncURI: "git://10.0.0.5/gentoo"}
	if src != want {
		t.Errorf("src = %+v, want %+v", src, want)
	}
}

func TestDetectGentooSyncSource_GitAsFile(t *testing.T) {
	// Worktree/submodule form: .git is a file, not a directory.
	withReposConfDir(t)

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, ".git"), []byte("gitdir: /elsewhere"), 0644); err != nil {
		t.Fatal(err)
	}

	stub := newRecRunner()
	stub.out[fmt.Sprintf("git -C %s remote get-url origin", repo)] = "https://mirrors.local/gentoo.git"

	src, err := DetectGentooSyncSource(repo, stub)
	if err != nil {
		t.Fatalf("DetectGentooSyncSource: %v", err)
	}
	if src.SyncType != "git" || src.SyncURI != "https://mirrors.local/gentoo.git" {
		t.Errorf("src = %+v, want git/https://mirrors.local/gentoo.git", src)
	}
}

func TestDetectGentooSyncSource_GitCommandFails(t *testing.T) {
	withReposConfDir(t)

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}

	stub := newRecRunner()
	stub.fail[fmt.Sprintf("git -C %s remote get-url origin", repo)] = fmt.Errorf("no origin")

	_, err := DetectGentooSyncSource(repo, stub)
	if err == nil {
		t.Fatal("expected error when .git exists but git remote get-url fails")
	}
}

func TestDetectGentooSyncSource_ReposConfRsync(t *testing.T) {
	dir := withReposConfDir(t)
	content := `# host rsync config
[gentoo]
location = /var/db/repos/gentoo
sync-type = rsync
sync-uri = rsync://mirror.example.com/gentoo

[other]
sync-type = git
sync-uri = https://example.com/other.git
`
	if err := os.WriteFile(filepath.Join(dir, "gentoo.conf"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	src, err := DetectGentooSyncSource(filepath.Join(t.TempDir(), "no-such-repo"), newRecRunner())
	if err != nil {
		t.Fatalf("DetectGentooSyncSource: %v", err)
	}
	want := SyncSource{SyncType: "rsync", SyncURI: "rsync://mirror.example.com/gentoo"}
	if src != want {
		t.Errorf("src = %+v, want %+v", src, want)
	}
}

func TestDetectGentooSyncSource_DropInPrecedence(t *testing.T) {
	// Drop-ins are read in glob order and override gentoo.conf.
	dir := withReposConfDir(t)
	if err := os.WriteFile(filepath.Join(dir, "gentoo.conf"),
		[]byte("[gentoo]\nsync-type = rsync\nsync-uri = rsync://default.example.com/gentoo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "10-local.conf"),
		[]byte("[gentoo]\nsync-uri = rsync://local.example.com/gentoo\n"), 0644); err != nil {
		t.Fatal(err)
	}

	src, err := DetectGentooSyncSource(filepath.Join(t.TempDir(), "no-such-repo"), newRecRunner())
	if err != nil {
		t.Fatalf("DetectGentooSyncSource: %v", err)
	}
	want := SyncSource{SyncType: "rsync", SyncURI: "rsync://local.example.com/gentoo"}
	if src != want {
		t.Errorf("src = %+v, want %+v (drop-in must override gentoo.conf)", src, want)
	}
}

func TestDetectGentooSyncSource_GitBeatsReposConf(t *testing.T) {
	// First hit wins: a git checkout of the tree beats any repos.conf entry.
	dir := withReposConfDir(t)
	if err := os.WriteFile(filepath.Join(dir, "gentoo.conf"),
		[]byte("[gentoo]\nsync-type = rsync\nsync-uri = rsync://mirror.example.com/gentoo\n"), 0644); err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	stub := newRecRunner()
	stub.out[fmt.Sprintf("git -C %s remote get-url origin", repo)] = "git://10.0.0.5/gentoo"

	src, err := DetectGentooSyncSource(repo, stub)
	if err != nil {
		t.Fatalf("DetectGentooSyncSource: %v", err)
	}
	if src.SyncType != "git" || src.SyncURI != "git://10.0.0.5/gentoo" {
		t.Errorf("src = %+v, want the git mirror (first hit wins)", src)
	}
}

func TestDetectGentooSyncSource_SyncTypeOnlyIsEmpty(t *testing.T) {
	// A sync-type without a sync-uri cannot drive emaint — fall back.
	dir := withReposConfDir(t)
	if err := os.WriteFile(filepath.Join(dir, "gentoo.conf"),
		[]byte("[gentoo]\nsync-type = rsync\n"), 0644); err != nil {
		t.Fatal(err)
	}

	src, err := DetectGentooSyncSource(filepath.Join(t.TempDir(), "no-such-repo"), newRecRunner())
	if err != nil {
		t.Fatalf("DetectGentooSyncSource: %v", err)
	}
	if src != (SyncSource{}) {
		t.Errorf("src = %+v, want empty (sync-type without sync-uri)", src)
	}
}

func TestDetectGentooSyncSource_FallbackEmpty(t *testing.T) {
	dir := withReposConfDir(t) // empty dir
	if err := os.WriteFile(filepath.Join(dir, "unrelated.conf"),
		[]byte("[guru]\nsync-type = git\nsync-uri = https://example.com/guru.git\n"), 0644); err != nil {
		t.Fatal(err)
	}

	src, err := DetectGentooSyncSource(filepath.Join(t.TempDir(), "no-such-repo"), newRecRunner())
	if err != nil {
		t.Fatalf("DetectGentooSyncSource: %v", err)
	}
	if src != (SyncSource{}) {
		t.Errorf("src = %+v, want empty fallback (Containerfile default)", src)
	}
}
