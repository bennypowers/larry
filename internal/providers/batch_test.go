package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"bennypowers.dev/larry/internal/github"
	"bennypowers.dev/larry/internal/httpclient"
	"bennypowers.dev/larry/internal/larryconfig"
	"bennypowers.dev/larry/internal/provider"
	"bennypowers.dev/larry/internal/remoteid"
)

// ---- GitHub BatchResolve ----

// graphqlRunner captures every `gh api graphql` query and answers with a fixed
// payload, so tests can assert on both the request shape and call count.
type graphqlRunner struct {
	mu       sync.Mutex
	queries  []string
	response []byte
	err      error
}

func (r *graphqlRunner) Run(cmd *exec.Cmd) error { return nil }

func (r *graphqlRunner) Output(cmd *exec.Cmd) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range cmd.Args {
		if strings.HasPrefix(a, "query=") {
			r.queries = append(r.queries, strings.TrimPrefix(a, "query="))
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	return r.response, nil
}

func (r *graphqlRunner) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.queries...)
}

func githubBatchRequests(repos ...string) []provider.BatchRequest {
	reqs := make([]provider.BatchRequest, 0, len(repos))
	for _, spec := range repos {
		owner, repo, _ := strings.Cut(spec, "/")
		reqs = append(reqs, provider.BatchRequest{
			ID: remoteid.RemoteId{Type: remoteid.TypeGitHub, Owner: owner, Repo: repo},
		})
	}
	return reqs
}

func batchGraphQLPayload(t *testing.T, repos map[string][]batchReleaseNode) []byte {
	t.Helper()
	data := make(map[string]batchRepoResult, len(repos))
	for alias, nodes := range repos {
		var r batchRepoResult
		r.Releases.Nodes = nodes
		data[alias] = r
	}
	body, err := json.Marshal(map[string]any{"data": data})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestGitHubBatchResolve_OneQueryForManyRepos(t *testing.T) {
	runner := &graphqlRunner{response: batchGraphQLPayload(t, map[string][]batchReleaseNode{
		"r0": {{TagName: "v1.2.3"}, {TagName: "v1.3.0"}},
		"r1": {{TagName: "v2.0.0"}},
	})}
	p := &GitHubProvider{Client: github.NewClientWithRunner(runner)}

	reqs := githubBatchRequests("acme/alpha", "acme/beta")
	out, err := p.BatchResolve(context.Background(), reqs, false)
	if err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if got := len(runner.calls()); got != 1 {
		t.Fatalf("gh calls = %d, want 1", got)
	}
	if !strings.Contains(runner.calls()[0], `repository(owner: "acme", name: "alpha")`) {
		t.Errorf("query missing alpha alias:\n%s", runner.calls()[0])
	}
	if !strings.Contains(runner.calls()[0], `repository(owner: "acme", name: "beta")`) {
		t.Errorf("query missing beta alias:\n%s", runner.calls()[0])
	}

	if got := out[provider.BatchKey(reqs[0].ID)]; got == nil || got.Version != "1.3.0" {
		t.Errorf("alpha resolution = %+v, want 1.3.0", got)
	}
	if got := out[provider.BatchKey(reqs[1].ID)]; got == nil || got.Version != "2.0.0" {
		t.Errorf("beta resolution = %+v, want 2.0.0", got)
	}
}

func TestGitHubBatchResolve_SkipsDraftsAndPrereleases(t *testing.T) {
	runner := &graphqlRunner{response: batchGraphQLPayload(t, map[string][]batchReleaseNode{
		"r0": {{TagName: "v9.0.0", IsDraft: true}},
		"r1": {{TagName: "v9.0.0", IsPrerelease: true}, {TagName: "v3.1.0"}},
	})}
	p := &GitHubProvider{Client: github.NewClientWithRunner(runner)}

	reqs := githubBatchRequests("acme/alpha", "acme/beta")
	out, err := p.BatchResolve(context.Background(), reqs, false)
	if err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if _, ok := out[provider.BatchKey(reqs[0].ID)]; ok {
		t.Errorf("draft-only repo should produce no resolution")
	}
	if got := out[provider.BatchKey(reqs[1].ID)]; got == nil || got.Version != "3.1.0" {
		t.Errorf("beta resolution = %+v, want 3.1.0", got)
	}
}

func TestGitHubBatchResolve_PrereleasesWhenAllowed(t *testing.T) {
	runner := &graphqlRunner{response: batchGraphQLPayload(t, map[string][]batchReleaseNode{
		"r0": {{TagName: "v4.0.0-beta.1", IsPrerelease: true}},
	})}
	p := &GitHubProvider{Client: github.NewClientWithRunner(runner)}

	reqs := githubBatchRequests("acme/alpha")
	out, err := p.BatchResolve(context.Background(), reqs, true)
	if err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if got := out[provider.BatchKey(reqs[0].ID)]; got == nil || got.Version != "4.0.0_beta1" {
		t.Errorf("resolution = %+v, want 4.0.0_beta1", got)
	}
}

func TestGitHubBatchResolve_SkipsTagsStrategy(t *testing.T) {
	runner := &graphqlRunner{response: batchGraphQLPayload(t, nil)}
	p := &GitHubProvider{Client: github.NewClientWithRunner(runner)}

	reqs := githubBatchRequests("acme/alpha", "acme/beta")
	reqs[1].Options = &larryconfig.ResolveOptions{Strategy: "tags"}
	out, err := p.BatchResolve(context.Background(), reqs, false)
	if err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if got := len(runner.calls()); got != 1 {
		t.Fatalf("gh calls = %d, want 1", got)
	}
	if strings.Contains(runner.calls()[0], "beta") {
		t.Errorf("tags-strategy repo must not appear in the batch query:\n%s", runner.calls()[0])
	}
	if _, ok := out[provider.BatchKey(reqs[1].ID)]; ok {
		t.Error("tags-strategy repo must not be resolved by the batch")
	}
}

func TestGitHubBatchResolve_ChunksLargeRequest(t *testing.T) {
	runner := &graphqlRunner{response: batchGraphQLPayload(t, nil)}
	p := &GitHubProvider{Client: github.NewClientWithRunner(runner)}

	repos := make([]string, batchChunkSize+1)
	for i := range repos {
		repos[i] = fmt.Sprintf("acme/repo%d", i)
	}
	if _, err := p.BatchResolve(context.Background(), githubBatchRequests(repos...), false); err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if got := len(runner.calls()); got != 2 {
		t.Errorf("gh calls = %d, want 2 (%d repos)", got, len(repos))
	}
}

func TestGitHubBatchResolve_GraphQLErrorIsReported(t *testing.T) {
	body, _ := json.Marshal(map[string]any{
		"errors": []map[string]string{{"message": "rate limited"}},
	})
	runner := &graphqlRunner{response: body}
	p := &GitHubProvider{Client: github.NewClientWithRunner(runner)}

	out, err := p.BatchResolve(context.Background(), githubBatchRequests("acme/alpha"), false)
	if err == nil {
		t.Fatal("want error for GraphQL errors payload")
	}
	if !strings.Contains(err.Error(), "rate limited") {
		t.Errorf("err = %v, want it to mention rate limited", err)
	}
	if len(out) != 0 {
		t.Errorf("out = %v, want empty on error", out)
	}
}

func TestGitHubBatchResolve_ContextCanceled(t *testing.T) {
	runner := &graphqlRunner{response: batchGraphQLPayload(t, nil)}
	p := &GitHubProvider{Client: github.NewClientWithRunner(runner)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := p.BatchResolve(ctx, githubBatchRequests("acme/alpha", "acme/beta"), false)
	if err == nil {
		t.Fatal("want context.Canceled")
	}
	if len(runner.calls()) != 0 {
		t.Errorf("gh calls = %d, want 0 after cancellation", len(runner.calls()))
	}
}

// ---- SourceHut BatchResolve (HTML refs pages — plan 46) ----

// refsTransport serves per-path HTML bodies and records every request.
// Unmapped paths answer 404, modelling git.sr.ht's "no such repo".
type refsTransport struct {
	mu       sync.Mutex
	pages    map[string]string
	requests []*http.Request
}

func (t *refsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Copy the request: the http stack may reuse and mutate it.
	cp := *req
	t.requests = append(t.requests, &cp)
	body, ok := t.pages[req.URL.Path]
	if !ok {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Body:       io.NopCloser(strings.NewReader("not found")),
			Header:     make(http.Header),
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func (t *refsTransport) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.requests)
}

func (t *refsTransport) req(i int) *http.Request {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.requests[i]
}

// sourceHutRefsPage renders a git.sr.ht refs page listing the given tags,
// deliberately in the given (possibly unsorted) order.
func sourceHutRefsPage(project string, tags ...string) string {
	var sb strings.Builder
	for _, tag := range tags {
		fmt.Fprintf(&sb, `<a href="/~alice/%s/refs/%s">%s</a>`+"\n", project, tag, tag)
	}
	return sb.String()
}

func sourceHutBatchRequests(specs ...string) []provider.BatchRequest {
	reqs := make([]provider.BatchRequest, 0, len(specs))
	for _, spec := range specs {
		reqs = append(reqs, provider.BatchRequest{
			ID: remoteid.RemoteId{Type: remoteid.TypeSourceHut, Host: "git.sr.ht", Path: spec},
		})
	}
	return reqs
}

// TestSourceHutBatchResolve_OneRequestPerRepo pins the plan-46 fallback-only
// behaviour: one refs-page GET per repository, no GraphQL.
func TestSourceHutBatchResolve_OneRequestPerRepo(t *testing.T) {
	transport := &refsTransport{pages: map[string]string{
		"/~alice/alpha/refs": sourceHutRefsPage("alpha", "alpha-1.0.0", "alpha-1.2.0"),
		"/~alice/beta/refs":  sourceHutRefsPage("beta", "beta-2.0.0"),
	}}
	p := &SourceHutProvider{Client: httpclient.NewClientWithTransport(transport)}

	reqs := sourceHutBatchRequests("~alice/alpha", "~alice/beta")
	out, err := p.BatchResolve(context.Background(), reqs, false)
	if err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if got := transport.count(); got != 2 {
		t.Fatalf("HTTP requests = %d, want 2 (one refs page per repo)", got)
	}
	if got := out[provider.BatchKey(reqs[0].ID)]; got == nil || got.Version != "1.2.0" {
		t.Errorf("alpha resolution = %+v, want 1.2.0", got)
	}
	if got := out[provider.BatchKey(reqs[1].ID)]; got == nil || got.Version != "2.0.0" {
		t.Errorf("beta resolution = %+v, want 2.0.0", got)
	}
}

// TestSourceHutBatchResolve_PinsRefsEndpoint pins URL, method, and host of the
// refs-page request (plan 46 T1). The old GraphQL POST to api.sr.ht is dead.
func TestSourceHutBatchResolve_PinsRefsEndpoint(t *testing.T) {
	transport := &refsTransport{pages: map[string]string{
		"/~alice/alpha/refs": sourceHutRefsPage("alpha", "alpha-1.0.0"),
	}}
	p := &SourceHutProvider{Client: httpclient.NewClientWithTransport(transport)}

	reqs := sourceHutBatchRequests("~alice/alpha")
	if _, err := p.BatchResolve(context.Background(), reqs, false); err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	r := transport.req(0)
	if r.Method != "GET" {
		t.Errorf("method = %q, want GET", r.Method)
	}
	if r.URL.Path != "/~alice/alpha/refs" {
		t.Errorf("path = %q, want /~alice/alpha/refs", r.URL.Path)
	}
	if r.Host != "git.sr.ht" {
		t.Errorf("host = %q, want git.sr.ht", r.Host)
	}
}

func TestSourceHutBatchResolve_PicksHighestTag(t *testing.T) {
	// Page order is creation date; version order can disagree (1.10 > 1.9).
	transport := &refsTransport{pages: map[string]string{
		"/~alice/alpha/refs": sourceHutRefsPage("alpha", "alpha-1.9.0", "alpha-1.10.0"),
	}}
	p := &SourceHutProvider{Client: httpclient.NewClientWithTransport(transport)}

	reqs := sourceHutBatchRequests("~alice/alpha")
	out, err := p.BatchResolve(context.Background(), reqs, false)
	if err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if got := out[provider.BatchKey(reqs[0].ID)]; got == nil || got.Version != "1.10.0" {
		t.Errorf("resolution = %+v, want 1.10.0", got)
	}
}

func TestSourceHutBatchResolve_FiltersPrereleases(t *testing.T) {
	transport := &refsTransport{pages: map[string]string{
		"/~alice/alpha/refs": sourceHutRefsPage("alpha", "alpha-2.0.0", "alpha-2.1.0-rc.1"),
	}}
	p := &SourceHutProvider{Client: httpclient.NewClientWithTransport(transport)}

	reqs := sourceHutBatchRequests("~alice/alpha")
	out, err := p.BatchResolve(context.Background(), reqs, false)
	if err != nil {
		t.Fatalf("BatchResolve: %v", err)
	}
	if got := out[provider.BatchKey(reqs[0].ID)]; got == nil || got.Version != "2.0.0" {
		t.Errorf("resolution = %+v, want 2.0.0", got)
	}
}

func TestSourceHutFetchLatestVersion_StripsProjectPrefix(t *testing.T) {
	transport := &refsTransport{pages: map[string]string{
		"/~alice/alpha/refs": sourceHutRefsPage("alpha", "alpha-1.9.0", "alpha-1.10.0"),
	}}
	p := &SourceHutProvider{Client: httpclient.NewClientWithTransport(transport)}

	got, err := p.FetchLatestVersion(remoteid.RemoteId{
		Type: remoteid.TypeSourceHut,
		Host: "git.sr.ht",
		Path: "~alice/alpha",
	}, false)
	if err != nil {
		t.Fatalf("FetchLatestVersion: %v", err)
	}
	if got == nil || got.Format() != "1.10.0" {
		t.Errorf("version = %v, want 1.10.0", got)
	}
	if transport.count() != 1 {
		t.Errorf("HTTP requests = %d, want 1 (refs page only)", transport.count())
	}
}

func TestSourceHutBatchResolve_MissingProjectFallsBack(t *testing.T) {
	transport := &refsTransport{pages: map[string]string{
		"/~alice/alpha/refs": sourceHutRefsPage("alpha", "alpha-1.0.0"),
	}}
	p := &SourceHutProvider{Client: httpclient.NewClientWithTransport(transport)}

	reqs := sourceHutBatchRequests("~alice/alpha", "~alice/missing")
	out, _ := p.BatchResolve(context.Background(), reqs, false)
	if got := out[provider.BatchKey(reqs[0].ID)]; got == nil || got.Version != "1.0.0" {
		t.Errorf("alpha resolution = %+v, want 1.0.0", got)
	}
	if _, ok := out[provider.BatchKey(reqs[1].ID)]; ok {
		t.Error("missing project must not produce a resolution")
	}
}

func TestSourceHutBatchResolve_ErrorIsReturned(t *testing.T) {
	transport := &refsTransport{pages: map[string]string{}} // everything 404s
	p := &SourceHutProvider{Client: httpclient.NewClientWithTransport(transport)}

	_, err := p.BatchResolve(context.Background(), sourceHutBatchRequests("~alice/alpha"), false)
	if err == nil {
		t.Fatal("want error for failed refs page")
	}
}
