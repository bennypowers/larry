package providers

import (
	"regexp"
	"strings"

	"bennypowers.dev/larry/internal/remoteid"
)

// urlMatchers holds URL pattern matchers for each provider type.
type urlMatcher struct {
	typeID   remoteid.RemoteIdType
	patterns []*regexp.Regexp
}

var matchers = []urlMatcher{
	{
		typeID: remoteid.TypeGitHub,
		patterns: []*regexp.Regexp{
			regexp.MustCompile(`(?i)github\.com/[^/]+/[^/]+`),
			regexp.MustCompile(`(?i)(?:github\.com[:/]|@github\.com[:/])`),
		},
	},
	{
		typeID: remoteid.TypePyPI,
		patterns: []*regexp.Regexp{
			regexp.MustCompile(`(?i)pypi\.org/project/[^/]+`),
			regexp.MustCompile(`(?i)pypi\.org/simple/[^/]+`),
			regexp.MustCompile(`(?i)files\.pythonhosted\.org`),
		},
	},
	{
		typeID: remoteid.TypeNPM,
		patterns: []*regexp.Regexp{
			regexp.MustCompile(`(?i)registry\.npmjs\.org/[^/]+`),
			regexp.MustCompile(`(?i)npmjs\.com/package/@[^/]+/[^/]+`), // scoped: @scope/package
			regexp.MustCompile(`(?i)npmjs\.com/package/[^/]+`),         // non-scoped
		},
	},
	{
		typeID: remoteid.TypeGitLab,
		patterns: []*regexp.Regexp{
			regexp.MustCompile(`(?i)gitlab\.com/[^/]+/[^/]+`),
		},
	},
	{
		typeID: remoteid.TypeCodeberg,
		patterns: []*regexp.Regexp{
			regexp.MustCompile(`(?i)codeberg\.org/[^/]+/[^/]+`),
		},
	},
	{
		typeID: remoteid.TypeSourceHut,
		patterns: []*regexp.Regexp{
			regexp.MustCompile(`(?i)git\.sr\.ht/~[^/]+/[^/]+`),
		},
	},
}

// ResolveProviderFromURL matches a URL to a RemoteIdType.
// It tries known URL patterns and returns the first match.
// Returns remoteid.TypeUnknown if no match is found.
func ResolveProviderFromURL(url string) remoteid.RemoteIdType {
	url = strings.TrimSpace(url)
	if url == "" {
		return remoteid.TypeUnknown
	}

	for _, m := range matchers {
		for _, pat := range m.patterns {
			if pat.MatchString(url) {
				return m.typeID
			}
		}
	}
	return remoteid.TypeUnknown
}
