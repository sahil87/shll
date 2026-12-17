# Plan: Redirect-Only Release Resolution

**Change**: 261217-wno2-redirect-only-release-resolution
**Intake**: `intake.md`

## Requirements

### internal/releases: Redirect-Only Release Resolution

#### R1: Resolve Latest Tag via GitHub `/releases/latest` Redirect
`internal/releases` SHALL export `LatestTag(ctx context.Context, repo string) (string, error)` that resolves a repository's latest release tag by issuing `GET <downloadBaseURL>/sahil87/<repo>/releases/latest` with redirect following disabled (`CheckRedirect` returning `http.ErrUseLastResponse`) and `User-Agent: shll`, bounded by a per-attempt request timeout and `maxRetries` exponential backoff on transient transport errors, HTTP `429`, and HTTP `5xx`. It MUST strictly require a `3xx` status (`301`, `302`, `303`, `307`, `308`) with a `Location` header whose parsed URL path ends in `/releases/tag/<tag>` (URL-unescaped, non-empty, and containing no `/`). Any other response (including `200`, `404`, missing `Location`, or redirect to `/releases` with no `/tag/` segment) MUST fail closed with an error wrapping `ErrReleaseUnavailable`.

- **GIVEN** `github.com/sahil87/wt/releases/latest` responds `302 Found` with `Location: https://github.com/sahil87/wt/releases/tag/v0.3.15`
- **WHEN** `releases.LatestTag(ctx, "wt")` is called
- **THEN** it returns `"v0.3.15"` and a `nil` error without following the redirect or calling `api.github.com`

- **GIVEN** `github.com/sahil87/tmux/releases/latest` responds `302 Found` with `Location: https://github.com/sahil87/tmux/releases/tag/v3.8a-hk2`
- **WHEN** `releases.LatestTag(ctx, "tmux")` is called
- **THEN** it returns `"v3.8a-hk2"` and a `nil` error

- **GIVEN** `github.com/sahil87/wt/releases/latest` responds `302 Found` with `Location: https://github.com/sahil87/wt/releases` (no release published) or `200 OK` (captive portal)
- **WHEN** `releases.LatestTag(ctx, "wt")` is called
- **THEN** it returns an error wrapping `ErrReleaseUnavailable`

#### R2: Fail-Loud Redirect-Only `ResolveRelease` & `checksums.txt`-Only Verification
`ResolveRelease(ctx, spec)` SHALL resolve pinned specs (`spec.Tag != ""`) directly to `<downloadBaseURL>/sahil87/<repo>/releases/download/<tag>/...` with zero network calls, and SHALL resolve unpinned specs exclusively via `LatestTag(ctx, spec.Repo)`. When `LatestTag` fails, `ResolveRelease` MUST return an error wrapping `ErrReleaseUnavailable` without consulting `api.github.com`, `shll.ai/versions.json`, or any hardcoded fallback tag. `VerifyAndInstall` SHALL verify downloads fail-closed against `checksums.txt` (falling back to `SHA256SUMS`).

- **GIVEN** an unpinned `ToolSpec` whose `/releases/latest` redirect fails with HTTP `404` or `500` (after retries)
- **WHEN** `ResolveRelease(ctx, spec)` is called
- **THEN** it returns an error wrapping `ErrReleaseUnavailable` and makes zero requests to `api.github.com` or `shll.ai/versions.json`

- **GIVEN** a valid `/releases/latest` redirect and matching `checksums.txt` asset
- **WHEN** `VerifyAndInstall` runs
- **THEN** the tarball is verified against `checksums.txt` (or `SHA256SUMS`), extracted, and atomically swapped; a missing or mismatched checksum fails closed

#### R3: Remove Hardcoded `tmux` Fallback Version and Offline Dry-Run Placeholder
`internal/releases` SHALL remove `FallbackTag` and `FallbackVersion` from `ToolSpec` and remove `TmuxReleaseTag` and `TmuxReleaseVersion` from `src/internal/releases/tmux.go`. `shll install --dry-run` SHALL render `download tmux-<latest>-<os>-<arch>.tar.gz (sahil87/tmux)` offline using `PlatformVersionTarball(TmuxTarballPattern, "<latest>")` instead of a hardcoded version string.

- **GIVEN** managed `tmux` is not installed
- **WHEN** `shll install --dry-run` runs with zero network calls
- **THEN** stdout previews `download tmux-<latest>-<os>-<arch>.tar.gz (sahil87/tmux)`

### cli/check-updates & internal/versions: Redirect-Backed `--source github`

#### R4: Switch `shll check-updates --source github` to Redirect Resolution
`internal/versions` SHALL expose `LatestGitHubTag(ctx context.Context, repo string) (string, error)` delegating to `releases.LatestTag(ctx, repo)`, and `shll check-updates --source github` SHALL resolve each target's latest version through `versions.LatestGitHubTag` instead of `api.github.com`. Per-tool failures MUST continue to degrade per-tool (`unavailable` in human table, omitted from `--json`, exit `0`). `shll changelog` SHALL remain on `versions.LatestGitHub` / `changelog.LatestTag` so release notes bodies continue to fetch in a single API call.

- **GIVEN** `shll check-updates --source github` is invoked
- **WHEN** it sweeps `shll` and every roster tool
- **THEN** each target resolves its latest tag via `GET .../sahil87/<repo>/releases/latest` redirect with zero calls to `api.github.com`
- **AND** a tool whose redirect fails renders `unavailable` in human output, is omitted from `--json`, and does not change the `0` exit code

### Docs, Help Copy, and Pages Workflow Schedule

#### R5: Align CLI Help Text, `update` Standard, and Pages Schedule
`shll update --help`, `shll check-updates --help`, `docs/site/standards/update.md`, and the synced embedded copy `src/cmd/shll/standards/update.md` SHALL accurately describe redirect-based GitHub Release resolution and fail-closed `checksums.txt` verification with no references to `shll.ai/versions.json` fallback or GitHub API asset `digest` lookups in `shll update`. `.github/workflows/pages.yml` SHALL update its scheduled cron from `'13 */2 * * *'` to `'13 */12 * * *'` while leaving `versions-policy.json` and `site/lib.mjs` unchanged.

- **GIVEN** `shll update --help`, `shll check-updates --help`, and `shll standards update`
- **WHEN** rendered and checked by `TestStandardsEmbedMatchesCanonical`
- **THEN** help and standard copy reflect redirect-only resolution and `checksums.txt` verification, and embedded standards match `docs/site/standards/` byte-for-byte

- **GIVEN** `.github/workflows/pages.yml`
- **WHEN** inspected
- **THEN** `on.schedule` uses `cron: '13 */12 * * *'`, and `versions-policy.json` and `site/lib.mjs` remain unmodified

### Non-Goals

- Adding `tmux` to `versions-policy.json` or `shll.ai/versions.json` — staged `tmux` promotion is handled via GitHub Releases' `prerelease` / `latest` flag in `sahil87/tmux` (separate repo).
- Cross-repo `repository_dispatch` triggers for `.github/workflows/pages.yml` — unnecessary once `shll update` no longer reads `versions.json`.
- Changing `shll changelog` or post-update `What changed:` release-notes fetches — those require release bodies from `api.github.com` and already degrade gracefully to compare URLs.

### Deprecated Requirements

#### GitHub Releases API Lookup and `versions.json` / `FallbackTag` Fallbacks in `internal/releases`
**Reason**: Unauthenticated `api.github.com` calls hit the 60 req/hr quota after ~6 updates and silently fell back to stale `shll.ai/versions.json` or hardcoded `v3.8a-hk1`, hiding newly published releases.
**Migration**: Replaced by redirect-only `GET /sahil87/<repo>/releases/latest` resolution (`releases.LatestTag`) that fails loudly on error; downloads verify fail-closed via `checksums.txt` / `SHA256SUMS`.

### Design Decisions

#### Redirect-only release resolution in `internal/releases` and `check-updates --source github`
**Decision**: Resolve latest release tags via `GET https://github.com/sahil87/<repo>/releases/latest` with `http.ErrUseLastResponse` and strict `/releases/tag/<tag>` parsing, removing `api.github.com`, `versions.json` fallback, and `FallbackTag`/`TmuxReleaseTag` from `internal/releases`, and sharing `releases.LatestTag` with `shll check-updates --source github` via `versions.LatestGitHubTag`.
**Why**: Eliminates the 60 req/hr unauthenticated GitHub API rate limit and silent stale-manifest fallbacks; tarballs and `checksums.txt` live on `github.com` anyway, so a `versions.json` fallback cannot complete downloads when `github.com` is unreachable. Respects GitHub's `prerelease`/`latest` flag natively for staged `sahil87/tmux` promotions without putting `tmux` in `versions.json`.
**Rejected**: Falling back to `shll.ai/versions.json` with a warning (still risks stale versions and requires adding `tmux` plus a non-semver exception to `site/lib.mjs`); keeping `api.github.com` as a secondary fallback (unnecessary code surface); pinning `tmux` in the `shll` binary (forces two `shll update` runs per tmux bump).
*Introduced by*: 261217-wno2-redirect-only-release-resolution

## Tasks

### Phase 1: Core Release Resolution

- [x] T001 Implement redirect-only `LatestTag` and `ResolveRelease`, remove `api.github.com`/`versions.json`/`FallbackTag`/`Digest`/`TmuxReleaseTag`/`TmuxReleaseVersion`, simplify `SetTransportForTest`, and update unit tests in `src/internal/releases/releases.go`, `src/internal/releases/tmux.go`, `src/internal/releases/layout.go`, `src/internal/releases/releases_test.go`, and `src/internal/releases/tmux_test.go` <!-- R1, R2, R3 -->

### Phase 2: CLI & Resolver Integration

- [x] T002 Add `LatestGitHubTag` delegating to `releases.LatestTag` in `src/internal/versions/versions.go` (with tests in `src/internal/versions/versions_test.go`) and wire `shll check-updates --source github` + help text + tests in `src/cmd/shll/check_updates.go` and `src/cmd/shll/check_updates_test.go` <!-- R4, R5 -->
- [x] T003 Update `shll install --dry-run` tmux `<latest>` placeholder in `src/cmd/shll/install.go`, update `shll update --help` copy in `src/cmd/shll/update.go`, and update test harnesses in `src/cmd/shll/install_test.go` and `src/cmd/shll/update_test.go` for redirect-only release fixtures and simplified `releases.SetTransportForTest` <!-- R2, R3, R5 -->

### Phase 3: Standards & CI Schedule

- [x] T004 Update `docs/site/standards/update.md`, sync `src/cmd/shll/standards/update.md` via `./scripts/sync-standards.sh`, and update `.github/workflows/pages.yml` cron from `'13 */2 * * *'` to `'13 */12 * * *'` <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `releases.LatestTag(ctx, repo)` resolves tags via `GET /sahil87/<repo>/releases/latest` with `CheckRedirect` returning `http.ErrUseLastResponse`, strictly parses `3xx` + `/releases/tag/<tag>`, and retries bounded on transient errors/429/5xx
- [x] A-002 R2: `ResolveRelease` uses `LatestTag` for unpinned specs and direct download URLs for pinned tags, failing loudly with `ErrReleaseUnavailable` when redirect resolution fails; `VerifyAndInstall` verifies downloads fail-closed against `checksums.txt` / `SHA256SUMS`
- [x] A-003 R3: `shll install --dry-run` renders `download tmux-<latest>-<os>-<arch>.tar.gz (sahil87/tmux)` with zero network calls
- [x] A-004 R4: `shll check-updates --source github` resolves latest tags through `versions.LatestGitHubTag` → `releases.LatestTag` with zero `api.github.com` calls, while `shll changelog` remains on `versions.LatestGitHub` / `changelog.LatestTag`
- [x] A-005 R5: `shll update --help`, `shll check-updates --help`, `docs/site/standards/update.md`, `src/cmd/shll/standards/update.md`, and `.github/workflows/pages.yml` (`cron: '13 */12 * * *'`) are updated and in sync

### Behavioral Correctness

- [x] A-006 R1, R2: `internal/releases` makes zero requests to `api.github.com` or `shll.ai/versions.json` and does not import `internal/versions`
- [x] A-007 R4: `shll check-updates --source github` continues to degrade per-tool failures to `unavailable` (human) / omitted (`--json`) and exit `0`

### Removal Verification

- [x] A-008 R2, R3: `apiBaseDefault`, `apiBaseURL`, `resolveViaGitHubAPI`, `manifestFetcher`, `FallbackTag`, `FallbackVersion`, `TmuxReleaseTag`, `TmuxReleaseVersion`, and `ResolvedRelease.Digest` are removed with no dead code remaining
- [x] A-009 R5: `versions-policy.json` and `site/lib.mjs` remain unmodified

### Scenario Coverage

- [x] A-010 R1: Unit tests cover `302` redirect happy path (including semver `v0.3.15` and tmux `v3.8a-hk2`), retries on `429`/`5xx`, and `shll check-updates --source github` redirect resolution
- [x] A-011 R2, R3, R4, R5: Full Go test suite (`go test ./...` under `src/`, including `TestCmdShllNoNetHTTP` and `TestStandardsEmbedMatchesCanonical`) and `node --test site/build.test.mjs` pass

### Edge Cases & Error Handling

- [x] A-012 R1: `LatestTag` rejects `200 OK` responses, `404`, missing `Location`, redirects to `/releases` without `/tag/`, and empty or slash-containing tags, wrapping `ErrReleaseUnavailable`

### Code Quality

- [x] A-013 Pattern consistency: New code follows naming, constant, and test-seam conventions of surrounding packages (`internal/releases`, `internal/versions`, `cmd/shll`)
- [x] A-014 No unnecessary duplication: `releases.LatestTag` is the single redirect implementation shared by `ResolveRelease` and `check-updates --source github`
- [x] A-015 Named constants & isolation: HTTP status/path tokens and timeouts use named constants (`code-quality.md`), and `src/cmd/shll` continues to have zero direct `net/http` or `os/exec` imports

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change already removes the obsolete GitHub API, `versions.json` fallback, and hardcoded `tmux` fallback code without making other existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Redirect-only `LatestTag` shared across `internal/releases` and `check-updates --source github` via `versions.LatestGitHubTag` | Keeps `internal/versions` as `check-updates`' single resolver seam with zero duplicate redirect HTTP code and no import cycle (`internal/releases` no longer imports `internal/versions`) | S:90 R:90 A:95 D:90 |
| 2 | Confident | Remove `ResolvedRelease.Digest` and `digestPrefix` alongside `resolveViaGitHubAPI` | Without GitHub Releases API responses, nothing populates `ResolvedRelease.Digest`; removing dead code keeps `resolveExpectedSHA256` cleanly focused on `checksums.txt` / `SHA256SUMS` | S:80 R:90 A:95 D:90 |
| 3 | Confident | Keep `versions.LatestGitHub` intact for `shll changelog` and add `versions.LatestGitHubTag` for `shll check-updates --source github` | Preserves `shll changelog`'s single-GET release-notes contract without breaking existing callers or tests | S:85 R:95 A:95 D:90 |

3 assumptions (1 certain, 2 confident, 0 tentative).
