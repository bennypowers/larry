package ebuild

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Plan 39 T1 — ExtractPatches: one parser for PATCHES=( ... ) lists.
// Pure: no variable expansion (the caller expands via BuildVariableMap +
// ExpandVariables), no filesystem access.

func TestExtractPatches(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "single_line",
			raw:  `PATCHES=( "foo.patch" "bar.patch" )`,
			want: []string{"foo.patch", "bar.patch"},
		},
		{
			name: "multi_line_filesdir",
			raw: `PATCHES=(
	"${FILESDIR}/${PN}-${PV}-r1-icu-version.patch"
	"${FILESDIR}/${PN}-${PV}-r1-mimalloc-v3.patch"
)`,
			want: []string{
				"${FILESDIR}/${PN}-${PV}-r1-icu-version.patch",
				"${FILESDIR}/${PN}-${PV}-r1-mimalloc-v3.patch",
			},
		},
		{
			name: "ladybird_r2_shape",
			raw: `# The icu, mimalloc and third-party-warnings patches are unchanged.
PATCHES=(
	"${FILESDIR}/${PN}-${PV}-r1-icu-version.patch"
	"${FILESDIR}/${PN}-${PV}-r1-mimalloc-v3.patch"
	"${FILESDIR}/${PN}-${PV}-r1-cmake-no-third-party-warnings.patch"
	"${FILESDIR}/${PN}-${PV}-r2-cmake-no-python-venv.patch"
)`,
			want: []string{
				"${FILESDIR}/${PN}-${PV}-r1-icu-version.patch",
				"${FILESDIR}/${PN}-${PV}-r1-mimalloc-v3.patch",
				"${FILESDIR}/${PN}-${PV}-r1-cmake-no-third-party-warnings.patch",
				"${FILESDIR}/${PN}-${PV}-r2-cmake-no-python-venv.patch",
			},
		},
		{
			name: "bare_unquoted",
			raw:  `PATCHES=( a.patch b.patch )`,
			want: []string{"a.patch", "b.patch"},
		},
		{
			name: "inline_comment",
			raw:  `PATCHES=( "a.patch" # trailing note )`,
			want: []string{"a.patch"},
		},
		{
			name: "comment_lines_inside",
			raw: `PATCHES=(
	# a comment
	"a.patch"
)`,
			want: []string{"a.patch"},
		},
		{
			name: "empty_list",
			raw:  `PATCHES=()`,
			want: nil,
		},
		{
			name: "absent_variable",
			raw:  "SRC_URI=\"https://example.com/foo-1.0.tar.gz\"\n",
			want: nil,
		},
		{
			name: "single_entry",
			raw:  `PATCHES=( "only.patch" )`,
			want: []string{"only.patch"},
		},
		{
			name: "closing_paren_own_line_with_trailing",
			raw: `PATCHES=(
	"a.patch"
) # done`,
			want: []string{"a.patch"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractPatches(tt.raw)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ExtractPatches() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestExtractPatches_MultiLineQuotedValueNotConfused(t *testing.T) {
	// A quoted multi-line value earlier in the file must not swallow the
	// PATCHES list.
	raw := `DESCRIPTION="Truly
independent browser"
PATCHES=( "x.patch" )`
	got := ExtractPatches(raw)
	want := []string{"x.patch"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// ---------------------------------------------------------------------------
// Plan 41 — DetectPatchRefs: merged detection (PATCHES + epatch/eapply + fs)
// ---------------------------------------------------------------------------

func TestDetectPatchRefs_PatchesOnly(t *testing.T) {
	raw := "EAPI=8\nPATCHES=( \"${FILESDIR}/fix.patch\" )\n"
	got, fromFS := DetectPatchRefs(raw, "")
	if fromFS {
		t.Error("fromFS must be false for ebuild references")
	}
	want := []string{"${FILESDIR}/fix.patch"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDetectPatchRefs_EpatchEapplyArgs(t *testing.T) {
	raw := `EAPI=7
src_prepare() {
	default
	"${FILESDIR}"/legacy.patch
	epatch "${WORKDIR}"/upstream-fix.patch
	eapply --strip=1 "${FILESDIR}"/nested/other.diff
	epatch_comment_or_something
}
`
	got, fromFS := DetectPatchRefs(raw, "")
	if fromFS {
		t.Error("fromFS must be false for ebuild references")
	}
	want := []string{
		"${WORKDIR}/upstream-fix.patch",
		"${FILESDIR}/nested/other.diff",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDetectPatchRefs_MergesAndDedupes(t *testing.T) {
	raw := `EAPI=8
PATCHES=( "${FILESDIR}/a.patch" )
src_prepare() {
	epatch "${FILESDIR}/b.patch"
	epatch "${FILESDIR}/a.patch"
}
`
	got, _ := DetectPatchRefs(raw, "")
	want := []string{"${FILESDIR}/a.patch", "${FILESDIR}/b.patch"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v (deduped, order preserved)", got, want)
	}
}

func TestDetectPatchRefs_FSFallback(t *testing.T) {
	dir := t.TempDir()
	filesDir := filepath.Join(dir, "files")
	if err := os.MkdirAll(filepath.Join(filesDir, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b.patch", "a.diff", "notes.txt", filepath.Join("nested", "c.patch")} {
		if err := os.WriteFile(filepath.Join(filesDir, name), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	raw := "EAPI=8\nSRC_URI=\"https://example.invalid/${P}.tar.gz\"\n"
	got, fromFS := DetectPatchRefs(raw, filesDir)
	if !fromFS {
		t.Error("fromFS must be true for the files/ fallback")
	}
	want := []string{"a.diff", "b.patch", filepath.Join("nested", "c.patch")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v (sorted, relative, patch-like only)", got, want)
	}
}

func TestDetectPatchRefs_FSFallbackNotUsedWhenReferenced(t *testing.T) {
	dir := t.TempDir()
	filesDir := filepath.Join(dir, "files")
	if err := os.MkdirAll(filesDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filesDir, "orphan.patch"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	raw := "EAPI=8\nPATCHES=( \"${FILESDIR}/fix.patch\" )\n"
	got, fromFS := DetectPatchRefs(raw, filesDir)
	if fromFS {
		t.Error("fs fallback must not fire when the ebuild references patches")
	}
	want := []string{"${FILESDIR}/fix.patch"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDetectPatchRefs_NothingFound(t *testing.T) {
	dir := t.TempDir()
	got, fromFS := DetectPatchRefs("EAPI=8\n", filepath.Join(dir, "missing"))
	if fromFS || len(got) != 0 {
		t.Errorf("got %v fromFS=%v, want nil false", got, fromFS)
	}
}

func TestDetectPatchRefs_IgnoresCommentedOutCalls(t *testing.T) {
	raw := `EAPI=7
src_prepare() {
	# epatch "${FILESDIR}/dead.patch"
	default
}
`
	got, fromFS := DetectPatchRefs(raw, "")
	if fromFS || len(got) != 0 {
		t.Errorf("got %v fromFS=%v, want nil false (commented calls ignored)", got, fromFS)
	}
}
