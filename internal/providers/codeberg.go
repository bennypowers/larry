package providers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"bennypowers.dev/larry/internal/httpclient"
	"bennypowers.dev/larry/internal/remoteid"
	"bennypowers.dev/larry/internal/provider"
	"bennypowers.dev/larry/internal/ratelimit"
	"bennypowers.dev/larry/internal/version"
)

// CodebergProvider implements upstream version discovery for Codeberg.
// Codeberg uses the Gitea API.
type CodebergProvider struct {
	RateLimiter *ratelimit.RateLimiter
	Client      *httpclient.Client
}

func (p *CodebergProvider) Type() remoteid.RemoteIdType {
	return remoteid.TypeCodeberg
}

func (p *CodebergProvider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:        "Codeberg",
		Description: "Codeberg git hosting",
		Homepage:    "https://codeberg.org",
	}
}

func (p *CodebergProvider) Name() string {
	return "Codeberg"
}

// codebergRelease represents a Codeberg/Gitea release
type codebergRelease struct {
	TagName string `json:"tag_name"`
	Name    string `json:"name"`
	Prerelease bool `json:"prerelease"`
}

// codebergReleasesResponse is the response from Codeberg's releases endpoint
type codebergReleasesResponse []codebergRelease

// codebergTag represents a Codeberg/Gitea tag (the /tags endpoint).
// Gitea does not expose a prerelease flag on tags.
type codebergTag struct {
	Name string `json:"name"`
}

// codebergTagsResponse is the response from Codeberg's tags endpoint.
type codebergTagsResponse []codebergTag

func (p *CodebergProvider) FetchLatestVersion(rid remoteid.RemoteId, allowPrereleases bool) (*version.Version, error) {
	if rid.Owner == "" || rid.Repo == "" {
		return nil, fmt.Errorf("codeberg: missing owner/repo in RemoteId")
	}

	if p.Client == nil {
		p.Client = httpclient.NewClient()
	}

	base := fmt.Sprintf("https://codeberg.org/api/v1/repos/%s/%s", rid.Owner, rid.Repo)

	// Codeberg uses Gitea API at codeberg.org/api/v1/repos/:owner/:repo/releases
	resp, err := p.Client.GetWithRetry(base + "/releases")
	if err != nil {
		return nil, fmt.Errorf("codeberg: failed to fetch releases: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		// Gitea returns 404 on /releases when the repo has zero releases,
		// even when it has tags. Fall back to /tags; if that 404s too, the
		// repo itself does not exist.
		return p.fetchLatestFromTags(base, allowPrereleases)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("codeberg: unexpected status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("codeberg: failed to read response: %w", err)
	}

	var releases codebergReleasesResponse
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("codeberg: failed to parse response: %w", err)
	}

	if len(releases) == 0 {
		// No releases (200 + []); tags may still exist.
		return p.fetchLatestFromTags(base, allowPrereleases)
	}

	// Gitea API returns releases sorted by created_at descending
	// Filter prereleases if not allowed
	var latest *codebergRelease
	for i := range releases {
		if releases[i].Prerelease && !allowPrereleases {
			continue
		}
		latest = &releases[i]
		break
	}

	if latest == nil {
		return nil, fmt.Errorf("codeberg: no releases found (all are prereleases)")
	}

	tagName := latest.TagName
	if tagName == "" {
		tagName = latest.Name
	}

	normVer := version.Normalize(tagName)
	v, err := version.Parse(normVer)
	if err != nil {
		return nil, fmt.Errorf("codeberg: failed to parse version %q: %w", tagName, err)
	}

	return v, nil
}

// fetchLatestFromTags resolves the latest version from the Gitea /tags endpoint.
// Tags have no prerelease flag, so prereleases are detected from the version
// itself and filtered unless allowPrereleases is set. Tag ordering from Gitea
// is not guaranteed, so all tags are compared by version. The endpoint is
// paginated (and large pages 504 on Codeberg), so fetch fixed-size pages
// following the Link rel="next" header.
func (p *CodebergProvider) fetchLatestFromTags(base string, allowPrereleases bool) (*version.Version, error) {
	const (
		tagPageSize = 10
		maxTagPages = 100 // guard against runaway pagination
	)

	var latest *version.Version
	for page := 1; page <= maxTagPages; page++ {
		url := fmt.Sprintf("%s/tags?limit=%d&page=%d", base, tagPageSize, page)
		resp, err := p.Client.GetWithRetry(url)
		if err != nil {
			if page == 1 {
				return nil, fmt.Errorf("codeberg: failed to fetch tags: %w", err)
			}
			break // later page failed; use what we have
		}

		if resp.StatusCode == http.StatusNotFound {
			if page == 1 {
				return nil, fmt.Errorf("codeberg: repository not found")
			}
			break
		}
		if resp.StatusCode != http.StatusOK {
			if page == 1 {
				return nil, fmt.Errorf("codeberg: unexpected status %d", resp.StatusCode)
			}
			break
		}

		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			if page == 1 {
				return nil, fmt.Errorf("codeberg: failed to read response: %w", err)
			}
			break
		}

		var tags codebergTagsResponse
		if err := json.Unmarshal(body, &tags); err != nil {
			if page == 1 {
				return nil, fmt.Errorf("codeberg: failed to parse tags: %w", err)
			}
			break
		}

		for i := range tags {
			name := tags[i].Name
			if name == "" {
				continue
			}
			v, err := version.Parse(version.Normalize(name))
			if err != nil {
				continue
			}
			if v.IsPrerelease() && !allowPrereleases {
				continue
			}
			if latest == nil || v.Compare(latest) > 0 {
				latest = v
			}
		}

		if len(tags) == 0 || !hasNextLink(resp.Header.Get("Link")) {
			break
		}
	}

	if latest == nil {
		return nil, fmt.Errorf("codeberg: no releases or tags found")
	}
	return latest, nil
}

// hasNextLink reports whether a Gitea Link header contains rel="next".
func hasNextLink(link string) bool {
	for _, part := range strings.Split(link, ",") {
		if strings.Contains(part, `rel="next"`) {
			return true
		}
	}
	return false
}

// IsPrerelease reports whether v is a pre-release version.
func (p *CodebergProvider) IsPrerelease(v *version.Version) bool {
	return v.IsPrerelease()
}

// NewCodebergProvider creates a new CodebergProvider with the given rate limiter.
func NewCodebergProvider(rl *ratelimit.RateLimiter) provider.UpstreamProvider {
	return &CodebergProvider{
		RateLimiter: rl,
		Client:      httpclient.NewClient(),
	}
}

// NewCodebergProviderWithClient creates a new CodebergProvider with a specific HTTP client.
// Useful for testing with httptest.Server.
func NewCodebergProviderWithClient(rl *ratelimit.RateLimiter, client *httpclient.Client) provider.UpstreamProvider {
	return &CodebergProvider{
		RateLimiter: rl,
		Client:      client,
	}
}
