package github

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// notFoundGHError builds an error that has gh's documented not-found shape:
// exit code 1 with "not found" on stderr (as captured by exec.Cmd.Output).
func notFoundGHError(t *testing.T) error {
	t.Helper()
	_, err := exec.Command("sh", "-c", "echo 'release not found' >&2; exit 1").Output()
	if err == nil {
		t.Fatal("test setup: expected sh to exit 1")
	}
	return err
}

// authGHError builds an exit-1 error with auth-flavored stderr — it must
// never be mistaken for "release not found".
func authGHError(t *testing.T) error {
	t.Helper()
	_, err := exec.Command("sh", "-c", "echo 'authentication required' >&2; exit 1").Output()
	if err == nil {
		t.Fatal("test setup: expected sh to exit 1")
	}
	return err
}

// argvRecorder records every command argv the client issues, tagged with
// the CmdRunner method used (Run vs Output matters: only Output captures
// stderr into ExitError, which IsNotFound depends on).
type argvRecorder struct {
	inner *StubRunner
	argv  []recArgv
}

type recArgv struct {
	method string // "Run" or "Output"
	argv   string
}

func newArgvRecorder(inner *StubRunner) *argvRecorder {
	return &argvRecorder{inner: inner}
}

func (r *argvRecorder) Run(cmd *exec.Cmd) error {
	r.argv = append(r.argv, recArgv{"Run", cmdArgs(cmd)})
	return r.inner.Run(cmd)
}

func (r *argvRecorder) Output(cmd *exec.Cmd) ([]byte, error) {
	r.argv = append(r.argv, recArgv{"Output", cmdArgs(cmd)})
	return r.inner.Output(cmd)
}

func (r *argvRecorder) ran(argv string) bool {
	for _, a := range r.argv {
		if a.argv == argv {
			return true
		}
	}
	return false
}

func (r *argvRecorder) ranVia(method, argv string) bool {
	for _, a := range r.argv {
		if a.method == method && a.argv == argv {
			return true
		}
	}
	return false
}

// tempFileWith writes content to a temp file and returns its path + sha256 hex.
func tempFileWith(t *testing.T, content string) (path, sum string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "asset.tar.gz")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	h := sha256.Sum256([]byte(content))
	return p, fmt.Sprintf("%x", h)
}

func TestNewClient(t *testing.T) {
	c := NewClient()
	if c == nil {
		t.Fatal("NewClient returned nil")
	}
	if c.runner == nil {
		t.Fatal("Client.runner is nil")
	}
}

func TestNewClientWithRunner(t *testing.T) {
	stub := NewStubRunner()
	c := NewClientWithRunner(stub)
	if c.runner != stub {
		t.Fatal("Client.runner not set to stub")
	}
}

func TestLatestRelease(t *testing.T) {
	stub := NewStubRunner()
	releaseOutput := `{"tag_name":"v1.2.3","prerelease":false,"draft":false}`
	stub.Outputs["gh api repos/owner/repo/releases/latest"] = []byte(releaseOutput)

	c := NewClientWithRunner(stub)
	tag, prerelease, draft, err := c.LatestRelease("owner", "repo")
	if err != nil {
		t.Fatalf("LatestRelease(): %v", err)
	}
	if tag != "v1.2.3" {
		t.Errorf("tag = %q, want v1.2.3", tag)
	}
	if prerelease {
		t.Error("prerelease should be false")
	}
	if draft {
		t.Error("draft should be false")
	}
}

func TestLatestRelease_ParsesPrereleaseAndDraft(t *testing.T) {
	// Plan 17b test: assert the three returned values for prerelease+draft.
	stub := NewStubRunner()
	releaseOutput := `{"tag_name":"v1","prerelease":true,"draft":true}`
	stub.Outputs["gh api repos/o/r/releases/latest"] = []byte(releaseOutput)

	c := NewClientWithRunner(stub)
	tag, prerelease, draft, err := c.LatestRelease("o", "r")
	if err != nil {
		t.Fatalf("LatestRelease(): %v", err)
	}
	if tag != "v1" {
		t.Errorf("tag = %q, want v1", tag)
	}
	if !prerelease {
		t.Error("prerelease should be true")
	}
	if !draft {
		t.Error("draft should be true")
	}
}

func TestLatestRelease_NoOutput(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh api repos/owner/repo/releases/latest"] = []byte(`{}`)

	c := NewClientWithRunner(stub)
	_, _, _, err := c.LatestRelease("owner", "repo")
	if err == nil {
		t.Error("LatestRelease() should return error for empty tag_name")
	}
}

func TestLatestRelease_GHError(t *testing.T) {
	stub := NewStubRunner()
	stub.Errors["gh api repos/owner/repo/releases/latest"] = &exec.ExitError{}

	c := NewClientWithRunner(stub)
	_, _, _, err := c.LatestRelease("owner", "repo")
	if err == nil {
		t.Error("LatestRelease() should return error when gh fails")
	}
}

func TestLatestRelease_MalformedJSON(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh api repos/owner/repo/releases/latest"] = []byte("not valid json")

	c := NewClientWithRunner(stub)
	_, _, _, err := c.LatestRelease("owner", "repo")
	if err == nil {
		t.Error("LatestRelease() should return error for malformed JSON")
	}
}

func TestPrereleaseReleaseTags_ParsesFlags(t *testing.T) {
	stub := NewStubRunner()
	key := "gh release list -R o/r --limit 100 --json tagName,isPrerelease"
	stub.Outputs[key] = []byte(`[
		{"tagName":"1.0.0","isPrerelease":false},
		{"tagName":"2.0.0-rc1","isPrerelease":true},
		{"tagName":"9.9.9","isPrerelease":true}
	]`)

	c := NewClientWithRunner(stub)
	got, err := c.PrereleaseReleaseTags("o", "r")
	if err != nil {
		t.Fatalf("PrereleaseReleaseTags(): %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(set) = %d, want 2 (%v)", len(got), got)
	}
	if !got["2.0.0-rc1"] || !got["9.9.9"] {
		t.Errorf("set = %v, want 2.0.0-rc1 and 9.9.9", got)
	}
	if got["1.0.0"] {
		t.Error("1.0.0 should not be in the prerelease set")
	}
}

func TestPrereleaseReleaseTags_EmptyAndError(t *testing.T) {
	stub := NewStubRunner()
	key := "gh release list -R o/r --limit 100 --json tagName,isPrerelease"
	stub.Outputs[key] = []byte(`[]`)

	c := NewClientWithRunner(stub)
	got, err := c.PrereleaseReleaseTags("o", "r")
	if err != nil {
		t.Fatalf("PrereleaseReleaseTags() on empty: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("set = %v, want empty", got)
	}

	stubErr := NewStubRunner()
	stubErr.Errors[key] = &exec.ExitError{}
	if _, err := NewClientWithRunner(stubErr).PrereleaseReleaseTags("o", "r"); err == nil {
		t.Error("PrereleaseReleaseTags() should error when gh fails")
	}
}

func TestLatestReleaseTag_ExcludesPrereleases(t *testing.T) {
	// Plan 17b test: assert --exclude-pre-releases is in argv when allowPrereleases == false.
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --exclude-pre-releases --json tagName"] = []byte(`[{"tagName":"1.0.0"}]`)

	c := NewClientWithRunner(stub)
	tag, err := c.LatestReleaseTag("o", "r", false, nil)
	if err != nil {
		t.Fatalf("LatestReleaseTag(): %v", err)
	}
	if tag != "1.0.0" {
		t.Errorf("tag = %q, want 1.0.0", tag)
	}
}

func TestLatestReleaseTag_AllowsPrereleases(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --json tagName"] = []byte(`[{"tagName":"2.0.0-rc1"}]`)

	c := NewClientWithRunner(stub)
	tag, err := c.LatestReleaseTag("o", "r", true, nil)
	if err != nil {
		t.Fatalf("LatestReleaseTag(): %v", err)
	}
	if tag != "2.0.0-rc1" {
		t.Errorf("tag = %q, want 2.0.0-rc1", tag)
	}
}

func TestLatestReleaseTag_EmptyOutput(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --exclude-pre-releases --json tagName"] = []byte(`[]`)

	c := NewClientWithRunner(stub)
	_, err := c.LatestReleaseTag("o", "r", false, nil)
	if err == nil {
		t.Error("LatestReleaseTag() should return error for empty output")
	}
}

// TestLatestReleaseTag_StripPrefixes: plan 46 — per-package strip_prefixes
// decide which tags count as versions; the hardcoded bun-/rocm-/pios/ list
// is gone from the client.
func TestLatestReleaseTag_StripPrefixes(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --exclude-pre-releases --json tagName"] =
		[]byte(`[{"tagName":"bun-v1.5.0"},{"tagName":"1.4.0"}]`)

	c := NewClientWithRunner(stub)
	// With the bun- prefix configured, bun-v1.5.0 wins over 1.4.0.
	tag, err := c.LatestReleaseTag("o", "r", false, []string{"bun-"})
	if err != nil {
		t.Fatalf("LatestReleaseTag(): %v", err)
	}
	if tag != "bun-v1.5.0" {
		t.Errorf("tag = %q, want bun-v1.5.0", tag)
	}

	// Without it, bun-v1.5.0 is not version-like and 1.4.0 wins.
	tag, err = c.LatestReleaseTag("o", "r", false, nil)
	if err != nil {
		t.Fatalf("LatestReleaseTag(): %v", err)
	}
	if tag != "1.4.0" {
		t.Errorf("tag = %q, want 1.4.0", tag)
	}
}

func TestEnsureRelease_Exists(t *testing.T) {
	stub := NewStubRunner()
	// gh release view v1.0.0 -R owner/repo succeeds
	stub.Outputs["gh release view v1.0.0 -R owner/repo"] = []byte(`{"tagName":"v1.0.0"}`)

	rec := newArgvRecorder(stub)
	c := NewClientWithRunner(rec)
	err := c.EnsureRelease("owner", "repo", "v1.0.0")
	if err != nil {
		t.Fatalf("EnsureRelease(): %v", err)
	}
	if rec.ran("gh release create v1.0.0 --title v1.0.0 --generate-notes -R owner/repo") {
		t.Error("create must not be invoked when the release exists")
	}
}

func TestEnsureRelease_NotFoundCreates(t *testing.T) {
	stub := NewStubRunner()
	// gh release view fails with gh's not-found shape
	stub.Errors["gh release view v2.0.0 -R owner/repo"] = notFoundGHError(t)

	rec := newArgvRecorder(stub)
	c := NewClientWithRunner(rec)
	err := c.EnsureRelease("owner", "repo", "v2.0.0")
	if err != nil {
		t.Fatalf("EnsureRelease(): %v", err)
	}
	if !rec.ran("gh release create v2.0.0 --title v2.0.0 --generate-notes -R owner/repo") {
		t.Errorf("expected gh release create, ran: %v", rec.argv)
	}
}

func TestEnsureRelease_AuthErrorDoesNotCreate(t *testing.T) {
	// Plan 43 T1: an auth/network-flavored failure of `gh release view` must
	// NOT fall through to `gh release create` — the create error would mask
	// the real cause. Both error shapes matter: plain errors and exit-1
	// ExitErrors with auth-flavored captured stderr.
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"plain", fmt.Errorf("gh: authentication required")},
		{"exit_error_stderr", authGHError(t)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := newArgvRecorder(NewStubRunner())
			rec.inner.Errors["gh release view v1.0.0 -R owner/repo"] = tt.err

			c := NewClientWithRunner(rec)
			err := c.EnsureRelease("owner", "repo", "v1.0.0")
			if err == nil {
				t.Fatal("EnsureRelease() must propagate the auth error")
			}
			if IsNotFound(err) {
				t.Errorf("error %v misclassified as not-found", err)
			}
			for _, a := range rec.argv {
				if strings.Contains(a.argv, "release create") {
					t.Errorf("create must not be invoked on non-not-found errors, ran: %+v", rec.argv)
				}
			}
		})
	}
}

func TestEnsureRelease_ProbeCapturesStderr(t *testing.T) {
	// The not-found discrimination reads ExitError.Stderr, which only
	// exec.Cmd.Output captures — Cmd.Run leaves it nil. The probe must go
	// through Output or IsNotFound never matches in production.
	stub := NewStubRunner()
	stub.Outputs["gh release view v1.0.0 -R owner/repo"] = []byte(`{"tagName":"v1.0.0"}`)

	rec := newArgvRecorder(stub)
	c := NewClientWithRunner(rec)
	if err := c.EnsureRelease("owner", "repo", "v1.0.0"); err != nil {
		t.Fatalf("EnsureRelease(): %v", err)
	}
	if !rec.ranVia("Output", "gh release view v1.0.0 -R owner/repo") {
		t.Errorf("probe must use runner.Output (captures stderr), ran: %+v", rec.argv)
	}
}

func TestEnsureRelease_ExistsDifferentOwner(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh release view v3.0.0 -R foo/bar"] = []byte(`{"tagName":"v3.0.0"}`)

	c := NewClientWithRunner(stub)
	err := c.EnsureRelease("foo", "bar", "v3.0.0")
	if err != nil {
		t.Fatalf("EnsureRelease(): %v", err)
	}
}

func TestEnsureRelease_CreateDifferentOwner(t *testing.T) {
	stub := NewStubRunner()
	stub.Errors["gh release view v3.0.0 -R foo/bar"] = notFoundGHError(t)

	rec := newArgvRecorder(stub)
	c := NewClientWithRunner(rec)
	err := c.EnsureRelease("foo", "bar", "v3.0.0")
	if err != nil {
		t.Fatalf("EnsureRelease(): %v", err)
	}
	if !rec.ran("gh release create v3.0.0 --title v3.0.0 --generate-notes -R foo/bar") {
		t.Errorf("expected gh release create -R foo/bar, ran: %v", rec.argv)
	}
}

// ---- Plan 43 T3: IsNotFound (moved from internal/prepare) ----

func TestIsNotFound(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"exit1_not_found_stderr", notFoundGHError(t), true},
		{"exit1_auth_stderr", authGHError(t), false},
		{"exit2_not_found_stderr", func() error {
			_, err := exec.Command("sh", "-c", "echo 'not found' >&2; exit 2").Output()
			return err
		}(), false},
		{"plain_error_not_found", fmt.Errorf("release not found"), true},
		{"plain_error_auth", fmt.Errorf("gh: authentication required"), false},
		{"exit_error_empty_stderr", &exec.ExitError{}, false},
		{"plain_error_http404", fmt.Errorf("gh api: HTTP 404: Not Found"), false},
		{"exit1_http404_stderr", func() error {
			_, err := exec.Command("sh", "-c", "echo 'HTTP 404: Not Found' >&2; exit 1").Output()
			return err
		}(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsNotFound(tt.err); got != tt.want {
				t.Errorf("IsNotFound(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestUploadAsset_DigestSkipClobber(t *testing.T) {
	// Plan 43 T2: digest-aware upload contract.
	//   asset absent            -> upload (no --clobber)
	//   digest matches local    -> no upload at all
	//   digest differs          -> upload with --clobber
	const content = "deps-tarball-content"
	filePath, localSum := tempFileWith(t, content)

	listKey := "gh release view v1.0.0 --json assets -R owner/repo"

	t.Run("absent_uploads_without_clobber", func(t *testing.T) {
		rec := newArgvRecorder(NewStubRunner())
		rec.inner.Outputs[listKey] = []byte(`{"assets":[]}`)

		c := NewClientWithRunner(rec)
		if err := c.UploadAsset("owner", "repo", "v1.0.0", filePath, "file.tar.gz"); err != nil {
			t.Fatalf("UploadAsset(): %v", err)
		}
		want := "gh release upload v1.0.0 " + filePath + " -R owner/repo"
		if !rec.ran(want) {
			t.Errorf("expected %q, ran: %v", want, rec.argv)
		}
	})

	t.Run("digest_match_skips_upload", func(t *testing.T) {
		rec := newArgvRecorder(NewStubRunner())
		rec.inner.Outputs[listKey] = []byte(fmt.Sprintf(
			`{"assets":[{"name":"file.tar.gz","digest":"sha256:%s"}]}`, localSum))

		c := NewClientWithRunner(rec)
		if err := c.UploadAsset("owner", "repo", "v1.0.0", filePath, "file.tar.gz"); err != nil {
			t.Fatalf("UploadAsset(): %v", err)
		}
		for _, a := range rec.argv {
			if strings.Contains(a.argv, "release upload") {
				t.Errorf("identical digest must skip upload, ran: %+v", rec.argv)
			}
		}
	})

	t.Run("digest_mismatch_clobbers", func(t *testing.T) {
		rec := newArgvRecorder(NewStubRunner())
		rec.inner.Outputs[listKey] = []byte(
			`{"assets":[{"name":"file.tar.gz","digest":"sha256:deadbeef"}]}`)

		c := NewClientWithRunner(rec)
		if err := c.UploadAsset("owner", "repo", "v1.0.0", filePath, "file.tar.gz"); err != nil {
			t.Fatalf("UploadAsset(): %v", err)
		}
		want := "gh release upload v1.0.0 " + filePath + " -R owner/repo --clobber"
		if !rec.ran(want) {
			t.Errorf("expected %q, ran: %v", want, rec.argv)
		}
	})

	t.Run("digest_absent_clobbers", func(t *testing.T) {
		// gh versions without the digest field (or an asset lacking it):
		// the asset exists but its sum is unknown — clobber, because a
		// plain upload would fail on the pre-existing asset.
		rec := newArgvRecorder(NewStubRunner())
		rec.inner.Outputs[listKey] = []byte(`{"assets":[{"name":"file.tar.gz"}]}`)

		c := NewClientWithRunner(rec)
		if err := c.UploadAsset("owner", "repo", "v1.0.0", filePath, "file.tar.gz"); err != nil {
			t.Fatalf("UploadAsset(): %v", err)
		}
		want := "gh release upload v1.0.0 " + filePath + " -R owner/repo --clobber"
		if !rec.ran(want) {
			t.Errorf("expected %q, ran: %+v", want, rec.argv)
		}
	})

	t.Run("non_sha256_digest_clobbers", func(t *testing.T) {
		rec := newArgvRecorder(NewStubRunner())
		rec.inner.Outputs[listKey] = []byte(
			`{"assets":[{"name":"file.tar.gz","digest":"sha512:deadbeef"}]}`)

		c := NewClientWithRunner(rec)
		if err := c.UploadAsset("owner", "repo", "v1.0.0", filePath, "file.tar.gz"); err != nil {
			t.Fatalf("UploadAsset(): %v", err)
		}
		want := "gh release upload v1.0.0 " + filePath + " -R owner/repo --clobber"
		if !rec.ran(want) {
			t.Errorf("expected %q, ran: %+v", want, rec.argv)
		}
	})

	t.Run("missing_local_file_errors", func(t *testing.T) {
		rec := newArgvRecorder(NewStubRunner())
		rec.inner.Outputs[listKey] = []byte(`{"assets":[]}`)

		c := NewClientWithRunner(rec)
		if err := c.UploadAsset("owner", "repo", "v1.0.0", "/nonexistent/asset.tar.gz", "file.tar.gz"); err == nil {
			t.Error("UploadAsset() must error when the local file is missing")
		}
	})
}

func TestListReleaseAssets(t *testing.T) {
	stub := NewStubRunner()

	assets := []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}{
		{Name: "pkg-1.0.0.tar.gz", URL: "https://github.com/owner/repo/releases/download/v1.0.0/pkg-1.0.0.tar.gz"},
		{Name: "pkg-1.0.0-src.zip", URL: "https://github.com/owner/repo/releases/download/v1.0.0/pkg-1.0.0-src.zip"},
	}
	outJSON, _ := json.Marshal(map[string]interface{}{"assets": assets})
	stub.Outputs["gh release view v1.0.0 --json assets -R owner/repo"] = outJSON

	c := NewClientWithRunner(stub)
	result, err := c.ListReleaseAssets("owner", "repo", "v1.0.0")
	if err != nil {
		t.Fatalf("ListReleaseAssets(): %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("ListReleaseAssets() returned %d assets, want 2", len(result))
	}
	if result[0].Name != "pkg-1.0.0.tar.gz" {
		t.Errorf("First asset name = %q, want pkg-1.0.0.tar.gz", result[0].Name)
	}
	if result[1].Name != "pkg-1.0.0-src.zip" {
		t.Errorf("Second asset name = %q, want pkg-1.0.0-src.zip", result[1].Name)
	}
}

func TestListReleaseAssets_ChecksumMatch(t *testing.T) {
	// Test case: asset exists with same checksum → skip
	stub := NewStubRunner()

	assets := []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}{
		{Name: "pkg-1.0.0.tar.gz", URL: "https://github.com/owner/repo/releases/download/v1.0.0/pkg-1.0.0.tar.gz"},
	}
	outJSON, _ := json.Marshal(map[string]interface{}{"assets": assets})
	stub.Outputs["gh release view v1.0.0 --json assets -R owner/repo"] = outJSON

	c := NewClientWithRunner(stub)
	result, err := c.ListReleaseAssets("owner", "repo", "v1.0.0")
	if err != nil {
		t.Fatalf("ListReleaseAssets(): %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("ListReleaseAssets() returned %d assets, want 1", len(result))
	}
}

func TestListReleaseAssets_ParsesDigest(t *testing.T) {
	// Plan 43 T2: ListReleaseAssets must surface the per-asset digest
	// (algorithm-tagged "sha256:..."), normalized to the bare hex sum.
	stub := NewStubRunner()
	stub.Outputs["gh release view v1.0.0 --json assets -R owner/repo"] = []byte(
		`{"assets":[` +
			`{"name":"a.tar.gz","digest":"sha256:abc123"},` +
			`{"name":"b.tar.gz"}` +
			`]}`)

	c := NewClientWithRunner(stub)
	result, err := c.ListReleaseAssets("owner", "repo", "v1.0.0")
	if err != nil {
		t.Fatalf("ListReleaseAssets(): %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("returned %d assets, want 2", len(result))
	}
	if result[0].SHA256 != "abc123" {
		t.Errorf("SHA256 = %q, want abc123 (algorithm prefix stripped)", result[0].SHA256)
	}
	if result[1].SHA256 != "" {
		t.Errorf("SHA256 = %q, want empty when absent", result[1].SHA256)
	}
}

func TestListReleaseAssets_Empty(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh release view v1.0.0 --json assets -R owner/repo"] = []byte(`{"assets":[]}`)

	c := NewClientWithRunner(stub)
	result, err := c.ListReleaseAssets("owner", "repo", "v1.0.0")
	if err != nil {
		t.Fatalf("ListReleaseAssets(): %v", err)
	}
	if len(result) != 0 {
		t.Errorf("ListReleaseAssets() returned %d assets, want 0", len(result))
	}
}

func TestListReleaseAssets_GHError(t *testing.T) {
	stub := NewStubRunner()
	stub.Errors["gh release view v1.0.0 --json assets -R owner/repo"] = &exec.ExitError{}

	c := NewClientWithRunner(stub)
	_, err := c.ListReleaseAssets("owner", "repo", "v1.0.0")
	if err == nil {
		t.Error("ListReleaseAssets() should return error when gh fails")
	}
}

func TestListReleaseAssets_MalformedJSON(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh release view v1.0.0 --json assets -R owner/repo"] = []byte("not json")

	c := NewClientWithRunner(stub)
	_, err := c.ListReleaseAssets("owner", "repo", "v1.0.0")
	if err == nil {
		t.Error("ListReleaseAssets() should return error for malformed JSON")
	}
}

// ---- Plan 31: LatestReleaseTag sorts by version, not creation date ----

func TestLatestReleaseTag_SortsByVersion(t *testing.T) {
	// cockpit-project/cockpit: 310.10 (newest by creation date) vs 368 (highest version)
	listJSON := `[` +
		`{"tagName":"310.10"},` +
		`{"tagName":"368"},` +
		`{"tagName":"356.4"}` +
		`]`
	stub := NewStubRunner()
	stub.Outputs["gh release list -R cockpit-project/cockpit --limit 100 --exclude-pre-releases --json tagName"] = []byte(listJSON)

	c := NewClientWithRunner(stub)
	tag, err := c.LatestReleaseTag("cockpit-project", "cockpit", false, nil)
	if err != nil {
		t.Fatalf("LatestReleaseTag(): %v", err)
	}
	// 368 > 356.4 > 310.10 when compared as versions
	if tag != "368" {
		t.Errorf("tag = %q, want 368 (highest version, not 310.10)", tag)
	}
}

func TestLatestReleaseTag_SortsByVersion_Prefixed(t *testing.T) {
	// Tags with v prefix
	listJSON := `[` +
		`{"tagName":"v1.0.0"},` +
		`{"tagName":"v2.0.0"},` +
		`{"tagName":"v1.9.0"}` +
		`]`
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --json tagName"] = []byte(listJSON)

	c := NewClientWithRunner(stub)
	tag, err := c.LatestReleaseTag("o", "r", true, nil)
	if err != nil {
		t.Fatalf("LatestReleaseTag(): %v", err)
	}
	if tag != "v2.0.0" {
		t.Errorf("tag = %q, want v2.0.0", tag)
	}
}

func TestLatestReleaseTag_EmptyReleases(t *testing.T) {
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --exclude-pre-releases --json tagName"] = []byte(`[]`)

	c := NewClientWithRunner(stub)
	_, err := c.LatestReleaseTag("o", "r", false, nil)
	if err == nil {
		t.Fatal("LatestReleaseTag() should return error for empty releases")
	}
}

func TestLatestReleaseTag_NoVersionLike(t *testing.T) {
	listJSON := `[` +
		`{"tagName":"nightly"},` +
		`{"tagName":"dev"},` +
		`{"tagName":"main"}` +
		`]`
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --exclude-pre-releases --json tagName"] = []byte(listJSON)

	c := NewClientWithRunner(stub)
	_, err := c.LatestReleaseTag("o", "r", false, nil)
	if err == nil {
		t.Fatal("LatestReleaseTag() should return error when no version-like tags exist")
	}
}

func TestLatestReleaseTag_SortsByVersion_Mixed(t *testing.T) {
	// Mix of version-like and non-version-like; should pick highest version
	listJSON := `[` +
		`{"tagName":"nightly"},` +
		`{"tagName":"v1.2.3"},` +
		`{"tagName":"v0.9.0"},` +
		`{"tagName":"latest"}` +
		`]`
	stub := NewStubRunner()
	stub.Outputs["gh release list -R o/r --limit 100 --exclude-pre-releases --json tagName"] = []byte(listJSON)

	c := NewClientWithRunner(stub)
	tag, err := c.LatestReleaseTag("o", "r", false, nil)
	if err != nil {
		t.Fatalf("LatestReleaseTag(): %v", err)
	}
	if tag != "v1.2.3" {
		t.Errorf("tag = %q, want v1.2.3", tag)
	}
}

// TestEnsureReleaseWithDescription verifies the custom title/notes path used
// by the dependency-upload pipelines (vendored/go/npm): the release is
// created with the caller's title and --notes instead of --generate-notes.
func TestEnsureReleaseWithDescription(t *testing.T) {
	stub := NewStubRunner()
	stub.Errors["gh release view v1.0.0 -R foo/bar"] = notFoundGHError(t)

	rec := newArgvRecorder(stub)
	c := NewClientWithRunner(rec)
	err := c.EnsureReleaseWithDescription("foo", "bar", "v1.0.0", "pkg deps", "vendored dependency cache for pkg")
	if err != nil {
		t.Fatalf("EnsureReleaseWithDescription(): %v", err)
	}
	if !rec.ran("gh release create v1.0.0 --title pkg deps --notes vendored dependency cache for pkg -R foo/bar") {
		t.Errorf("expected custom title/notes create, ran: %v", rec.argv)
	}
	if rec.ran("gh release create v1.0.0 --title v1.0.0 --generate-notes -R foo/bar") {
		t.Errorf("must not fall back to the generated-notes create, ran: %v", rec.argv)
	}
}

// TestIsNotFound_HTTP404NotMisread pins the access-error guard: gh reports
// private/restricted repos as "HTTP 404: Not Found" — that is an auth/scoping
// problem, not a missing release, and must not trigger a create attempt.
