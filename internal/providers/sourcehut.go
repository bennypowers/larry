package providers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"bennypowers.dev/larry/internal/httpclient"
	"bennypowers.dev/larry/internal/provider"
	"bennypowers.dev/larry/internal/ratelimit"
	"bennypowers.dev/larry/internal/remoteid"
	"bennypowers.dev/larry/internal/version"
)

// SourceHutProvider implements upstream version discovery for SourceHut.
//
// API strategy: SourceHut publishes no API for listing git refs. The old
// Gitea-shaped GraphQL path POSTed to https://api.sr.ht/gitea, a host that
// does not exist (no DNS record); the real GraphQL endpoint (meta.sr.ht)
// serves the account/billing schema and requires a bearer token — it has no
// repository refs at all (plan 46, T0 findings). So the only channel is the
// refs page at https://git.sr.ht/<path>/refs, parsed from HTML.
//
// No authentication is required or supported.
type SourceHutProvider struct {
	RateLimiter *ratelimit.RateLimiter
	Client      *httpclient.Client
}

func (p *SourceHutProvider) Type() remoteid.RemoteIdType {
	return remoteid.TypeSourceHut
}

func (p *SourceHutProvider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:        "SourceHut",
		Description: "SourceHut git hosting",
		Homepage:    "https://sr.ht",
	}
}

func (p *SourceHutProvider) Name() string {
	return "SourceHut"
}

// sourceHutRefsURL builds the refs-page URL for a repository.
func sourceHutRefsURL(host, path string) string {
	return fmt.Sprintf("https://%s/%s/refs", host, path)
}

// FetchLatestVersion fetches the latest version from a SourceHut repository
// by parsing its refs page.
func (p *SourceHutProvider) FetchLatestVersion(rid remoteid.RemoteId, allowPrereleases bool) (*version.Version, error) {
	if rid.Host == "" || rid.Path == "" {
		return nil, fmt.Errorf("sourcehut: missing host/path in RemoteId")
	}
	if p.Client == nil {
		p.Client = httpclient.NewClient()
	}
	return p.resolveLatestTag(rid, allowPrereleases)
}

// resolveLatestTag fetches the refs page and returns the highest parseable
// version among its tags. Version order — not page order — decides: the page
// lists refs by creation date, which can disagree (1.10.0 released before
// 1.9.0). When !allowPrereleases, prerelease-marked tags are skipped.
func (p *SourceHutProvider) resolveLatestTag(rid remoteid.RemoteId, allowPrereleases bool) (*version.Version, error) {
	refsURL := sourceHutRefsURL(rid.Host, rid.Path)

	resp, err := p.Client.GetWithRetry(refsURL)
	if err != nil {
		return nil, fmt.Errorf("sourcehut: failed to fetch refs page: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sourcehut: unexpected status %d for %s", resp.StatusCode, refsURL)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("sourcehut: failed to read response: %w", err)
	}

	tags := extractSourceHutTags(string(body))
	if len(tags) == 0 {
		return nil, fmt.Errorf("sourcehut: no tags found")
	}

	// SourceHut's refs page also has non-version links like /refs/rss.xml.
	pkgName := extractSourceHutPkgName(rid.Path)
	var best *version.Version
	for _, t := range tags {
		if !containsDigit(t) {
			continue
		}
		// Tags are often named <pkg>-<version> (e.g. nirius-0.10.0).
		tag := stripPkgNamePrefix(t, pkgName)
		v, err := version.Parse(tag)
		if err != nil {
			continue
		}
		if !allowPrereleases && v.IsPrerelease() {
			continue
		}
		if best == nil || v.Compare(best) > 0 {
			best = v
		}
	}
	if best == nil {
		return nil, fmt.Errorf("sourcehut: no version-like tags found for %s", rid.Path)
	}
	return best, nil
}

// BatchResolve resolves SourceHut repositories by fetching one refs page per
// repository — SourceHut has no batching API. Failed repositories are
// omitted from the result (callers fall back per repository); the first
// error is returned alongside the partial map.
func (p *SourceHutProvider) BatchResolve(ctx context.Context, reqs []provider.BatchRequest, allowPrereleases bool) (map[string]*provider.Resolution, error) {
	out := make(map[string]*provider.Resolution)
	if p.Client == nil {
		p.Client = httpclient.NewClient()
	}

	var firstErr error
	seen := make(map[string]bool)
	for _, req := range reqs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if req.ID.Host == "" || req.ID.Path == "" {
			continue
		}
		// One fetch per distinct repository, even if requested twice.
		key := req.ID.Host + req.ID.Path
		if seen[key] {
			continue
		}
		seen[key] = true
		v, err := p.resolveLatestTag(req.ID, allowPrereleases)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out[provider.BatchKey(req.ID)] = &provider.Resolution{Version: v.Format()}
	}
	return out, firstErr
}

// extractSourceHutTags extracts tag names from a SourceHut refs page.
// Handles two patterns:
//   - <a href=".../refs/<tagname>"> — tag link hrefs
//   - <pre class="pb-0">Release <name></pre> — release name text
func extractSourceHutTags(html string) []string {
	var tags []string
	seen := make(map[string]bool)

	addTag := func(tag string) {
		if tag != "" && !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}

	// Pattern 1: href=".../refs/<tagname>" — match /refs/ followed by a tag name.
	for idx := 0; ; {
		rest := html[idx:]
		i := strings.Index(rest, "/refs/")
		if i < 0 {
			break
		}
		idx += i + len("/refs/")
		end := idx
		for end < len(html) {
			ch := html[end]
			if ch == '"' || ch == '\'' || ch == '>' || ch == ' ' || ch == '/' {
				break
			}
			end++
		}
		if end > idx {
			addTag(html[idx:end])
		}
	}

	// Pattern 2: "Release <name>" inside <pre> blocks.
	for idx := 0; ; {
		rest := html[idx:]
		i := strings.Index(rest, "Release ")
		if i < 0 {
			break
		}
		idx += i + len("Release ")
		end := idx
		for end < len(html) {
			ch := html[end]
			if ch == '\n' || ch == '\r' || ch == ' ' || ch == '<' {
				break
			}
			end++
		}
		if end > idx {
			addTag(html[idx:end])
		}
	}

	return tags
}

// IsPrerelease reports whether v is a pre-release version.
func (p *SourceHutProvider) IsPrerelease(v *version.Version) bool {
	return v.IsPrerelease()
}

// containsDigit reports whether s contains at least one digit character.
// Used to filter out non-version link targets like "rss.xml".
func containsDigit(s string) bool {
	for _, c := range s {
		if c >= '0' && c <= '9' {
			return true
		}
	}
	return false
}

// extractSourceHutPkgName extracts the package name from a SourceHut path.
// Path format: ~user/project → returns "project"
func extractSourceHutPkgName(path string) string {
	// Strip ~user/ prefix
	path = strings.TrimPrefix(path, "~")
	if idx := strings.Index(path, "/"); idx >= 0 {
		return path[idx+1:]
	}
	return path
}

// stripPkgNamePrefix removes the package name prefix from a tag name.
// E.g. "nirius-0.10.0" with pkgName "nirius" → "0.10.0".
// Also handles tags like "nirius_v0.10.0" (underscore separator).
func stripPkgNamePrefix(tag, pkgName string) string {
	// Try dash separator first: pkg-name (also covers pkg-vX.Y.Z)
	if strings.HasPrefix(tag, pkgName+"-") {
		return strings.TrimPrefix(tag, pkgName+"-")
	}
	// Try underscore separator: pkg_name
	if strings.HasPrefix(tag, pkgName+"_") {
		return strings.TrimPrefix(tag, pkgName+"_")
	}
	// No prefix to strip
	return tag
}

// NewSourceHutProvider creates a new SourceHutProvider with the given rate limiter.
func NewSourceHutProvider(rl *ratelimit.RateLimiter) provider.UpstreamProvider {
	return &SourceHutProvider{
		RateLimiter: rl,
		Client:      httpclient.NewClient(),
	}
}

// NewSourceHutProviderWithClient creates a new SourceHutProvider with a specific HTTP client.
// Useful for testing with httptest.Server.
func NewSourceHutProviderWithClient(rl *ratelimit.RateLimiter, client *httpclient.Client) provider.UpstreamProvider {
	return &SourceHutProvider{
		RateLimiter: rl,
		Client:      client,
	}
}