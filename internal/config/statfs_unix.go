//go:build unix

package config

import "syscall"

// FreeSpaceBytes returns the free bytes available to unprivileged users on
// the filesystem holding path, via statfs. Note this is filesystem-wide
// free space, not the calling user's disk quota.
func FreeSpaceBytes(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
