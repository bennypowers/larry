package bump

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bennypowers.dev/larry/internal/git"
)

// Rollback reverts the working-tree changes under dir (repo-relative) that
// happened after the before snapshot: tracked files whose status changed are
// checked out from HEAD, files deleted from the worktree are restored, and
// untracked files that did not exist in before are removed. Files already
// present or dirty before the snapshot are left alone, so a user's own
// in-progress work outside this operation survives.
//
// Returns the first restore error, if any; remaining paths are still
// attempted so a single odd file does not strand the rest.
func Rollback(repo *git.Repo, before map[string]git.FileStatus, dir string) error {
	dir = strings.Trim(strings.ReplaceAll(dir, "\\", "/"), "/")

	after, err := repo.Status()
	if err != nil {
		return fmt.Errorf("rollback: status: %w", err)
	}

	root := repo.RootPath()
	var firstErr error
	for path, st := range after {
		if !strings.HasPrefix(path, dir+"/") {
			continue
		}
		// The snapshot only lists paths that were already dirty; a missing
		// entry means the path was unmodified tracked (or absent) at
		// snapshot time. Untracked paths do appear, so for them absence
		// means the operation created the file.
		beforeSt := before[path]
		switch st.Worktree {
		case git.Untracked:
			if _, existed := before[path]; !existed {
				if err := os.Remove(filepath.Join(root, path)); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		case git.Deleted:
			// Deleted tracked file: restore it unless it was already gone.
			if beforeSt.Worktree != git.Deleted {
				if err := repo.CheckoutPath(path); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		default:
			// Modified (or staged): restore when the status changed since the
			// snapshot, so pre-existing dirt is not clobbered.
			if beforeSt.Worktree != st.Worktree {
				if err := repo.CheckoutPath(path); err != nil && firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	return firstErr
}

// SuggestedCommitMessage builds the combined commit message for a
// multi-package bump: "bump: cat/one 1.0.0 → 1.1.0, cat/two -r2".
func SuggestedCommitMessage(results []*BumpResult) string {
	if len(results) == 0 {
		return ""
	}
	parts := make([]string, 0, len(results))
	for _, r := range results {
		if r.Revision > 0 {
			parts = append(parts, fmt.Sprintf("%s -r%d", r.PackageName, r.Revision))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %s → %s", r.PackageName, r.OldVersion, r.NewVersion))
	}
	return "bump: " + strings.Join(parts, ", ")
}
