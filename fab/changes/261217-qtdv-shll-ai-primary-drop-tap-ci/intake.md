# Intake: Flip Primary Manifest URL to `shll.ai` & Drop Homebrew Tap CI (P2)

**Change**: 261217-qtdv-shll-ai-primary-drop-tap-ci
**Created**: 2026-12-17

## Origin

> Execute step P2 (Flip manifestURLDefault in src/internal/versions/versions.go to https://shll.ai/versions.json, update check_updates.go/update.go/uninstall.go + tests to shll.ai, remove Update Homebrew tap + .github/formula-template.rb from release.yml) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-shll-ai-plumbing-and-tap-retirement.md. Read the whole plan first (Decisions and Rules bind you), then implement only the P2 Brief.

Initiated as a one-shot invocation referencing the locked multi-repo plan `26-12-17-shll-ai-plumbing-and-tap-retirement.md` (Step **P2** of Wave 2, following **P1** `261217-lnig-shll-ai-pages-plumbing` and cutover gate **G1**). All architectural decisions in the plan's "Decisions Already Taken (Do Not Reopen at Intake)" section bind this change.

**Scope boundary (P2 only):** This change implements solely Step P2 in `sahil87/shll`. It does **not** touch `hexokit-site` (`W1`), `hexokit` (`H1`), the six sibling CLI repos (`T1`–`T6`), or `homebrew-tap` (`T7`). Cutting the next `shll` patch release tag and revoking the `HOMEBREW_TAP_TOKEN` GitHub repository secret are post-merge operator actions, not PR commits.

## Why

1. **Eliminate the wasted 404 primary probe on `shll check-updates` and `internal/releases` fallback**: `sahil87/shll` now directly owns and publishes `https://shll.ai/versions.json` via GitHub Pages (P1 + G1), and `hexokit-site` (W1) retires `https://hexokit.com/versions.json` (returning 404). Today `src/internal/versions/versions.go` probes `https://hexokit.com/versions.json` first and only falls back to `https://shll.ai/versions.json` after the first request fails — causing every `shll check-updates` run (and every GitHub API fallback in `internal/releases`) to pay a guaranteed 404 round-trip before hitting `shll.ai`.
2. **Align CLI help, farewell copy, and docs with the canonical `shll.ai` plumbing host**: User-facing strings in `check_updates.go`, `update.go`, `uninstall.go`, `docs/site/skill.md`, `README.md`, `docs/site/install.md`, and `docs/site/workflows.md` still advertise `hexokit.com/versions.json` and `hexokit.com/install`. Flipping them to `https://shll.ai/versions.json` and `https://shll.ai/install` removes dead references to `hexokit.com/versions.json` and points users directly to the canonical installer URL without relying on legacy forwarding shims.
3. **Retire Homebrew tap release pushes**: `shll v0.3.10+` installs and upgrades directly from GitHub Releases, and `sahil87/homebrew-tap` is permanently frozen at `Formula/shll.rb` `0.3.12` + `Formula/hexokit.rb` `3.44.0` as the migration bridge for legacy Homebrew users. Continuing to run `Update Homebrew tap` in `.github/workflows/release.yml` adds CI fragility and `HOMEBREW_TAP_TOKEN` secret-management overhead for zero value and would overwrite the frozen bridge formula on future `shll` releases.

## What Changes

### 1. Flip `src/internal/versions/versions.go` and update `versions_test.go`

- In `src/internal/versions/versions.go`:
  - Change `manifestURLDefault` to `"https://shll.ai/versions.json"`:
    ```go
    const manifestURLDefault = "https://shll.ai/versions.json"
    ```
  - Delete `const manifestURLFallback = "https://shll.ai/versions.json"`.
  - Change `manifestURLs` to a single-element slice:
    ```go
    var manifestURLs = []string{manifestURLDefault}
    ```
  - Keep `FetchManifest` iterating over `manifestURLs` and keep `SetTransportForTest(url string, client *http.Client) (restore func())` unchanged so the package test seam and multi-URL loop behavior remain intact.
  - Update doc comments in `src/internal/versions/versions.go` (package comment, `manifestURLDefault`, `manifestURLs`, `ErrUnavailable`, `FetchManifest`) to document `https://shll.ai/versions.json` as the sole production manifest URL (1 HTTPS GET per invocation, no `hexokit.com` probe).
- In `src/internal/versions/versions_test.go`:
  - Update `TestSetTransportForTest_CollapsesToSingleURL` so it no longer indexes `manifestURLs[1]` or references `manifestURLFallback` — assert `len(manifestURLs) == 1 && manifestURLs[0] == manifestURLDefault` (and verify restore matches `prev`, e.g. `slices.Equal(manifestURLs, prev)`).
  - Update the stale comment in `TestFetchManifest_PrimaryFailureFallsThrough` (replacing `during the shll.ai → hexokit.com cutover` with neutral seam-contract phrasing) while keeping the ordered-list fallback unit tests intact against injected multi-URL `manifestURLs` slices.
- Verified `src/internal/releases/`: `src/internal/releases/releases.go` delegates manifest fetches via `manifestFetcher = versions.FetchManifest` and contains no hardcoded `hexokit.com/versions.json` URL, so flipping `src/internal/versions/versions.go` automatically routes `internal/releases` fallback resolution to `https://shll.ai/versions.json`.

### 2. Update CLI help strings, farewell message, tests, and skill/doc copy to `shll.ai`

- **`src/cmd/shll/check_updates.go`**:
  - Update `sourceFlagUsage`:
    ```go
    sourceFlagUsage = "update-check backend: released (shll.ai versions manifest + notify policy; the default) or github (release tags, no notify policy)"
    ```
  - Update `Long` help text:
    ```text
      --source released   latest versions + notify policy from https://shll.ai/versions.json
                          (the default when the flag is omitted)
    ```
    (removing the old `(falls back to https://shll.ai/versions.json)` line).
  - Update the comment in `runCheckUpdates` above `versions.FetchManifest(ctx)` to describe one GET against `https://shll.ai/versions.json`.
- **`src/cmd/shll/check_updates_test.go`**:
  - Update the stale comment on `TestCheckUpdates_JSONResolvesHexokitFromLegacyManifestKey` (`// The shll.ai manifest also carries the legacy run-kit key: ...`).
- **`src/cmd/shll/update.go`**:
  - Update `Long` help text: replace `hexokit.com/versions.json` with `shll.ai/versions.json`.
- **`src/cmd/shll/uninstall.go`** & **`src/cmd/shll/uninstall_test.go`**:
  - Update `shllFarewellMsg`:
    ```go
    shllFarewellMsg = "shll has been uninstalled. Reinstall the toolkit with: curl -fsSL https://shll.ai/install | sh"
    ```
  - Update both test assertions in `src/cmd/shll/uninstall_test.go` (`TestUninstall_RemovesLegacyBrewSuite` / line ~105 and `TestUninstall_PrintsGuidanceInOrder` / line ~403) from `"curl -fsSL https://hexokit.com/install | sh"` to `"curl -fsSL https://shll.ai/install | sh"`.
- **`docs/site/skill.md`** & embedded **`src/cmd/shll/skill/skill.md`**:
  - Update the `shll check-updates` capability bullet from `hexokit.com versions manifest with notify policy` to `shll.ai versions manifest with notify policy`.
  - Run `./scripts/sync-standards.sh` so `src/cmd/shll/skill/skill.md` stays byte-identical to `docs/site/skill.md` (`TestShllSkillEmbedMatchesCanonical`).
- **`README.md`**, **`docs/site/install.md`**, and **`docs/site/workflows.md`**:
  - Update `hexokit.com/versions.json` references in `README.md` to `https://shll.ai/versions.json` (removing the stale "falling back to shll.ai's byte copy" note).
  - Update `curl -fsSL https://hexokit.com/install | sh` examples in `README.md`, `docs/site/install.md`, and `docs/site/workflows.md` to `curl -fsSL https://shll.ai/install | sh`.
  - Keep all `https://hexokit.com` website/docs/toolkit/commands links and `https://telemetry.hexokit.com` links untouched (per plan, `hexokit.com` remains the website and documentation domain).

### 3. Remove `Update Homebrew tap` from `.github/workflows/release.yml` & delete `.github/formula-template.rb`

- In `.github/workflows/release.yml`:
  - Remove the final `Update Homebrew tap` step (which references `secrets.HOMEBREW_TAP_TOKEN`, clones `sahil87/homebrew-tap`, renders `.github/formula-template.rb`, and pushes `Formula/shll.rb`).
  - Keep all other release steps (`Checkout`, `Create tag (manual dispatch)`, `setup-go`, `Extract version from tag`, `Cross-compile`, `Generate checksums`, `Determine release notes base tag`, `Create GitHub Release`) unchanged.
- Delete `.github/formula-template.rb`.

## Affected Memory

- `internal/versions`: (modify) Update manifest fetch URL contract from ordered `{hexokit.com, shll.ai}` two-host list to single production URL `https://shll.ai/versions.json` (`manifestURLDefault` only, `manifestURLFallback` removed).
- `cli/check-updates`: (modify) Update `--source released` manifest URL description and backend prose from `https://hexokit.com/versions.json` (+ `shll.ai` fallback) to `https://shll.ai/versions.json`.
- `cli/update`: (modify) Update GitHub API fallback prose from `hexokit.com/versions.json` to `shll.ai/versions.json`.
- `cli/uninstall`: (modify) Update post-removal reinstall command guidance from `https://hexokit.com/install` to `https://shll.ai/install`.
- `ci/release-workflow`: (modify) Remove step 8 (`Update Homebrew tap`), `.github/formula-template.rb` rendering, `HOMEBREW_TAP_TOKEN` usage, and outdated Homebrew tap push references; note that `sahil87/homebrew-tap` is frozen at `shll 0.3.12`.

## Impact

- **Go packages**: `src/internal/versions` (`versions.go`, `versions_test.go`), `src/cmd/shll` (`check_updates.go`, `check_updates_test.go`, `update.go`, `uninstall.go`, `uninstall_test.go`, `skill/skill.md`).
- **Docs & embedded skill**: `docs/site/skill.md`, `README.md`, `docs/site/install.md`, `docs/site/workflows.md`.
- **CI / Release**: `.github/workflows/release.yml`, removal of `.github/formula-template.rb`.
- **Constitution note**: `fab/project/constitution.md` Principle VI currently contains legacy wording ("updates `homebrew-tap`"); this change follows the locked plan decision in `26-12-17-shll-ai-plumbing-and-tap-retirement.md` retiring Homebrew tap CI across all 8 tool repos. Constitution amendments are kept separate unless explicitly requested.
- **Verification**: `just test` (both `src` and `src/telemetry` Go modules), `gofmt`, `go vet`, and `node --test site/build.test.mjs`. PR evidence for CLI help/output updates (`shll check-updates --help`, `shll update --help`, `shll uninstall` farewell message) per `docs/site/standards/pr-evidence.md`.

## Open Questions

None — all design and scoping decisions are locked by `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-shll-ai-plumbing-and-tap-retirement.md` (Decisions Already Taken & Step P2 Brief).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Flip `manifestURLDefault` to `https://shll.ai/versions.json`, remove `manifestURLFallback`, and set `manifestURLs = []string{manifestURLDefault}` while keeping the `manifestURLs` slice loop and `SetTransportForTest` signature intact | Explicitly specified verbatim in Step P2 item 1 of the locked plan; preserves the existing test seam without breaking `check_updates_test.go` | S:95 R:95 A:95 D:95 |
| 2 | Certain | Update CLI help and farewell strings in `check_updates.go`, `update.go`, `uninstall.go`, and test expectations in `versions_test.go`, `uninstall_test.go`, `check_updates_test.go` to `shll.ai` | Explicitly specified in Step P2 item 2 of the locked plan; verified `src/internal/releases/` delegates directly to `versions.FetchManifest` with no hardcoded URL | S:95 R:95 A:95 D:95 |
| 3 | Certain | Remove the `Update Homebrew tap` step from `.github/workflows/release.yml` and delete `.github/formula-template.rb`, superseding the legacy `homebrew-tap` wording in Constitution Principle VI without amending `constitution.md` in this PR | Explicitly mandated by Step P2 item 3 and the plan's locked "Homebrew tap CI retirement" decision; matches how `shll` direct-install changes left `constitution.md` untouched | S:95 R:90 A:90 D:95 |
| 4 | Certain | Also update `hexokit.com/versions.json` and `hexokit.com/install` references in `docs/site/skill.md` (synced to `src/cmd/shll/skill/skill.md`), `README.md`, `docs/site/install.md`, and `docs/site/workflows.md` to `shll.ai`, while leaving `hexokit.com` website/docs/telemetry URLs untouched | Consistent with the plan's "Client URL updates (`hexokit` + `shll`)" decision and prevents `README.md` and `shll skill shll` from advertising the retired `hexokit.com/versions.json` endpoint; trivially reversible | S:80 R:95 A:90 D:85 |
| 5 | Certain | Do not cut a git tag/release or delete the `HOMEBREW_TAP_TOKEN` GitHub secret inside this change PR; leave those as post-merge operator actions | Cutting a release tag and deleting repository secrets are post-merge release/admin steps per the plan's Operator Execution Rules | S:90 R:95 A:95 D:95 |

5 assumptions (5 certain, 0 confident, 0 tentative, 0 unresolved).
