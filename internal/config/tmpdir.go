package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// defaultMinPortageTmpdirFree is the free space a /tmp filesystem must have
// for larry to prefer it as PORTAGE_TMPDIR. Tunable via the
// portage_tmpdir_min_free config key / $LARRY_PORTAGE_TMPDIR_MIN_FREE.
const defaultMinPortageTmpdirFree = 8 << 30 // 8 GiB

// portageTmpdirExhaustedTTL bounds how long a space-exhausted build keeps
// the next runs off /tmp. After it expires the preflight decides again.
const portageTmpdirExhaustedTTL = 24 * time.Hour

// portageTmpdirFullMarker records that a build died with the PORTAGE_TMPDIR
// filesystem nearly full. Its mtime is the timestamp.
func portageTmpdirFullMarker(cacheDir string) string {
	return filepath.Join(cacheDir, "portage-tmpdir-full")
}

// RecordPortageTmpdirExhausted stamps the exhaustion marker so the next
// ResolvePortageTmpdir call escalates away from the full filesystem.
func RecordPortageTmpdirExhausted(cacheDir string) error {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	f, err := os.Create(portageTmpdirFullMarker(cacheDir))
	if err != nil {
		return err
	}
	return f.Close()
}

// portageTmpdirExhaustedRecently reports whether a build ran out of space
// within the TTL.
func portageTmpdirExhaustedRecently(cacheDir string) bool {
	st, err := os.Stat(portageTmpdirFullMarker(cacheDir))
	if err != nil {
		return false
	}
	return time.Since(st.ModTime()) < portageTmpdirExhaustedTTL
}

// freeSpaceBytes is the statfs probe, a package seam for tests.
var freeSpaceBytes = FreeSpaceBytes

// ResolvePortageTmpdir returns the PORTAGE_TMPDIR to use and whether larry
// chose it itself (managed: safe to clean up after a successful run).
//
// Explicit choices win and are never managed:
//
//  1. override — explicit value from --portage-tmpdir flag
//  2. $LARRY_PORTAGE_TMPDIR
//  3. cfg.PortageTmpdir — from config file
//
// Otherwise the placement policy picks a managed directory:
//
//  4. a build ran out of space recently (within 24h) → <CacheDir>/portage-test
//  5. /tmp has at least PortageTmpdirMinFree free → /tmp/portage-test
//     (fast tmpfs on most systems, wiped on reboot)
//  6. else → <CacheDir>/portage-test (disk; overflow only)
//
// The policy exists because /tmp is frequently a small tmpfs: heavy builds
// (Rust, bun) exhaust it mid-compile and die with SIGBUS and no message.
// Note statfs sees filesystem-wide free space, not per-user disk quotas.
func (c *Config) ResolvePortageTmpdir(override string) (string, bool) {
	if override != "" {
		return override, false
	}
	if v := os.Getenv("LARRY_PORTAGE_TMPDIR"); v != "" {
		return v, false
	}
	if c.PortageTmpdir != "" {
		return c.PortageTmpdir, false
	}
	cacheCandidate := filepath.Join(c.CacheDir, "portage-test")
	if portageTmpdirExhaustedRecently(c.CacheDir) {
		return cacheCandidate, true
	}
	minFree := c.PortageTmpdirMinFree
	if minFree <= 0 {
		minFree = defaultMinPortageTmpdirFree
	}
	if free, err := freeSpaceBytes("/tmp"); err == nil && free >= minFree {
		return "/tmp/portage-test", true
	}
	return cacheCandidate, true
}

// sizeSuffixes are accepted by parseSize, longest suffix first so "GiB"
// beats "G". Multipliers are binary (1024-based).
var sizeSuffixes = []struct {
	suffix string
	mul    int64
}{
	{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30}, {"TIB", 1 << 40},
	{"K", 1 << 10}, {"M", 1 << 20}, {"G", 1 << 30}, {"T", 1 << 40},
}

// parseSize parses a byte size: a plain integer is bytes; a K/M/G/T
// (or KiB/MiB/GiB/TiB) suffix is a binary multiplier. "8G" is 8 GiB.
func parseSize(s string) (int64, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, errors.New("empty size")
	}
	upper := strings.ToUpper(t)
	for _, sf := range sizeSuffixes {
		if strings.HasSuffix(upper, sf.suffix) {
			n, err := strconv.ParseInt(strings.TrimSpace(t[:len(t)-len(sf.suffix)]), 10, 64)
			if err != nil {
				return 0, fmt.Errorf("invalid size %q", s)
			}
			return n * sf.mul, nil
		}
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return n, nil
}
