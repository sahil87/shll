---
type: memory
description: "GitHub Pages generator and workflow publishing `https://shll.ai` directly from `shllai/shll-cli`: `versions-policy.json`, zero-dep Node 22 `site/build.mjs` + `site/lib.mjs` + `site/fixtures/shll-ai-paths.txt`, `.github/workflows/pages.yml`, fail-closed GitHub Releases `versions.json`, `map.keep` exclusion, and best-effort `hexokit.com` redirect stubs with local fallback."
---
# ci/pages-plumbing

**Domain**: ci

`shllai/shll-cli` builds and publishes `https://shll.ai` via GitHub Pages. Sources: `versions-policy.json`, `site/lib.mjs`, `site/build.mjs`, `site/build.test.mjs`, `site/fixtures/shll-ai-paths.txt`, `scripts/refresh-versions.sh`, and `.github/workflows/pages.yml`. (6sn4)

## Overview

The zero-dependency Node 22 ESM generator (`site/build.mjs` + `site/lib.mjs`, no `package.json`) emits the complete `https://shll.ai` static site into `dist/`. It co-locates all toolkit distribution endpoints (`/install`, `/link`, `/versions.json`) in `shllai/shll-cli`, resolves latest versions directly from the GitHub Releases API in seconds on a 12-hour schedule, and serves permanent HTML redirect stubs and `404.html` pointing web visitors at `https://hexokit.com/`.

## Emitted artifacts (`dist/`)

- `CNAME`: `shll.ai\n`
- `install`: verbatim bytes of `scripts/install.sh`, validated fail-closed (`#!/bin/sh`, non-empty, `main "$@"` tail)
- `link`: verbatim bytes of `scripts/link.sh`, validated fail-closed (`#!/bin/sh`, non-empty, `main "$@"` tail)
- `versions.json`: schema-1 manifest (`{ schema: 1, generated_at, tools }`) pairing root `versions-policy.json` (roster tools, `shll` with `envelope: "shll-cli"` and `formula: "shll"`, legacy `run-kit`, and `tmux`) with `GET /repos/shllai/<repo>/releases/latest` (`GITHUB_OWNER = 'shllai'`, authenticated via `GITHUB_TOKEN` when present). Deduplicates repos via `entry.envelope ?? slug` (`run-kit` and `hexokit` share one `shllai/hexokit` fetch, emitting both rows with `"formula": "hexokit"`, and `shll` fetches `shllai/shll-cli`, emitting tool key `"shll"` with `"formula": "shll"`). Strips a single leading `v` and validates via `isValidManifestVersion`: strict semver for toolkit tools, and `<major>.<minor><letter>[-hk<N>]` (`isValidTmuxVersion`) for `tmux`. (6sn4)
- `index.html` and `<path>/index.html`: permanent redirect stubs (`0`-second meta refresh, `<link rel="canonical">`, visible focusable link, `location.replace`, HTML and JS `<` escaping, no `noindex`, no external requests).
- `404.html`: self-contained catch-all embedding `to`, ordered `rules`, and inline `canonicalPath`/`applyRules`.
- `llms.txt` and `llms-full.txt`: best-effort copies from `https://hexokit.com` (skipped with a stderr warning if unavailable or HTML).
- `robots.txt`: `User-agent: *\nAllow: /\n` (no `Sitemap:` line).
- `.well-known/security.txt`: RFC 9116 file canonicalized to `https://shll.ai/.well-known/security.txt` with `Contact`/`Policy` links to `https://github.com/shllai/.github/...` and `Expires` stamped 6 months out. (6sn4)

## Failure posture & invariants

- **Fail-closed on owned plumbing**: `versions-policy.json`, `scripts/install.sh`, `scripts/link.sh`, and all GitHub Releases API lookups / semver checks run BEFORE `dist/` is cleared or written. Any failure exits non-zero so live Pages is never overwritten with bad data.
- **`map.keep` exclusion**: `site/build.mjs` NEVER fetches `/install`, `/link`, or `/versions.json` (or anything in `map.keep`) from `hexokit.com`, and `validateMap` ignores `map.keep` while rejecting any `map.redirects` key colliding with `LOCAL_OWNED_PATHS`.
- **Graceful fallback on `hexokit.com`**: `shll-ai-redirects.json` and `/llms*.txt` are fetched with `redirect: 'manual'` and `FETCH_TIMEOUT_MS` (20s). If `hexokit.com` is unreachable, redirects, or serves an invalid map, the build logs a warning and synthesizes stubs from committed `site/fixtures/shll-ai-paths.txt` using `DEFAULT_REDIRECT_RULES`. Missing floor paths on a live map are supplemented via `mergeFloorPaths`.

## Workflows & test gate

- `.github/workflows/pages.yml`: runs on `push` to `main` (paths: `scripts/install.sh`, `scripts/link.sh`, `versions-policy.json`, `site/**`, `.github/workflows/pages.yml`), `workflow_dispatch`, and `schedule` (`cron: '13 */12 * * *'`). Passes `GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}` to `node site/build.mjs`, uploads `dist/`, and deploys to `github-pages`. All third-party actions are pinned to commit SHAs.
- `site/build.test.mjs`: hermetic `node --test` suite (in-process `node:http` mocks for GitHub Releases API and `hexokit.com`, zero external network) run in `.github/workflows/ci.yml` (`jobs.test` → `ci-gate`).

## Design Decisions

### Zero-dependency Node 22 Pages generator in `site/`
**Decision**: Implement the `shll.ai` static site generator in zero-dependency Node 22 ESM (`site/build.mjs`, `site/lib.mjs`, `site/build.test.mjs`, `site/fixtures/shll-ai-paths.txt`) with no `package.json`.
**Why**: Cleanly absorbs `sahil87/shll.ai`'s proven redirect-stub generator and test suite with zero dependency maintenance while keeping Go `src/` purely focused on the `shll` CLI binary.
**Rejected**: Rewriting the site generator in Go inside `src/` (couples site HTML/Pages concerns into the CLI module) or adding npm/Astro dependencies (slower 2h cron builds and lockfile churn).
*Introduced by*: 261217-lnig-shll-ai-pages-plumbing

### Split failure posture: fail-closed on owned plumbing, graceful fallback on `hexokit.com`
**Decision**: Fail closed before touching `dist/` on any local script (`install.sh`, `link.sh`), `versions-policy.json`, or GitHub Releases API / semver error, while treating `hexokit.com/shll-ai-redirects.json` and `/llms*.txt` as best-effort with local fallback to `site/fixtures/shll-ai-paths.txt` + `DEFAULT_REDIRECT_RULES` and ignoring `map.keep`.
**Why**: `versions.json`, `install`, and `link` are critical toolkit plumbing owned by `shllai/shll-cli` — bad data must never overwrite live Pages, whereas a `hexokit.com` hiccup or removal of `hexokit.com/versions.json` must never block publishing fresh tool versions.
**Rejected**: Fail-closed fetching of `hexokit.com` and `map.keep` (breaks the 2h Pages cron whenever `hexokit.com/versions.json` is absent or `hexokit.com` has a transient outage).
*Introduced by*: 261217-lnig-shll-ai-pages-plumbing

## Cross-references

- Bootstrap scripts emitted to `/install` and `/link`: [`ci/install-bootstrap`](/ci/install-bootstrap.md).
- CI gate running `site/build.test.mjs`: [`ci/release-workflow`](/ci/release-workflow.md).
