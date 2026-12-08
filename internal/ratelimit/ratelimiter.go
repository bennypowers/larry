package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Config holds rate limiter configuration.
type Config struct {
	// PerHostDelay is the minimum interval between requests to the same host.
	PerHostDelay time.Duration

	// GlobalConcurrency is the maximum number of concurrent requests across all hosts.
	// Default: 8
	GlobalConcurrency int
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		PerHostDelay:      100 * time.Millisecond, // common default (PyPI, NPM)
		GlobalConcurrency: 8,
	}
}

// RateLimiter enforces per-host and global rate limits.
type RateLimiter struct {
	mu       sync.Mutex
	perHost  map[string]*time.Ticker
	sem      chan struct{} // global concurrency semaphore
	config   *Config
}

// NewRateLimiter creates a new RateLimiter with default config.
func NewRateLimiter() *RateLimiter {
	return NewRateLimiterWithConfig(DefaultConfig())
}

// NewRateLimiterWithConfig creates a new RateLimiter with the given config.
func NewRateLimiterWithConfig(cfg *Config) *RateLimiter {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	if cfg.GlobalConcurrency <= 0 {
		cfg.GlobalConcurrency = 8
	}
	return &RateLimiter{
		perHost: make(map[string]*time.Ticker),
		sem:     make(chan struct{}, cfg.GlobalConcurrency),
		config:  cfg,
	}
}

// Allow acquires the global concurrency semaphore AND checks per-host delay.
// This is a convenience method — prefer Do() for actual work.
func (r *RateLimiter) Allow(ctx context.Context, host string) error {
	// Acquire global concurrency slot
	select {
	case r.sem <- struct{}{}:
		// Will release via release() in Do()
	case <-ctx.Done():
		return ctx.Err()
	}

	// Check per-host delay (semaphore is held during work)
	ticker := r.getPerHostTicker(host)
	select {
	case <-ticker.C:
		return nil
	case <-ctx.Done():
		ticker.Stop()
		<-r.sem // release semaphore
		return ctx.Err()
	}
}

// Release releases a previously acquired global concurrency slot.
// Called after Do() completes.
func (r *RateLimiter) Release() {
	<-r.sem
}

// Do wraps a function call with full rate limiting (concurrency + per-host).
// The global concurrency slot is acquired before fn() runs and released after.
// If ctx is nil, no cancellation is supported and the call blocks until a slot is available.
func (r *RateLimiter) Do(ctx context.Context, host string, fn func() error) error {
	if ctx == nil {
		// No context: acquire semaphore and proceed.
		// Block until a slot is available.
		r.sem <- struct{}{}
		defer func() { <-r.sem }()

		ticker := r.getPerHostTicker(host)
		<-ticker.C
		return fn()
	}

	// Acquire global concurrency slot
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	// Check per-host delay
	ticker := r.getPerHostTicker(host)
	select {
	case <-ticker.C:
		return fn()
	case <-ctx.Done():
		ticker.Stop()
		return ctx.Err()
	}
}

func (r *RateLimiter) getPerHostTicker(host string) *time.Ticker {
	r.mu.Lock()
	defer r.mu.Unlock()
	ticker, ok := r.perHost[host]
	if !ok {
		ticker = time.NewTicker(r.config.PerHostDelay)
		r.perHost[host] = ticker
	}
	return ticker
}
