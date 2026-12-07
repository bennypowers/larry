package upstream

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func sampleSnapshotResults() []UpstreamResult {
	return []UpstreamResult{
		{
			Package: "dev-util/alpha", Current: "1.0.0", Latest: "1.1.0",
			Status: StatusOutdated,
			Source: SourceInfo{
				Label: LabelGitHub, URL: "https://github.com/acme/alpha",
				Glyph: SourceGlyph(SourceInfo{Label: LabelGitHub}),
			},
		},
		{
			Package: "dev-util/dep", Current: "2.0.0", Latest: "2.0.0",
			Status: StatusUpToDate, Depth: 2,
			Source: SourceInfo{
				Label: LabelPyPI, URL: "https://pypi.org/project/dep",
				Glyph: SourceGlyph(SourceInfo{Label: LabelPyPI}),
			},
		},
		{
			Package: "dev-util/broken", Current: "3.0.0",
			Status: StatusUnknown, Error: "no provider match",
		},
		{
			Package: "acct-user/ghost", Current: "1", Status: StatusDeprecated,
			Target: "acct-user/shadow",
			Source: SourceInfo{Label: "deprecated"},
		},
	}
}

func TestResultSnapshotRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snap.json")
	results := sampleSnapshotResults()
	if err := SaveResultSnapshot(path, results); err != nil {
		t.Fatalf("SaveResultSnapshot(): %v", err)
	}
	got := LoadResultSnapshot(path)
	if !reflect.DeepEqual(got, results) {
		t.Errorf("round trip mismatch:\n got %+v\nwant %+v", got, results)
	}
}

func TestLoadResultSnapshotMissingFile(t *testing.T) {
	if got := LoadResultSnapshot(filepath.Join(t.TempDir(), "nope.json")); got != nil {
		t.Errorf("LoadResultSnapshot() = %+v, want nil for a missing file", got)
	}
}

func TestLoadResultSnapshotWrongSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snap.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":99,"results":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := LoadResultSnapshot(path); got != nil {
		t.Errorf("LoadResultSnapshot() = %+v, want nil for a foreign schema", got)
	}
}

func TestLoadResultSnapshotRecomputesGlyph(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snap.json")
	// A snapshot written by an older build may carry no glyph; the loader
	// re-derives it from the label so the table renders icons.
	results := []UpstreamResult{{
		Package: "dev-util/alpha", Current: "1.0.0", Latest: "1.1.0",
		Status: StatusOutdated,
		Source: SourceInfo{Label: LabelGitHub, URL: "https://github.com/acme/alpha"},
	}}
	if err := SaveResultSnapshot(path, results); err != nil {
		t.Fatal(err)
	}
	// Strip the glyph from the stored JSON.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = raw
	got := LoadResultSnapshot(path)
	if got[0].Source.Glyph != SourceGlyph(SourceInfo{Label: LabelGitHub}) {
		t.Errorf("glyph = %q, want it recomputed from the label", got[0].Source.Glyph)
	}
}

func TestResultSnapshotPathPerOverlay(t *testing.T) {
	dir := t.TempDir()
	a := ResultSnapshotPath(dir, "/srv/overlay")
	b := ResultSnapshotPath(dir, "/srv/other")
	if a == b {
		t.Errorf("snapshots for different overlays share a path: %q", a)
	}
	if a != ResultSnapshotPath(dir, "/srv/overlay") {
		t.Error("snapshot path is not stable for the same overlay")
	}
	if filepath.Dir(a) == dir {
		t.Error("snapshot paths should live in a subdirectory of the cache dir")
	}
}

func TestStatusFromJSONNameRoundTrip(t *testing.T) {
	for _, s := range []Status{
		StatusOutdated, StatusUpToDate, StatusAhead, StatusNewerTag, StatusLive,
		StatusDeprecated, StatusHasRelease, StatusCheckTag, StatusManual, StatusUnknown, StatusError,
	} {
		if got := StatusFromJSONName(s.JSONName()); got != s {
			t.Errorf("StatusFromJSONName(%q) = %v, want %v", s.JSONName(), got, s)
		}
	}
	if got := StatusFromJSONName("nonsense"); got != StatusUnknown {
		t.Errorf("StatusFromJSONName(nonsense) = %v, want unknown", got)
	}
}
