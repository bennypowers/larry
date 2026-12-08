package ebuild

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"bennypowers.dev/larry/internal/atom"
)

var (
	// assignRe extracts "VARNAME="value"" patterns from SRC_URI.
	// The name may start with '_' (e.g. openvino's _COMMIT="<sha>"): a
	// first char restricted to [A-Z] captures the assignment without the
	// underscore (COMMIT), leaving ${_COMMIT} unexpanded and 404ing fetches.
	assignRe = regexp.MustCompile(`([A-Z_][A-Z0-9_]*)="([^"]*)"`)
	// singleQuoteAssignRe extracts 'VARNAME=value' patterns.
	singleQuoteAssignRe = regexp.MustCompile(`([A-Z_][A-Z0-9_]*)='([^']*)'`)
)

// VariableMap holds variable names and their expanded values for SRC_URI resolution.
type VariableMap map[string]string

// ExpandVariables expands all ${VAR} and $VAR references in a string using the provided VariableMap.
// It handles nested variable references by iterating until no more replacements are possible.
// Supports: ${VAR}, ${VAR//pattern/replacement}, ${VAR//pattern}
func ExpandVariables(input string, vars VariableMap) string {
	if input == "" || vars == nil {
		return input
	}

	maxIter := 10
	for i := 0; i < maxIter; i++ {
		original := input
		var result strings.Builder
		remaining := input

		for len(remaining) > 0 {
			// Find the next ${ or $ reference
			braceIdx := strings.Index(remaining, "${")
			dollarIdx := strings.Index(remaining, "$")

			// Determine which comes first
			var pos int
			if braceIdx >= 0 && dollarIdx >= 0 {
				if braceIdx < dollarIdx {
					pos = braceIdx
				} else {
					pos = dollarIdx
				}
			} else if braceIdx >= 0 {
				pos = braceIdx
			} else {
				pos = dollarIdx
			}

			// If no reference found, write the rest and exit
			if pos < 0 {
				result.WriteString(remaining)
				break
			}

			// Write everything before the reference
			result.WriteString(remaining[:pos])

			if remaining[pos] == '$' && pos+1 < len(remaining) && remaining[pos+1] == '{' {
				// ${VAR} or ${VAR//...} form
				remaining = remaining[pos+2:]
				end := strings.Index(remaining, "}")
				if end < 0 {
					result.WriteString("${")
					result.WriteString(remaining)
					remaining = ""
					break
				}
				inner := remaining[:end]
				remaining = remaining[end+1:]

				varName, hasManip, sepIdx := extractVarName(inner)
				val, ok := vars[varName]
				if !ok {
					result.WriteString("${")
					result.WriteString(inner)
					result.WriteString("}")
					continue
				}

				if hasManip {
					val = applyBashManip(val, inner[sepIdx:])
				}
				result.WriteString(val)
			} else {
				// $VAR form (no braces)
				remaining = remaining[pos+1:]
				// Extract variable name: [A-Za-z_][A-Za-z0-9_]*
				varEnd := 0
				for varEnd < len(remaining) && (remaining[varEnd] >= 'a' && remaining[varEnd] <= 'z' ||
					remaining[varEnd] >= 'A' && remaining[varEnd] <= 'Z' ||
					remaining[varEnd] >= '0' && remaining[varEnd] <= '9' ||
					remaining[varEnd] == '_') {
					varEnd++
				}
				if varEnd == 0 {
					// No valid var name after $, write as-is
					result.WriteString("$")
					continue
				}
				varName := remaining[:varEnd]
				remaining = remaining[varEnd:]

				val, ok := vars[varName]
				if !ok {
					result.WriteString("$")
					result.WriteString(varName)
					continue
				}
				result.WriteString(val)
			}
		}

		input = result.String()
		if input == original {
			break
		}
	}

	return input
}

// extractVarName extracts the variable name and its bash operator from an
// inner ${...} expression. As in bash, the FIRST operator character after
// the name decides the operation: %/%% strip a suffix, #/## strip a
// prefix, // and / substitute, :: and : take a substring, = assigns.
// Patterns may themselves contain operator characters (${VAR%/x/y} strips
// the suffix "/x/y"; ${VAR/a%b/c} substitutes), so scanning for the first
// operator — not for a preferred one — is what keeps them apart.
// Returns (varName, hasManipulation, operatorIndex); operatorIndex is the
// position of the first operator character (-1 for plain references).
func extractVarName(inner string) (varName string, hasManip bool, sepIdx int) {
	for i := 1; i < len(inner); i++ {
		switch inner[i] {
		case '%', '#', '/':
			return inner[:i], true, i
		case ':':
			// A ':' that is neither doubled nor followed by a digit is not
			// a substring operator; treat the expression as a plain
			// reference (arithmetic offsets are unsupported).
			if i+1 < len(inner) && (inner[i+1] == ':' || (inner[i+1] >= '0' && inner[i+1] <= '9')) {
				return inner[:i], true, i
			}
			return inner, false, -1
		case '=':
			// ${VAR="value"} — assignment, no manipulation applied.
			return inner[:i], false, i
		}
	}
	return inner, false, -1
}

// globStripSuffix removes the shortest (longest=false) or longest
// (longest=true) suffix of value that glob-matches pattern, bash-style.
// Unchanged when nothing matches.
func globStripSuffix(value, pattern string, longest bool) string {
	re, err := globToRegexp(pattern)
	if err != nil {
		return value
	}
	best := -1
	for k := 1; k <= len(value); k++ {
		if re.MatchString(value[len(value)-k:]) {
			best = k
			if !longest {
				return value[:len(value)-k]
			}
		}
	}
	if best < 0 {
		return value
	}
	return value[:len(value)-best]
}

// globStripPrefix is globStripSuffix for prefixes: ${VAR#pat} / ${VAR##pat}.
func globStripPrefix(value, pattern string, longest bool) string {
	re, err := globToRegexp(pattern)
	if err != nil {
		return value
	}
	best := -1
	for k := 1; k <= len(value); k++ {
		if re.MatchString(value[:k]) {
			best = k
			if !longest {
				return value[k:]
			}
		}
	}
	if best < 0 {
		return value
	}
	return value[best:]
}

// globToRegexp converts a bash glob pattern to an anchored regexp. Unlike
// path.Match semantics, * and ? match any byte including '/': ${var%pattern}
// patterns are not path-constrained, so path.Match is not usable here.
func globToRegexp(pattern string) (*regexp.Regexp, error) {
	var sb strings.Builder
	sb.WriteString(`^`)
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; c {
		case '*':
			sb.WriteString(`.*`)
		case '?':
			sb.WriteByte('.')
		case '[':
			j := i + 1
			if j < len(pattern) && pattern[j] == '!' {
				// bash negation [!...] — regexp uses [^...]
				sb.WriteString(`[^`)
				j++
			} else {
				sb.WriteByte('[')
			}
			for j < len(pattern) && pattern[j] != ']' {
				sb.WriteString(regexp.QuoteMeta(string(pattern[j])))
				j++
			}
			if j >= len(pattern) {
				return nil, fmt.Errorf("unterminated character class in glob %q", pattern)
			}
			sb.WriteByte(']')
			i = j
		default:
			sb.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	sb.WriteByte('$')
	return regexp.Compile(sb.String())
}

// parseIntOrDefault parses a decimal string as an int, returning 0 if non-numeric.
func parseIntOrDefault(s string) int {
	if s == "" {
		return 0
	}
	var n int
	_, err := fmt.Sscanf(s, "%d", &n)
	if err != nil {
		return 0
	}
	return n
}

// applyBashManip applies bash-style string manipulation from a ${VAR} inner expression.
// The manip string is everything after the operator (/, //, :, or ::) inside ${...}.
func applyBashManip(value, manip string) string {
	// Suffix strip: ${VAR%pat} (shortest) / ${VAR%%pat} (longest).
	if manip[0] == '%' {
		pattern := manip[1:]
		longest := strings.HasPrefix(manip, "%%")
		if longest {
			pattern = manip[2:]
		}
		return globStripSuffix(value, pattern, longest)
	}
	// Prefix strip: ${VAR#pat} (shortest) / ${VAR##pat} (longest).
	if manip[0] == '#' {
		pattern := manip[1:]
		longest := strings.HasPrefix(manip, "##")
		if longest {
			pattern = manip[2:]
		}
		return globStripPrefix(value, pattern, longest)
	}
	// Check for :: (byte slice from start): ${VAR::N}
	if strings.HasPrefix(manip, "::") {
		n := parseIntOrDefault(manip[2:])
		if n <= 0 {
			return value
		}
		if n >= len(value) {
			return value
		}
		return value[:n]
	}
	if strings.HasPrefix(manip, ":") {
		// ${VAR:N:M} or ${VAR:N}
		parts := strings.SplitN(manip[1:], ":", 2)
		offset := parseIntOrDefault(parts[0])
		if offset >= len(value) {
			return ""
		}
		if len(parts) == 1 {
			return value[offset:]
		}
		length := parseIntOrDefault(parts[1])
		if length == 0 {
			return ""
		}
		end := offset + length
		if end > len(value) {
			end = len(value)
		}
		return value[offset:end]
	}
	// Check for // replacement (all occurrences): ${VAR//pat/repl}
	if strings.HasPrefix(manip, "//") {
		sub := manip[2:]
		idx := strings.Index(sub[1:], "/")
		var pattern, replacement string
		if idx >= 0 {
			sepPos := idx + 1
			pattern = sub[:sepPos]
			replacement = sub[sepPos+1:]
		} else {
			pattern = sub
			replacement = ""
		}
		return strings.ReplaceAll(value, pattern, replacement)
	}
	// Single / replacement (first occurrence): ${VAR/pat/repl}
	if len(manip) >= 1 && manip[0] == '/' {
		sub := manip[1:]
		idx := strings.Index(sub, "/")
		var pattern, replacement string
		if idx >= 0 {
			pattern = sub[:idx]
			replacement = sub[idx+1:]
		} else {
			pattern = sub
			replacement = ""
		}
		return strings.Replace(value, pattern, replacement, 1)
	}
	return value
}

// BuildVariableMap collects every simple top-level assignment in the raw ebuild text
// and adds the Portage core variables derived from pe.
// pe may be nil, in which case only the scanned assignments are returned.
func BuildVariableMap(raw string, pe *atom.ParsedEbuild) VariableMap {
	vars := make(VariableMap)

	// Set core Portage variables from parsed ebuild path
	if pe != nil {
		vars["PN"] = pe.PN
		vars["PV"] = pe.PV
		vars["PR"] = "r" + strconv.Itoa(pe.Revision)
		vars["P"] = pe.P
		vars["PF"] = pe.PF
		vars["CATEGORY"] = pe.Category
	}

	// Scan raw text for simple top-level assignments: VAR="value" or VAR='value'
	// Only collect lines where the closing quote is on the same line.
	// Skip comment lines.
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		// Skip comments
		if strings.HasPrefix(line, "#") {
			continue
		}
		// Match VAR="..." or VAR='...'
		if m := assignRe.FindStringSubmatch(line); len(m) == 3 {
			// Only set if not already in vars (core vars take priority)
			if _, ok := vars[m[1]]; !ok {
				vars[m[1]] = m[2]
			}
		} else if m := singleQuoteAssignRe.FindStringSubmatch(line); len(m) == 3 {
			if _, ok := vars[m[1]]; !ok {
				vars[m[1]] = m[2]
			}
		}
	}

	return vars
}

// ResolveSRCURIWithVars resolves a SRC_URI string with a custom variable map.
// It handles mirror://npm/, mirror://pypi/, and mirror://kernel/; other
// mirror schemes are an error (a guessed URL would 404 silently).
// Pure variable assignments (MY_P="...", etc.) are stripped before URI resolution.
func ResolveSRCURIWithVars(uri string, vars VariableMap) ([]string, error) {
	if uri == "" {
		return nil, nil
	}

	// Pre-process: strip leading "SRC_URI=" prefix if present.
	stripped := strings.TrimSpace(uri)
	if strings.HasPrefix(stripped, "SRC_URI=") {
		stripped = strings.TrimLeft(stripped[8:], " \t=")
		uri = stripped
	}

	rawEntries := splitSRCURI(uri)

	resolved := make([]string, 0, len(rawEntries))
	for _, raw := range rawEntries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}

		// Skip pure variable assignment entries like MY_P="..." or MY_PN="${PV}"
		if isPureAssignment(entry) {
			continue
		}

		// Also strip "SRC_URI=" prefix from individual entries
		// (handles multi-line SRC_URI where assignments and URIs are on same line)
		strippedEntry := strings.TrimSpace(entry)
		if strings.HasPrefix(strippedEntry, "SRC_URI=") {
			strippedEntry = strings.TrimLeft(strippedEntry[8:], " \t=")
			// Strip surrounding quotes
			strippedEntry = strings.TrimSpace(strippedEntry)
			if len(strippedEntry) >= 2 && strippedEntry[0] == '"' && strippedEntry[len(strippedEntry)-1] == '"' {
				strippedEntry = strippedEntry[1 : len(strippedEntry)-1]
			}
			entry = strippedEntry
		}

		if vars != nil {
			entry = ExpandVariables(entry, vars)
		}

		resolvedEntry, err := resolveMirror(entry)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, resolvedEntry)
	}

	return resolved, nil
}

// isPureAssignment checks if an entry is a bare variable assignment like MY_P="value"
// but NOT a Portage variable line like DEPEND="...", SRC_URI="...", etc.
func isPureAssignment(entry string) bool {
	if !strings.Contains(entry, "=") {
		return false
	}
	if len(entry) == 0 || entry[0] < 'A' || entry[0] > 'Z' {
		return false
	}
	// Find the first = sign
	for i, c := range entry {
		if c == '=' {
			if i+1 >= len(entry) {
				return false
			}
			next := entry[i+1]
			if next != '"' && next != '\'' {
				return false
			}
			name := entry[:i]
			// Exclude known Portage variable names
			switch name {
			case "SRC_URI", "DEPEND", "RDEPEND", "PDEPEND", "BDEPEND",
				"HOMEPAGE", "LICENSE", "SLOT", "KEYWORDS", "IUSE",
				"CONFIG_CHECK", "REQUIRED_USE", "RESTRICT", "PROPERTIES",
				"PATCHES", "EGIT_REPO_URI", "EGIT_BRANCH", "EGIT_COMMIT",
				"EAPI", "PYTHON_COMPAT", "RUBY_TARGETS":
				return false // Portage variable, not a pure assignment
			}
			// Pure assignments: MY_P, MY_PN, etc. (contain underscore or short name)
			return true
		}
	}
	return false
}

// splitSRCURI splits a SRC_URI string into individual URI entries.
// Backslash-newline continuations are joined; literal backslash sequences
// are NOT separators — no real ebuild uses them in a SRC_URI (plan 44).
func splitSRCURI(uri string) []string {
	uri = strings.ReplaceAll(uri, "\\\n", " ")
	return strings.Fields(uri)
}

// resolveMirror resolves a mirror:// URI entry. Schemes not defined here
// return an error rather than a guessed URL: a wrong mirror URL 404s
// silently downstream (plan 44). Verified mappings:
//
//   - npm:    the guru repo's thirdpartymirrors defines npm → https://registry.npmjs.org/
//   - pypi:   the PyPI source layout is packages/source/<letter>/<name>/<file>
//             (files.pythonhosted.org/packages/<letter>/... 404s)
//   - kernel: kernel.org serves its tarballs under /pub/
func resolveMirror(uri string) (string, error) {
	if !strings.HasPrefix(uri, "mirror://") {
		return uri, nil
	}

	rest := strings.TrimPrefix(uri, "mirror://")

	switch {
	case strings.HasPrefix(rest, "npm/"):
		return "https://registry.npmjs.org/" + strings.TrimPrefix(rest, "npm/"), nil
	case strings.HasPrefix(rest, "pypi/"):
		return "https://files.pythonhosted.org/packages/source/" + strings.TrimPrefix(rest, "pypi/"), nil
	case strings.HasPrefix(rest, "kernel/"):
		return "https://www.kernel.org/pub/" + strings.TrimPrefix(rest, "kernel/"), nil
	}

	return "", fmt.Errorf("unsupported mirror scheme in %q", uri)
}

// IsNpmRegistryURL reports whether a variable-expanded SRC_URI entry URL
// points at the npm registry, either via the legacy mirror://npm/ scheme or
// directly (https://registry.npmjs.org/…).
func IsNpmRegistryURL(url string) bool {
	return strings.HasPrefix(url, "mirror://npm/") ||
		strings.HasPrefix(url, "https://registry.npmjs.org/") ||
		strings.HasPrefix(url, "http://registry.npmjs.org/")
}

// ResolveNpmDistfile resolves a mirror://npm/ URI to the actual npm registry URL.
func ResolveNpmDistfile(uri string, vars VariableMap) (string, error) {
	if !strings.Contains(uri, "mirror://npm/") {
		return "", fmt.Errorf("not an npm mirror URI: %s", uri)
	}

	expanded := ExpandVariables(uri, vars)

	if strings.HasPrefix(expanded, "mirror://npm/") {
		return "https://registry.npmjs.org/" + strings.TrimPrefix(expanded, "mirror://npm/"), nil
	}

	if strings.HasPrefix(expanded, "https://registry.npmjs.org/") {
		return expanded, nil
	}

	parts := strings.SplitN(expanded, "/", 2)
	if len(parts) >= 2 {
		return "https://registry.npmjs.org/" + parts[1], nil
	}

	return "", fmt.Errorf("cannot resolve npm URI: %s", uri)
}

// SrcUriEntry is one downloadable item parsed out of a SRC_URI value.
type SrcUriEntry struct {
	URL      string // variable-expanded, MIRROR-UNRESOLVED (still "mirror://npm/…")
	Filename string // the "-> name" target, else path.Base(URL)
	UseFlag  string // "webui" for `webui? ( … )`, "!foo" for `!foo? ( … )`, "" when unconditional
}

// ParseSrcUri splits a SRC_URI value into entries, stripping USE-conditional
// wrappers and resolving `->` renames. A rename target that is not a plain
// filename (empty, absolute, containing path separators or "..") is a parse
// error — it is used verbatim as the DISTDIR filename and must not be able
// to escape it.
func ParseSrcUri(s string, vars VariableMap) ([]SrcUriEntry, error) {
	// 1. Expand variables first.
	s = ExpandVariables(s, vars)

	// 2. Join backslash continuations.
	s = strings.ReplaceAll(s, "\\\n", " ")

	// 3. Tokenise on whitespace.
	tokens := strings.Fields(s)

	var entries []SrcUriEntry
	currentFlag := ""

	// 4. Walk tokens left to right.
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]

		// Skip pure assignment entries.
		if isPureAssignment(tok) {
			continue
		}

		// Check for USE-conditional group opening: "flag?" followed by "(".
		if strings.HasSuffix(tok, "?") && i+1 < len(tokens) && tokens[i+1] == "(" {
			currentFlag = strings.TrimSuffix(tok, "?")
			i++ // skip the "("
			continue
		}

		// Check for group closing.
		if tok == ")" {
			currentFlag = ""
			continue
		}

		// Check for rename target.
		if tok == "->" {
			if i+1 < len(tokens) {
				name := tokens[i+1]
				if name == "" || name == "." || name == ".." || path.Base(name) != name {
					return nil, fmt.Errorf("SRC_URI rename target %q is not a plain filename (no directories or \"..\" allowed)", name)
				}
				if len(entries) > 0 {
					entries[len(entries)-1].Filename = name
				}
				i++ // consume the filename token
			}
			continue
		}

		// Ordinary token: emit a new entry.
		entries = append(entries, SrcUriEntry{
			URL:      tok,
			Filename: path.Base(tok),
			UseFlag:  currentFlag,
		})
	}

	return entries, nil
}
