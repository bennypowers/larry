package ebuild

import "strings"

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
