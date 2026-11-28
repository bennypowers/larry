package test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// GentooRepoPath is the host location of the ::gentoo checkout.
var GentooRepoPath = "/var/db/repos/gentoo"

// reposConfDir is where the host's Portage repository configuration lives
// (injectable in tests).
var reposConfDir = "/etc/portage/repos.conf"

// SyncSource describes how the host keeps ::gentoo fresh. The zero value
// means "no host configuration found"; the Containerfile then keeps its
// built-in default (public rsync).
type SyncSource struct {
	SyncType string // "git" or "rsync"
	SyncURI  string
}

// DetectGentooSyncSource finds how the host keeps the ::gentoo tree at
// repoPath fresh. Detection order (first hit wins):
//
//  1. git checkout: <repoPath>/.git exists (file or dir) → origin URL via
//     `git -C <repoPath> remote get-url origin`. Covers local git mirrors.
//  2. repos.conf: [gentoo] sync-type / sync-uri in gentoo.conf plus *.conf
//     drop-ins (later files override), rsync-style configs.
//  3. fallback: zero value — the Containerfile default applies.
//
// Pure detection: no side effects, no network.
func DetectGentooSyncSource(repoPath string, runner CmdRunner) (SyncSource, error) {
	if repoPath != "" {
		if _, err := os.Stat(filepath.Join(repoPath, ".git")); err == nil {
			url, err := gitRemoteURL(repoPath, runner)
			if err != nil {
				return SyncSource{}, fmt.Errorf("reading origin of %s: %w", repoPath, err)
			}
			return SyncSource{SyncType: "git", SyncURI: url}, nil
		}
	}
	syncType, syncURI := parseGentooReposConf(reposConfDir)
	if syncType == "" || syncURI == "" {
		return SyncSource{}, nil
	}
	return SyncSource{SyncType: syncType, SyncURI: syncURI}, nil
}

// gitRemoteURL reads the origin URL of a git checkout, preferring a runner
// with output capture; runners without capture fall back to direct exec.
func gitRemoteURL(repoPath string, runner CmdRunner) (string, error) {
	args := []string{"-C", repoPath, "remote", "get-url", "origin"}
	if runner != nil {
		if cap, ok := runner.(OutputRunner); ok {
			out, err := cap.RunCapture("git", args...)
			if err != nil {
				return "", err
			}
			return requireURL(out)
		}
	}
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return "", err
	}
	return requireURL(string(out))
}

func requireURL(out string) (string, error) {
	url := strings.TrimSpace(out)
	if url == "" {
		return "", fmt.Errorf("git remote get-url origin printed nothing (no origin remote?)")
	}
	return url, nil
}

// parseGentooReposConf collects sync-type/sync-uri from the [gentoo] section
// of gentoo.conf and every *.conf drop-in. gentoo.conf is read first, then
// the drop-ins in glob order, so a drop-in overrides gentoo.conf.
func parseGentooReposConf(dir string) (syncType, syncURI string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".conf") {
			continue
		}
		files = append(files, e.Name())
	}
	sort.Strings(files)

	var ordered []string
	for _, f := range files {
		if f == "gentoo.conf" {
			ordered = append([]string{f}, ordered...)
		} else {
			ordered = append(ordered, f)
		}
	}

	for _, name := range ordered {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		section := ""
		for line := range strings.SplitSeq(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = strings.Trim(line, "[]")
				continue
			}
			if section != "gentoo" {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			switch strings.TrimSpace(key) {
			case "sync-type":
				syncType = strings.TrimSpace(value)
			case "sync-uri":
				syncURI = strings.TrimSpace(value)
			}
		}
	}
	return syncType, syncURI
}
