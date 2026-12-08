package github

import (
	"testing"
)

// Plan 45 T1 — prepare pipelines wire their gh copies into Client. Their
// stub runners answer every command with empty output; `release view
// --json assets` with an empty body must read as "no assets reported",
// not a parse failure, so the upload path stays usable through stubs.
func TestListReleaseAssets_EmptyOutput(t *testing.T) {
	runner := NewStubRunner()
	c := NewClientWithRunner(runner)

	assets, err := c.ListReleaseAssets("owner", "repo", "v1.0.0")
	if err != nil {
		t.Fatalf("empty view output must yield no assets, got error: %v", err)
	}
	if len(assets) != 0 {
		t.Errorf("assets = %v, want none", assets)
	}
}
