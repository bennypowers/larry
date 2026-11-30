package ebuild

import (
	"reflect"
	"testing"
)

// Plan 39 T1 — ExtractPatches: one parser for PATCHES=( ... ) lists.
// Pure: no variable expansion (the caller expands via BuildVariableMap +
// ExpandVariables), no filesystem access.

func TestExtractPatches(t *testing.T) {
	tests := []struct {
		name  string
		raw   string
		want  []string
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
