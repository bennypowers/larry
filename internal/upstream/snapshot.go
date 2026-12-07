package upstream

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// ResultSnapshotSchemaVersion is bumped when the snapshot shape changes
// incompatibly. A snapshot with a different version is discarded.
const ResultSnapshotSchemaVersion = 1

// resultSnapshot is the on-disk form of a completed check. The interactive
// session shows it immediately on launch and refreshes in the background.
type resultSnapshot struct {
	SchemaVersion int              `json:"schema_version"`
	Results       []snapshotResult `json:"results"`
}

type snapshotResult struct {
	Package string     `json:"package"`
	Current string     `json:"current"`
	Latest  string     `json:"latest"`
	Status  string     `json:"status"`
	Source  SourceInfo `json:"source"`
	Target  string     `json:"target,omitempty"`
	Error   string     `json:"error,omitempty"`
	Depth   int        `json:"depth"`
}

// ResultSnapshotPath returns the snapshot file for one overlay inside the
// cache dir. The overlay root is hashed so overlays with names that collide
// on disk never share a snapshot.
func ResultSnapshotPath(cacheDir, overlay string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(overlay)))
	name := hex.EncodeToString(sum[:8]) + ".json"
	return filepath.Join(cacheDir, "snapshots", name)
}

// SaveResultSnapshot writes results atomically: a crash mid-write must never
// leave a half snapshot that the next launch would render.
func SaveResultSnapshot(path string, results []UpstreamResult) error {
	snap := resultSnapshot{
		SchemaVersion: ResultSnapshotSchemaVersion,
		Results:       make([]snapshotResult, 0, len(results)),
	}
	for _, r := range results {
		snap.Results = append(snap.Results, snapshotResult{
			Package: r.Package,
			Current: r.Current,
			Latest:  r.Latest,
			Status:  r.Status.JSONName(),
			Source:  SourceInfo{Label: r.Source.Label, URL: r.Source.URL},
			Target:  r.Target,
			Error:   r.Error,
			Depth:   r.Depth,
		})
	}
	body, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	return nil
}

// LoadResultSnapshot reads a snapshot. A missing, unreadable, corrupt, or
// foreign-schema file yields nil: the caller treats that as "nothing cached".
func LoadResultSnapshot(path string) []UpstreamResult {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var snap resultSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return nil
	}
	if snap.SchemaVersion != ResultSnapshotSchemaVersion {
		return nil
	}
	results := make([]UpstreamResult, 0, len(snap.Results))
	for _, sr := range snap.Results {
		source := sr.Source
		// The glyph is derived from the label; recompute it so snapshots
		// written before glyphs existed still render icons.
		source.Glyph = SourceGlyph(source)
		results = append(results, UpstreamResult{
			Package: sr.Package,
			Current: sr.Current,
			Latest:  sr.Latest,
			Status:  StatusFromJSONName(sr.Status),
			Source:  source,
			Target:  sr.Target,
			Error:   sr.Error,
			Depth:   sr.Depth,
		})
	}
	return results
}
