# Plan 42 — `internal/httpclient`: request fidelity, host keying, real User-Agent

**Status:** done (2026-12 remediation; Tier 1 green)
**Precondition:** none
**Pain point:** (review 2026-12, findings #1, #15, #16)

`Do(req)` / `DoWithRetry(req)` extract only method, URL, and body, then
build a **fresh** request inside `doWithRateLimit`/`doWithRetry`, setting
only `User-Agent`. Consequences:

1. **Headers are silently dropped.** Live victim: `internal/providers/
   sourcehut.go:200-203` sets `Content-Type: application/json` and calls
   `DoWithRetry(req)` — the header never reaches the wire. Any future
   caller relying on `Authorization` etc. breaks the same way, silently.
2. **Retry sends an empty body.** `DoWithRetry` passes the caller's
   `io.Reader` straight through; after the first attempt consumes it, every
   retry (429/5xx/transport error) posts a zero-length body.
3. **`extractHost` is wrong at the edges:** `HTTP://` (uppercase scheme) is
   not stripped, and the port stays in the key, so `host:443` and `host`
   are different rate-limit buckets.
4. **User-Agent is the hardcoded string `larry/0.1.0`** in two places in
   this package, and bare `larry` in `internal/prepare/patchcheck.go`.
   There is no build-version injection anywhere; the string drifts forever.

## Design decisions

- `Do`/`DoWithRetry` take a `*http.Request` **prototype** and clone it per
  attempt (`req.Clone(ctx)`), so headers, context, and method all survive.
- Body replay: buffer the body once into memory (`io.ReadAll`, capped —
  these are API JSON calls, not distfiles) and rebuild a fresh reader per
  attempt. Distfile downloads must **not** go through this path (they use
  streaming); document that constraint on `Do`.
- `extractHost` → lowercase scheme, strip userinfo, strip port. The
  rate-limit key is the bare hostname.
- User-Agent comes from one constant sourced from a build-injected version
  (`-X` ldflags var in `internal/version`, fallback `"dev"`), and
  `patchcheck.go` switches to the shared `httpclient.Client` (plan 45
  removes the last raw `http.Client` in prepare).

## Tasks (TDD — red first)

- [x] T1 `internal/httpclient/client_test.go`:
      `TestDo_PreservesHeaders`, `TestDoWithRetry_ReplaysBody`
      (httptest server asserts `Content-Type` and identical body on the
      2nd attempt after a forced 429). Implement clone+buffer.
- [x] T2 `TestExtractHost`: uppercase scheme, `user:pass@host:port/path`,
      no scheme. Rate-limit bucket assertions: `host:443` and `host` share
      a bucket.
- [x] T3 `internal/version`: `var BuildVersion` + ldflags wiring in the
      Makefile; `httpclient` UA becomes `larry/<version>`. Test that the
      header contains the injected value.
- [x] T4 Sweep: no other caller passes headers today (verified by grep at
      plan time — re-verify before starting); add a doc comment on `Do`
      warning about non-replayable streams.

## Acceptance

- `go test ./internal/httpclient/... ./internal/providers/... -count=1`
  green; `golangci-lint run ./...` clean.
- `sourcehut` provider test asserts the POST carries
  `Content-Type: application/json`.