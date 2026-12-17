# Intake: Own & Publish `https://shll.ai` via GitHub Pages (P1)

**Change**: 261217-lnig-shll-ai-pages-plumbing
**Created**: 2026-12-17

## Origin

> Execute step P1 (Add scripts/link.sh, versions-policy.json, zero-dep Node 22 Pages generator site/build.mjs, and .github/workflows/pages.yml) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-shll-ai-plumbing-and-tap-retirement.md. Read the whole plan first (Decisions and Rules bind you), then implement only the P1 Brief.

Initiated as a one-shot invocation referencing the locked multi-repo plan `26-12-17-shll-ai-plumbing-and-tap-retirement.md` (Step **P1** of Wave 1). All architectural decisions in the plan's "Decisions Already Taken (Do Not Reopen at Intake)" section bind this change.

**Scope boundary (P1 only):** This change implements solely Step P1 in `sahil87/shll`. It does **not** flip `manifestURLDefault` in `src/internal/versions/versions.go` or remove Homebrew tap CI / `.github/formula-template.rb` (that is **P2**, gated on **G1**), and it does **not** touch GitHub Pages settings (`G1`) or any sibling repo (`W1`, `H1`, `T1`–`T7`).

## Why

1. **Split ownership & fragile mirrors**: Currently `sahil87/hexokit-site` (`hexokit.com`) carries both the Astro marketing/docs site and the toolkit's distribution plumbing (`/install`, `/link`, `/versions.json`, `versions-policy.json`), while a third repo (`sahil87/shll.ai`) mirrors `/install` and `/versions.json` from `hexokit.com` on a delayed daily cron and serves redirect stubs.
2. **Stale `versions.json` blinding `v3.44.0` users**: `hexokit-site`'s `refresh-help.yml` pulls tool versions via Homebrew (`Formula/hexokit.rb` is frozen at `3.44.0` as the migration bridge), so `https://hexokit.com/versions.json` is stuck at `3.44.0` and never advertises `hexokit v4.0.x` to users' ambient 6h `UpdateChip`.
3. **Why consolidate into `sahil87/shll`**: Publishing `https://shll.ai` directly from `sahil87/shll` via GitHub Pages co-locates `scripts/install.sh`, `scripts/link.sh`, `versions-policy.json`, and `versions.json` in one repo. Generating `versions.json` directly from the GitHub Releases API on a 2-hour cron takes ~3s with zero Homebrew or Astro builds, immediately reflects `hexokit v4.0.x` and all 8 tool releases without cross-repo push tokens, and lets `sahil87/shll.ai` be archived after the `G1` custom-domain cutover.

## What Changes

### 1. Canonical `scripts/link.sh`, `scripts/install.sh` comment update, and `installer.yml` CI

- **Add `scripts/link.sh`** (`chmod 755`): copy the proven SHA256-verified static `hexokit` bootstrapper from `/home/sahil/code/sahil87/hexokit-site/sites/astro-starlight-terminal1/public/link`, updating header and usage comments from `https://hexokit.com/link` to `https://shll.ai/link`.
  - Keep all executable work inside `main() { ... }` with `main "$@"` as the last line so a truncated pipe download executes nothing.
  - Preserve full existing behavior: `set -eu`, `RELEASE_BASE="https://github.com/sahil87/hexokit/releases/latest/download"`, `PATH` augmentation (`$HOME/.local/share/shll/bin:$HOME/.local/bin` + `HEXOKIT_EXTRA_PATH` default `/opt/homebrew/bin:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin`), fast handoff to `exec xk hosts link "$@"` when `xk` is on `PATH`, otherwise `detect_os`/`detect_arch`, `mktemp -d` + `EXIT`/`INT`/`TERM` traps, `curl -fsSL` of `hexokit-${os}-${arch}.tar.gz` and `checksums.txt`, fail-closed `verify_checksum` (`sha256sum` or `shasum -a 256`), `tar -xzf ... hexokit`, `HEXOKIT_BOOTSTRAP_TMP` export, and `exec "${BOOTSTRAP_TMP}/hexokit" hosts link --bootstrap "$@"`.
  - Usage error when `$# -eq 0`: `usage: curl -fsSL https://shll.ai/link | sh -s -- <peer-url> [flags...]` (exit 2).
- **Update `scripts/install.sh`**:
  - Update header comments to reference `https://shll.ai/install` as the canonical URL (`# HexoKit toolkit bootstrap — served at https://shll.ai/install` and `#   curl -fsSL https://shll.ai/install | sh`). Keep `main "$@"` as the last line.
  - Update `ensure_path` (mirroring `scripts/link.sh`) to append existing standard user/Homebrew bin dirs (`$HOME/.local/bin` plus existing entries in `${SHLL_EXTRA_PATH-/opt/homebrew/bin:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin}`) to `PATH` if absent, keeping `rk/shims` and `$shll_home/bin` ahead of them. This prevents minimal-PATH shells (`curl -fsSL .../install | sh`) from silently skipping already-installed agent CLIs (in `~/.local/bin`, `/home/linuxbrew/.linuxbrew/bin`, `/opt/homebrew/bin`, `/usr/local/bin`) during `shll update --setup -> hexokit agent setup --yes`.
- **Add unit test coverage in `scripts/test-install-rc.sh`**: verify `ensure_path` appends existing `$HOME/.local/bin` and standard/Homebrew bin dirs in order when absent, skips nonexistent dirs, avoids duplicates, and preserves `rk/shims` and `$shll_home/bin` ahead of them.
- **Update `.github/workflows/installer.yml`**:
  - Add `scripts/link.sh` to both `on.pull_request.paths` and `on.push.paths`.
  - Add `scripts/link.sh` to the `shellcheck -s sh -S warning` command in `jobs.unit-tests`:
    ```yaml
    run: shellcheck -s sh -S warning scripts/install.sh scripts/link.sh scripts/test-install-rc.sh scripts/test-install-trust.sh
    ```

### 2. Root `versions-policy.json`

Add `versions-policy.json` at the repository root, mirroring `hexokit-site/versions-policy.json` verbatim (preserving both `"run-kit"` and `"hexokit"` rows for backward compatibility with older `shll` binaries):

```json
{
  "run-kit": { "notify": "minor", "envelope": "hexokit", "formula": "hexokit" },
  "hexokit": { "notify": "minor" },
  "fab-kit": { "notify": "minor" },
  "shll": { "notify": "patch" },
  "tu": { "notify": "minor" },
  "wt": { "notify": "minor" },
  "idea": { "notify": "minor" },
  "hop": { "notify": "minor" },
  "gig": { "notify": "minor" }
}
```

### 3. Zero-dependency Node 22 Pages generator (`site/`)

Create a zero-dependency Node 22 static site generator (no `package.json`, no npm install) under `site/`, absorbing the battle-tested redirect-stub logic from `/home/sahil/code/sahil87/shll.ai/sites/shll-ai-redirect-stub/` and adding direct GitHub Releases `versions.json` generation and local `install`/`link` emission:

- **`site/fixtures/shll-ai-paths.txt`**: copy verbatim from `/home/sahil/code/sahil87/shll.ai/sites/shll-ai-redirect-stub/fixtures/shll-ai-paths.txt` (75 sitemap paths + historical `/tools/<slug>/*` paths) as the committed fallback & completeness floor.
- **`site/lib.mjs`**: pure, dependency-free logic (no disk I/O or network) exported for hermetic testing:
  - Constants:
    - `MANIFEST_SCHEMA = 1`, `MAP_SCHEMA = 1`, `NOTIFY_VALUES = ['never', 'patch', 'minor']`
    - `SHLL_AI_ORIGIN = 'https://shll.ai'`, `HEXOKIT_ORIGIN = 'https://hexokit.com'`, `GITHUB_API_ORIGIN = 'https://api.github.com'`, `GITHUB_OWNER = 'sahil87'`
    - `LOCAL_OWNED_PATHS = ['/install', '/link', '/versions.json']` (paths owned and emitted locally by `sahil87/shll` — NEVER fetched from `hexokit.com`)
    - `AGENT_ENDPOINTS = ['/llms.txt', '/llms-full.txt']`
    - `CNAME = 'shll.ai'`, `FETCH_TIMEOUT_MS = 20_000`, `SECURITY_EXPIRY_MONTHS = 6`, `ROBOTS_TXT = 'User-agent: *\nAllow: /\n'`
    - `DEFAULT_REDIRECT_RULES`: canonical fallback `[regexSource, replacement]` rules ported from `hexokit-site/sites/astro-starlight-terminal1/src/lib/shll-ai-redirects.ts`:
      ```js
      export const DEFAULT_REDIRECT_RULES = [
        ['^/tools/?$', '/toolkit/'],
        ['^/(?:tools/)?run-kit/overview/?$', '/docs/'],
        ['^/(?:tools/)?run-kit(/.*)?$', '/docs$1'],
        ['^/tools/hexokit/overview/?$', '/docs/'],
        ['^/tools/hexokit(/.*)?$', '/docs$1'],
        ['^/tools/([^/]+)/overview/?$', '/$1/'],
        ['^/tools/([^/]+)(/.*)?$', '/$1$2'],
        ['^/getting-started/overview/?$', '/toolkit/'],
        ['^/getting-started(/.*)?$', '/toolkit$1'],
        ['^(/.*)$', '$1'],
      ];
      ```
  - Policy & manifest helpers:
    - `validatePolicy(raw)`: strict-parses policy object; rejects non-objects, empty objects, unknown keys inside an entry (only `notify`, optional string `formula`, optional string `envelope` allowed), or `notify` not in `NOTIFY_VALUES`. Throws descriptive Error (fail-closed).
    - `stripVersionPrefix(tag)`: strips a single leading `v` if present.
    - `isValidSemver(v)`: validates strict semver (`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`).
    - `uniqueReposFromPolicy(policy)`: returns deduplicated list of repo names (`entry.envelope ?? key`) so `run-kit` and `hexokit` share a single `sahil87/hexokit` release lookup (8 API calls total).
    - `buildVersionsManifest(policy, latestByRepo, now = new Date())`: validates every required repo has a valid semver version (fail-closed on missing or invalid semver) and returns schema 1 JSON object:
      ```json
      {
        "schema": 1,
        "generated_at": "2026-12-17T00:00:00Z",
        "tools": {
          "run-kit": { "latest": "4.0.1", "notify": "minor", "formula": "hexokit" },
          "hexokit": { "latest": "4.0.1", "notify": "minor", "formula": "hexokit" },
          "fab-kit": { "latest": "...", "notify": "minor", "formula": "fab-kit" },
          "shll": { "latest": "...", "notify": "patch", "formula": "shll" },
          "tu": { "latest": "...", "notify": "minor", "formula": "tu" },
          "wt": { "latest": "...", "notify": "minor", "formula": "wt" },
          "idea": { "latest": "...", "notify": "minor", "formula": "idea" },
          "hop": { "latest": "...", "notify": "minor", "formula": "hop" },
          "gig": { "latest": "...", "notify": "minor", "formula": "gig" }
        }
      }
      ```
      `generated_at` uses `now.toISOString().replace(/\.\d{3}Z$/, 'Z')` (byte-compatible with `hexokit-site/versions-manifest.ts` and `src/internal/versions/versions.go`).
  - Local script validation:
    - `validateLocalScript(name, text)`: fail-closed check verifying the script is non-empty, starts with `#!/bin/sh`, and its last non-empty line is `main "$@"`.
  - Redirect map, fallback, and rendering helpers (absorbed from `shll.ai`'s `lib.mjs` with the critical `map.keep` change):
    - `canonicalPath(p)`, `applyRules(rules, pathname)`, `isFileLike(p)`, `escapeHtml(text)`.
    - `validateMap(map)`: validates `schema === 1`, `from === 'https://shll.ai'`, `to === 'https://hexokit.com'`, canonical/non-traversing `redirects` keys with `https://hexokit.com/` targets (no collision with `LOCAL_OWNED_PATHS`), valid compiling `rules` ending with `['^(/.*)$', '$1']`, and equivalence invariant `to + applyRules(rules, key) === value`. **MUST NOT** assert `map.keep` equals `['/install', '/versions.json']` (ignoring `map.keep` completely so removing `/versions.json` on `hexokit.com` in W1 never breaks validation).
    - `buildFallbackMap(floorText, to = HEXOKIT_ORIGIN, rules = DEFAULT_REDIRECT_RULES)`: parses non-blank, non-`#` lines from `shll-ai-paths.txt` (always ensuring `/` is present), skips file-like and `LOCAL_OWNED_PATHS`, and builds `{ schema: 1, from: SHLL_AI_ORIGIN, to, keep: [], redirects, rules }` where every `redirects[path] = to + applyRules(rules, path)`.
    - `mergeFloorPaths(map, floorText)`: ensures every non-file-like, non-owned path from `shll-ai-paths.txt` is covered in `map.redirects` (if the fetched map omitted one, fills it via `map.to + applyRules(map.rules, p)` and returns the list of supplemented paths for warning logs) so a `hexokit.com` drift never blocks publishing `versions.json`.
    - `validateAgentCopy(copyPath, text)`: verifies non-empty and does not start with `<` (rejects HTML 404 bodies at text paths).
    - `renderStub(target)`: 0s `<meta http-equiv="refresh">`, `<link rel="canonical">`, visible link, `location.replace`, HTML + JS (`<` → `\u003c`) escaping, `:root{color-scheme:light dark}`, `a:focus-visible`, no `noindex`, no external requests.
    - `render404(to, rules)`: embeds `const MAP = { to, rules }` and stringified `canonicalPath`/`applyRules`, updates `#target` link, calls `location.replace(target)`, includes no-JS fallback link to `${to}/`.
    - `renderSecurityTxt(now = new Date())`: RFC 9116 `security.txt` with `Canonical: https://shll.ai/.well-known/security.txt` and `Expires` 6 months out.

- **`site/build.mjs`**: thin executable CLI (`#!/usr/bin/env node`):
  - Flags (all optional, defaults relative to repo root):
    - `--out <dir>` (default: `<repoRoot>/dist`)
    - `--origin <url>` (default: `https://hexokit.com`)
    - `--github-api <url>` (default: `https://api.github.com`)
    - `--floor <path>` (default: `<repoRoot>/site/fixtures/shll-ai-paths.txt`)
    - `--policy <path>` (default: `<repoRoot>/versions-policy.json`)
    - `--install <path>` (default: `<repoRoot>/scripts/install.sh`)
    - `--link <path>` (default: `<repoRoot>/scripts/link.sh`)
  - Execution order (**all fail-closed steps complete BEFORE `dist/` is cleared or written**):
    1. **Read & validate local inputs (fail-closed)**: `versions-policy.json`, `scripts/install.sh` (raw bytes + `validateLocalScript`), `scripts/link.sh` (raw bytes + `validateLocalScript`), and `site/fixtures/shll-ai-paths.txt`.
    2. **Fetch latest GitHub releases & build `versions.json` (fail-closed)**: for each repo in `uniqueReposFromPolicy(policy)`, `GET <githubApi>/repos/sahil87/<repo>/releases/latest` (parallel with `Promise.all`, `Accept: application/vnd.github+json`, `User-Agent: shll-pages-build`, `Authorization: Bearer $GITHUB_TOKEN` if set, `AbortSignal.timeout(FETCH_TIMEOUT_MS)`). Parse `tag_name`, strip leading `v`, validate semver, construct schema-1 manifest via `buildVersionsManifest`. Any HTTP non-2xx, network/timeout error, or malformed semver throws and exits 1 before `dist/` is touched.
    3. **Fetch redirect map from `<origin>/shll-ai-redirects.json` (best-effort with graceful fallback)**: `GET` with `redirect: 'manual'` and timeout; validate with `validateMap`. On any fetch or validation failure, log a warning to stderr and call `buildFallbackMap(floorText)`. On success, call `mergeFloorPaths(map, floorText)` (warning if any floor path was supplemented).
    4. **CRITICAL — NEVER fetch `map.keep` from `<origin>`**: only fetch file-like agent endpoints (`AGENT_ENDPOINTS` union file-like keys in `map.redirects`, explicitly filtering out `LOCAL_OWNED_PATHS` `/install`, `/link`, `/versions.json`). Each agent copy is fetched best-effort (`redirect: 'manual'`, timeout) and checked with `validateAgentCopy`; on error, log a warning and skip cleanly without failing the build.
    5. **Emit `dist/`**: clear `out` and write:
       - `dist/CNAME` → `shll.ai\n`
       - `dist/install` → verbatim bytes of `scripts/install.sh`
       - `dist/link` → verbatim bytes of `scripts/link.sh`
       - `dist/versions.json` → formatted JSON (`JSON.stringify(manifest, null, 2) + '\n'`)
       - `dist/index.html` and `dist/<path>/index.html` → redirect stubs for every non-file-like, non-owned key in `map.redirects`
       - `dist/<agent-file>` → any successfully fetched agent copies (e.g. `dist/llms.txt`, `dist/llms-full.txt`)
       - `dist/404.html` → `render404(map.to, map.rules)`
       - `dist/robots.txt` → `ROBOTS_TXT`
       - `dist/.well-known/security.txt` → `renderSecurityTxt()`
    6. Print concise summary line to stdout (e.g. tools count, stubs count, agent copies count, fallback indicator).

- **`site/build.test.mjs`**: hermetic `node --test` suite (zero network; in-process `node:http` servers mocking both GitHub Releases API and `hexokit.com`):
  - Unit tests for `validatePolicy`, `stripVersionPrefix`, `isValidSemver`, `uniqueReposFromPolicy`, `buildVersionsManifest`, `validateLocalScript`, `canonicalPath`, `applyRules`, `validateMap`, `buildFallbackMap`, `renderStub` (including XSS escaping), `render404` (`vm.runInNewContext` path resolution), `renderSecurityTxt`.
  - Integration tests running `site/build.mjs` via `execFile`:
    1. Happy path: emits `CNAME`, `install`, `link`, `versions.json` (schema 1 with all 9 policy keys including `run-kit` + `hexokit` sharing one API call), redirect stubs, `llms.txt`/`llms-full.txt`, `404.html`, `robots.txt`, `.well-known/security.txt`.
    2. **`map.keep` isolation**: mock `hexokit.com` serves `shll-ai-redirects.json` containing `"keep": ["/install", "/versions.json"]` and returns 404 for `/install`, `/link`, and `/versions.json`; test records every request path received by the mock `hexokit.com` server and asserts NONE of `/install`, `/link`, `/versions.json` were ever requested, while `dist/install`, `dist/link`, and `dist/versions.json` contain the local/GitHub-API outputs.
    3. **Fail-closed on GitHub Releases failure**: one tool returns HTTP 500 or non-semver `tag_name` (`"nightly"` / missing `tag_name`) → build exits non-zero and `dist/` is never created/modified.
    4. **Fail-closed on bad local script**: `install.sh` or `link.sh` missing `#!/bin/sh` or `main "$@"` tail → build exits non-zero and `dist/` is not written.
    5. **Graceful fallback when `hexokit.com` is down / returns 404 / 302 / invalid JSON**: build still exits 0 and emits valid `dist/versions.json`, `dist/install`, `dist/link`, `dist/CNAME`, `dist/robots.txt`, `dist/.well-known/security.txt`, `dist/404.html`, and fallback redirect stubs from `shll-ai-paths.txt` (including `dist/index.html` → `https://hexokit.com/`), cleanly omitting unavailable `/llms.txt` and `/llms-full.txt`.
    6. **`Authorization: Bearer` forwarding**: verifies `GITHUB_TOKEN` env var is sent as `Authorization: Bearer <token>` to the mock GitHub API server.

### 4. Wire `site/build.test.mjs` into `.github/workflows/ci.yml`

Add Node 22 setup (`actions/setup-node` pinned to commit SHA) and `node --test site/build.test.mjs` to `jobs.test` in `.github/workflows/ci.yml` so `ci-gate` enforces the Pages generator tests on every PR and push to `main`.

### 5. Add `.github/workflows/pages.yml`

Add `.github/workflows/pages.yml` to build and deploy `https://shll.ai` via GitHub Pages:

- **Triggers**:
  - `push` to `main` with `paths`: `scripts/install.sh`, `scripts/link.sh`, `versions-policy.json`, `site/**`, `.github/workflows/pages.yml`
  - `workflow_dispatch`
  - `schedule`: `cron: '13 */2 * * *'` (every 2 hours)
- **Permissions**: `contents: read`, `pages: write`, `id-token: write`
- **Concurrency**: `group: pages`, `cancel-in-progress: false`
- **Jobs**:
  - `build` (`runs-on: ubuntu-latest`):
    - `actions/checkout` (pinned SHA matching repo workflows)
    - `actions/setup-node` (pinned SHA, `node-version: 22`)
    - `node site/build.mjs` with `env: GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}`
    - `actions/upload-pages-artifact` (v3, pinned SHA) uploading `path: dist`
  - `deploy` (`needs: build`, `runs-on: ubuntu-latest`, `environment: { name: github-pages, url: ${{ steps.deployment.outputs.page_url }} }`):
    - `actions/deploy-pages` (v4, pinned SHA)

## Affected Memory

- `ci/install-bootstrap`: (modify) Update canonical URL to `https://shll.ai/install`, document `scripts/link.sh` (`https://shll.ai/link`) and its `installer.yml` shellcheck coverage, and reference local validation in `site/build.mjs`.
- `ci/pages-plumbing`: (new) Document `sahil87/shll`'s ownership of `https://shll.ai` GitHub Pages (`versions-policy.json`, `site/build.mjs` + `lib.mjs` + `fixtures/shll-ai-paths.txt`, `.github/workflows/pages.yml`, fail-closed GitHub Releases API `versions.json` generation, `map.keep` non-fetch invariant, and best-effort `hexokit.com` redirect stubs with local fallback).
- `ci/release-workflow`: (modify) Note that `.github/workflows/ci.yml` also runs `node --test site/build.test.mjs` under `jobs.test` (gated by `ci-gate`).

## Impact

- **Added files**: `scripts/link.sh`, `versions-policy.json`, `site/build.mjs`, `site/lib.mjs`, `site/build.test.mjs`, `site/fixtures/shll-ai-paths.txt`, `.github/workflows/pages.yml`.
- **Modified files**: `scripts/install.sh` (header comments + `ensure_path` standard bin dirs), `scripts/test-install-rc.sh`, `.github/workflows/installer.yml`, `.github/workflows/ci.yml`.
- **Untouched**: all Go code under `src/`, `justfile`, `.github/workflows/release.yml`, `.github/formula-template.rb` (reserved for P2).
- **Dependencies**: zero external Node dependencies (Node 22 built-ins only; no `package.json`).
- **PR Evidence**: no CLI binary output change — per `fab/project/context.md`, use `No evidence: <reason>` citing `node --test site/build.test.mjs`, `sh scripts/test-install-rc.sh`, `sh scripts/test-install-trust.sh`, `go test ./...`, and local `node site/build.mjs` dry-run output.

## Open Questions

None — all design decisions are locked in `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-shll-ai-plumbing-and-tap-retirement.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Implement zero-dependency Node 22 Pages generator (`site/build.mjs`, `site/lib.mjs`, `site/build.test.mjs`, `site/fixtures/shll-ai-paths.txt`) with no `package.json` | Explicitly locked in plan `26-12-17-shll-ai-plumbing-and-tap-retirement.md` § P1.3 | S:100 R:90 A:100 D:100 |
| 2 | Certain | Emit `dist/versions.json` (schema 1) directly from GitHub Releases API (`api.github.com/repos/sahil87/<repo>/releases/latest`) paired with root `versions-policy.json`, failing closed on any missing or non-semver version | Explicitly locked in plan § Decisions Already Taken and § P1.2–P1.3; schema matches `src/internal/versions/versions.go` and `hexokit-site/versions-manifest.ts` | S:100 R:90 A:100 D:100 |
| 3 | Certain | Never fetch `map.keep` (`/install`, `/versions.json`, `/link`) from `hexokit.com`; ignore `map.keep` during redirect-map validation and emit `/install`, `/link`, `/versions.json` locally | Explicitly locked as CRITICAL in plan § P1.3 so removing `/versions.json` on `hexokit.com` in W1 never breaks the 2h Pages cron | S:100 R:90 A:100 D:100 |
| 4 | Certain | Fetch `hexokit.com/shll-ai-redirects.json` and `/llms.txt` / `/llms-full.txt` best-effort, falling back to `site/fixtures/shll-ai-paths.txt` + default rules on any upstream hiccup | Explicitly specified in plan § P1.3 so a `hexokit.com` outage never blocks publishing fresh `versions.json`, `install`, or `link` | S:95 R:90 A:95 D:95 |
| 5 | Certain | Leave `src/internal/versions/versions.go`, `.github/workflows/release.yml`, and `.github/formula-template.rb` untouched in this change | Plan scopes those strictly to Wave 2 (`P2`), gated on `G1` cutover | S:100 R:95 A:100 D:100 |
| 6 | Certain | Default `site/build.mjs --out` to repo-root `dist/` (matching `.gitignore` and `pages.yml` upload path) and deduplicate the `hexokit`/`run-kit` GitHub Releases lookup via `entry.envelope ?? key` | Repo `.gitignore` already ignores `dist/`, plan specifies `dist/` directly, and `versions-policy.json` already declares `"envelope": "hexokit"` on `"run-kit"` | S:85 R:95 A:95 D:90 |
| 7 | Certain | Pin third-party GitHub Actions in `.github/workflows/pages.yml` and `.github/workflows/ci.yml` to commit SHAs with `# vX` comments | Matches existing convention across `.github/workflows/{ci,installer,release}.yml` and `docs/memory/ci/release-workflow.md` | S:80 R:95 A:95 D:90 |
| 8 | Certain | Add `node --test site/build.test.mjs` inside `jobs.test` of `.github/workflows/ci.yml` so `ci-gate` enforces it automatically without changing branch-protection check names | Preserves `ci-gate`'s single-job `needs: [test]` structure documented in `ci.yml` | S:80 R:95 A:95 D:85 |

8 assumptions (8 certain, 0 confident, 0 tentative, 0 unresolved).
