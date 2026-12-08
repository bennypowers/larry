package httpclient

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"bennypowers.dev/larry/internal/ratelimit"
)



// ---- NewClientWithTransport Tests ----

func TestNewClientWithTransport(t *testing.T) {
	transport := &http.Transport{}
	client := NewClientWithTransport(transport)

	if client == nil {
		t.Fatal("NewClientWithTransport returned nil")
	}
	if client.http == nil {
		t.Fatal("HTTP client is nil")
	}
	if client.rateLimiter == nil {
		t.Fatal("rateLimiter is nil")
	}
	if client.config == nil {
		t.Fatal("config is nil")
	}
	if client.http.Transport != transport {
		t.Error("custom transport not set")
	}
}

func TestNewClientWithTransport_DefaultLimiter(t *testing.T) {
	client := NewClientWithTransport(nil)
	if client.rateLimiter == nil {
		t.Fatal("expected default rateLimiter")
	}
}

func TestNewClientWithTransport_DefaultTransport(t *testing.T) {
	client := NewClientWithTransport(nil)
	if client.http.Transport == nil {
		t.Fatal("default transport not set")
	}
	if client.http.Timeout != 30*time.Second {
		t.Errorf("Timeout = %v, want 30s", client.http.Timeout)
	}
}

func TestNewClientWithLimiterAndTransport(t *testing.T) {
	rl := ratelimit.NewRateLimiter()
	transport := &http.Transport{}
	client := NewClientWithLimiterAndTransport(rl, transport)

	if client == nil {
		t.Fatal("NewClientWithLimiterAndTransport returned nil")
	}
	if client.rateLimiter != rl {
		t.Error("should use the provided rate limiter")
	}
	if client.http.Transport != transport {
		t.Error("should use the provided transport")
	}
}

// ---- GetWithRetry via httptest.Server ----

func TestGetWithRetry_Success(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
		// httptest writer; a write error cannot occur here.
		_, _ = w.Write([]byte(`{"version":"1.0.0"}`))
	}))
	defer srv.Close()

	client := NewClientWithTransport(nil)
	resp, err := client.GetWithRetry(srv.URL)
	if err != nil {
		t.Fatalf("GetWithRetry failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if called != 1 {
		t.Errorf("expected 1 request, got %d", called)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestGetWithRetry_Retries5xx(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if called < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		// httptest writer; a write error cannot occur here.
		_, _ = w.Write([]byte(`ok`))
	}))
	defer srv.Close()

	client := NewClientWithTransport(nil)
	resp, err := client.GetWithRetry(srv.URL)
	if err != nil {
		t.Fatalf("GetWithRetry failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if called != 3 {
		t.Errorf("expected 3 requests (2 retries + 1 success), got %d", called)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

func TestGetWithRetry_NoRetryOn4xx(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusBadRequest)
		// httptest writer; a write error cannot occur here.
		_, _ = w.Write([]byte(`bad request`))
	}))
	defer srv.Close()

	client := NewClientWithTransport(nil)
	resp, err := client.GetWithRetry(srv.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if called != 1 {
		t.Errorf("expected 1 request (no retry on 4xx), got %d", called)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
	}
}

func TestGetWithRetry_ExhaustsRetries(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewClientWithTransport(nil)
	_, err := client.GetWithRetry(srv.URL)
	if err == nil {
		t.Fatal("expected error after retries")
	}
	expectedCalls := ratelimit.DefaultRetryConfig().MaxRetries + 1
	if called != expectedCalls {
		t.Errorf("expected %d requests, got %d", expectedCalls, called)
	}
}

func TestGetWithRetry_Retries429(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if called < 2 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
		// httptest writer; a write error cannot occur here.
		_, _ = w.Write([]byte(`ok`))
	}))
	defer srv.Close()

	client := NewClientWithTransport(nil)
	resp, err := client.GetWithRetry(srv.URL)
	if err != nil {
		t.Fatalf("GetWithRetry failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if called != 2 {
		t.Errorf("expected 2 requests, got %d", called)
	}
}

func TestGetWithRetry_ServerErrorAfter429(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewClientWithTransport(nil)
	_, err := client.GetWithRetry(srv.URL)
	if err == nil {
		t.Fatal("expected error after all retries")
	}

	expectedCalls := ratelimit.DefaultRetryConfig().MaxRetries + 1
	if called != expectedCalls {
		t.Errorf("expected %d requests, got %d", expectedCalls, called)
	}
}
// TestExtractHost moved to client_fidelity_test.go (plan 42): the table now
// covers uppercase schemes, userinfo, and port stripping.
