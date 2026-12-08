package ebuild

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bennypowers.dev/larry/internal/atom"
)

// ParseEbuildFromFile is the single ebuild parser (plan 44): PN/PV/Category
// come from the filename via atom.ParseEbuildPath (the filename is the source
// of truth per AGENTS.md), everything else from the file content. No
// `ebuild info` subprocess — its output truncated multi-line SRC_URI values
// and forced merge logic that existed only to paper over that.
//
// DEPEND/RDEPEND/BDEPEND are extracted and ${…}-expanded with the shared
// whole-file variable map (BuildVariableMap + ExpandVariables).
func ParseEbuildFromFile(path string) (*EbuildInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ebuild file: %w", err)
	}
	content := string(data)

	info := &EbuildInfo{
		Path:     path,
		SRC_URI:  ExtractVar(content, "SRC_URI"),
		HOMEPAGE: ExtractVar(content, "HOMEPAGE"),
		DEPEND:   ExtractVar(content, "DEPEND"),
		RDEPEND:  ExtractVar(content, "RDEPEND"),
		BDEPEND:  ExtractVar(content, "BDEPEND"),
	}

	// Derive category from path
	pe, err := atom.ParseEbuildPath(path)
	if err == nil {
		info.Category = pe.Category
	} else {
		// Fallback: category is parent of parent directory
		info.Category = filepath.Base(filepath.Dir(path))
	}

	// Extract PN from file or derive from filename
	if pn := ExtractVar(content, "PN"); pn != "" {
		info.Pkg = pn
	} else if pe != nil {
		info.Pkg = pe.PN
	}

	// Extract PV from file or derive from filename
	if pv := ExtractVar(content, "PV"); pv != "" {
		info.PVVal = pv
	} else if pe != nil {
		info.PVVal = pe.PV
	}

	// Extract P from file, or derive PN-PV
	if p := ExtractVar(content, "P"); p != "" {
		info.PVal = p
	} else if info.Pkg != "" && info.PVVal != "" {
		info.PVal = info.Pkg + "-" + info.PVVal
	}

	info.Inherit = ParseInherit(content)
	info.InheritRaw = extractInheritRaw(content)
	info.Raw = content

	// Expand shell variables in DEPEND/RDEPEND/BDEPEND with the shared
	// whole-file variable map so cross-references (RDEPEND="${DEPEND}") and
	// core vars (${PN}, ${PV}) resolve. Only these fields are expanded —
	// SRC_URI has its own expansion path (ParseSrcUri + BuildVariableMap).
	vars := BuildVariableMap(content, pe)
	if _, ok := vars["PN"]; !ok && info.Pkg != "" {
		vars["PN"] = info.Pkg
		if _, ok := vars["P"]; !ok && info.PVVal != "" {
			vars["P"] = info.Pkg + "-" + info.PVVal
		}
	}
	if _, ok := vars["PV"]; !ok && info.PVVal != "" {
		vars["PV"] = info.PVVal
	}
	info.DEPEND = ExpandVariables(info.DEPEND, vars)
	info.RDEPEND = ExpandVariables(info.RDEPEND, vars)
	info.BDEPEND = ExpandVariables(info.BDEPEND, vars)

	return info, nil
}

// ExtractVar extracts a variable value from ebuild content. This is the
// shared variable extractor — callers in other packages use it instead of
// rolling their own line scanners.
// Only matches variables at the start of a line (after optional whitespace).
// Handles both single-line and multi-line quoted values (e.g., SRC_URI="...").
func ExtractVar(content, name string) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, name+"=") {
			continue
		}
		valuePart := strings.TrimSpace(trimmed[len(name)+1:])

		// Check if value starts with a quote
		if len(valuePart) >= 1 && (valuePart[0] == '"' || valuePart[0] == '\'') {
			quote := valuePart[0]
			// Check if the closing quote is on the same line (after the opening quote)
			end := strings.Index(valuePart[1:], string(quote))
			if end >= 0 {
				// Single-line value
				return valuePart[1 : 1+end]
			}
			// Multi-line value: collect lines until closing quote
			var parts []string
			// Take remainder of first line (after opening quote)
			parts = append(parts, valuePart[1:])
			for j := i + 1; j < len(lines); j++ {
				l := lines[j]
				closeIdx := strings.Index(l, string(quote))
				if closeIdx >= 0 {
					parts = append(parts, l[:closeIdx])
					return strings.Join(parts, "\n")
				}
				parts = append(parts, l)
			}
			// No closing quote found, return what we have
			return strings.Join(parts, "\n")
		}

		// Unquoted value: take until whitespace
		end := strings.IndexAny(valuePart, " \t\n")
		if end > 0 {
			return valuePart[:end]
		}
		if len(valuePart) > 0 {
			return valuePart
		}
	}
	return ""
}

// extractInheritRaw extracts the raw inherit line content (after "inherit ").
func extractInheritRaw(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "inherit ") {
			return strings.TrimSpace(line[len("inherit "):])
		}
	}
	return ""
}
