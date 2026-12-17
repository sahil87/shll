# Intake: Redirect-Only Release Resolution

**Change**: 261217-wno2-redirect-only-release-resolution
**Created**: 2026-12-17

## Origin

> Conversational design session starting from two observed problems:
> 1. `shll update` silently missed new releases (e.g. `v0.3.15`) after anonymous GitHub REST API calls exhausted the 60 req/hr quota (~9 requests per full update) and quietly fell back to a stale `shll.ai/versions.json`.
> 2. Removing the hardcoded `tmux` fallback version (`v3.8a-hk1`) raised the question of whether `tmux` needed to be added to `versions.json` (which currently enforces strict semver and rejects `3.8a-hk1`) and how `tmux` promotion should be gated, alongside reducing `.github/workflows/pages.yml` rebuild frequency from every 2 hours to twice daily.
>
> Decisions finalized in conversation:
> - Switch `internal/releases` (`shll update` / `shll install`) to **redirect-only** resolution against `https://github.com/sahil87/<repo>/releases/latest` (no `api.github.com` lookup, no `versions.json` fallback, fail loudly on error).
> - Drop `FallbackTag`/`FallbackVersion` and hardcoded `TmuxReleaseTag`/`TmuxReleaseVersion` (`v3.8a-hk1`). Gate `tmux` promotions via GitHub Releases' `prerelease` / `latest` flag on `sahil87/tmux` (separate follow-up in that repo) — keeping `tmux` out of `versions.json` and `versions-policy.json` untouched.
> - Switch `shll check-updates --source github` to use the same redirect-based `releases.LatestTag` resolver so it stops burning the 60 req/hr GitHub API quota too (while `shll changelog` keeps `changelog.LatestTag` because it consumes release bodies).
> - Reduce `.github/workflows/pages.yml` scheduled rebuilds from `'13 */2 * * *'` to `'13 */12 * * *'` (twice daily), keeping `shll.ai/versions.json` for `shll check-updates --source released` (HexoKit's daemon) and older `shll` binaries without adding cross-repo dispatch plumbing.

## Why

1. **Silent update misses from GitHub REST API rate limits**: `internal/releases.ResolveRelease` queries `https://api.github.com/repos/sahil87/<repo>/releases/latest` for each tool (~9 requests per full `shll update`), and `shll check-updates --source github` queries `/releases?per_page=100` (~8 requests per run). Unauthenticated GitHub API requests are capped at 60/hr per IP. Once exhausted, `ResolveRelease` silently fell back to `https://shll.ai/versions.json`, which lagged behind newly published releases — causing `shll update` to report "already up to date" when a newer release was live.
2. **Stale fallback & unnecessary coupling**: Because tarballs and `checksums.txt` are served from `https://github.com/sahil87/<repo>/releases/download/<tag>/...`, falling back to `versions.json` when `github.com` is unreachable cannot actually complete a download anyway, while introducing stale-version masking, a coupling from `internal/releases` into `internal/versions`, and a hardcoded `TmuxReleaseTag = "v3.8a-hk1"` fallback constant.
3. **Why redirect-only over alternatives**:
   - `GET https://github.com/sahil87/<repo>/releases/latest` with redirects disabled (`http.ErrUseLastResponse`) returns a lightweight `302` with `Location: .../releases/tag/<tag>`, uses **zero** GitHub REST API quota, reflects published releases immediately, respects GitHub's `prerelease`/`latest` promotion gate natively (solving `tmux` staged promotion with zero special cases), and matches `scripts/install.sh`'s existing `/releases/latest/download` contract.
   - Rejected keeping `versions.json` as a fallback in `internal/releases` (requires adding `tmux` + non-semver validation to `site/lib.mjs`, still cannot download tarballs if `github.com` is down, and risks serving stale versions).
   - Rejected keeping `api.github.com` as a secondary fallback in `internal/releases` (unnecessary code and test surface; user explicitly chose redirect-only and fail-loudly).
   - Rejected pinning `tmux` in `versions-policy.json` or in the `shll` binary (binary pin forces two `shll update` runs; `versions-policy.json` pin re-couples `shll update` to `shll.ai`; GitHub's `prerelease` flag on `sahil87/tmux` provides instant promotion/rollback with zero shll special-casing).
   - Rejected cross-repo `repository_dispatch` for `pages.yml` (unnecessary once `shll update` no longer reads `versions.json`; passive `check-updates --source released` notifications tolerate a 12h cron).

## What Changes

### 1. Redirect-only release resolution in `src/internal/releases/`

- **`src/internal/releases/releases.go`**:
  - Remove `apiBaseDefault`, `apiBaseURL`, `envGitHubToken`, `envGHToken`, `githubToken`, `manifestFetcher`, `ghReleaseAsset`, `ghReleaseResponse`, `resolveViaGitHubAPI`, and the `github.com/sahil87/shll/internal/versions` import.
  - Export `LatestTag(ctx context.Context, repo string) (string, error)` (or equivalent single shared redirect resolver):
    - Sends `GET <downloadBaseURL>/sahil87/<repo>/releases/latest` using a shallow copy of `httpClient` whose `CheckRedirect` returns `http.ErrUseLastResponse` (never following into the HTML release page), with `User-Agent: shll`, bounded by `apiRequestTimeout` (renamed e.g. `resolveRequestTimeout`), and bounded retries (`maxRetries`, exponential backoff) on transient transport errors, HTTP `429`, and HTTP `5xx`.
    - Strictly validates the response: requires a `3xx` status (`301`, `302`, `303`, `307`, `308`) with a non-empty `Location` header whose parsed URL path contains `/releases/tag/<tag>`. URL-unescapes `<tag>`, trims nothing invalid, and rejects empty tags or tags containing `/` (e.g., rejects redirects to `/releases` when a repo has no latest release, `200` captive-portal HTML responses, or `404`).
    - Wraps failures with `ErrReleaseUnavailable`.
  - Update `ResolveRelease(ctx, spec)`:
    - If `spec.Tag != ""` (pinned tag): construct `directReleaseURLs` directly from `spec.Tag` and `spec.Version` (no network call).
    - Otherwise: call `LatestTag(ctx, spec.Repo)` and construct `directReleaseURLs(spec, tag, ver, tarballName)` where `ver = strings.TrimPrefix(tag, "v")` (unless `spec.Version` is set). Fail loudly with `ErrReleaseUnavailable` on error — no `versions.json` fallback and no `FallbackTag` fallback.
  - Remove `FallbackTag` and `FallbackVersion` fields from `ToolSpec`.
  - Remove `Digest` field from `ResolvedRelease` (or leave unused/remove since `resolveExpectedSHA256` resolves strictly via `checksums.txt` / `SHA256SUMS`, failing closed when missing). Cleanly remove unused `Digest` / `digestPrefix` if no longer produced anywhere; keep fail-closed SHA256 verification via `checksums.txt` and `SHA256SUMS`.
  - Simplify `SetTransportForTest(dlBase string, client *http.Client, sleep func(context.Context, time.Duration) error)` (drop unused `apiBase` and `manifest` parameters and update callers in `src/internal/releases/releases_test.go`, `src/cmd/shll/update_test.go`, `src/cmd/shll/install_test.go`, etc.).
- **`src/internal/releases/tmux.go`**:
  - Remove `TmuxReleaseTag` (`"v3.8a-hk1"`) and `TmuxReleaseVersion` (`"3.8a-hk1"`).
  - Update `TmuxSpec()` to omit `FallbackTag` and `FallbackVersion`.
- **`src/internal/releases/layout.go`**:
  - Update package doc comment to reflect redirect-only resolution (no API / `versions.json` fallback).

### 2. CLI command & help updates in `src/cmd/shll/`

- **`src/cmd/shll/check_updates.go`**:
  - On `--source github`, resolve each tool's latest tag via `releases.LatestTag(ctx, tgt.repo)` (or via a `versions.LatestGitHubTag` delegation to `releases.LatestTag` if keeping `internal/versions` as the single seam — ensure no duplicate redirect implementation and preserve per-tool degradation to `unavailable` / omitted from `--json` on error).
  - Update `newCheckUpdatesCmd` `Long` help and `--source` usage string so `--source github` describes GitHub release tags (no longer "from the GitHub API").
  - Keep `src/cmd/shll/changelog.go` calling `versions.LatestGitHub` / `changelog.LatestTag` untouched (it needs release bodies from the API).
- **`src/cmd/shll/install.go`**:
  - Replace `releases.PlatformVersionTarball(releases.TmuxTarballPattern, releases.TmuxReleaseVersion)` in `installDirectPreviewRows` (line 268) with `releases.PlatformVersionTarball(releases.TmuxTarballPattern, "<latest>")` so `shll install --dry-run` prints `download tmux-<latest>-<os>-<arch>.tar.gz (sahil87/tmux)` offline with no hardcoded tmux version.
- **`src/cmd/shll/update.go`**:
  - Update `newUpdateCmd` `Long` help text to remove "(falling back to shll.ai/versions.json if the GitHub API is unavailable)" and accurately describe redirect-based GitHub Release resolution.

### 3. Standards doc & embedded copy sync

- **`docs/site/standards/update.md`** (and synced **`src/cmd/shll/standards/update.md`** via `./scripts/sync-standards.sh`):
  - Update the `Release artifacts & checksums.txt` bullet (line 60) to state that `shll` resolves the latest release via GitHub's `/releases/latest` redirect and verifies every download fail-closed against `checksums.txt` (falling back to `SHA256SUMS`), removing the obsolete claim that shll checks the GitHub Release API asset `digest` field first or falls back to `versions.json`.

### 4. Pages workflow schedule

- **`.github/workflows/pages.yml`**:
  - Change `cron: '13 */2 * * *'` to `cron: '13 */12 * * *'` (twice daily).
  - Leave `versions-policy.json` and `site/lib.mjs` unchanged (no `tmux` entry, no semver exception).

## Affected Memory

- `internal/releases`: (modify) Replace GitHub Releases API + `versions.json` + `FallbackTag` resolution with redirect-only `GET /releases/latest` resolution (`LatestTag`), remove `TmuxReleaseTag`/`TmuxReleaseVersion`, update `SetTransportForTest` signature, and update SHA256 verification to `checksums.txt` / `SHA256SUMS` only.
- `internal/versions`: (modify) Document redirect-based latest-tag resolution for `check-updates --source github` (if delegating through `internal/versions`) vs `LatestGitHub` for `changelog`.
- `cli/update`: (modify) Update resolution description (redirect-only, no API or `versions.json` fallback).
- `cli/install`: (modify) Update `--dry-run` preview description (`tmux-<latest>-<os>-<arch>.tar.gz` instead of hardcoded version).
- `cli/check-updates`: (modify) Document `--source github` using GitHub `/releases/latest` redirects instead of the REST API.
- `cli/standards-content`: (modify) Update `update` standard summary if it mentions the API asset digest / `versions.json` fallback.
- `ci/pages-plumbing`: (modify) Update cron schedule from 2-hour (`13 */2 * * *`) to 12-hour (`13 */12 * * *`).

## Impact

- `src/internal/releases/`: `releases.go`, `tmux.go`, `layout.go`, `releases_test.go`, `tmux_test.go`
- `src/internal/versions/`: `versions.go`, `versions_test.go` (if exposing redirect delegation or doc updates)
- `src/cmd/shll/`: `check_updates.go`, `check_updates_test.go`, `install.go`, `install_test.go`, `update.go`, `update_test.go`, `standards/update.md`
- `docs/site/standards/update.md`
- `.github/workflows/pages.yml`
- Out-of-repo follow-up (not part of this repo's PR): configure `sahil87/tmux` release workflow to publish with `prerelease: true` by default.

## Open Questions

None — all design decisions were resolved during discussion.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use redirect-only `GET /releases/latest` (no `api.github.com` or `versions.json` fallback) in `internal/releases` | Discussed — user explicitly selected redirect-only and dropping `versions.json` fallback from `shll update`/`install` | S:95 R:85 A:95 D:95 |
| 2 | Certain | Remove `TmuxReleaseTag`/`TmuxReleaseVersion` and `FallbackTag`/`FallbackVersion`; do not add `tmux` to `versions-policy.json` | Discussed — user chose Option 1 (GitHub `prerelease` flag on `sahil87/tmux`) so `tmux` uses the same `/releases/latest` redirect with no special cases | S:95 R:90 A:95 D:95 |
| 3 | Certain | Switch `shll check-updates --source github` to the shared redirect resolver while keeping `shll changelog` on `changelog.LatestTag` | Discussed — user explicitly requested switching `check-updates --source github` to redirects; `changelog` still requires release notes bodies from the API | S:90 R:90 A:95 D:95 |
| 4 | Certain | Change `.github/workflows/pages.yml` cron from `'13 */2 * * *'` to `'13 */12 * * *'` without adding cross-repo `repository_dispatch` | Discussed — user confirmed skipping event-driven dispatch since `versions.json` is now only for passive `check-updates --source released` notifications | S:95 R:95 A:95 D:95 |
| 5 | Confident | Use `GET` with `CheckRedirect: http.ErrUseLastResponse` (rather than `HEAD`) and strictly require `3xx` + `Location` containing `/releases/tag/<tag>` | Standard Go pattern; 302 body is ~100B, avoids rare proxy/CDN quirks with `HEAD`, and fails closed against captive portals or repos with no latest release | S:80 R:90 A:90 D:85 |
| 6 | Confident | Render `tmux-<latest>-<os>-<arch>.tar.gz` in `shll install --dry-run` now that `TmuxReleaseVersion` is removed | Preserves offline zero-network dry-run preview without keeping a stale hardcoded version string | S:75 R:95 A:90 D:85 |
| 7 | Confident | Expose `releases.LatestTag(ctx, repo)` and wire `check-updates --source github` through `internal/versions` (or directly) with zero duplicated HTTP code | Follows `code-quality.md` (no duplication) and preserves `TestCmdShllNoNetHTTP` isolation | S:80 R:90 A:90 D:85 |

7 assumptions (4 certain, 3 confident, 0 tentative, 0 unresolved).
