package ebuild

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// ExtractPatches returns the entries of the PATCHES=( ... ) assignment in an
// ebuild, in order. Pure parsing: no variable expansion (callers expand via
// BuildVariableMap + ExpandVariables) and no filesystem access. Returns nil
// when the ebuild has no PATCHES variable or the list is empty.
//
// Handles multi-line lists, quoted and bare entries, and # comments
// (whole-line or trailing). This is the one PATCHES parser — do not add a
// second copy (AGENTS.md).
func ExtractPatches(content string) []string {
	lines := strings.Split(content, "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "PATCHES=(") {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}

	// Collect the list body: from after the opening paren on the start line
	// until the first ')' outside of quotes.
	var body []string
	rest := strings.TrimSpace(lines[start][strings.Index(lines[start], "PATCHES=(")+len("PATCHES=("):])
	inQuote := byte(0)
	if close := scanForCloseParens(rest, &inQuote); close >= 0 {
		body = append(body, rest[:close])
	} else {
		body = append(body, rest)
		for _, l := range lines[start+1:] {
			if close := scanForCloseParens(l, &inQuote); close >= 0 {
				body = append(body, l[:close])
				break
			}
			body = append(body, l)
		}
	}

	var entries []string
	for _, l := range body {
		l = stripComment(l)
		for _, tok := range strings.Fields(l) {
			if tok == "(" || tok == ")" {
				continue
			}
			tok = strings.Trim(tok, `"'`)
			if tok != "" {
				entries = append(entries, tok)
			}
		}
	}
	return entries
}

// scanForCloseParens returns the index of the first ')' outside of quotes in
// s, updating inQuote across calls (so quote state survives line breaks), or
// -1 when s does not contain one.
func scanForCloseParens(s string, inQuote *byte) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if *inQuote != 0 {
			if c == *inQuote {
				*inQuote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			*inQuote = c
		case ')':
			return i
		}
	}
	return -1
}

// stripComment removes a trailing # comment that is not inside quotes.
func stripComment(s string) string {
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			inQuote = c
		case '#':
			return strings.TrimRight(s[:i], " \t")
		}
	}
	return s
}

// DetectPatchRefs returns the patch references a bump-time dry-run should
// cover, merged from three sources in priority order:
//
//  1. entries of the PATCHES=( ... ) assignment (ExtractPatches);
//  2. patch-looking (.patch/.diff) arguments of epatch/eapply calls in the
//     ebuild body — dequoted, option flags (leading "-") skipped, so the
//     common EAPI≤7 style is covered too;
//  3. fallback, only when 1+2 found nothing: every *.patch / *.diff file
//     under filesDir, sorted, returned relative to filesDir.
//
// fromFS reports that the result came from the files/ fallback. An
// unreferenced file may be stale, so callers should treat fallback
// failures as warnings rather than hard errors.
//
// Sources 1+2 are merged deduped with order preserved. Entries are raw
// (unexpanded); callers expand via BuildVariableMap + ExpandVariables.
// This is the one patch-reference detector — do not add a second copy
// (AGENTS.md).
func DetectPatchRefs(content, filesDir string) (entries []string, fromFS bool) {
	entries = append(entries, ExtractPatches(content)...)
	entries = append(entries, extractEpatchArgs(content)...)
	entries = dedupePreserveOrder(entries)
	if len(entries) > 0 {
		return entries, false
	}
	if fs := scanFilesDirPatchRefs(filesDir); len(fs) > 0 {
		return fs, true
	}
	return nil, false
}

// extractEpatchArgs collects patch-looking arguments from epatch/eapply
// calls in the ebuild body. Command detection is word-boundary based
// (epatch_foo and # epatch ... do not match); quoted concatenations like
// "${FILESDIR}"/fix.patch dequote to ${FILESDIR}/fix.patch.
func extractEpatchArgs(content string) []string {
	var out []string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !hasEpatchCall(trimmed) {
			continue
		}
		for _, tok := range strings.Fields(trimmed) {
			// Remove ALL quotes: quoted concatenations like
			// "${WORKDIR}"/x.patch dequote to ${WORKDIR}/x.patch.
			tok = dequote(tok)
			if tok == "" || strings.HasPrefix(tok, "-") {
				continue
			}
			if strings.HasSuffix(tok, ".patch") || strings.HasSuffix(tok, ".diff") {
				out = append(out, tok)
			}
		}
	}
	return out
}

// hasEpatchCall reports whether line invokes epatch or eapply as a command
// (word boundary: not epatch_foo, not myepatch).
func hasEpatchCall(line string) bool {
	for _, cmd := range []string{"epatch", "eapply"} {
		rest := line
		for {
			i := strings.Index(rest, cmd)
			if i < 0 {
				break
			}
			before := i == 0 || !isIdentChar(rest[i-1])
			j := i + len(cmd)
			after := j >= len(rest) || !isIdentChar(rest[j])
			if before && after {
				return true
			}
			rest = rest[i+len(cmd):]
		}
	}
	return false
}

func dequote(s string) string {
	return strings.NewReplacer(`"`, "", `'`, "").Replace(s)
}

func isIdentChar(c byte) bool {
	return c == '_' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// scanFilesDirPatchRefs lists patch-like files under filesDir, sorted,
// relative to filesDir. Nil when filesDir is missing or holds none.
func scanFilesDirPatchRefs(filesDir string) []string {
	if filesDir == "" {
		return nil
	}
	var rel []string
	_ = filepath.WalkDir(filesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".patch") || strings.HasSuffix(name, ".diff") {
			r, rerr := filepath.Rel(filesDir, path)
			if rerr == nil {
				rel = append(rel, r)
			}
		}
		return nil
	})
	if len(rel) == 0 {
		return nil
	}
	sort.Strings(rel)
	return rel
}

func dedupePreserveOrder(in []string) []string {
	var out []string
	seen := make(map[string]bool, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
