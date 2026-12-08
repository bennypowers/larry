# Plan 46 — `internal/providers` + `internal/version`: real endpoints, configurable prefixes

**Status:** done
**Precondition:** none
**Pain point:** (review 2026-12, findings #5, #24)

1. **SourceHut provider queries a nonexistent endpoint** —
   `sourcehut.go:195` POSTs to `https://api.sr.ht/gitea` with a
   Gitea-shaped GraphQL schema (repositories/edges/target.oid). SourceHut
   has no such API (its GraphQL is `https://meta.sr.ht/query`; `api.sr.ht`
   serves meta users). The GraphQL path almost certainly always fails,
   leaving only the HTML-scraping fallback — and the doc comment claims
   auth via `GITHUB_TOKEN`, a copy-paste leftover.
2. **Package-specific tag prefixes are baked into generic code** — three
   copies, already diverged:
   - `version.Normalize` (`version.go:96-99`): strips `bun-`, `rocm-`,
     `release-`;
   - `internal/github.stripTagPrefix` (`github.go:118-133`): the same
     three **plus** `pios/`;
   - `internal/providers/github.go:400+`: yet another `stripTagPrefix`.
   Meanwhile `.larry/config.yaml` already has `upstream.strip_prefixes`
   for exactly this, per package.

## Design decisions

- **SourceHut:** verify at execution time what `api.sr.ht` actually
  returns for that path (curl against the live host, record in the plan
  file below this section). Two outcomes:
  - If the endpoint is genuinely dead: delete the GraphQL path entirely
    and keep/strengthen the HTML fallback (`git.sr.ht/~user/proj/refs`
    parsing) — fewer moving parts, no auth story to maintain. Fix the doc
    comment (`GITHUB_TOKEN` → SourceHut token or "none").
  - If a real GraphQL endpoint exists: point it there with a
    SourceHut-shaped query and token header (via plan 42's fixed
    `DoWithRetry` so headers survive).
  Either way the provider gets an httptest-based test that pins the URL
  and payload shape.
- **Prefixes:** one function, `version.StripTagPrefix(tag string,
  extra []string) string`, owning `v`/`V`/`v.` stripping, `^{...}`
  peeling, and an ordered caller-supplied prefix list. `Normalize` keeps
  only the generic part (`v` prefix, peel). The overlay-specific
  `bun-`/`rocm-`/`pios/`/`release-` defaults move to
  `.larry/config.yaml` `strip_prefixes` on the reference overlay — the
  migration is part of this plan's acceptance, not a follow-up. All three
  diverged copies die.
- `release-` deserves scrutiny: stripping it globally can mangle real
  version-like tags; per-package config is the correct home.

## Tasks (TDD — red first)

- [x] T0 (investigation, no code) curl `https://api.sr.ht/gitea`; record
      the verdict here before writing any test.
- [x] T1 `internal/providers/sourcehut_test.go`: pin endpoint + payload
      (or fallback-only behavior). Delete the dead path.
- [x] T2 `internal/version`: `StripTagPrefix` table tests (generic part +
      extra prefixes, order-sensitive, no double-strip). Delete
      `stripTagPrefix`/`versionStartsWithDigit` from `internal/github`
      and `internal/providers/github.go`; call sites pass
      `ResolveOptions.StripPrefixes`.
- [x] T3 Reference overlay: add `strip_prefixes` to the packages that
      relied on the hardcoded defaults; `larry upstream` output unchanged
      (golden diff on the reference overlay).

## Acceptance

- [x] `grep -rn "bun-\|rocm-\|pios/" --include="*.go" internal | grep -v _test.go`
      → empty.
- [x] SourceHut provider has a green httptest suite pinning its endpoint
      (`TestSourceHutBatchResolve_PinsRefsEndpoint`,
      `TestSourceHutProvider_FetchLatest`, HTML refs-page suite).
- [x] `go test ./... -count=1` green; lint clean (`make lint` +
      `golangci-lint run`: 0 issues).

T3 detail: `strip_prefixes` added in the reference overlay to
`dev-lang/bun-bin` (`bun-`), `dev-libs/migraphx` + `dev-libs/rocMLIR`
(`rocm-`), and `sys-firmware/raspberrypi-wifi-firmware` (`pios/`, alongside
its existing tag_match/version_template). Golden diff: `larry upstream -v
--fresh --output json` over those packages plus `gui-apps/nirius`
(SourceHut) is byte-identical before vs. after. No overlay package used a
`release-` tag, so nothing migrated that prefix.

---

### T0 findings

Executed 2026-12 from the workstation:

- `curl -X POST https://api.sr.ht/gitea …` → `curl: (6) Could not resolve
  host: api.sr.ht (Domain name not found)`. `getent hosts api.sr.ht meta.sr.ht
  git.sr.ht` resolves only **meta.sr.ht** and **git.sr.ht** — `api.sr.ht` has
  no DNS record at all. The GraphQL path has never succeeded; every lookup
  fell through to the HTML fallback.
- The real SourceHut GraphQL endpoint `https://meta.sr.ht/query` exists and
  answers, but with HTTP 401:
  `{"errors":[{"message":"Authorization header is required. Expected
  'Authorization: Bearer [token]'", …}]}`. It serves the meta schema (user
  accounts, billing, OAuth) — it has no `user(login).repositories.refs`
  field, so the Gitea-shaped query is unusable there regardless of auth.
- **Verdict: the endpoint is genuinely dead.** Delete the GraphQL path
  entirely; keep and strengthen the HTML fallback (`git.sr.ht/<path>/refs`
  parsing, now selecting the highest version rather than page-order first).
  Fix the doc comment (`GITHUB_TOKEN` → no auth).