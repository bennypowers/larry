package test

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ImageMaxAge is the maximum age of the test container image before larry
// rebuilds it. Gentoo netiquette: sync ::gentoo at most once a day.
const ImageMaxAge = 24 * time.Hour

// nowFunc is the injectable clock used by the freshness gate.
var nowFunc = time.Now

// OutputRunner is optionally implemented by CmdRunners that can capture a
// command's stdout (used for `podman image inspect` and git queries).
type OutputRunner interface {
	RunCapture(name string, args ...string) (string, error)
}

// imageFresh reports whether the podman image exists and is younger than
// ImageMaxAge, together with its age (0 when absent). An absent image, an
// inspect failure, or an unparseable Created timestamp all report
// not-fresh (the caller rebuilds) rather than an error.
func imageFresh(name string, runner CmdRunner, now time.Time) (fresh bool, age time.Duration, err error) {
	if runner == nil {
		runner = &realRunner{}
	}
	if err := runner.Run("podman", "image", "exists", name); err != nil {
		return false, 0, nil
	}
	var out string
	if cap, ok := runner.(OutputRunner); ok {
		out, err = cap.RunCapture("podman", "image", "inspect", "--format", "json", name)
	} else {
		out, err = captureOutput("podman", "image", "inspect", "--format", "json", name)
	}
	if err != nil {
		return false, 0, nil
	}
	// JSON inspect emits RFC3339Nano; --format '{{.Created}}' would emit
	// Go's default time format, which is not stable across podman versions.
	var meta []struct {
		Created string `json:"Created"`
	}
	if jerr := json.Unmarshal([]byte(out), &meta); jerr != nil || len(meta) == 0 {
		return false, 0, nil
	}
	parsed, perr := time.Parse(time.RFC3339Nano, strings.TrimSpace(meta[0].Created))
	if perr != nil {
		return false, 0, nil
	}
	age = now.Sub(parsed)
	return age < ImageMaxAge, max(age, 0), nil
}

func captureOutput(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	return string(out), err
}

// humanAge renders an image age for progress messages (e.g. "48h", "30m").
// humanAge renders an image age for progress messages (e.g. "48h", "30m").
// Duration.String() would print "48h0m0s" — format explicitly.
func humanAge(d time.Duration) string {
	if h := int(d.Hours()); h > 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}
