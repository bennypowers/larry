package upstream

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

)

// ─── Atom Extraction Tests ───────────────────────────────────────────────────

// TestExtractAtoms is one table-driven test with exact inputs and outputs.
func TestExtractAtoms(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{
			input:    ">=dev-libs/foo-1.2.3:0=[bar]",
			expected: []string{"dev-libs/foo"},
		},
		{
			input:    "|| ( a-cat/b c-cat/d )",
			expected: []string{"a-cat/b", "c-cat/d"},
		},
		{
			input:    "python? ( dev-python/x )",
			expected: []string{"dev-python/x"},
		},
		{
			input:    "dev-libs/foo dev-libs/foo",
			expected: []string{"dev-libs/foo"},
		},
		{
			input:    "dev-libs/libstdc++",
			expected: []string{"dev-libs/libstdc++"}, // D9: + and . in name
		},
		{
			input:    "dev-python/zope.interface",
			expected: []string{"dev-python/zope.interface"}, // D9
		},
		{
			input:    "app-text/docbook-xml-dtd",
			expected: []string{"app-text/docbook-xml-dtd"},
		},
		{
			input:    ">=dev-lang/python-exec-2.4.6",
			expected: []string{"dev-lang/python-exec"},
		},
		{
			input:    "sys-libs/db-5.3:=",
			expected: []string{"sys-libs/db"},
		},
		{
			input:    "",
			expected: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := extractAtoms(tc.input)
			if len(got) != len(tc.expected) {
				t.Fatalf("expected %v, got %v", tc.expected, got)
			}
			for i, exp := range tc.expected {
				if got[i] != exp {
					t.Errorf("got[%d] = %q, want %q", i, got[i], exp)
				}
			}
		})
	}
}

// TestExtractAtoms_Existing verifies the pre-existing test cases still work.
func TestExtractAtoms_Simple(t *testing.T) {
	input := ">=dev-lang/python-3.9"
	atoms := extractAtoms(input)
	if len(atoms) != 1 {
		t.Fatalf("expected 1 atom, got %d", len(atoms))
	}
	if atoms[0] != "dev-lang/python" {
		t.Errorf("expected 'dev-lang/python', got %q", atoms[0])
	}
}

func TestExtractAtoms_Multi(t *testing.T) {
	input := ">=dev-lang/python-3.9 dev-java/icedtea-web"
	atoms := extractAtoms(input)
	if len(atoms) != 2 {
		t.Fatalf("expected 2 atoms, got %d", len(atoms))
	}
	expected := []string{"dev-java/icedtea-web", "dev-lang/python"}
	for i, exp := range expected {
		if atoms[i] != exp {
			t.Errorf("atom[%d] = %q, want %q", i, atoms[i], exp)
		}
	}
}

func TestExtractAtoms_UseFlag(t *testing.T) {
	input := "python? ( dev-python/requests dev-python/urllib3 )"
	atoms := extractAtoms(input)
	if len(atoms) != 2 {
		t.Fatalf("expected 2 atoms from use-flag, got %d: %v", len(atoms), atoms)
	}
	found := map[string]bool{}
	for _, a := range atoms {
		found[a] = true
	}
	if !found["dev-python/requests"] || !found["dev-python/urllib3"] {
		t.Errorf("expected dev-python/requests and dev-python/urllib3, got %v", atoms)
	}
}

func TestExtractAtoms_Disjunction(t *testing.T) {
	input := "|| ( app-crypt/gpgme app-crypt/gpgmepp )"
	atoms := extractAtoms(input)
	if len(atoms) != 2 {
		t.Fatalf("expected 2 atoms from disjunction, got %d: %v", len(atoms), atoms)
	}
}

func TestExtractAtoms_BraceExpansion(t *testing.T) {
	input := "app-arch/bzip2[bzip2?] dev-libs/expat"
	atoms := extractAtoms(input)
	if len(atoms) != 2 {
		t.Fatalf("expected 2 atoms, got %d: %v", len(atoms), atoms)
	}
}

func TestExtractAtoms_VersionSpec(t *testing.T) {
	input := ">=dev-lang/perl-5.32.0"
	atoms := extractAtoms(input)
	if len(atoms) != 1 {
		t.Fatalf("expected 1 atom, got %d", len(atoms))
	}
	if atoms[0] != "dev-lang/perl" {
		t.Errorf("expected 'dev-lang/perl', got %q", atoms[0])
	}
}

func TestExtractAtoms_Empty(t *testing.T) {
	if len(extractAtoms("")) != 0 {
		t.Error("expected 0 atoms from empty string")
	}
	if len(extractAtoms("  ")) != 0 {
		t.Error("expected 0 atoms from whitespace")
	}
}

// ─── ParseEbuildInfo DEPEND tests ────────────────────────────────────────────

// TestParseEbuildInfo_PopulatesDepends verifies that ParseEbuildInfo fills DEPEND,
// RDEPEND, BDEPEND (D2). The ebuild body uses multi-line RDEPEND.
func TestParseEbuildInfo_PopulatesDepends(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "dev-libs", "testpkg")
	if err := os.MkdirAll(pkgDir, 0755); err != nil {
		t.Fatal(err)
	}
	ebuildPath := filepath.Join(pkgDir, "testpkg-1.0.0.ebuild")
	if err := os.WriteFile(ebuildPath, []byte(`EAPI=8
DESCRIPTION="Test"
SLOT="0"
DEPEND="dev-libs/foo"
RDEPEND="${DEPEND}
    dev-libs/bar
    dev-libs/baz"
BDEPEND="dev-util/qux"
`), 0644); err != nil {
		t.Fatal(err)
	}

	ei, err := ParseEbuildInfo(ebuildPath)
	if err != nil {
		t.Fatalf("ParseEbuildInfo: %v", err)
	}

	if ei.DEPEND != "dev-libs/foo" {
		t.Errorf("DEPEND = %q, want %q", ei.DEPEND, "dev-libs/foo")
	}
	if ei.BDEPEND != "dev-util/qux" {
		t.Errorf("BDEPEND = %q, want %q", ei.BDEPEND, "dev-util/qux")
	}
	// RDEPEND should contain all three references (multi-line expansion).
	// The multi-line value expands ${DEPEND} → "dev-libs/foo", so RDEPEND
	// should contain "dev-libs/foo", "dev-libs/bar", "dev-libs/baz".
	rdep := ei.RDEPEND
	if !strings.Contains(rdep, "dev-libs/foo") {
		t.Errorf("RDEPEND missing dev-libs/foo: %q", rdep)
	}
	if !strings.Contains(rdep, "dev-libs/bar") {
		t.Errorf("RDEPEND missing dev-libs/bar: %q", rdep)
	}
	if !strings.Contains(rdep, "dev-libs/baz") {
		t.Errorf("RDEPEND missing dev-libs/baz: %q", rdep)
	}
}

// ─── StripVersion tests ──────────────────────────────────────────────────────

func TestStripVersion(t *testing.T) {
	tests := []struct {
		input  string
		expect string
	}{
		{">=dev-libs/foo-1.2.3:0", "dev-libs/foo"}, // slot then version
		{"dev-libs/foo-1.0", "dev-libs/foo"},
		{"dev-libs/foo", "dev-libs/foo"}, // no version
		{"sys-libs/db-5.3", "sys-libs/db"},
		{"dev-lang/python-exec-2.4.6", "dev-lang/python-exec"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			got := stripVersion(strings.TrimLeft(tc.input, "<>="))
			if got != tc.expect {
				t.Errorf("stripVersion(%q) = %q, want %q", tc.input, got, tc.expect)
			}
		})
	}
}
