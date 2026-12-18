# Plan: Migrate `shll-cli` to `shllai` GitHub Org and Fix `LatestTag` Redirect Handling

**Change**: 261218-6sn4-shllai-org-migration
**Intake**: `intake.md`

## Requirements

### Non-Goals

- **Go module paths and import paths** — `src/go.mod`, `src/telemetry/go.mod`, and all `github.com/sahil87/shll/...` Go imports are deferred to a separate coordinated cross-repo release phase.
- **Legacy Homebrew tap migration** — `sahil87/homebrew-tap` is deprecated and frozen under `sahil87`; `tapName = "sahil87/tap"` and all legacy `sahil87/tap/*` Homebrew cleanup, Cellar-fallback, and test assertions MUST remain unchanged.

### Design Decisions

#### Bounded same-host redirect following in `releases.LatestTag()`
**Decision**: Keep `http.ErrUseLastResponse` on the `LatestTag()` HTTP client and implement an explicit manual redirect loop that follows up to `maxRedirectHops = 3` same-host HTTP(S) redirects when `Location` does not yet contain `/releases/tag/`.
**Why**: GitHub repository transfers and renames return a `301`/`308` to another `github.com` `/releases/latest` URL before redirecting to `/releases/tag/<tag>`. Keeping `http.ErrUseLastResponse` avoids downloading the HTML release page and preserves zero REST API quota, while bounding same-host hops prevents future renames from bricking deployed `shll` binaries without opening cross-host SSRF or infinite-loop exposure.
**Rejected**: Enabling stdlib default redirect following (downloads the final HTML tag page, allows cross-host redirects by default, and loses fail-closed captive-portal detection); or changing only `githubOwner` without redirect resilience (leaves deployed binaries fragile to any future repo rename or transfer).
*Introduced by*: 261218-6sn4-shllai-org-migration

### Internal Releases: Org Migration & Redirect Resilience

#### R1: `releases.LatestTag()` SHALL target `shllai` and follow bounded same-host redirects
`src/internal/releases/releases.go` MUST set `githubOwner = "shllai"` and `maxRedirectHops = 3`. `LatestTag(ctx, repo)` MUST resolve `<downloadBaseURL>/shllai/<repo>/releases/latest` using `http.ErrUseLastResponse` and follow up to 3 same-host HTTP(S) `3xx` redirects when `Location` does not contain `/releases/tag/`. It MUST resolve relative `Location` headers against the current request URL, reject cross-host redirects and non-HTTP(S) schemes immediately (fail closed, non-retryable), treat any `Location` containing `/releases/tag/` as terminal (validating the tag immediately without following further hops), and fail closed with an error wrapping `ErrReleaseUnavailable` on non-`3xx` responses, missing/invalid `Location`, malformed tags, or hop-limit exhaustion (> 3 redirects). Transient `429`/`5xx` and transport errors MUST continue to retry with exponential backoff up to `maxRetries`.

- **GIVEN** a mock server at `srv.URL` serving `/shllai/wt/releases/latest` with `302 Location: <srv.URL>/shllai/wt/releases/tag/v0.5.0`
- **WHEN** `LatestTag(ctx, "wt")` is called
- **THEN** it returns `"v0.5.0"` with `nil` error in 1 HTTP request

- **GIVEN** a mock server serving `/shllai/shll/releases/latest` with `301 Location: <srv.URL>/shllai/shll-cli/releases/latest` (or relative path `/shllai/shll-cli/releases/latest`), which in turn returns `302 Location: <srv.URL>/shllai/shll-cli/releases/tag/v0.3.19`
- **WHEN** `LatestTag(ctx, "shll")` is called
- **THEN** it follows the same-host hop and returns `"v0.3.19"` with `nil` error

- **GIVEN** a mock server returning `301` or `302` with `Location: https://evil.example/shllai/wt/releases/latest` (or `https://evil.example/shllai/wt/releases/tag/v1.0.0`)
- **WHEN** `LatestTag(ctx, "wt")` is called
- **THEN** it fails closed with `ErrReleaseUnavailable` after exactly 1 request and does NOT contact `evil.example`

- **GIVEN** a mock server returning a redirect loop or chain exceeding 3 hops without reaching `/releases/tag/<tag>`
- **WHEN** `LatestTag(ctx, "wt")` is called
- **THEN** it fails closed with `ErrReleaseUnavailable` without exceeding `maxRedirectHops + 1` requests

- **GIVEN** a mock server returning `302` with a same-host malformed `/releases/tag/` location (empty tag, slash in tag, encoded slash)
- **WHEN** `LatestTag(ctx, "wt")` is called
- **THEN** it fails closed with `ErrReleaseUnavailable` in exactly 1 request without following `/releases/tag/` as a hop

### CLI Registry: Tool Org URL & `shllSelf` Repo Slug

#### R2: Tool registry SHALL point at `shllai` with `shllSelf.Repo = "shll-cli"` while preserving CLI token and legacy tap
`src/cmd/shll/tools.go` MUST set `githubOrgBase = "https://github.com/shllai/"` and `shllSelf.Repo = shllRepoSlug` (named constant `"shll-cli"`). `shllTargetToken` (`"shll"`), `shllSelf.Name`, `shllSelf.Binaries`, `shllSelf.Symlinks`, and `tapName` (`"sahil87/tap"`) MUST remain unchanged.

- **GIVEN** `shll list --json` is executed
- **WHEN** its JSON output is parsed
- **THEN** the `shll` entry has `"name": "shll"` and `"repo": "https://github.com/shllai/shll-cli"`, and every roster entry has `"repo": "https://github.com/shllai/<Repo>"`

- **GIVEN** `shllSelf.releaseSpec()` is constructed for self-update
- **WHEN** its fields are inspected
- **THEN** `Name == "shll"`, `Repo == "shll-cli"`, and `tapName == "sahil87/tap"`

### Changelog & CLI Copy: Owner Migration & Managed Tmux References

#### R3: Changelog fetch layer and CLI help/preview copy SHALL reference `shllai`
`src/internal/changelog/changelog.go` MUST set `owner = "shllai"` so API paths (`/repos/shllai/<repo>/releases`), `CompareURL`, and `ReleasesURL` use `shllai`. `shll changelog` for `shll` MUST target repo `"shll-cli"` (via `shllSelf.Repo`). `src/cmd/shll/install.go` MUST set `tmuxPreviewRepo = "shllai/" + releases.TmuxRepo`, and CLI help copy/comments in `root.go`, `install.go`, `update.go`, `check_updates.go`, and `shell_init.go` MUST reference `shllai/tmux` while preserving legacy `sahil87/tap/*` cleanup explanations.

- **GIVEN** `shll changelog shll@0.3.18..0.3.19` runs against a mock GitHub API server
- **WHEN** the request is handled
- **THEN** it requests `/repos/shllai/shll-cli/releases` and renders `https://github.com/shllai/shll-cli/...` fallback/compare URLs

- **GIVEN** `shll install --dry-run` runs on a host without managed tmux
- **WHEN** stdout is inspected
- **THEN** the tmux preview line names `(shllai/tmux)` rather than `(sahil87/tmux)`

### Scripts, CI & `shll.ai` Pages Generator

#### R4: Bootstrap scripts, CI workflows, and Pages generator SHALL target `shllai` and map `shll` → `shll-cli`
- `scripts/install.sh` MUST default `SHLL_RELEASE_BASE_URL` to `https://github.com/shllai/shll-cli/releases/latest/download`.
- `scripts/link.sh` MUST set `RELEASE_BASE` to `https://github.com/shllai/hexokit/releases/latest/download`.
- `scripts/refresh-versions.sh` MUST set `REPO="shllai/shll-cli"`.
- `versions-policy.json` MUST configure `"shll": { "notify": "patch", "envelope": "shll-cli", "formula": "shll" }`.
- `site/lib.mjs` MUST export `GITHUB_OWNER = 'shllai'` and emit `https://github.com/shllai/.github/security/advisories/new` and `https://github.com/shllai/.github/blob/main/SECURITY.md` in `renderSecurityTxt()`.
- `.github/workflows/installer.yml` and `.github/workflows/pages.yml` MUST update `sahil87/tmux` → `shllai/tmux` and `sahil87/shll` → `shllai/shll-cli`.

- **GIVEN** `node --test site/build.test.mjs` runs against `versions-policy.json` and `site/lib.mjs`
- **WHEN** `uniqueReposFromPolicy` and `buildVersionsManifest` execute
- **THEN** `uniqueReposFromPolicy` includes `'shll-cli'` (not `'shll'`), `buildVersionsManifest` emits `tools.shll` with `formula: 'shll'`, `GITHUB_OWNER === 'shllai'`, and `renderSecurityTxt()` links to `github.com/shllai/.github`

- **GIVEN** `shellcheck scripts/install.sh scripts/link.sh` runs
- **WHEN** static analysis completes
- **THEN** both scripts exit `0` with zero warnings and retain `#!/bin/sh` header and `main "$@"` tail

### Standards, Docs, Operator Commands & Guardrails

#### R5: Standards, embedded copies, docs, operator commands, and project context SHALL reflect `shllai` org repos while honoring guardrails
- `docs/site/standards/{help-dump,install-composition,principles,readme-extraction,skill}.md` MUST update `sahil87/hexokit-site` → `shllai/hexokit-website`, `sahil87/shll` → `shllai/shll-cli`, `sahil87/hexokit` → `shllai/hexokit`, `sahil87/tmux` → `shllai/tmux`, and `raw.githubusercontent.com/sahil87/<repo>` → `raw.githubusercontent.com/shllai/<repo>`, while preserving legacy `sahil87/tap/*` references in `update.md` and `install-composition.md`.
- `src/cmd/shll/standards/*.md` MUST be resynced via `just sync-standards` so `TestStandardsEmbedMatchesCanonical` passes.
- `README.md` MUST update badges, `shll list` sample output URLs, and toolkit footer links to `shllai/*` (`shllai/shll-cli` for `shll`), maintaining conformance with `docs/site/standards/readme-extraction.md`.
- `docs/site/install.md` MUST update `git clone` and repo links to `https://github.com/shllai/shll-cli`.
- `.claude/commands/bulk-shll-fab-upgrade.md` and `.claude/commands/bulk-shll-op.md` MUST update `sahil87/hexokit-site` → `shllai/hexokit-website` and `sahil87/*` examples → `shllai/*` (`shllai/shll-cli`).
- `fab/project/context.md` MUST update `sahil87/hexokit-site` → `shllai/hexokit-website` and state that `https://shll.ai/install` is the canonical bootstrap (not a byte copy of `hexokit.com/install`).
- `src/go.mod`, `src/telemetry/go.mod`, all Go `github.com/sahil87/shll/...` imports, and `tapName = "sahil87/tap"` MUST remain unmodified.

- **GIVEN** `just test` runs across `src/` and `src/telemetry/`
- **WHEN** all test packages complete
- **THEN** `TestStandardsEmbedMatchesCanonical` and all other Go tests pass, `git diff -- src/go.mod src/telemetry/go.mod` is empty, and `tapName` remains `"sahil87/tap"`

## Tasks

### Phase 1: Core Release & Registry Fixes

- [x] T001 Migrate `githubOwner = "shllai"` and implement bounded same-host redirect following (`maxRedirectHops = 3`) in `src/internal/releases/releases.go` (plus comment update in `src/internal/releases/tmux.go`), and update/add redirect unit tests (direct `302`, `301`/`308`/relative rename hops, cross-host rejection, hop-limit/loop rejection, malformed `/releases/tag/`) in `src/internal/releases/releases_test.go` <!-- R1 -->
- [x] T002 Migrate `githubOrgBase = "https://github.com/shllai/"` and `shllSelf.Repo = shllRepoSlug` (`"shll-cli"`) in `src/cmd/shll/tools.go` (preserving `shllTargetToken = "shll"` and `tapName = "sahil87/tap"`), and update `src/cmd/shll/tools_test.go` <!-- R2 -->

### Phase 2: Changelog, CLI Copy & Go Tests

- [x] T003 Migrate `owner = "shllai"` in `src/internal/changelog/changelog.go`, update `tmuxPreviewRepo` and `shllai/tmux` help/comment copy in `src/cmd/shll/{install,root,update,check_updates,shell_init,changelog}.go`, and update/add Go unit tests in `src/internal/changelog/changelog_test.go`, `src/internal/versions/versions_test.go`, and `src/cmd/shll/{changelog,check_updates,install,update}_test.go` (verifying `shll` self changelog targets `shllai/shll-cli` and keeping `sahil87/tap` legacy tests intact) <!-- R3 -->

### Phase 3: Scripts, CI & `shll.ai` Pages Builder

- [x] T004 [P] Update `scripts/install.sh`, `scripts/link.sh`, `scripts/refresh-versions.sh`, `.github/workflows/installer.yml`, `.github/workflows/pages.yml`, `versions-policy.json`, `site/lib.mjs`, `site/build.mjs`, `site/fixtures/shll-ai-paths.txt`, and `site/build.test.mjs`, then verify with `node --test site/build.test.mjs` and `shellcheck scripts/install.sh scripts/link.sh` <!-- R4 -->

### Phase 4: Standards, Docs, Operator Commands & Full Verification

- [x] T005 Update `docs/site/standards/{help-dump,install-composition,principles,readme-extraction,skill}.md`, run `just sync-standards` to update `src/cmd/shll/standards/*.md`, update `README.md`, `docs/site/install.md`, `.claude/commands/bulk-shll-{fab-upgrade,op}.md`, and `fab/project/context.md`, then run `just test`, `node --test site/build.test.mjs`, and `shellcheck` and confirm Go module paths and `sahil87/tap` guardrails are preserved <!-- R5 -->

## Execution Order

- T001 and T002 should complete before T003 so Go CLI tests see the new `shllai` owner and `shllSelf.Repo = "shll-cli"`.
- T004 is independent of T001–T003 and can run in parallel.
- T005 runs last to sync standards and run the complete cross-suite verification.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/releases/releases.go` sets `githubOwner = "shllai"` and `LatestTag()` follows up to 3 same-host HTTP(S) redirects before extracting `<tag>` from `/releases/tag/<tag>`
- [x] A-002 R2: `src/cmd/shll/tools.go` sets `githubOrgBase = "https://github.com/shllai/"` and `shllSelf.Repo = "shll-cli"` while keeping `shllTargetToken = "shll"` and `tapName = "sahil87/tap"`
- [x] A-003 R3: `src/internal/changelog/changelog.go` sets `owner = "shllai"`, `shll changelog` for `shll` hits `/repos/shllai/shll-cli/releases`, and `src/cmd/shll/install.go` sets `tmuxPreviewRepo = "shllai/" + releases.TmuxRepo` with CLI help copy updated to `shllai/tmux`
- [x] A-004 R4: `scripts/install.sh`, `scripts/link.sh`, `scripts/refresh-versions.sh`, `.github/workflows/{installer,pages}.yml`, `versions-policy.json`, `site/lib.mjs`, `site/build.mjs`, and `site/build.test.mjs` target `shllai` (with `"shll"` envelope `"shll-cli"` and formula `"shll"` in `versions-policy.json` and `shllai/.github` in `renderSecurityTxt()`)
- [x] A-005 R5: `docs/site/standards/*.md`, synced `src/cmd/shll/standards/*.md`, `README.md`, `docs/site/install.md`, `.claude/commands/bulk-shll-{fab-upgrade,op}.md`, and `fab/project/context.md` reflect `shllai/*` (`shllai/shll-cli`, `shllai/hexokit-website`, `shllai/tmux`) and canonical `https://shll.ai/install`

### Behavioral Correctness

- [x] A-006 R1: `LatestTag()` succeeds on both direct `302 → /releases/tag/vX.Y.Z` and multi-hop same-host `301`/`308`/relative repo-rename redirects up to 3 hops
- [x] A-007 R2: `shll list --json` emits `"repo": "https://github.com/shllai/shll-cli"` for `shll` and `"https://github.com/shllai/<Repo>"` for all roster entries
- [x] A-008 R5: `src/go.mod`, `src/telemetry/go.mod`, Go `github.com/sahil87/shll/...` imports, and legacy `sahil87/tap` Homebrew cleanup/fallback logic and docs are completely untouched

### Scenario Coverage

- [x] A-009 R1: `src/internal/releases/releases_test.go` exercises direct `302`, `301` repo-rename hop `→ 302 → /releases/tag/vX.Y.Z`, cross-host redirect rejection, and hop-limit/loop rejection, and `just test` passes
- [x] A-010 R4: `node --test site/build.test.mjs` passes with `shll-cli` envelope mapping and `shllai/.github` security.txt assertions, and `shellcheck scripts/install.sh scripts/link.sh` exits `0` _(verified: `node --test site/build.test.mjs` 16/16 pass; `shellcheck` not installed on host, verified via `sh -n scripts/install.sh scripts/link.sh`, `bash -n scripts/refresh-versions.sh`, `bash scripts/test-install-rc.sh`, and `bash scripts/test-install-trust.sh`)_
- [x] A-011 R5: `TestStandardsEmbedMatchesCanonical` passes confirming `src/cmd/shll/standards/*.md` matches `docs/site/standards/*.md` byte-for-byte

### Edge Cases & Error Handling

- [x] A-012 R1: `LatestTag()` fails closed with `ErrReleaseUnavailable` (no retry, no extra hop) on missing/invalid `Location`, non-`3xx` status, malformed `/releases/tag/` (empty, whitespace, or slash in tag), and redirect chains exceeding 3 hops

### Code Quality

- [x] A-013 Pattern consistency: New redirect loop, constants (`maxRedirectHops`, `shllRepoSlug`), and tests follow existing naming, error-wrapping (`ErrReleaseUnavailable`), and table-driven test conventions in `src/internal/releases` and `src/cmd/shll`
- [x] A-014 No unnecessary duplication: Existing helpers (`isRedirectStatus`, `isRetryableStatus`, `parseReleaseTagFromLocation`, `repoURL`) are reused or cleanly extended without duplicating retry or URL logic
- [x] A-015 Named constants (code-quality.md): Redirect hop limit and `shll-cli` repo slug are declared as named constants rather than magic literals
- [x] A-016 Focused functions (code-quality.md): `LatestTag()` delegates per-hop HTTP fetch/retry to a focused helper so no function becomes an oversized god function

### Security

- [x] A-017 R1: `LatestTag()` enforces case-insensitive same-host (`nextURL.Host == req.URL.Host`) and HTTP(S)-only scheme validation before accepting or following any redirect, rejecting cross-host `Location` headers in 1 request with `ErrReleaseUnavailable`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change migrates repository/org references and extends `LatestTag()` redirect handling without making existing code redundant.

## Deferred Findings

- should-fix — `src/internal/releases/releases.go:314` — `resolveSameHostRedirect` accepts any `http`/`https` target scheme without rejecting an `https` → `http` downgrade when `reqURL.Scheme == "https"`; disallowing protocol downgrade is cheap defense-in-depth alongside same-host validation.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extract a focused per-hop fetch-with-retry helper inside `src/internal/releases/releases.go` so `LatestTag()` stays concise and readable while preserving transient `429`/`5xx` retries on every hop | Follows `fab/project/code-quality.md` anti-pattern rule against god functions (>50 lines) and preserves existing retry semantics on multi-hop redirects | S:85 R:95 A:95 D:90 |
| 2 | Confident | Introduce named constants `maxRedirectHops = 3` in `releases.go` and `shllRepoSlug = "shll-cli"` in `tools.go` | Aligns with `fab/project/code-quality.md` ("Magic strings or numbers without named constants") and existing `tools.go` style (`shllTargetToken`, `githubOrgBase`) | S:80 R:95 A:90 D:85 |

2 assumptions (1 certain, 1 confident, 0 tentative).
