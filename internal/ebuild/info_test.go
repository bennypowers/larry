package ebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeEbuildFixture writes raw into dir/<cat>/<pn>/<pn>-<pv>.ebuild and
// returns the ebuild path.
func writeEbuildFixture(t *testing.T, cat, name, pv, raw string) string {
	t.Helper()
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, cat, name)
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(pkgDir, name+"-"+pv+".ebuild")
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// ---- TestParseEbuildFromFile_Basics (plan 44 T1) ----
// PN/PV/Category come from the filename (atom.ParseEbuildPath), the other
// fields from the file content.

func TestParseEbuildFromFile_Basics(t *testing.T) {
	path := writeEbuildFixture(t, "dev-python", "requests", "1.0.0", `EAPI=8
DESCRIPTION="A test package"
HOMEPAGE="https://pypi.org/project/requests/"
SRC_URI="mirror://pypi/r/requests/requests-1.0.0.tar.gz"
LICENSE="Apache-2.0"
SLOT="0"
`)
	info, err := ParseEbuildFromFile(path)
	if err != nil {
		t.Fatalf("ParseEbuildFromFile(%q) error: %v", path, err)
	}
	if info.Pkg != "requests" {
		t.Errorf("Pkg = %q, want requests", info.Pkg)
	}
	if info.PVVal != "1.0.0" {
		t.Errorf("PVVal = %q, want 1.0.0", info.PVVal)
	}
	if info.Category != "dev-python" {
		t.Errorf("Category = %q, want dev-python", info.Category)
	}
	if info.PVal != "requests-1.0.0" {
		t.Errorf("PVal = %q, want requests-1.0.0", info.PVal)
	}
	if !strings.Contains(info.SRC_URI, "mirror://pypi") {
		t.Errorf("SRC_URI = %q, want it to contain mirror://pypi", info.SRC_URI)
	}
	if info.HOMEPAGE != "https://pypi.org/project/requests/" {
		t.Errorf("HOMEPAGE = %q", info.HOMEPAGE)
	}
	if info.Raw == "" {
		t.Error("Raw should hold the file content")
	}
}

// ---- TestParseEbuildFromFile_MultiLineSRCURI ----
// `ebuild info` truncated multi-line SRC_URI values; the native parser must
// keep the whole quoted body.

func TestParseEbuildFromFile_MultiLineSRCURI(t *testing.T) {
	path := writeEbuildFixture(t, "dev-util", "vtsls", "0.3.0", `EAPI=8
MY_NPM_NAME="language-server"
SRC_URI="
	mirror://npm/@vtsls/${MY_NPM_NAME}/-/${MY_NPM_NAME}-${PV}.tgz
	https://example.com/extra.tar.gz
"
`)
	info, err := ParseEbuildFromFile(path)
	if err != nil {
		t.Fatalf("ParseEbuildFromFile(%q) error: %v", path, err)
	}
	if !strings.Contains(info.SRC_URI, "mirror://npm/") {
		t.Errorf("SRC_URI missing mirror://npm entry: %q", info.SRC_URI)
	}
	if !strings.Contains(info.SRC_URI, "https://example.com/extra.tar.gz") {
		t.Errorf("SRC_URI missing second entry: %q", info.SRC_URI)
	}
}

// ---- TestParseEbuildFromFile_MyPRefs ----
// MY_P-style custom assignments referenced from SRC_URI/DEPEND.

func TestParseEbuildFromFile_MyPRefs(t *testing.T) {
	path := writeEbuildFixture(t, "dev-libs", "widget", "1.0.0", `EAPI=8
MY_P="widget-src"
SRC_URI="https://example.com/${MY_P}.tar.gz"
`)
	info, err := ParseEbuildFromFile(path)
	if err != nil {
		t.Fatalf("ParseEbuildFromFile(%q) error: %v", path, err)
	}
	if !strings.Contains(info.SRC_URI, "${MY_P}") {
		t.Errorf("SRC_URI should keep the raw ${MY_P} reference for later expansion, got %q", info.SRC_URI)
	}
}

// ---- TestParseEbuildFromFile_DependExpansion ----
// DEPEND/RDEPEND/BDEPEND are extracted and ${…} references between them are
// expanded with the shared whole-file variable map (plan 20a + plan 44).

func TestParseEbuildFromFile_DependExpansion(t *testing.T) {
	path := writeEbuildFixture(t, "dev-libs", "testpkg", "1.0.0", `EAPI=8
DEPEND="dev-libs/foo"
RDEPEND="${DEPEND}
	dev-libs/bar"
BDEPEND="dev-util/qux"
`)
	info, err := ParseEbuildFromFile(path)
	if err != nil {
		t.Fatalf("ParseEbuildFromFile(%q) error: %v", path, err)
	}
	if info.DEPEND != "dev-libs/foo" {
		t.Errorf("DEPEND = %q, want dev-libs/foo", info.DEPEND)
	}
	if info.BDEPEND != "dev-util/qux" {
		t.Errorf("BDEPEND = %q, want dev-util/qux", info.BDEPEND)
	}
	for _, want := range []string{"dev-libs/foo", "dev-libs/bar"} {
		if !strings.Contains(info.RDEPEND, want) {
			t.Errorf("RDEPEND = %q, want it to contain %q", info.RDEPEND, want)
		}
	}
}

// ---- TestParseEbuildFromFile_PNOverride ----
// An in-file PN=/PV= assignment wins over the filename-derived value.

func TestParseEbuildFromFile_PNOverride(t *testing.T) {
	path := writeEbuildFixture(t, "dev-python", "requests", "1.0.0", `EAPI=8
PN="requests-core"
`)
	info, err := ParseEbuildFromFile(path)
	if err != nil {
		t.Fatalf("ParseEbuildFromFile(%q) error: %v", path, err)
	}
	if info.Pkg != "requests-core" {
		t.Errorf("Pkg = %q, want requests-core", info.Pkg)
	}
}

// ---- TestParseEbuildFromFile_InheritAccumulatesAllLines ----
// Multiple `inherit` lines accumulate (ported from the upstream parser test).

func TestParseEbuildFromFile_InheritAccumulatesAllLines(t *testing.T) {
	path := writeEbuildFixture(t, "test-pkg", "my-pkg", "1.0.0", `EAPI=8
inherit pam python-single-r1
DESCRIPTION="x"
inherit systemd tmpfiles
`)
	info, err := ParseEbuildFromFile(path)
	if err != nil {
		t.Fatalf("ParseEbuildFromFile(%q) error: %v", path, err)
	}
	want := []string{"pam", "python-single-r1", "systemd", "tmpfiles"}
	if len(info.Inherit) != len(want) {
		t.Fatalf("Inherit = %v, want %v", info.Inherit, want)
	}
	for i, w := range want {
		if info.Inherit[i] != w {
			t.Errorf("Inherit[%d] = %q, want %q", i, info.Inherit[i], w)
		}
	}
}

// ---- TestParseEbuildFromFile_MissingFile ----

func TestParseEbuildFromFile_MissingFile(t *testing.T) {
	if _, err := ParseEbuildFromFile(filepath.Join(t.TempDir(), "nope-1.0.ebuild")); err == nil {
		t.Fatal("expected error for missing file")
	}
}
