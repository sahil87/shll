# Plan: Own & Publish `https://shll.ai` via GitHub Pages (P1)

**Change**: 261217-lnig-shll-ai-pages-plumbing
**Intake**: `intake.md`

## Requirements

### Installer & Link Scripts: Canonical Ownership

#### R1: Canonical `scripts/link.sh`, `scripts/install.sh` updates, and `installer.yml` coverage
The repository MUST provide `scripts/link.sh` (executable POSIX `sh`, `set -eu`) copied from `hexokit-site`'s proven SHA256-verified static `hexokit` bootstrapper with header and usage comments referencing `https://shll.ai/link` and all executable work wrapped inside `main() { ... }` invoked via `main "$@"` as the last non-empty line. `scripts/install.sh` header comments MUST reference `https://shll.ai/install` as canonical with `main "$@"` intact, and its `ensure_path` MUST append existing standard user/Homebrew bin directories (`$HOME/.local/bin` and existing directories from `${SHLL_EXTRA_PATH-/opt/homebrew/bin:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin}`) to `PATH` when absent while keeping `rk/shims` and `$shll_home/bin` ahead of them, covered by unit tests in `scripts/test-install-rc.sh`. `.github/workflows/installer.yml` MUST trigger on changes to `scripts/link.sh` (`pull_request` and `push` to `main`) and lint `scripts/link.sh` with `shellcheck -s sh -S warning`.

- **GIVEN** a clean host invoking `sh scripts/link.sh` with zero arguments
- **WHEN** `main` executes
- **THEN** it prints `usage: curl -fsSL https://shll.ai/link | sh -s -- <peer-url> [flags...]` to stderr and exits `2`
- **AND** `tail -n 1 scripts/link.sh` and `tail -n 1 scripts/install.sh` both equal `main "$@"`

- **GIVEN** a minimal-PATH shell running `scripts/install.sh` where `$HOME/.local/bin` and standard Homebrew bin directories exist on disk
- **WHEN** `ensure_path "$shll_home/bin"` runs
- **THEN** existing standard directories absent from `PATH` are appended at the tail (nonexistent directories are skipped, already-present directories are not duplicated) while `rk/shims` and `$shll_home/bin` stay ahead of them

- **GIVEN** `.github/workflows/installer.yml`
- **WHEN** a PR modifies `scripts/link.sh`
- **THEN** the workflow triggers and `jobs.unit-tests` runs `shellcheck -s sh -S warning` on `scripts/link.sh` alongside `scripts/install.sh`, `scripts/test-install-rc.sh`, and `scripts/test-install-trust.sh`

### Ecosystem Manifest Policy: Root Authority

#### R2: Root `versions-policy.json`
The repository MUST commit `versions-policy.json` at the repo root matching `hexokit-site/versions-policy.json` verbatim, preserving all 9 policy keys (`run-kit`, `hexokit`, `fab-kit`, `shll`, `tu`, `wt`, `idea`, `hop`, `gig`), including `"run-kit": { "notify": "minor", "envelope": "hexokit", "formula": "hexokit" }` for backward compatibility with older `shll` binaries and `"shll": { "notify": "patch" }`.

- **GIVEN** `versions-policy.json` at the repository root
- **WHEN** parsed as JSON and validated by `validatePolicy`
- **THEN** it contains all 9 expected tool keys with valid `notify` thresholds and maps `"run-kit"` to `"envelope": "hexokit"` and `"formula": "hexokit"`

### Pages Generator: `versions.json` & Local Script Validation

#### R3: Fail-closed `versions.json` generation and local script validation (`site/lib.mjs`)
`site/lib.mjs` MUST be zero-dependency Node 22 ESM (no `package.json`, no external imports) and SHALL implement:
- `validatePolicy(raw)`: strict validation rejecting non-objects, empty objects, unknown entry keys (only `notify`, optional string `formula`, optional string `envelope` allowed), or `notify` outside `['never', 'patch', 'minor']`.
- `uniqueReposFromPolicy(policy)`: deduplicates GitHub repository names via `entry.envelope ?? key` (8 unique repos for the 9 policy keys).
- `stripVersionPrefix(tag)` and `isValidSemver(v)`: strips a single leading `v` and validates strict semver (`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`).
- `buildVersionsManifest(policy, latestByRepo, now)`: builds schema-1 JSON `{ schema: 1, generated_at, tools }` where `generated_at` is ISO-8601 UTC without fractional seconds and each tool row is `{ latest, notify, formula: entry.formula ?? key }`, failing closed (throwing an Error) if any policy repo is missing or has a non-semver version.
- `validateLocalScript(name, text)`: fails closed unless `text` is non-empty, starts with `#!/bin/sh`, and its last non-empty line is `main "$@"`.

- **GIVEN** a valid `versions-policy.json` and latest release tags for all 8 unique repos (including `"v4.0.1"` for `hexokit`)
- **WHEN** `buildVersionsManifest` runs
- **THEN** it emits schema `1` JSON with `tools.hexokit.latest === "4.0.1"`, `tools["run-kit"].latest === "4.0.1"`, and `tools["run-kit"].formula === "hexokit"`

- **GIVEN** a missing repo version, malformed semver tag (e.g. `"nightly"`), invalid `versions-policy.json`, or a truncated `scripts/install.sh` / `scripts/link.sh` missing `main "$@"`
- **WHEN** validation runs
- **THEN** it throws a descriptive `Error` and never produces partial output

### Pages Generator: Redirect Stubs, Fallback & `map.keep` Exclusion

#### R4: Redirect stubs, `404.html`, `security.txt`, local fallback, and `map.keep` exclusion (`site/lib.mjs`, `site/fixtures/shll-ai-paths.txt`)
The repository MUST commit `site/fixtures/shll-ai-paths.txt` copied verbatim from `sahil87/shll.ai`'s completeness floor. `site/lib.mjs` MUST absorb `shll.ai`'s pure redirect-stub logic (`canonicalPath`, `applyRules`, `isFileLike`, `escapeHtml`, `validateMap`, `renderStub`, `render404`, `renderSecurityTxt`, `ROBOTS_TXT`, `CNAME`) with the following adaptations:
- `LOCAL_OWNED_PATHS = ['/install', '/link', '/versions.json']` MUST be owned locally and MUST NEVER be fetched from `hexokit.com`.
- `validateMap(map)` MUST ignore `map.keep` (MUST NOT assert `map.keep` equals `['/install', '/versions.json']`) and MUST reject any `map.redirects` key colliding with `LOCAL_OWNED_PATHS` or containing dot segments.
- `buildFallbackMap(floorText, to, rules)` MUST synthesize a valid redirect map from `site/fixtures/shll-ai-paths.txt` using `DEFAULT_REDIRECT_RULES` (including `/` → `https://hexokit.com/`), skipping file-like and locally owned paths.
- `mergeFloorPaths(map, floorText)` MUST ensure every non-file-like, non-owned floor path exists in `map.redirects` by filling missing entries via `map.to + applyRules(map.rules, p)`.
- `validateAgentCopy(copyPath, text)` MUST reject empty bodies and HTML bodies (starting with `<`).

- **GIVEN** a redirect map from `hexokit.com` whose `keep` array is `['/install', '/versions.json']` or `[]` or omitted
- **WHEN** `validateMap` runs
- **THEN** validation succeeds without requiring any particular `keep` array
- **AND** `renderStub` escapes hostile URL characters in HTML attributes, text, and inline JS (`<` → `\u003c`)

- **GIVEN** `site/fixtures/shll-ai-paths.txt` when `hexokit.com` is unreachable
- **WHEN** `buildFallbackMap` runs
- **THEN** it produces stubs covering `/` (`https://hexokit.com/`) and all non-file-like floor paths using `DEFAULT_REDIRECT_RULES`

### Pages Generator: End-to-End CLI Builder

#### R5: Zero-dependency Pages build CLI (`site/build.mjs`)
`site/build.mjs` MUST be a zero-dependency Node 22 executable CLI supporting `--out` (default `<repoRoot>/dist`), `--origin` (default `https://hexokit.com`), `--github-api` (default `https://api.github.com`), `--floor`, `--policy`, `--install`, and `--link`. All fail-closed checks (local policy, `scripts/install.sh`, `scripts/link.sh`, and parallel GitHub Releases API fetches for all unique policy repos sending `Authorization: Bearer $GITHUB_TOKEN` when `GITHUB_TOKEN` is set) MUST complete BEFORE `dist/` is cleared or written. Upstream fetches from `--origin` (`shll-ai-redirects.json` and file-like agent endpoints `/llms.txt`, `/llms-full.txt`) MUST use `redirect: 'manual'` and `FETCH_TIMEOUT_MS`, MUST NEVER request any path in `LOCAL_OWNED_PATHS` (including anything in `map.keep`), and MUST degrade gracefully (falling back to `buildFallbackMap` for redirects and skipping unavailable/invalid agent endpoints with warnings to stderr) without failing the build. On success, it MUST emit `CNAME`, `install`, `link`, `versions.json`, HTML redirect stubs, available agent endpoints, `404.html`, `robots.txt`, and `.well-known/security.txt`.

- **GIVEN** a mock GitHub Releases API serving valid semver tags for all 8 repos and a mock `hexokit.com` returning 404 for `/install`, `/link`, and `/versions.json` while advertising `"keep": ["/install", "/versions.json"]`
- **WHEN** `node site/build.mjs` runs
- **THEN** the build exits `0`, emits valid local `dist/install`, `dist/link`, and `dist/versions.json`, and the mock `hexokit.com` server receives zero requests for `/install`, `/link`, or `/versions.json`

- **GIVEN** one GitHub Releases API endpoint returning HTTP 500 or a non-semver `tag_name`
- **WHEN** `node site/build.mjs` runs
- **THEN** the build exits non-zero and `dist/` is NOT created or overwritten

- **GIVEN** a mock `hexokit.com` server returning HTTP 404 or 503 on every route while GitHub Releases API succeeds
- **WHEN** `node site/build.mjs` runs
- **THEN** the build exits `0`, emits `dist/versions.json`, `dist/install`, `dist/link`, `dist/CNAME`, `dist/robots.txt`, `dist/.well-known/security.txt`, `dist/404.html`, and fallback redirect stubs from `shll-ai-paths.txt`, cleanly omitting `/llms.txt` and `/llms-full.txt`

### Verification & CI Workflows

#### R6: Hermetic `node --test` suite and `ci.yml` integration
`site/build.test.mjs` MUST exercise all unit and end-to-end integration contracts hermetically (zero external network; in-process `node:http` mocks for both GitHub Releases API and `hexokit.com`, plus `vm.runInNewContext` for `404.html`). `.github/workflows/ci.yml` MUST set up Node 22 (pinned commit SHA) and run `node --test site/build.test.mjs` inside `jobs.test` so `ci-gate` enforces it on every PR and push to `main`.

- **GIVEN** a clean checkout with Node 22+ and no internet access
- **WHEN** `node --test site/build.test.mjs` runs
- **THEN** all unit and integration tests pass with exit code `0`

#### R7: GitHub Pages deployment workflow (`.github/workflows/pages.yml`)
`.github/workflows/pages.yml` MUST deploy `dist/` to GitHub Pages on `push` to `main` (paths: `scripts/install.sh`, `scripts/link.sh`, `versions-policy.json`, `site/**`, `.github/workflows/pages.yml`), `workflow_dispatch`, and `schedule` (`cron: '13 */2 * * *'`), with permissions `contents: read`, `pages: write`, `id-token: write`, concurrency `group: pages` (`cancel-in-progress: false`), `GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}` passed to `node site/build.mjs`, and all third-party actions pinned to commit SHAs with `# vX` comments.

- **GIVEN** `.github/workflows/pages.yml`
- **WHEN** inspected for triggers, permissions, concurrency, build step, and deploy step
- **THEN** all triggers, permissions, `GITHUB_TOKEN` env pass-through, `dist` artifact upload, `github-pages` environment deploy, and SHA-pinned actions match specification

### Non-Goals

- Flipping `manifestURLDefault` in `src/internal/versions/versions.go` or touching any Go code under `src/` — reserved for Wave 2 (`P2`), gated on `G1` custom-domain cutover.
- Removing `Update Homebrew tap` or `.github/formula-template.rb` from `.github/workflows/release.yml` — reserved for Wave 2 (`P2`).
- Executing GitHub Pages custom domain cutover (`G1`), archiving `sahil87/shll.ai`, or modifying `hexokit-site` (`W1`) or sibling tool repos (`H1`, `T1`–`T7`).

### Design Decisions

#### Zero-dependency Node 22 Pages generator in `site/`
**Decision**: Implement the `shll.ai` static site generator in zero-dependency Node 22 ESM (`site/build.mjs`, `site/lib.mjs`, `site/build.test.mjs`, `site/fixtures/shll-ai-paths.txt`) with no `package.json`.
**Why**: Cleanly absorbs `sahil87/shll.ai`'s proven redirect-stub generator and test suite with zero dependency maintenance while keeping Go `src/` purely focused on the `shll` CLI binary.
**Rejected**: Rewriting the site generator in Go inside `src/` (couples site HTML/Pages concerns into the CLI module) or adding npm/Astro dependencies (slower 2h cron builds and lockfile churn).
*Introduced by*: 261217-lnig-shll-ai-pages-plumbing

#### Split failure posture: fail-closed on owned plumbing, graceful fallback on `hexokit.com`
**Decision**: Fail closed before touching `dist/` on any local script (`install.sh`, `link.sh`), `versions-policy.json`, or GitHub Releases API / semver error, while treating `hexokit.com/shll-ai-redirects.json` and `/llms*.txt` as best-effort with local fallback to `site/fixtures/shll-ai-paths.txt` + `DEFAULT_REDIRECT_RULES` and ignoring `map.keep`.
**Why**: `versions.json`, `install`, and `link` are critical toolkit plumbing owned by `sahil87/shll` — bad data must never overwrite live Pages, whereas a `hexokit.com` hiccup or removal of `hexokit.com/versions.json` (in W1) must never block publishing fresh tool versions.
**Rejected**: Preserving `shll.ai`'s old fail-closed fetch of `hexokit.com` and `map.keep` (would immediately break the 2h Pages cron once W1 deletes `hexokit.com/versions.json`).
*Introduced by*: 261217-lnig-shll-ai-pages-plumbing

## Tasks

### Phase 1: Setup

- [x] T001 [P] Add canonical `scripts/link.sh` (copied from `hexokit-site` with `https://shll.ai/link` comments and `main "$@"` tail), update `scripts/install.sh` (header comments to `https://shll.ai/install` and `ensure_path` appending existing standard user/Homebrew bin dirs behind `rk/shims` and `$shll_home/bin`), add `ensure_path` unit test in `scripts/test-install-rc.sh`, and add `scripts/link.sh` to `.github/workflows/installer.yml` path triggers and `shellcheck` <!-- R1 -->
- [x] T002 [P] Add root `versions-policy.json` (verbatim policy for all 9 keys) and `site/fixtures/shll-ai-paths.txt` (verbatim floor from `sahil87/shll.ai`) <!-- R2, R4 -->

### Phase 2: Core Implementation

- [x] T003 Implement pure zero-dependency Node 22 module `site/lib.mjs` (strict policy validation, repo dedup, semver + schema-1 manifest builder, local script validation, `map.keep`-free redirect map validation, fallback map synthesis, floor merge, agent-copy validation, and stub/404/security.txt renderers) <!-- R3, R4 -->
- [x] T004 Implement zero-dependency Node 22 Pages generator CLI `site/build.mjs` (CLI flags, fail-closed local & GitHub Releases API checks before writing `dist/`, best-effort `hexokit.com` redirects + agent endpoints with graceful fallback, zero `map.keep` fetches, complete `dist/` emission) <!-- R5 -->

### Phase 3: Integration & Edge Cases

- [x] T005 Add hermetic unit & integration tests in `site/build.test.mjs`, wire Node 22 + `node --test site/build.test.mjs` into `.github/workflows/ci.yml`, and add `.github/workflows/pages.yml` (push/dispatch/2h cron, SHA-pinned actions) <!-- R6, R7 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `scripts/link.sh` exists (executable, POSIX `sh`, `main "$@"` tail, `https://shll.ai/link` usage/comments), `scripts/install.sh` references `https://shll.ai/install` in header comments with `main "$@"` intact and appends existing standard user/Homebrew bin dirs (`$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`) behind `rk/shims` and `$shll_home/bin` (tested in `scripts/test-install-rc.sh`), and `.github/workflows/installer.yml` triggers on and `shellcheck`s `scripts/link.sh`
- [x] A-002 R2: `versions-policy.json` at repo root matches the exact 9-key policy including `"run-kit"` (`"envelope": "hexokit"`, `"formula": "hexokit"`) and `"shll"` (`"notify": "patch"`)
- [x] A-003 R3: `site/lib.mjs` validates `versions-policy.json`, deduplicates repos via `entry.envelope ?? key`, strips leading `v`, validates strict semver, emits schema-1 `versions.json`, and validates local `install`/`link` scripts fail-closed
- [x] A-004 R4: `site/fixtures/shll-ai-paths.txt` is committed verbatim and `site/lib.mjs` implements `map.keep`-free redirect validation, `DEFAULT_REDIRECT_RULES` fallback map synthesis, floor path merging, agent-copy validation, and HTML/404/security.txt rendering
- [x] A-005 R5: `site/build.mjs` emits the full `dist/` site (`CNAME`, `install`, `link`, `versions.json`, redirect stubs, available agent endpoints, `404.html`, `robots.txt`, `.well-known/security.txt`) with zero external dependencies and no `package.json`
- [x] A-006 R6: `site/build.test.mjs` passes via `node --test site/build.test.mjs` with zero network access and is wired into `.github/workflows/ci.yml` `jobs.test` (enforced by `ci-gate`)
- [x] A-007 R7: `.github/workflows/pages.yml` configures push-on-main paths, `workflow_dispatch`, `13 */2 * * *` cron, Pages permissions, `pages` concurrency, `GITHUB_TOKEN` pass-through, `dist` artifact upload, Pages deployment, and SHA-pinned actions

### Scenario Coverage

- [x] A-008 R5: Integration test proves `site/build.mjs` never requests `/install`, `/link`, or `/versions.json` from `hexokit.com` even when `shll-ai-redirects.json` lists them in `keep`, and succeeds when `hexokit.com` returns 404 for those paths
- [x] A-009 R5: Integration test proves `site/build.mjs` forwards `Authorization: Bearer <token>` when `GITHUB_TOKEN` is set and deduplicates `run-kit`/`hexokit` to a single `sahil87/hexokit` release API call
- [x] A-010 R6: Existing installer tests (`sh scripts/test-install-rc.sh`, `sh scripts/test-install-trust.sh`) and Go test suite (`./scripts/test.sh`) remain green

### Edge Cases & Error Handling

- [x] A-011 R3: Missing release, HTTP 5xx, timeout, or non-semver `tag_name` from GitHub Releases API fails the build non-zero BEFORE `dist/` is created or modified
- [x] A-012 R3: Malformed `versions-policy.json` or a truncated `scripts/install.sh`/`scripts/link.sh` (missing `#!/bin/sh` or `main "$@"`) fails the build non-zero BEFORE `dist/` is touched
- [x] A-013 R5: When `hexokit.com` returns HTTP 404/5xx/302 or invalid JSON, `site/build.mjs` logs a warning, falls back cleanly to `site/fixtures/shll-ai-paths.txt` + `DEFAULT_REDIRECT_RULES`, skips unavailable `/llms.txt`/`/llms-full.txt`, and exits `0` with intact `versions.json`, `install`, and `link`

### Security

- [x] A-014 R4: `renderStub` and `render404` HTML-escape and JS-escape (`<` → `\u003c`) targets, `validateMap` rejects dot-segment path traversal and non-`https://hexokit.com` origins, and upstream fetches use `redirect: 'manual'`

### Code Quality

- [x] A-015 Pattern consistency: New files follow repo naming, SHA-pinned workflow action conventions, and zero-dependency ESM structure; `src/` Go code and `release.yml` remain untouched
- [x] A-016 No unnecessary duplication: Shared constants (`LOCAL_OWNED_PATHS`, `DEFAULT_REDIRECT_RULES`, `FETCH_TIMEOUT_MS`) and pure helpers live once in `site/lib.mjs` without magic strings or god functions

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use verified SHA-pinned actions (`actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5`, `actions/setup-node@8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce`, `actions/upload-pages-artifact@fc324d3547104276b827a68afc52ff2a11cc49c9`, `actions/deploy-pages@368f82528645a54fb793d4d04e342629a3f51346`) | Matches `shll`'s existing checkout pin and verified SHA pins from `sahil87/hexokit` workflows | S:95 R:95 A:100 D:95 |
| 2 | Certain | Supplement any missing floor paths from `site/fixtures/shll-ai-paths.txt` via `mergeFloorPaths` (warning to stderr) when the fetched `hexokit.com` redirect map succeeds | Prevents `hexokit.com` sitemap/page churn from blocking 2h `versions.json` deploys while guaranteeing every historical `shll.ai` URL still redirects | S:90 R:95 A:95 D:90 |

2 assumptions (2 certain, 0 confident, 0 tentative).
