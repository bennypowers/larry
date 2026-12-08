package httpclient

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"bennypowers.dev/larry/internal/version"
)

// ---- T1: request fidelity (headers survive, body replay) ----

// TestDo_PreservesHeaders asserts every header on the prototype request
// reaches the wire. The pre-plan-42 implementation built a fresh request
// inside doWithRateLimit and dropped all caller headers.
func TestDo_PreservesHeaders(t *testing.T) {
	var (
		gotCT   string
		gotAuth string
		gotXReq string
		gotBody string
		calls   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotCT = r.Header.Get("Content-Type")
		gotAuth = r.Header.Get("Authorization")
		gotXReq = r.Header.Get("X-Custom")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api", strings.NewReader(`{"q":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer tok123")
	req.Header.Set("X-Custom", "custom-value")

	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if calls != 1 {
		t.Fatalf("server saw %d calls, want 1", calls)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, want %q", gotCT, "application/json")
	}
	if gotAuth != "Bearer tok123" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer tok123")
	}
	if gotXReq != "custom-value" {
		t.Errorf("X-Custom = %q, want %q", gotXReq, "custom-value")
	}
	if gotBody != `{"q":1}` {
		t.Errorf("body = %q, want %q", gotBody, `{"q":1}`)
	}
}

// TestDoWithRetry_ReplaysBody forces a 429 on the first attempt and asserts
// the retry carries an identical body and the caller's headers. Before plan
// 42, every retry posted a zero-length body (the io.Reader was consumed by
// the first attempt) and all caller headers were dropped.
func TestDoWithRetry_ReplaysBody(t *testing.T) {
	var (
		mu      sync.Mutex
		bodies  []string
		content []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		content = append(content, r.Header.Get("Content-Type"))
		mu.Unlock()
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api", strings.NewReader(`{"page":2}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.DoWithRetry(req)
	if err != nil {
		t.Fatalf("DoWithRetry: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("final status = %d, want 200", resp.StatusCode)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 2 {
		t.Fatalf("server saw %d attempts, want >= 2 (429 then 200)", len(bodies))
	}
	if bodies[0] != `{"page":2}` || bodies[1] != `{"page":2}` {
		t.Errorf("attempt bodies = %q, %q; both must be %q", bodies[0], bodies[1], `{"page":2}`)
	}
	for i, ct := range content {
		if ct != "application/json" {
			t.Errorf("attempt %d Content-Type = %q, want %q", i+1, ct, "application/json")
		}
	}
}

// ---- T2: extractHost normalization ----

func TestExtractHost(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"plain https", "https://api.github.com/repos/x/y/releases", "api.github.com"},
		{"uppercase scheme", "HTTP://API.Example.com/path", "api.example.com"},
		{"mixed-case scheme", "HtTp://Example.com", "example.com"},
		{"with port", "https://example.com:8443/path", "example.com"},
		{"userinfo and port", "https://user:pass@example.com:443/path", "example.com"},
		{"userinfo no port", "https://token@example.com/path", "example.com"},
		{"no scheme", "example.com/path", "example.com"},
		{"no scheme no path", "example.com", "example.com"},
		{"no scheme with port", "example.com:8080/x", "example.com"},
		{"query string", "https://example.com/api?foo=bar", "example.com"},
		{"fragment", "https://example.com#frag", "example.com"},
		{"ipv6 with port", "https://[::1]:8080/path", "::1"},
		{"ipv6 bare", "https://[::1]/path", "::1"},
		// Unbracketed v6:port is ambiguous (net.SplitHostPort: "too many
		// colons"); the heuristic strips a numeric last segment only when
		// there are 3+ colons, so a bare v6 with 2 colons survives.
		{"ipv6 unbracketed with port", "fd00::1:8080/x", "fd00::1"},
		{"ipv6 unbracketed bare (two colons)", "fd00::1", "fd00::1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractHost(tt.url); got != tt.want {
				t.Errorf("extractHost(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

// TestRateLimitBucket_HostPortShareBucket asserts host:443 and host map to
// the same rate-limit key — one bucket, not two.
func TestRateLimitBucket_HostPortShareBucket(t *testing.T) {
	withPort := extractHost("https://example.com:443/api")
	bare := extractHost("https://example.com/api")
	if withPort != bare {
		t.Errorf("host:443 key %q and host key %q must be identical (same rate-limit bucket)", withPort, bare)
	}
	upper := extractHost("HTTP://Example.COM/api")
	if upper != bare {
		t.Errorf("HTTP://Example.COM key %q and https://example.com key %q must be identical", upper, bare)
	}
}

// ---- T3: User-Agent from build-injected version ----

// TestUserAgent_UsesBuildVersion mutates the global version.BuildVersion.
// Do not add t.Parallel to this test (or to any test touching
// version.BuildVersion) without synchronizing the mutation.
func TestUserAgent_UsesBuildVersion(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	orig := version.BuildVersion
	version.BuildVersion = "9.9.9-testsha"
	t.Cleanup(func() { version.BuildVersion = orig })

	c := NewClient()
	resp, err := c.Get(srv.URL + "/x")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	want := "larry/9.9.9-testsha"
	if gotUA != want {
		t.Errorf("User-Agent = %q, want %q", gotUA, want)
	}
}

// TestDo_CallerUserAgentWins asserts a caller-set User-Agent is not
// clobbered by the shared larry UA fallback.
func TestDo_CallerUserAgentWins(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "my-tool/2.0")

	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if gotUA != "my-tool/2.0" {
		t.Errorf("User-Agent = %q, want caller value %q", gotUA, "my-tool/2.0")
	}
}
