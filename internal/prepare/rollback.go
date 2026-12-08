package prepare

import (
	"errors"
	"fmt"
	"os"
)

// Backup creates a .bak backup of a file. It refuses to clobber an existing
// .bak: a stale backup means a previous run died mid-flight, and overwriting
// it would destroy the true original file. The user decides what to do with
// the stale .bak; the error names it.
func Backup(path string) error {
	bak := path + ".bak"
	switch _, err := os.Lstat(bak); {
	case err == nil:
		return fmt.Errorf("backup: %s already exists — a previous run may have been interrupted; resolve it before retrying", bak)
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(bak, data, 0o644)
}

// Restore restores a .bak backup.
func Restore(path string) error {
	data, err := os.ReadFile(path + ".bak")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
