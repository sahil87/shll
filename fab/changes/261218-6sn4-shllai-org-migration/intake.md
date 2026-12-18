# Intake: Migrate `shll-cli` to `shllai` GitHub Org and Fix `LatestTag` Redirect Handling

**Change**: 261218-6sn4-shllai-org-migration
**Created**: 2026-12-18

## Origin

> Execute step S1 (Fix LatestTag redirect handling + migrate owner/repo (shllai/shll-cli), scripts, shll.ai site builder, standards & docs (P0)) of the plan at /home/sahil/code/shllai/hexokit/fab/plans/sahil/26-12-18-shllai-org-migration.md. Read the whole plan first (Decisions and Rules bind you), then implement only the S1 Brief.

Initiated as a one-shot `/fab-new` invocation executing step **S1 (P0)** of the cross-repo migration plan `26-12-18-shllai-org-migration.md` (authored from a `/fab-discuss` audit in `hexokit`). All architectural decisions and guardrails in the plan's *Decisions Already Taken* and *Rules* sections are binding and carried verbatim into this intake.

## Why

1. **`shll update`, `shll install`, and `shll check-updates --source github` are broken across all 9 toolkit targets right now.**
   All HexoKit toolkit repositories were transferred from `github.com/sahil87/*` to `github.com/shllai/*` (with `sahil87/shll` renamed to `shllai/shll-cli` and `sahil87/hexokit-site` renamed to `shllai/hexokit-website`, while `sahil87/homebrew-tap` remains deprecated/frozen under `sahil87`).
   `src/internal/releases/releases.go` hardcodes `githubOwner = "sahil87"`, disables HTTP redirects via `http.ErrUseLastResponse`, and fails closed unless the very first `Location` header contains `/releases/tag/`. GitHub's repo-transfer redirect now returns `301 → https://github.com/shllai/<repo>/releases/latest` on the first hop, causing every target to fail with `ErrReleaseUnavailable`. Updating only the owner to `"shllai"` would still leave `shll` self-update broken because `shllSelf.Repo = "shll"` redirects `301 → shllai/shll-cli/releases/latest`.
2. **Scheduled CI and bootstrap installers are broken or relying on fragile transfer redirects.**
   `hexokit-website`'s daily `Refresh: Help` cron (`07:13 UTC`) and `shll-cli`'s `.github/workflows/installer.yml` run `scripts/install.sh` → `shll update --setup`, which fails until this change ships and `v0.3.19` is released. Meanwhile `scripts/install.sh`, `scripts/link.sh`, `scripts/refresh-versions.sh`, `site/lib.mjs`, `versions-policy.json`, `internal/changelog`, `shll list --json`, embedded standards, docs, and `.claude/commands/` still reference `sahil87/shll`, `sahil87/hexokit-site`, and `sahil87/*`.
3. **Why both migrate constants AND make `LatestTag()` redirect-resilient?**
   Migrating `githubOwner = "shllai"` and `shllSelf.Repo = "shll-cli"` eliminates redirect overhead and fixes all direct download/API/UI URLs immediately. Adding bounded same-host redirect following (up to 3 hops) in `LatestTag()` ensures future repository renames or org transfers cannot brick deployed `shll` binaries while preserving zero GitHub REST API quota usage and fail-closed security against cross-host redirects and captive portals.

## What Changes

### 1. Bounded Same-Host Redirect Handling and Org Migration in `src/internal/releases/`

- **`src/internal/releases/releases.go`:**
  - Change `githubOwner = "sahil87"` (line 24) to `"shllai"`.
  - Define a named constant `maxRedirectHops = 3` (per `fab/project/code-quality.md`, no magic numbers).
  - Update `LatestTag(ctx, repo)` (lines 208–294) so it still disables stdlib automatic redirect following (`http.ErrUseLastResponse`) to avoid downloading the final `/releases/tag/<tag>` HTML page, and instead runs a bounded manual redirect loop:
    - Start at `currentURL = fmt.Sprintf(releasesLatestPathFmt, downloadBaseURL, githubOwner, repo)`.
    - For each hop (`0 .. maxRedirectHops`), perform the `GET` (with existing `maxRetries = 3` exponential backoff on transient `429` / `5xx` / retryable transport errors).
    - On a non-`3xx` response (e.g., `200` captive portal, `404` not found), fail closed immediately (non-retryable) with `ErrReleaseUnavailable`.
    - Read and trim `Location`; if empty or unparseable, fail closed immediately with `ErrReleaseUnavailable`.
    - Resolve `Location` against the current request URL (`req.URL.Parse(loc)`) so both absolute URLs and relative paths work cleanly.
    - Enforce **same-host** and HTTP(S) scheme validation: `strings.EqualFold(nextURL.Host, req.URL.Host)` and scheme in `{"http", "https"}`. On any cross-host redirect (or non-HTTP(S) scheme), fail closed immediately (non-retryable, 1 hit) with `ErrReleaseUnavailable`.
    - If `nextURL.Path` contains `releaseTagPathSegment` (`"/releases/tag/"`), treat it as a terminal tag response and validate the tag immediately (empty, whitespace-padded, or `/`-containing tags fail closed in 1 hit — never follow `/releases/tag/...` as another redirect hop).
    - Otherwise (e.g., GitHub `301`/`308` repo transfer or rename pointing to another same-host `/releases/latest` URL): if `hop >= maxRedirectHops`, fail closed immediately with `ErrReleaseUnavailable`; else set `currentURL = nextURL.String()` and follow the next hop.
  - Update doc comments in `src/internal/releases/releases.go` and `src/internal/releases/tmux.go` from `sahil87` to `shllai`.
- **`src/internal/releases/releases_test.go`:**
  - Update existing mock route paths and URLs from `/sahil87/` to `/shllai/`.
  - Keep the malformed `/releases/tag/` failure table cases on `srv.URL` (same-host) so they directly exercise malformed tag rejection rather than cross-host rejection, and cover `/releases` (no-releases page) returning `200` after a same-host redirect.
  - Add explicit unit tests covering:
    - **(a) Direct `302 → /shllai/<repo>/releases/tag/vX.Y.Z`**
    - **(b) Repo-rename / transfer hop(s)**: `301` (and `308` / relative `Location`) → `302 → /releases/tag/vX.Y.Z`, including up to 3 hops succeeding
    - **(c) Cross-host redirect rejection**: `301`/`302` to a different host (both with and without `/releases/tag/`) fails closed with `ErrReleaseUnavailable` in 1 hit (no retry, no second request)
    - **(d) Redirect loop / hop-limit exhaustion**: > 3 redirects without reaching `/releases/tag/<tag>` fails closed with `ErrReleaseUnavailable`

### 2. Tool Registry and `shllSelf` Repo Slug (`src/cmd/shll/tools.go` + Tests)

- **`src/cmd/shll/tools.go`:**
  - Line 219: change `const githubOrgBase = "https://github.com/sahil87/"` to `"https://github.com/shllai/"` (and update doc comment on line 83).
  - Add a named constant `const shllRepoSlug = "shll-cli"` and set `shllSelf.Repo = shllRepoSlug` (line 329).
  - **MUST NOT change** `shllTargetToken = "shll"`, `shllSelf.Name`, `shllSelf.Binaries`, or `shllSelf.Symlinks` — the CLI/target/binary name remains `shll`; only its GitHub repository slug is `shll-cli`.
  - **MUST NOT change** `const tapName = "sahil87/tap"` (line 21) — legacy Homebrew tap remains under `sahil87`.
- **`src/cmd/shll/tools_test.go`:**
  - Update line 161–162 assertion so `shllSelf.Repo` is checked against `shllRepoSlug` (`"shll-cli"`) → `https://github.com/shllai/shll-cli`.

### 3. Changelog Fetch Layer and CLI Preview/Help Copy

- **`src/internal/changelog/changelog.go` + tests:**
  - Line 41: change `const owner = "sahil87"` to `"shllai"` (updating comments on lines 34, 48, 236).
  - `src/cmd/shll/changelog.go:351` (`repoForSpec`) already returns `shllSelf.Repo` for `s.self`; update its comment (`shll-self → shll-cli`) and verify via unit test in `src/cmd/shll/changelog_test.go` that `shll changelog shll@...` queries `/repos/shllai/shll-cli/releases` and renders `https://github.com/shllai/shll-cli/...` URLs.
  - Update path fixtures in `src/internal/changelog/changelog_test.go`, `src/cmd/shll/changelog_test.go`, `src/internal/versions/versions_test.go`, `src/cmd/shll/check_updates_test.go`, `src/cmd/shll/install_test.go`, and `src/cmd/shll/update_test.go` from `sahil87` to `shllai` (keeping all `sahil87/tap` legacy Homebrew tests intact).
- **`src/cmd/shll/install.go`, `root.go`, `update.go`, `check_updates.go`, `shell_init.go`:**
  - `src/cmd/shll/install.go:21`: change `const tmuxPreviewRepo = "sahil87/" + releases.TmuxRepo` to `"shllai/" + releases.TmuxRepo`.
  - Update `sahil87/tmux` references in help copy and comments (`root.go:14`, `install.go:32`, `update.go:89,286`, `check_updates.go:125,139,311`, `shell_init.go:23`) to `shllai/tmux`.
  - Update `src/cmd/shll/install_test.go:432` dry-run preview assertion from `(sahil87/tmux)` to `(shllai/tmux)`.
  - Preserve legacy `sahil87/tap/*` Homebrew cleanup explanations in `update.go`, `uninstall.go`, `brew.go`, `direct.go`, and `doctor.go`.

### 4. Shell Scripts, CI Workflows, and `shll.ai` Pages Generator

- **`scripts/install.sh` (line 107):**
  ```sh
  base_url=${SHLL_RELEASE_BASE_URL:-https://github.com/shllai/shll-cli/releases/latest/download}
  ```
- **`scripts/link.sh` (line 17):**
  ```sh
  RELEASE_BASE="https://github.com/shllai/hexokit/releases/latest/download"
  ```
  *(Note: `scripts/link.sh` uses `RELEASE_BASE` on line 17; update the URL in place while preserving script structure and `main "$@"` tail.)*
- **`scripts/refresh-versions.sh` (line 9):**
  ```bash
  REPO="shllai/shll-cli"
  ```
- **`versions-policy.json` (line 5):**
  ```json
  "shll": { "notify": "patch", "envelope": "shll-cli", "formula": "shll" },
  ```
  This causes `site/build.mjs` (`uniqueReposFromPolicy` / `buildVersionsManifest`) to query `https://api.github.com/repos/shllai/shll-cli/releases/latest` directly while continuing to emit tool key `"shll"` with `"formula": "shll"` in `versions.json`.
- **`site/lib.mjs`:**
  - Line 17: `export const GITHUB_OWNER = 'shllai';`
  - Lines 430–433 (`renderSecurityTxt`):
    ```js
    'Contact: https://github.com/shllai/.github/security/advisories/new',
    ...
    'Policy: https://github.com/shllai/.github/blob/main/SECURITY.md',
    ```
  - Update comments referencing `sahil87/shll` → `shllai/shll-cli` and `hexokit-site` → `hexokit-website`.
- **`site/build.mjs` and `site/fixtures/shll-ai-paths.txt`:**
  - Update comments referencing `sahil87/shll` → `shllai/shll-cli`, `sahil87/<repo>` → `shllai/<repo>`, and `sahil87/hexokit-site` → `shllai/hexokit-website`.
- **`site/build.test.mjs`:**
  - Update `SAMPLE_RELEASES` (`'shll-cli'` key), `uniqueReposFromPolicy` assertions (`shll-cli` included, `shll` excluded), `renderSecurityTxt` assertions (`shllai/.github`), and mock GitHub API routes (`/repos/shllai/...`).
- **`.github/workflows/installer.yml` & `.github/workflows/pages.yml`:**
  - Update step/error text `sahil87/tmux` → `shllai/tmux` in `installer.yml` (lines 131, 144, 183, 197) and header comment `sahil87/shll` → `shllai/shll-cli` in `pages.yml` (line 3).

### 5. Embedded Standards, Docs, Operator Commands, and Project Context

- **`docs/site/standards/*.md` + synced `src/cmd/shll/standards/*.md`:**
  - `docs/site/standards/help-dump.md:5`: `sahil87/hexokit-site` → `shllai/hexokit-website`
  - `docs/site/standards/install-composition.md:12`: `sahil87/tmux` → `shllai/tmux` (**keep** line 14 `sahil87/tap/<tool>` legacy Homebrew cleanup untouched)
  - `docs/site/standards/principles.md:126`: `https://github.com/sahil87/shll` → `https://github.com/shllai/shll-cli` and `https://github.com/sahil87/hexokit-site/tree/main/docs/specs` → `https://github.com/shllai/hexokit-website/tree/main/docs/specs`
  - `docs/site/standards/readme-extraction.md:5,17`: `sahil87/hexokit-site` → `shllai/hexokit-website`, `raw.githubusercontent.com/sahil87/<repo>/main/…` → `raw.githubusercontent.com/shllai/<repo>/main/…`
  - `docs/site/standards/skill.md:19`: `https://github.com/sahil87/hexokit` → `https://github.com/shllai/hexokit`
  - `docs/site/standards/update.md:17`: **keep** `brew upgrade sahil87/tap/<formula>` untouched (legacy Cellar fallback).
  - Run `just sync-standards` (`./scripts/sync-standards.sh`) so `src/cmd/shll/standards/*.md` stays byte-identical to `docs/site/standards/*.md` (enforced by `TestStandardsEmbedMatchesCanonical`).
- **`README.md` and `docs/site/install.md`:**
  - `README.md`: update release/downloads/stars badges (`sahil87/shll` → `shllai/shll-cli`), `shll list` sample output URLs (`https://github.com/shllai/shll-cli` and `https://github.com/shllai/<tool>`), and footer toolkit links (`https://github.com/shllai/<tool>`). Conform to `docs/site/standards/readme-extraction.md` (H1 → blockquote → badges → prose).
  - `docs/site/install.md`: update `git clone https://github.com/sahil87/shll.git` (line 105) → `git clone https://github.com/shllai/shll-cli.git` and `[github.com/sahil87/shll](https://github.com/sahil87/shll)` (line 198) → `[github.com/shllai/shll-cli](https://github.com/shllai/shll-cli)`.
- **`.claude/commands/`:**
  - `.claude/commands/bulk-shll-fab-upgrade.md`: update `sahil87/hexokit-site` → `shllai/hexokit-website`, description `hexokit-site` → `hexokit-website`, and window example `<wt>-hexokit-website`.
  - `.claude/commands/bulk-shll-op.md`: update illustrative examples (`sahil87/*` → `shllai/*`, `sahil87/shll` → `shllai/shll-cli`).
- **`fab/project/context.md`:**
  - Line 7: update `sahil87/hexokit-site` → `shllai/hexokit-website` (and local path).
  - Line 31: update comment to reflect that `https://shll.ai/install` is the canonical curl|sh bootstrap (not a byte copy of `hexokit.com/install`).

### 6. Explicit Non-Goals / Binding Guardrails

- **Do NOT touch** `src/go.mod`, `src/telemetry/go.mod`, or Go `import "github.com/sahil87/shll/..."` paths (deferred to a separate coordinated phase).
- **Do NOT rename** `tapName = "sahil87/tap"` or any legacy `sahil87/tap/*` Homebrew cleanup / Cellar-fallback constants, tests, or legacy-cleanup docs.
- **Canonical URLs**: keep `https://shll.ai/install` and `https://shll.ai/link` everywhere (never `hexokit.com/install` or `hexokit.com/link`).

### 7. Verification & PR Evidence

- Run `just test` (covers `src/` and `src/telemetry/` Go test suites).
- Run `node --test site/build.test.mjs`.
- Run `shellcheck scripts/install.sh scripts/link.sh` (and `scripts/test-install-*.sh` if applicable).
- Run `just demo standards --before` (standards changed) and capture CLI stdout/help Before/After evidence via `just demo` for `shll list --json` / `shll --help` / `shll install --help` / `shll update --help` per `fab/project/context.md` § PR evidence and `docs/site/standards/pr-evidence.md`.

## Affected Memory

- `internal/releases`: (modify) Document `githubOwner = "shllai"` and bounded same-host redirect following (up to 3 hops) with cross-host and hop-limit fail-closed guarantees in `LatestTag()`.
- `internal/changelog`: (modify) Update GitHub owner to `shllai` for API paths and compare/releases URLs.
- `cli/commands`: (modify) Update `githubOrgBase` (`https://github.com/shllai/`) and `shllSelf.Repo` (`shll-cli`).
- `cli/list`: (modify) Update repo URL contract (`https://github.com/shllai/shll-cli` for `shll`, `https://github.com/shllai/<repo>` for roster tools).
- `cli/install`: (modify) Update managed tmux reference from `sahil87/tmux` to `shllai/tmux` (`tmuxPreviewRepo` and help copy).
- `cli/update`: (modify) Update managed tmux reference to `shllai/tmux` and self-update target repo to `shllai/shll-cli`.
- `cli/check-updates`: (modify) Update managed tmux reference to `shllai/tmux` and GitHub source owner to `shllai`.
- `cli/changelog`: (modify) Note `shll` self changelog targets `shllai/shll-cli`.
- `cli/standards-content`: (modify) Update canonical repo/site URLs in standards docs (`shllai/shll-cli`, `shllai/hexokit-website`, `shllai/tmux`, `shllai/hexokit`).
- `ci/install-bootstrap`: (modify) Update default release base URLs in `scripts/install.sh` (`shllai/shll-cli`) and `scripts/link.sh` (`shllai/hexokit`).
- `ci/pages-plumbing`: (modify) Update `GITHUB_OWNER` (`shllai`), `versions-policy.json` (`shll` envelope `shll-cli`, formula `shll`), `security.txt` (`shllai/.github`), and `scripts/refresh-versions.sh` (`shllai/shll-cli`).
- `operator/bulk-op-commands`: (modify) Update extra repo (`shllai/hexokit-website`) and `shllai/*` slug examples in `.claude/commands/bulk-shll-*.md`.

## Impact

- **Go packages**: `src/internal/releases`, `src/internal/changelog`, `src/internal/versions` (tests), `src/cmd/shll` (registry, CLI help/preview copy, embedded standards, unit tests).
- **Pages / Node build**: `versions-policy.json`, `site/lib.mjs`, `site/build.mjs`, `site/build.test.mjs`, `site/fixtures/shll-ai-paths.txt`.
- **Shell scripts & CI**: `scripts/install.sh`, `scripts/link.sh`, `scripts/refresh-versions.sh`, `.github/workflows/installer.yml`, `.github/workflows/pages.yml`.
- **Docs & Operator tooling**: `docs/site/standards/*.md`, `src/cmd/shll/standards/*.md`, `docs/site/install.md`, `README.md`, `fab/project/context.md`, `.claude/commands/bulk-shll-*.md`.
- **Downstream release dependency**: Unblocks user action **RS** (release `shll-cli v0.3.19` + re-bootstrap local machines) and `hexokit-website`'s daily `Refresh: Help` workflow.

## Open Questions

None — all design decisions and guardrails are fixed by the cross-repo migration plan (`26-12-18-shllai-org-migration.md`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Set `githubOwner = "shllai"` and `shllSelf.Repo = "shll-cli"` while keeping `shllTargetToken = "shll"` | Explicitly mandated by Plan Decisions & S1 Brief #1–2; CLI/target/binary name stays `shll` | S:95 R:85 A:100 D:100 |
| 2 | Certain | Allow `LatestTag()` to follow up to 3 same-host redirects before failing closed on cross-host redirects, non-3xx, hop exhaustion, or missing/malformed `/releases/tag/` | Explicitly mandated by Plan Decisions & S1 Brief #1; preserves zero API quota and fail-closed security | S:95 R:85 A:95 D:95 |
| 3 | Certain | Preserve `tapName = "sahil87/tap"` and all legacy `sahil87/tap/*` Homebrew cleanup/Cellar-fallback code, tests, and docs | Explicitly mandated by Plan Decisions & Rule #7 (`shllai/homebrew-tap` does not exist) | S:95 R:90 A:100 D:100 |
| 4 | Certain | Leave `src/go.mod`, `src/telemetry/go.mod`, and all Go `github.com/sahil87/shll/...` import paths untouched | Explicitly deferred by Plan Decisions, Rule #7, and S1 Brief #5 | S:95 R:95 A:100 D:100 |
| 5 | Certain | Keep `https://shll.ai/install` and `https://shll.ai/link` as canonical URLs everywhere and update `fab/project/context.md:31` accordingly | Explicitly mandated by Plan Decisions, Rule #7, and S1 Brief #5 | S:95 R:95 A:100 D:100 |
| 6 | Certain | Add `"envelope": "shll-cli", "formula": "shll"` to `"shll"` in `versions-policy.json` | Explicitly mandated by S1 Brief #4 and verified against `site/lib.mjs` `buildVersionsManifest()` | S:95 R:90 A:100 D:100 |
| 7 | Confident | Update `RELEASE_BASE` in `scripts/link.sh:17` in place to `https://github.com/shllai/hexokit/releases/latest/download` without renaming the variable | S1 Brief #4 calls it `HEXOKIT_RELEASE_BASE_URL` while the actual file uses `RELEASE_BASE`; updating the URL in place avoids breaking script internals | S:65 R:85 A:80 D:70 |
| 8 | Confident | Treat a `3xx` `Location` containing `/releases/tag/` as terminal (validate immediately, never follow as a redirect hop) and enforce same-host (`http`/`https`) before accepting or following any redirect | Consistent with `releases_test.go` malformed-tag expectations (1 hit, no retry) and Constitution Principle I security-first fail-closed design | S:70 R:80 A:80 D:75 |

8 assumptions (6 certain, 2 confident, 0 tentative, 0 unresolved).
