package test

import (
	"os"
	"strings"
	"testing"
)

// containerfilePath is the shipped test Containerfile that
// findContainerfile (container.go) resolves at the overlay root. go test
// always runs with the working directory set to the package directory, so
// this relative path is deterministic. The real file is verified rather
// than a testdata copy: a copy would drift from the shipped Containerfile
// and test a snapshot the production path never reads.
const containerfilePath = "../../Containerfile.larry-test"

// readContainerfile reads and returns the Containerfile content.
func readContainerfile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(containerfilePath)
	if err != nil {
		t.Fatalf("read %s: %v", containerfilePath, err)
	}
	return string(b)
}

// stripComments returns lines with everything from the first '#' stripped.
func stripComments(content string) []string {
	var out []string
	for line := range strings.SplitSeq(content, "\n") {
		if idx := strings.Index(line, "#"); idx >= 0 {
			line = line[:idx]
		}
		out = append(out, line)
	}
	return out
}

// --- TestContainerfile_Present ---

func TestContainerfile_Present(t *testing.T) {
	info, err := os.Stat(containerfilePath)
	if err != nil {
		t.Fatalf("%s does not exist or is not accessible: %v", containerfilePath, err)
	}
	if info.Size() == 0 {
		t.Fatalf("%s is empty", containerfilePath)
	}
}

// --- TestContainerfile_UsesGentooStage3 (D1) ---

func TestContainerfile_UsesGentooStage3(t *testing.T) {
	content := readContainerfile(t)
	for line := range strings.SplitSeq(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "FROM" {
			want := "docker.io/gentoo/stage3:amd64-openrc"
			if fields[1] != want {
				t.Errorf("first FROM image = %q; want %q", fields[1], want)
			}
			return
		}
	}
	t.Fatal("no FROM instruction found in Containerfile.larry-test")
}

// --- TestContainerfile_NotUbuntu (D2) ---

func TestContainerfile_NotUbuntu(t *testing.T) {
	content := readContainerfile(t)
	lower := strings.ToLower(content)
	for _, word := range []string{"ubuntu", "apt-get"} {
		if strings.Contains(lower, word) {
			t.Errorf("Containerfile must not reference %s", word)
		}
	}
	for _, instr := range []string{"useradd", "EPREFIX"} {
		if strings.Contains(content, instr) {
			t.Errorf("Containerfile must not contain %q", instr)
		}
	}
}

// --- TestContainerfile_ConfiguresReposConf ---

func TestContainerfile_ConfiguresReposConf(t *testing.T) {
	content := readContainerfile(t)
	if !strings.Contains(content, "/etc/portage/repos.conf") {
		t.Error("Containerfile must configure /etc/portage/repos.conf")
	}
	if !strings.Contains(content, "location = /var/db/repos/") {
		t.Error("Containerfile must set location = /var/db/repos/")
	}
}

// --- TestContainerfile_SetsDistdirAndPkgdir ---

func TestContainerfile_SetsDistdirAndPkgdir(t *testing.T) {
	content := readContainerfile(t)
	if !strings.Contains(content, `DISTDIR="/var/cache/distfiles"`) {
		t.Error(`Containerfile must set DISTDIR="/var/cache/distfiles"`)
	}
	if !strings.Contains(content, `PKGDIR="/var/cache/binpkgs"`) {
		t.Error(`Containerfile must set PKGDIR="/var/cache/binpkgs"`)
	}
}

// --- TestContainerfile_SyncsPortageTree ---

func TestContainerfile_SyncsPortageTree(t *testing.T) {
	// Continuation lines (backslash) are joined so RUNs spanning lines are
	// checked as one command.
	content := readContainerfile(t)
	var joined strings.Builder
	for _, line := range stripComments(content) {
		trimmed := strings.TrimSpace(line)
		if rest, ok := strings.CutSuffix(trimmed, "\\"); ok {
			joined.WriteString(rest)
			joined.WriteString(" ")
			continue
		}
		if strings.HasPrefix(joined.String(), "RUN ") {
			cmd := strings.TrimSpace(joined.String()[4:] + " " + trimmed)
			joined.Reset()
			if strings.Contains(cmd, "emaint sync -r gentoo") {
				return
			}
		}
		if strings.HasPrefix(trimmed, "RUN ") {
			cmd := strings.TrimSpace(trimmed[4:])
			if strings.Contains(cmd, "emaint sync -r gentoo") {
				return
			}
		}
	}
	t.Error("Containerfile must sync the gentoo tree with emaint")
}

// --- TestContainerfile_HasGentooSyncArgs (plan 38) ---

func TestContainerfile_HasGentooSyncArgs(t *testing.T) {
	content := readContainerfile(t)
	for _, line := range stripComments(content) {
		if strings.TrimSpace(line) == `ARG GENTOO_SYNC_TYPE=""` {
			return
		}
	}
	t.Error(`Containerfile must declare ARG GENTOO_SYNC_TYPE=""`)
}

func TestContainerfile_HasGentooSyncURIArg(t *testing.T) {
	content := readContainerfile(t)
	for _, line := range stripComments(content) {
		if strings.TrimSpace(line) == `ARG GENTOO_SYNC_URI=""` {
			return
		}
	}
	t.Error(`Containerfile must declare ARG GENTOO_SYNC_URI=""`)
}

// --- TestContainerfile_GitSyncInstallsGitFirst (plan 38) ---

// collectCommands joins backslash-continued lines and returns the RUN
// command bodies in order.
func collectCommands(content string) []string {
	var joined strings.Builder
	var commands []string
	for _, line := range stripComments(content) {
		trimmed := strings.TrimSpace(line)
		if rest, ok := strings.CutSuffix(trimmed, "\\"); ok {
			joined.WriteString(rest)
			joined.WriteString(" ")
			continue
		}
		full := strings.TrimSpace(joined.String() + " " + trimmed)
		joined.Reset()
		if strings.HasPrefix(full, "RUN ") {
			commands = append(commands, full[4:])
		}
	}
	return commands
}

func TestContainerfile_GitSyncBorrowsHostGit(t *testing.T) {
	content := readContainerfile(t)

	// stage3 has no git and emerge cannot run before the first sync (the
	// profile is invalid until the tree exists), so a git sync must borrow
	// the host's git binary from the build context — not emerge it.
	if !strings.Contains(content, "COPY host-git* /tmp/larry-donor/") {
		t.Error("Containerfile must COPY the donated host-git binary (wildcard so rsync builds stay no-op)")
	}

	commands := collectCommands(content)
	donorBeforeSync, confGuarded, noEmergeBeforeSync := false, false, true
	for _, cmd := range commands {
		if strings.Contains(cmd, "emaint sync -r gentoo") {
			idxGit := strings.Index(cmd, "/tmp/larry-donor/host-git")
			idxSync := strings.Index(cmd, "emaint sync -r gentoo")
			if strings.Contains(cmd, `"$GENTOO_SYNC_TYPE" = "git"`) && idxGit >= 0 && idxSync > idxGit {
				donorBeforeSync = true
			}
			if strings.Contains(cmd, "dev-vcs/git") {
				noEmergeBeforeSync = false
			}
		}
		if strings.Contains(cmd, "repos.conf/gentoo.conf") {
			if strings.Contains(cmd, `"$GENTOO_SYNC_TYPE"`) && strings.Contains(cmd, `"$GENTOO_SYNC_URI"`) &&
				strings.Contains(cmd, "[gentoo]") && strings.Contains(cmd, "sync-type = %s") && strings.Contains(cmd, "sync-uri = %s") {
				confGuarded = true
			}
		}
	}

	if !donorBeforeSync {
		t.Error("the donated host git must be installed before 'emaint sync -r gentoo', guarded on GENTOO_SYNC_TYPE=git")
	}
	if !noEmergeBeforeSync {
		t.Error("the gentoo sync RUN must not emerge dev-vcs/git — portage cannot run before the first sync")
	}
	if !confGuarded {
		t.Error("Containerfile must write repos.conf/gentoo.conf guarded on both GENTOO_SYNC_TYPE and GENTOO_SYNC_URI being set")
	}
}

// --- TestContainerfile_HasRepoArg ---

func TestContainerfile_HasRepoArg(t *testing.T) {
	content := readContainerfile(t)
	var foundRepo, foundVCards, foundGpu bool
	for _, line := range stripComments(content) {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "ARG REPO="):
			foundRepo = true
			if strings.TrimSpace(trimmed[8:]) == "" {
				t.Error("ARG REPO= must have a default value")
			}
		case strings.HasPrefix(trimmed, "ARG VIDEO_CARDS="):
			foundVCards = true
			if strings.TrimSpace(trimmed[14:]) == "" {
				t.Error("ARG VIDEO_CARDS= must have a default value")
			}
		case strings.HasPrefix(trimmed, "ARG AMDGPU_TARGETS="):
			foundGpu = true
			if strings.TrimSpace(trimmed[19:]) == "" {
				t.Error("ARG AMDGPU_TARGETS= must have a default value")
			}
		}
	}
	if !foundRepo {
		t.Error("Containerfile must have ARG REPO=")
	}
	if !foundVCards {
		t.Error("Containerfile must have ARG VIDEO_CARDS=")
	}
	if !foundGpu {
		t.Error("Containerfile must have ARG AMDGPU_TARGETS=")
	}
}
