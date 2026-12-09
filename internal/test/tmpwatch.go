package test

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bennypowers.dev/larry/internal/config"
	"bennypowers.dev/larry/internal/output"
)

const (
	// tmpFullFloor: below this much free space on the PORTAGE_TMPDIR
	// filesystem the build is doomed — every write ENOSPCes or SIGBUSes —
	// so the runner kills it early and the failure gets attributed to space.
	tmpFullFloor = 1 << 30 // 1 GiB

	// defaultSpacePollInterval is how often the runner samples the
	// PORTAGE_TMPDIR filesystem while a build runs. One statfs per poll.
	defaultSpacePollInterval = 2 * time.Second
)

// spacePollInterval is a test seam.
var spacePollInterval = defaultSpacePollInterval

// freeSpaceBytes is the statfs probe (config.FreeSpaceBytes), a test seam.
var freeSpaceBytes = config.FreeSpaceBytes

// watchPortageTmpdir samples the PORTAGE_TMPDIR filesystem while the build
// runs and kills the process group once free space drops below the floor.
// Without it, a build that exhausts a small tmpfs dies with SIGBUS from ar
// (or ENOSPC noise) and no message pointing at the real cause.
//
// The caller must have started the process (cmd.Start) before calling this:
// the goroutine reads cmd.Process, which Start writes. Returns the stop
// function; call it when the child exits. It blocks until the watcher
// goroutine has actually returned, so nothing keeps reading shared state
// (seams like spacePollInterval) after the caller moves on.
func watchPortageTmpdir(env []string, cmd *exec.Cmd) func() {
	dir := ""
	for _, e := range env {
		if s, ok := strings.CutPrefix(e, "PORTAGE_TMPDIR="); ok && s != "" {
			dir = s
		}
	}
	if dir == "" {
		return func() {}
	}
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(spacePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				free, err := freeSpaceBytes(dir)
				if err != nil || free >= tmpFullFloor {
					continue
				}
				if cmd.Process == nil {
					continue // not started yet; keep watching
				}
				output.Tracef("PORTAGE_TMPDIR %s below %d MiB free — killing the build",
					dir, tmpFullFloor>>20)
				killProcessGroup(cmd)
				return
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// spaceExhaustionNote checks the PORTAGE_TMPDIR filesystem after a failed
// run: if it is nearly full the build almost certainly died on the filesystem
// rather than a code defect. It records the exhaustion (the next run's
// placement policy escalates off this filesystem) and returns an actionable
// note, or "" when space looks fine.
func spaceExhaustionNote(dir, cacheDir string) string {
	free, err := freeSpaceBytes(dir)
	if err != nil || free >= tmpFullFloor {
		return ""
	}
	_ = config.RecordPortageTmpdirExhausted(cacheDir)
	return fmt.Sprintf(" — PORTAGE_TMPDIR %s ran out of space (%d MiB free); "+
		"the next run escalates to %s; override with --portage-tmpdir",
		dir, free>>20, filepath.Join(cacheDir, "portage-test"))
}
