package provider

import (
	"fmt"
	"sync"

	"bennypowers.dev/larry/internal/remoteid"
	"bennypowers.dev/larry/internal/ratelimit"
	"bennypowers.dev/larry/internal/version"
)

// ProviderRegistry holds registered providers and resolves them by RemoteIdType.
type ProviderRegistry struct {
	mu          sync.RWMutex
	providers   map[remoteid.RemoteIdType]UpstreamProvider
	rateLimiter *ratelimit.RateLimiter
}

// NewProviderRegistry creates a new empty registry with a default rate limiter.
func NewProviderRegistry() *ProviderRegistry {
	return NewProviderRegistryWithRateLimiter(ratelimit.NewRateLimiter())
}

// NewProviderRegistryWithRateLimiter creates a new registry with a specific rate limiter.
func NewProviderRegistryWithRateLimiter(rl *ratelimit.RateLimiter) *ProviderRegistry {
	if rl == nil {
		rl = ratelimit.NewRateLimiter()
	}
	return &ProviderRegistry{
		providers:   make(map[remoteid.RemoteIdType]UpstreamProvider),
		rateLimiter: rl,
	}
}

// Register registers a provider directly.
func (r *ProviderRegistry) Register(p UpstreamProvider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.Type()] = p
}

// Resolve returns a provider for the given RemoteId.
// Providers are instantiated once and cached.
func (r *ProviderRegistry) Resolve(rid remoteid.RemoteId) (UpstreamProvider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[rid.Type]
	if !ok {
		return nil, fmt.Errorf("no provider registered for type %q", rid.Type)
	}
	return p, nil
}

// Version resolves the latest version for a RemoteId using the correct provider.
func (r *ProviderRegistry) Version(rid remoteid.RemoteId, allowPrereleases bool) (*version.Version, error) {
	p, err := r.Resolve(rid)
	if err != nil {
		return nil, err
	}
	return p.FetchLatestVersion(rid, allowPrereleases)
}
