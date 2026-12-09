//go:build !unix

package config

import "errors"

// FreeSpaceBytes is unavailable on non-unix platforms; callers treat the
// probe failure as "unknown" and fall back to the cache-dir candidate.
func FreeSpaceBytes(path string) (int64, error) {
	return 0, errors.New("free-space probing requires statfs (unix)")
}
