package providers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bennypowers.dev/larry/internal/httpclient"
	"bennypowers.dev/larry/internal/ratelimit"
	"bennypowers.dev/larry/internal/remoteid"
)

// ---- PyPIProvider (httptest) ----

func TestPyPIProvider_NotFound(t *testing.T) {
	// Test that a missing package name returns an error.
	rl := ratelimit.NewRateLimiter()
	prov := NewPyPIProviderWithClient(rl, httpclient.NewClient())
	v, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: ""}, false)
	if err == nil {
		t.Fatal("expected error for empty package name")
	}
	if v != nil {
		t.Errorf("expected nil version, got %v", v)
	}
}

func TestPyPIProvider_FetchLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pypi/testpkg/json" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		resp := map[string]interface{}{
			"info": map[string]string{
				"version": "1.2.3",
			},
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp) // httptest writer; write cannot fail on in-memory buffer
	}))
	defer srv.Close()

	// Build a client that routes pypi.org requests through our mock server.
	// We use a transport that replaces the host.
	transport := &pypiReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewPyPIProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "1.2.3" {
		t.Errorf("version = %q, want 1.2.3", v.String())
	}
}

func TestPyPIProvider_FetchLatest_Prerelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]interface{}{
			"info": map[string]string{
				"version": "1.0.0_alpha1",
			},
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp) // httptest writer; write cannot fail on in-memory buffer
	}))
	defer srv.Close()

	transport := &pypiReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewPyPIProviderWithClient(rl, client)

	// Without prerelease flag, should error (alpha IS a prerelease)
	_, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, false)
	if err == nil {
		t.Fatal("expected prerelease error without allowPrereleases")
	}

	// With prerelease flag, should succeed
	v, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, true)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "1.0.0_alpha1" {
		t.Errorf("version = %q, want 1.0.0_alpha1", v.String())
	}
}

func TestPyPIProvider_FetchLatest_SdistFilter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pypi/sdistpkg/json" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		resp := map[string]interface{}{
			"info": map[string]string{
				"version": "2.0.0", // latest overall
			},
			"releases": map[string]interface{}{
				// 2.0.0 only has wheels — no sdist
				"2.0.0": []interface{}{
					map[string]string{"packagetype": "bdist_wheel"},
				},
				// 1.5.0 has sdist
				"1.5.0": []interface{}{
					map[string]string{"packagetype": "bdist_wheel"},
					map[string]string{"packagetype": "sdist"},
				},
				// 1.0.0 also has sdist but is older
				"1.0.0": []interface{}{
					map[string]string{"packagetype": "sdist"},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	transport := &pypiReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewPyPIProviderWithClient(rl, client)

	// Should return latest version WITH sdist (1.5.0), not latest overall (2.0.0)
	v, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "sdistpkg"}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "1.5.0" {
		t.Errorf("version = %q, want 1.5.0 (latest with sdist)", v.String())
	}
}

// ---- NpmProvider (httptest) ----

func TestNpmProvider_FetchLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]string{
			"name":    "testpkg",
			"version": "3.0.0",
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp) // httptest writer; write cannot fail on in-memory buffer
	}))
	defer srv.Close()

	transport := &npmReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewNpmProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "3.0.0" {
		t.Errorf("version = %q, want 3.0.0", v.String())
	}
}

func TestNpmProvider_FetchLatest_Prerelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]string{
			"name":    "testpkg",
			"version": "1.0.0_alpha1",
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp) // httptest writer; write cannot fail on in-memory buffer
	}))
	defer srv.Close()

	transport := &npmReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewNpmProviderWithClient(rl, client)

	// Without prerelease flag, should error (alpha IS a prerelease)
	_, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, false)
	if err == nil {
		t.Fatal("expected prerelease error without allowPrereleases")
	}

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, true)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "1.0.0_alpha1" {
		t.Errorf("version = %q, want 1.0.0_alpha1", v.String())
	}
}

// ---- GitLabProvider (httptest) ----

func TestGitLabProvider_FetchLatest_NoHost(t *testing.T) {
	rl := ratelimit.NewRateLimiter()
	prov := NewGitLabProvider(rl)
	_, err := prov.FetchLatestVersion(remoteid.RemoteId{}, false)
	if err == nil {
		t.Fatal("expected error for missing host")
	}
}

func TestGitLabProvider_FetchLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/projects/owner/repo/releases" {
			releases := []map[string]interface{}{
				{"tag_name": "v1.0.0", "name": "Release 1.0.0"},
				{"tag_name": "v0.9.0", "name": "Release 0.9.0"},
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(releases) // httptest writer; write cannot fail on in-memory buffer
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	transport := &gitlabReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewGitLabProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Host: "gitlab.example.com",
		Path: "/owner/repo",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "1.0.0" {
		t.Errorf("version = %q, want 1.0.0", v.String())
	}
}

func TestGitLabProvider_RateLimited(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		if called < 2 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		releases := []map[string]interface{}{
			{"tag_name": "v2.0.0", "name": "Release 2.0.0"},
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(releases) // httptest writer; write cannot fail on in-memory buffer
	}))
	defer srv.Close()

	transport := &gitlabReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewGitLabProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Host: "gitlab.example.com",
		Path: "/owner/repo",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "2.0.0" {
		t.Errorf("version = %q, want 2.0.0", v.String())
	}
	if called != 2 {
		t.Errorf("expected 2 requests (1 retry + 1 success), got %d", called)
	}
}

// ---- CodebergProvider (httptest) ----

func TestCodebergProvider_FetchLatest_NoOwner(t *testing.T) {
	rl := ratelimit.NewRateLimiter()
	prov := NewCodebergProvider(rl)
	_, err := prov.FetchLatestVersion(remoteid.RemoteId{Repo: "test"}, false)
	if err == nil {
		t.Fatal("expected error for missing owner")
	}
}

func TestCodebergProvider_FetchLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/repos/testowner/testrepo/releases" {
			releases := []map[string]interface{}{
				{"tag_name": "v1.5.0", "name": "v1.5.0", "prerelease": false},
				{"tag_name": "v1.4.0-rc1", "name": "v1.4.0-rc1", "prerelease": true},
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(releases) // httptest writer; write cannot fail on in-memory buffer
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	transport := &codebergReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewCodebergProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Owner: "testowner",
		Repo:  "testrepo",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "1.5.0" {
		t.Errorf("version = %q, want 1.5.0", v.String())
	}
}

// Gitea/Codeberg return 404 on /releases when a repo has zero releases even
// though it has tags. The provider must fall back to /tags.
func TestCodebergProvider_FetchLatest_TagFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/repos/testowner/testrepo/releases":
			// Gitea returns 404 (not []) when the repo has no releases.
			w.WriteHeader(http.StatusNotFound)
		case "/api/v1/repos/testowner/testrepo/tags":
			// Gitea does not guarantee tag ordering; include a prerelease
			// that must be filtered out when prereleases are disallowed.
			tags := []map[string]interface{}{
				{"name": "v2.5.0"},
				{"name": "v2.6.0"},
				{"name": "v2.7.0-rc1"},
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(tags) // httptest writer; write cannot fail on in-memory buffer
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := httpclient.NewClientWithTransport(&codebergReplacingTransport{srv: srv})
	rl := ratelimit.NewRateLimiter()
	prov := NewCodebergProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Owner: "testowner",
		Repo:  "testrepo",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "2.6.0" {
		t.Errorf("version = %q, want 2.6.0 (latest non-prerelease tag)", v.String())
	}
}

// With prereleases allowed, the fallback should pick the newest tag including
// prereleases.
func TestCodebergProvider_FetchLatest_TagFallback_AllowPrereleases(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/repos/testowner/testrepo/releases":
			w.WriteHeader(http.StatusNotFound)
		case "/api/v1/repos/testowner/testrepo/tags":
			tags := []map[string]interface{}{
				{"name": "v2.5.0"},
				{"name": "v2.7.0-rc1"},
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(tags) // httptest writer; write cannot fail on in-memory buffer
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := httpclient.NewClientWithTransport(&codebergReplacingTransport{srv: srv})
	rl := ratelimit.NewRateLimiter()
	prov := NewCodebergProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Owner: "testowner",
		Repo:  "testrepo",
	}, true)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "2.7.0_rc1" {
		t.Errorf("version = %q, want 2.7.0_rc1", v.String())
	}
}

// The tags endpoint paginates; the fallback must follow Link rel="next"
// across pages and pick the newest version across all of them.
func TestCodebergProvider_FetchLatest_TagFallback_Pagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/repos/testowner/testrepo/releases":
			w.WriteHeader(http.StatusNotFound)
		case "/api/v1/repos/testowner/testrepo/tags":
			if r.URL.Query().Get("page") == "2" {
				tags := []map[string]interface{}{{"name": "v2.8.0"}}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(tags) // httptest writer; write cannot fail on in-memory buffer
				return
			}
			tags := []map[string]interface{}{{"name": "v2.4.0"}, {"name": "v2.3.0"}}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Link", `<https://codeberg.org/api/v1/repos/testowner/testrepo/tags?limit=10&page=2>; rel="next"`)
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(tags) // httptest writer; write cannot fail on in-memory buffer
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := httpclient.NewClientWithTransport(&codebergReplacingTransport{srv: srv})
	rl := ratelimit.NewRateLimiter()
	prov := NewCodebergProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Owner: "testowner",
		Repo:  "testrepo",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "2.8.0" {
		t.Errorf("version = %q, want 2.8.0 (newest tag across pages)", v.String())
	}
}

// An empty releases list (200, []) should also fall back to tags.
func TestCodebergProvider_FetchLatest_EmptyReleasesTagFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/repos/testowner/testrepo/releases":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("[]"))
		case "/api/v1/repos/testowner/testrepo/tags":
			tags := []map[string]interface{}{{"name": "1.2.3"}}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(tags) // httptest writer; write cannot fail on in-memory buffer
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := httpclient.NewClientWithTransport(&codebergReplacingTransport{srv: srv})
	rl := ratelimit.NewRateLimiter()
	prov := NewCodebergProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Owner: "testowner",
		Repo:  "testrepo",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "1.2.3" {
		t.Errorf("version = %q, want 1.2.3", v.String())
	}
}

// When both releases and tags 404, the repo genuinely does not exist.
func TestCodebergProvider_FetchLatest_RepoNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client := httpclient.NewClientWithTransport(&codebergReplacingTransport{srv: srv})
	rl := ratelimit.NewRateLimiter()
	prov := NewCodebergProviderWithClient(rl, client)

	_, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Owner: "testowner",
		Repo:  "testrepo",
	}, false)
	if err == nil {
		t.Fatal("expected error when repo does not exist")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %q, want it to mention not found", err.Error())
	}
}

// ---- SourceHutProvider (httptest) ----

func TestSourceHutProvider_FetchLatest_MissingFields(t *testing.T) {
	rl := ratelimit.NewRateLimiter()
	prov := NewSourceHutProvider(rl)

	_, err := prov.FetchLatestVersion(remoteid.RemoteId{}, false)
	if err == nil {
		t.Fatal("expected error for missing host/path")
	}

	_, err = prov.FetchLatestVersion(remoteid.RemoteId{Host: "git.sr.ht"}, false)
	if err == nil {
		t.Fatal("expected error for missing path")
	}
}

func TestSourceHutProvider_FetchLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// GraphQL endpoint
		if r.URL.Path == "/gitea" && r.Method == "POST" {
			resp := map[string]interface{}{
				"data": map[string]interface{}{
					"user": map[string]interface{}{
						"repositories": map[string]interface{}{
							"edges": []map[string]interface{}{
								{
									"node": map[string]interface{}{
										"name": "testproject",
										"refs": map[string]interface{}{
											"edges": []map[string]interface{}{
												{
													"node": map[string]interface{}{
														"name": "refs/tags/v2.0.0",
														"target": map[string]string{
															"oid": "abc123",
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(resp) // httptest writer; write cannot fail on in-memory buffer
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	transport := &sourceHutReplacingTransport{srv: srv}
	client := httpclient.NewClientWithTransport(transport)

	rl := ratelimit.NewRateLimiter()
	prov := NewSourceHutProviderWithClient(rl, client)

	v, err := prov.FetchLatestVersion(remoteid.RemoteId{
		Host: "git.sr.ht",
		Path: "~testuser/testproject",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion(): %v", err)
	}
	if v.String() != "2.0.0" {
		t.Errorf("version = %q, want 2.0.0", v.String())
	}
}

// ---- URL resolver (unit) ----

func TestResolveProviderFromURL_Providers(t *testing.T) {
	tests := []struct {
		url      string
		wantType remoteid.RemoteIdType
	}{
		{"https://github.com/owner/repo", remoteid.TypeGitHub},
		{"https://pypi.org/project/requests/", remoteid.TypePyPI},
		{"https://registry.npmjs.org/express", remoteid.TypeNPM},
		{"https://gitlab.com/group/project", remoteid.TypeGitLab},
		{"https://codeberg.org/owner/repo", remoteid.TypeCodeberg},
		{"https://git.sr.ht/~user/project", remoteid.TypeSourceHut},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			got := ResolveProviderFromURL(tt.url)
			if got != tt.wantType {
				t.Errorf("ResolveProviderFromURL(%q) = %q, want %q", tt.url, got, tt.wantType)
			}
		})
	}
}

func TestResolveProviderFromURL_NotMatched(t *testing.T) {
	tests := []string{
		"https://unknown.org/owner/repo",
		"https://example.com",
	}
	for _, url := range tests {
		t.Run(url, func(t *testing.T) {
			got := ResolveProviderFromURL(url)
			if got != remoteid.TypeUnknown {
				t.Errorf("ResolveProviderFromURL(%q) = %q, want TypeUnknown", url, got)
			}
		})
	}
}

// ---- httptest.Transport helpers ----

// pypiReplacingTransport routes pypi.org requests to the test server.
type pypiReplacingTransport struct {
	srv *httptest.Server
}

func (t *pypiReplacingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Host == "pypi.org" {
		req.URL.Host = t.srv.Listener.Addr().String()
		req.URL.Scheme = "http"
	}
	return http.DefaultTransport.RoundTrip(req)
}

// npmReplacingTransport routes registry.npmjs.org requests to the test server.
type npmReplacingTransport struct {
	srv *httptest.Server
}

func (t *npmReplacingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Host == "registry.npmjs.org" {
		req.URL.Host = t.srv.Listener.Addr().String()
		req.URL.Scheme = "http"
	}
	return http.DefaultTransport.RoundTrip(req)
}

// gitlabReplacingTransport routes the specified GitLab host to the test server.
type gitlabReplacingTransport struct {
	srv *httptest.Server
}

func (t *gitlabReplacingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Host == "gitlab.example.com" {
		req.URL.Host = t.srv.Listener.Addr().String()
		req.URL.Scheme = "http"
	}
	return http.DefaultTransport.RoundTrip(req)
}

// codebergReplacingTransport routes codeberg.org requests to the test server.
type codebergReplacingTransport struct {
	srv *httptest.Server
}

func (t *codebergReplacingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Host == "codeberg.org" {
		req.URL.Host = t.srv.Listener.Addr().String()
		req.URL.Scheme = "http"
	}
	return http.DefaultTransport.RoundTrip(req)
}

// sourceHutReplacingTransport routes api.sr.ht requests to the test server.
type sourceHutReplacingTransport struct {
	srv *httptest.Server
}

func (t *sourceHutReplacingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Host == "api.sr.ht" {
		req.URL.Host = t.srv.Listener.Addr().String()
		req.URL.Scheme = "http"
	}
	return http.DefaultTransport.RoundTrip(req)
}

// TestSourceHutHTMLFallback — end-to-end HTML fallback for SourceHut
func TestSourceHutHTMLFallback(t *testing.T) {
	html := `<a href="/~tsdh/nirius/refs/nirius-0.10.0">0.10.0</a>
<a href="/~tsdh/nirius/refs/nirius-0.9.0">0.9.0</a>
<pre class="pb-0">Release nirius-0.10.0
</pre>`

	// Use TLS server so the provider's https:// prefix works
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/~tsdh/nirius/refs" {
			_, _ = fmt.Fprint(w, html)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	// Replace rid.Host with the TLS server's host (ip:port)
	host := srv.Listener.Addr().String()
	// Strip the leading [] for IPv6 if present
	if idx := strings.Index(host, "]"); idx >= 0 {
		host = host[idx+1:]
	}

	client := httpclient.NewClientWithTransport(&http.Transport{
		TLSClientConfig: srv.Client().Transport.(*http.Transport).TLSClientConfig,
	})

	rl := ratelimit.NewRateLimiter()
	prov := NewSourceHutProviderWithClient(rl, client)

	rid := remoteid.RemoteId{
		Type: remoteid.TypeSourceHut,
		Host: host,
		Path: "~tsdh/nirius",
	}

	v, err := prov.FetchLatestVersion(rid, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion: %v", err)
	}
	if v == nil {
		t.Fatal("expected non-nil version")
	}
	if v.String() != "0.10.0" {
		t.Errorf("version = %q, want \"0.10.0\"", v.String())
	}
}

// TestPyPIProvider_DevReleases verifies PEP 440 dev releases are filtered by
// default (real shapes from einops, onnxscript, comfyui-frontend-package).
func TestPyPIProvider_DevReleases(t *testing.T) {
	tests := []struct {
		name       string
		stable     string
		dev        string
		wantStable string
		wantDev    string
	}{
		{"comfyui", "1.57.1", "1.59.0.dev1", "1.57.1", "1.59.0_dev1"},
		{"einops", "0.8.2", "0.9.0.dev0", "0.8.2", "0.9.0_dev0"},
		{"onnxscript", "0.7.2", "0.7.3.dev20261007", "0.7.2", "0.7.3_dev20261007"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				resp := map[string]interface{}{
					"info": map[string]string{"version": tt.stable},
					"releases": map[string]interface{}{
						tt.stable: []interface{}{map[string]string{"packagetype": "sdist"}},
						tt.dev:    []interface{}{map[string]string{"packagetype": "sdist"}},
					},
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(resp)
			}))
			defer srv.Close()

			client := httpclient.NewClientWithTransport(&pypiReplacingTransport{srv: srv})
			prov := NewPyPIProviderWithClient(ratelimit.NewRateLimiter(), client)

			v, err := prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, false)
			if err != nil {
				t.Fatalf("FetchLatestVersion(false): %v", err)
			}
			if v.String() != tt.wantStable {
				t.Errorf("without prereleases: version = %q, want %q", v.String(), tt.wantStable)
			}

			v, err = prov.FetchLatestVersion(remoteid.RemoteId{Name: "testpkg"}, true)
			if err != nil {
				t.Fatalf("FetchLatestVersion(true): %v", err)
			}
			if v.String() != tt.wantDev {
				t.Errorf("with prereleases: version = %q, want %q", v.String(), tt.wantDev)
			}
		})
	}
}
