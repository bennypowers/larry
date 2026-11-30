package prepare

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/ebuild"
)

// Plan 39 T2 — resolvePrimarySource.

func TestResolvePrimarySource(t *testing.T) {
	ladybirdRaw := `SRC_URI="
	https://github.com/LadybirdBrowser/ladybird/archive/refs/tags/${PV}.tar.gz -> ${P}.tar.gz
	https://github.com/bennypowers/gentoo-overlay/releases/download/${PN}/${P}-crates.tar.xz
	https://github.com/google/wuffs/archive/refs/tags/v${WUFFS_PV}.tar.gz -> wuffs-${WUFFS_PV}.tar.gz
	https://raw.githubusercontent.com/chromium/chromium/main/net/http/transport_security_state_static.json -> hsts-preload.json
"`
	vars := ebuild.VariableMap{
		"PN": "ladybird", "PV": "2026.48.1-r2", "P": "ladybird-2026.48.1-r2",
		"WUFFS_PV": "0.3.5",
	}

	tests := []struct {
		name     string
		raw      string
		p        string
		vars     ebuild.VariableMap
		wantURL  string
		wantName string
		wantOK   bool
	}{
		{
			name:     "rename_to_P",
			raw:      ladybirdRaw,
			p:        "ladybird-2026.48.1-r2",
			vars:     vars,
			wantURL:  "https://github.com/LadybirdBrowser/ladybird/archive/refs/tags/2026.48.1-r2.tar.gz",
			wantName: "ladybird-2026.48.1-r2.tar.gz",
			wantOK:   true,
		},
		{
			name:     "plain_P_targz",
			raw:      `SRC_URI="https://example.com/${P}.tar.gz"`,
			p:        "foo-1.0",
			vars:     ebuild.VariableMap{"P": "foo-1.0"},
			wantURL:  "https://example.com/foo-1.0.tar.gz",
			wantName: "foo-1.0.tar.gz",
			wantOK:   true,
		},
		{
			name:     "plain_P_tarxz",
			raw:      `SRC_URI="https://example.com/${P}.tar.xz"`,
			p:        "foo-1.0",
			vars:     ebuild.VariableMap{"P": "foo-1.0"},
			wantURL:  "https://example.com/foo-1.0.tar.xz",
			wantName: "foo-1.0.tar.xz",
			wantOK:   true,
		},
		{
			name:     "fallback_first_tarball",
			raw:      `SRC_URI="https://example.com/foo-src-1.0.tar.xz https://example.com/readme.json"`,
			p:        "foo-1.0",
			vars:     ebuild.VariableMap{"P": "foo-1.0"},
			wantURL:  "https://example.com/foo-src-1.0.tar.xz",
			wantName: "foo-src-1.0.tar.xz",
			wantOK:   true,
		},
		{
			name:     "fallback_zip",
			raw:      `SRC_URI="https://example.com/readme.json https://example.com/foo-1.0.zip"`,
			p:        "foo-1.0",
			vars:     ebuild.VariableMap{"P": "foo-1.0"},
			wantURL:  "https://example.com/foo-1.0.zip",
			wantName: "foo-1.0.zip",
			wantOK:   true,
		},
		{
			name:   "no_tarball",
			raw:    `SRC_URI="https://example.com/readme.json"`,
			p:      "foo-1.0",
			vars:   ebuild.VariableMap{"P": "foo-1.0"},
			wantOK: false,
		},
		{
			name: "use_conditional_not_preferred",
			raw: `SRC_URI="
	extra? ( https://example.com/${P}-extra.tar.gz )
	https://example.com/${P}.tar.xz
"`,
			p:        "foo-1.0",
			vars:     ebuild.VariableMap{"P": "foo-1.0"},
			wantURL:  "https://example.com/foo-1.0.tar.xz",
			wantName: "foo-1.0.tar.xz",
			wantOK:   true,
		},
		{
			name:   "empty_src_uri",
			raw:    `SRC_URI=""`,
			p:      "foo-1.0",
			vars:   ebuild.VariableMap{"P": "foo-1.0"},
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, name, ok := resolvePrimarySource(tt.raw, tt.p, tt.vars)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if url != tt.wantURL || name != tt.wantName {
				t.Errorf("got (%q, %q), want (%q, %q)", url, name, tt.wantURL, tt.wantName)
			}
		})
	}
}

// Plan 39 T3 — ensureDistfile.

func TestEnsureDistfile(t *testing.T) {
	t.Run("existing_file_skips_download", func(t *testing.T) {
		dd := t.TempDir()
		p := filepath.Join(dd, "foo-1.0.tar.gz")
		if err := os.WriteFile(p, []byte("here"), 0644); err != nil {
			t.Fatal(err)
		}
		// Port 1 on loopback is closed: if the early return were skipped the
		// nil-client DefaultClient download would fail fast, so a clean
		// return proves no download was attempted.
		if err := ensureDistfile(dd, "http://127.0.0.1:1/foo-1.0.tar.gz", "foo-1.0.tar.gz", nil); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("nil_client_uses_default_and_downloads", func(t *testing.T) {
		// Regression: a nil *http.Client passed where an interface was
		// expected failed the `== nil` guard and panicked at Do.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ok"))
		}))
		t.Cleanup(srv.Close)

		dd := t.TempDir()
		if err := ensureDistfile(dd, srv.URL+"/foo.tar.gz", "foo.tar.gz", nil); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got, _ := os.ReadFile(filepath.Join(dd, "foo.tar.gz")); string(got) != "ok" {
			t.Errorf("content = %q", got)
		}
	})

	t.Run("downloads_missing_file", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("tarball-bytes"))
		}))
		t.Cleanup(srv.Close)

		dd := t.TempDir()
		if err := ensureDistfile(dd, srv.URL+"/foo-1.0.tar.gz", "foo-1.0.tar.gz", srv.Client()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dd, "foo-1.0.tar.gz"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "tarball-bytes" {
			t.Errorf("content = %q", got)
		}
		if _, err := os.Stat(filepath.Join(dd, "foo-1.0.tar.gz.part")); !os.IsNotExist(err) {
			t.Error(".part file left behind")
		}
	})

	t.Run("http_error_leaves_no_trace", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "nope", http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)

		dd := t.TempDir()
		if err := ensureDistfile(dd, srv.URL+"/foo-1.0.tar.gz", "foo-1.0.tar.gz", srv.Client()); err == nil {
			t.Fatal("expected error for 404")
		}
		entries, _ := os.ReadDir(dd)
		if len(entries) != 0 {
			t.Errorf("distdir not empty after failure: %v", entries)
		}
	})

	t.Run("creates_distdir", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
		}))
		t.Cleanup(srv.Close)

		dd := filepath.Join(t.TempDir(), "nested", "dd")
		if err := ensureDistfile(dd, srv.URL+"/foo.tar.gz", "foo.tar.gz", srv.Client()); err != nil {
			t.Fatal(err)
		}
	})
}

// Plan 39 T4 — unpack + dry-run.

// patchArgvRecorder fakes patchCmdRunner and records every invocation.
type patchArgvRecorder struct {
	calls     []patchCmdCall
	failError error // non-nil → every call fails with this
}

type patchCmdCall struct {
	name   string
	args   []string
	stdin  bool // true when a non-nil stdin was provided
	stdinS string // content drained from stdin, if any
}

func (r *patchArgvRecorder) run(name string, args []string, stdin io.Reader) (string, error) {
	call := patchCmdCall{name, args, stdin != nil, ""}
	if stdin != nil {
		if data, err := io.ReadAll(stdin); err == nil {
			call.stdinS = string(data)
		}
	}
	r.calls = append(r.calls, call)
	if r.failError != nil {
		return "", r.failError
	}
	return "", nil
}

func TestDryRunPatch_Argv(t *testing.T) {
	srcDir := t.TempDir()
	rejectsDir := t.TempDir()

	t.Run("git_format_uses_git_apply", func(t *testing.T) {
		patch := filepath.Join(t.TempDir(), "x.patch")
		if err := os.WriteFile(patch, []byte("diff --git a/hello.txt b/hello.txt\nindex 123..456 100644\n--- a/hello.txt\n+++ b/hello.txt\n@@ -1 +1 @@\n-hello\n+world\n"), 0644); err != nil {
			t.Fatal(err)
		}
		rec := &patchArgvRecorder{}
		orig := patchCmdRunner
		patchCmdRunner = rec.run
		t.Cleanup(func() { patchCmdRunner = orig })

		if err := dryRunPatch(patch, srcDir, rejectsDir); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(rec.calls) != 1 {
			t.Fatalf("calls = %d, want 1", len(rec.calls))
		}
		c := rec.calls[0]
		if c.name != "git" {
			t.Fatalf("name = %q, want git", c.name)
		}
		joined := strings.Join(c.args, " ")
		for _, want := range []string{"-C", srcDir, "apply", "--check", "-p1"} {
			if !strings.Contains(joined, want) {
				t.Errorf("args %q missing %q", joined, want)
			}
		}
		if !strings.Contains(joined, patch) {
			t.Errorf("git apply must take the patch file as an argument: %q", joined)
		}
	})

	t.Run("unified_format_uses_patch", func(t *testing.T) {
		patch := filepath.Join(t.TempDir(), "y.patch")
		if err := os.WriteFile(patch, []byte("--- a/hello.txt\n+++ b/hello.txt\n@@ -1 +1 @@\n-hello\n+world\n"), 0644); err != nil {
			t.Fatal(err)
		}
		rec := &patchArgvRecorder{}
		orig := patchCmdRunner
		patchCmdRunner = rec.run
		t.Cleanup(func() { patchCmdRunner = orig })

		if err := dryRunPatch(patch, srcDir, rejectsDir); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(rec.calls) != 1 {
			t.Fatalf("calls = %d, want 1", len(rec.calls))
		}
		c := rec.calls[0]
		if c.name != "patch" {
			t.Fatalf("name = %q, want patch", c.name)
		}
		joined := strings.Join(c.args, " ")
		for _, want := range []string{"-d", srcDir, "-p1", "--dry-run", "-s", "--batch", "-r", rejectsDir} {
			if !strings.Contains(joined, want) {
				t.Errorf("args %q missing %q", joined, want)
			}
		}
		// The patch must travel on stdin, not argv: GNU patch treats a single
		// existing file argument as the destination, not the patch data.
		if strings.Contains(joined, patch) {
			t.Errorf("patch path must not be an argv element: %q", joined)
		}
		if !c.stdin {
			t.Error("patch data must be piped on stdin")
		}
		if !strings.Contains(c.stdinS, "hello.txt") {
			t.Errorf("stdin should carry the patch content, got %q", c.stdinS)
		}
	})

	t.Run("tool_failure_is_an_error", func(t *testing.T) {
		patch := filepath.Join(t.TempDir(), "z.patch")
		if err := os.WriteFile(patch, []byte("--- a/hello.txt\n+++ b/hello.txt\n@@ -1 +1 @@\n-hello\n+world\n"), 0644); err != nil {
			t.Fatal(err)
		}
		rec := &patchArgvRecorder{failError: errors.New("1 out of 1 hunk FAILED")}
		orig := patchCmdRunner
		patchCmdRunner = rec.run
		t.Cleanup(func() { patchCmdRunner = orig })

		if err := dryRunPatch(patch, srcDir, rejectsDir); err == nil {
			t.Fatal("expected error when the tool reports failure")
		}
	})
}

// writeTarGz builds a .tar.gz of dir into path (fixture helper).
func writeTarGz(t *testing.T, path, dir string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	defer func() { _ = gz.Close() }()
	tw := tar.NewWriter(gz)
	defer func() { _ = tw.Close() }()
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		hdr := &tar.Header{Name: filepath.Join("src", filepath.Base(p)), Mode: 0644, Size: int64(len(data))}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestDryRunPatch_RealBinaries exercises the real tar/patch/git path with a
// fixture tree. Skipped where a tool is missing.
func TestDryRunPatch_RealBinaries(t *testing.T) {
	for _, tool := range []string{"tar", "patch", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available: %v", tool, err)
		}
	}

	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "hello.txt"), []byte("hello world\nsecond line\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tarPath := filepath.Join(t.TempDir(), "foo-1.0.tar.gz")
	writeTarGz(t, tarPath, srcDir)

	extracted := t.TempDir()
	if err := unpackPrimarySource(tarPath, extracted); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if _, err := os.Stat(filepath.Join(extracted, "src", "hello.txt")); err != nil {
		t.Fatalf("expected src/hello.txt in %s: %v", extracted, err)
	}

	good := filepath.Join(t.TempDir(), "good.patch")
	if err := os.WriteFile(good, []byte(
		"--- a/hello.txt\n+++ b/hello.txt\n@@ -1,2 +1,2 @@\n-hello world\n+goodbye world\n second line\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := dryRunPatch(good, filepath.Join(extracted, "src"), t.TempDir()); err != nil {
		t.Errorf("clean patch should apply: %v", err)
	}

	bad := filepath.Join(t.TempDir(), "bad.patch")
	if err := os.WriteFile(bad, []byte(
		"--- a/hello.txt\n+++ b/hello.txt\n@@ -1 +1 @@\n-this line is not in the file\n+replacement\n"), 0644); err != nil {
		t.Fatal(err)
	}
	err := dryRunPatch(bad, filepath.Join(extracted, "src"), t.TempDir())
	if err == nil {
		t.Fatal("patch with wrong context must fail")
	}
	if !strings.Contains(err.Error(), "bad.patch") {
		t.Errorf("error should name the failing patch: %v", err)
	}
}
