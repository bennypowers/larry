package httpclient

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"bennypowers.dev/larry/internal/output"
	"bennypowers.dev/larry/internal/ratelimit"
	"bennypowers.dev/larry/internal/remoteid"
	"bennypowers.dev/larry/internal/version"
)

// maxReplayBodyBytes caps the request body buffered for retry replay. These
// are API JSON calls, not distfiles: anything streaming larger than this
// must not go through Do/DoWithRetry.
const maxReplayBodyBytes = 8 << 20

// UserAgent returns the User-Agent value for larry HTTP requests:
// "larry/<version>" with the version injected at build time into
// version.BuildVersion.
func UserAgent() string { return "larry/" + version.BuildVersion }

// Client wraps an http.Client with rate-limit helpers.
type Client struct {
	http        *http.Client
	rateLimiter *ratelimit.RateLimiter
	config      *ratelimit.RetryConfig
}

// NewClient creates a new HTTP client with sensible defaults.
func NewClient() *Client {
	return NewClientWithLimiter(ratelimit.NewRateLimiter())
}

// NewClientWithLimiter creates a new HTTP client with a specific rate limiter.
func NewClientWithLimiter(rl *ratelimit.RateLimiter) *Client {
	return NewClientWithLimiterAndTransport(rl, nil)
}

// NewClientWithTransport creates a new HTTP client with a custom transport.
// If transport is nil, the default transport is used.
// If rateLimiter is nil, a new default rate limiter is created.
func NewClientWithTransport(transport http.RoundTripper) *Client {
	return NewClientWithLimiterAndTransport(nil, transport)
}

// NewClientWithLimiterAndTransport creates a new HTTP client with a specific
// rate limiter and an optional custom transport. If transport is nil, the
// default transport is used.
func NewClientWithLimiterAndTransport(rl *ratelimit.RateLimiter, transport http.RoundTripper) *Client {
	if rl == nil {
		rl = ratelimit.NewRateLimiter()
	}
	if transport == nil {
		transport = &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		}
	}
	return &Client{
		http: &http.Client{
			Timeout:   30 * time.Second,
			Transport: transport,
		},
		rateLimiter: rl,
		config:      ratelimit.DefaultRetryConfig(),
	}
}

// Get performs a GET request with rate limiting.
func (c *Client) Get(url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return c.Do(req)
}

// Do performs an HTTP request with rate limiting.
//
// req is a prototype: it is cloned per attempt, so headers, context and
// method all survive, and the request body — if any — is buffered in memory
// so DoWithRetry can replay it. Response bodies stream normally. The
// prototype itself is consumed (its body is drained and closed), so never
// reuse a request across two Do calls. Request bodies are capped at
// maxReplayBodyBytes (8 MiB): larger bodies are an error even on Do, which
// never retries. Do not use Do for distfile downloads or any streaming
// request body: those must stream end-to-end and must not pass through this
// path.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	return c.doWithRateLimit(req)
}

// GetWithRetry performs a GET request with rate limiting and retry on 5xx/429.
func (c *Client) GetWithRetry(url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return c.DoWithRetry(req)
}

// DoWithRetry performs an HTTP request with rate limiting and retry on
// 5xx/429. Like Do, req is a prototype cloned per attempt; the request body
// is buffered once and replayed on every retry.
func (c *Client) DoWithRetry(req *http.Request) (*http.Response, error) {
	return c.doWithRetry(req)
}

// requestHost returns the rate-limit key for req: the bare, lowercased
// hostname (no userinfo, no port), so host:443 and host share one bucket.
// extractHost already normalizes case, userinfo and port.
func requestHost(req *http.Request) string {
	host := extractHost(req.URL.String())
	if host == "" {
		host = req.Host
	}
	return strings.ToLower(host)
}

// prepareAttempt reads the prototype's body once (bounded) and returns a
// builder that produces a fresh request per attempt with the shared
// User-Agent as a fallback (a caller-set User-Agent wins). Request bodies
// larger than maxReplayBodyBytes are an error: streaming request bodies are
// not supported on this path.
func prepareAttempt(req *http.Request) (func() *http.Request, error) {
	var body []byte
	if req.Body != nil && req.Body != http.NoBody {
		var err error
		body, err = io.ReadAll(io.LimitReader(req.Body, maxReplayBodyBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read request body: %w", err)
		}
		_ = req.Body.Close()
		if len(body) > maxReplayBodyBytes {
			return nil, fmt.Errorf("request body exceeds %d bytes; streaming request bodies are not supported by Do/DoWithRetry", maxReplayBodyBytes)
		}
	}
	return func() *http.Request {
		clone := req.Clone(req.Context())
		if body != nil {
			// body is non-nil whenever the prototype had a body: even a
			// zero-byte body replaces clone.Body (which still references the
			// drained, closed prototype reader).
			clone.Body = io.NopCloser(bytes.NewReader(body))
			clone.ContentLength = int64(len(body))
		}
		// Caller-supplied User-Agent wins; the shared one is the fallback.
		if clone.Header.Get("User-Agent") == "" {
			clone.Header.Set("User-Agent", UserAgent())
		}
		return clone
	}, nil
}

// NewClientForProvider creates an HTTP client optimized for a specific provider type.
// It reuses the provided rate limiter (which should already be configured for the provider).
func NewClientForProvider(rl *ratelimit.RateLimiter, rtype remoteid.RemoteIdType) *Client {
	_ = rtype // provider type is used for rate limiter config (applied via rl)
	return NewClientWithLimiterAndTransport(rl, nil)
}

// ParseRateHeaders extracts rate-limit information from response headers.
func ParseRateHeaders(resp *http.Response) map[string]string {
	if resp == nil {
		return nil
	}
	headers := make(map[string]string)
	for _, key := range []string{"X-RateLimit-Remaining", "X-RateLimit-Reset", "X-RateLimit-Limit", "Retry-After"} {
		if val := resp.Header.Get(key); val != "" {
			headers[key] = val
		}
	}
	return headers
}

func (c *Client) doWithRateLimit(req *http.Request) (*http.Response, error) {
	host := requestHost(req)
	if host == "" {
		return nil, fmt.Errorf("no host in request")
	}
	buildAttempt, err := prepareAttempt(req)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	var resp *http.Response
	err = c.rateLimiter.Do(req.Context(), host, func() error {
		var doErr error
		resp, doErr = c.http.Do(buildAttempt())
		return doErr
	})
	if resp != nil {
		output.Tracef("http %s %s -> %d (%s)", req.Method, req.URL.String(), resp.StatusCode, time.Since(start).Round(time.Millisecond))
	} else {
		output.Tracef("http %s %s -> error: %v (%s)", req.Method, req.URL.String(), err, time.Since(start).Round(time.Millisecond))
	}
	return resp, err
}

func (c *Client) doWithRetry(req *http.Request) (*http.Response, error) {
	host := requestHost(req)
	if host == "" {
		return nil, fmt.Errorf("no host in request")
	}
	buildAttempt, err := prepareAttempt(req)
	if err != nil {
		return nil, err
	}
	var resp *http.Response
	var lastErr error
	for i := 0; i <= c.config.MaxRetries; i++ {
		var reqErr error
		reqErr = c.rateLimiter.Do(req.Context(), host, func() error {
			resp, reqErr = c.http.Do(buildAttempt())
			return reqErr
		})
		if reqErr != nil {
			lastErr = reqErr
			if i < c.config.MaxRetries {
				time.Sleep(c.config.ExponentialBackoff(i))
			}
			continue
		}

		// Check status code
		if resp.StatusCode >= 500 || resp.StatusCode == 429 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if resp.Body != nil {
				// Best-effort discard of body before retry.
				_ = resp.Body.Close()
			}
			if i < c.config.MaxRetries {
				time.Sleep(c.config.ExponentialBackoff(i))
			}
			continue
		}

		return resp, nil
	}
	return nil, fmt.Errorf("after %d retries, last error: %w", c.config.MaxRetries, lastErr)
}

// extractHost reduces a URL (or bare host[:port]) to the lowercase hostname:
// scheme (any case), userinfo, port, path, query and fragment are all
// stripped. IPv6 literals keep their bare address without brackets.
func extractHost(rawURL string) string {
	host := rawURL
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	// Cut at the end of the authority component.
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	// Strip userinfo.
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	// Strip port (handles [v6]:port and v6:port forms).
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return strings.ToLower(host)
}
