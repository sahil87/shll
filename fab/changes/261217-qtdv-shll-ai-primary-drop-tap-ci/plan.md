# Plan: Flip Primary Manifest URL to `shll.ai` & Drop Homebrew Tap CI (P2)

**Change**: 261217-qtdv-shll-ai-primary-drop-tap-ci
**Intake**: `intake.md`

## Requirements

### Internal: Versions Manifest Resolution

#### R1: Single `shll.ai` Manifest Primary URL
`src/internal/versions/versions.go` SHALL set `manifestURLDefault = "https://shll.ai/versions.json"`, remove `manifestURLFallback`, and set `manifestURLs = []string{manifestURLDefault}`. `FetchManifest` SHALL continue iterating over `manifestURLs` and `SetTransportForTest` SHALL keep its existing signature and restore contract. Doc comments in `versions.go` and tests in `src/internal/versions/versions_test.go` SHALL reflect the single production URL.

- **GIVEN** the production `manifestURLs` slice in `src/internal/versions/versions.go`
- **WHEN** `versions.FetchManifest` runs
- **THEN** it issues a single HTTPS GET to `https://shll.ai/versions.json` with no `hexokit.com` probe
- **AND** `TestSetTransportForTest_CollapsesToSingleURL` verifies `len(manifestURLs) == 1 && manifestURLs[0] == manifestURLDefault` after restore.

### CLI: Help, Farewell Copy & Skill Docs

#### R2: CLI Help and Farewell Strings Point to `shll.ai`
`src/cmd/shll/check_updates.go` (`sourceFlagUsage`, `Long`, and `runCheckUpdates` comment), `src/cmd/shll/update.go` (`Long`), and `src/cmd/shll/uninstall.go` (`shllFarewellMsg`) SHALL reference `https://shll.ai/versions.json` / `shll.ai/versions.json` and `https://shll.ai/install` rather than `hexokit.com/versions.json` and `hexokit.com/install`. Corresponding test assertions and comments in `src/cmd/shll/uninstall_test.go` and `src/cmd/shll/check_updates_test.go` SHALL be updated to match.

- **GIVEN** `shll check-updates --help`, `shll update --help`, and `shll uninstall` completion output
- **WHEN** a user or test inspects those surfaces
- **THEN** `check-updates --help` cites `https://shll.ai/versions.json` (with no `hexokit.com` primary/fallback note), `update --help` cites `shll.ai/versions.json`, and `uninstall` prints `curl -fsSL https://shll.ai/install | sh`.

#### R3: Embedded Skill and User Docs Align on `shll.ai` Plumbing URLs
`docs/site/skill.md` (synced byte-identically to `src/cmd/shll/skill/skill.md` via `scripts/sync-standards.sh`), `README.md`, `docs/site/install.md`, and `docs/site/workflows.md` SHALL update `hexokit.com/versions.json` and `curl -fsSL https://hexokit.com/install | sh` references to `shll.ai/versions.json` and `https://shll.ai/install`. Website, docs, commands, toolkit, and telemetry links (`https://hexokit.com/...`, `https://telemetry.hexokit.com`) SHALL remain unchanged.

- **GIVEN** `docs/site/skill.md`, `src/cmd/shll/skill/skill.md`, `README.md`, `docs/site/install.md`, and `docs/site/workflows.md`
- **WHEN** `go test ./...` runs and docs are audited
- **THEN** `TestShllSkillEmbedMatchesCanonical` passes, zero `hexokit.com/versions.json` or `hexokit.com/install` references remain in those files, and `hexokit.com` website/docs/telemetry links stay intact.

### CI: Release Workflow & Homebrew Tap Retirement

#### R4: Retire Homebrew Tap Push and Formula Template from Release CI
`.github/workflows/release.yml` SHALL remove the `Update Homebrew tap` step (and its `HOMEBREW_TAP_TOKEN` and `.github/formula-template.rb` references), and `.github/formula-template.rb` SHALL be deleted. All cross-compilation, checksum generation, release-notes base-tag detection, and GitHub Release creation steps SHALL remain intact.

- **GIVEN** `.github/workflows/release.yml` and `.github/`
- **WHEN** a `v*` tag push or `workflow_dispatch` triggers Release CI
- **THEN** the workflow builds all 4 platform tarballs, generates `checksums.txt`, and publishes the GitHub Release without cloning or pushing to `sahil87/homebrew-tap`
- **AND** `.github/formula-template.rb` no longer exists in the repository.

### Non-Goals

- Cutting the next `shll` patch release tag or deleting the `HOMEBREW_TAP_TOKEN` GitHub repository secret — post-merge operator actions.
- Modifying `fab/project/constitution.md` — Constitution amendments are handled separately from P2.
- Modifying `https://hexokit.com` website/docs/commands/toolkit links or `https://telemetry.hexokit.com` links — `hexokit.com` remains the website and docs host.

### Design Decisions

#### Single production manifest URL (`shll.ai`) while keeping the `manifestURLs` slice seam
**Decision**: Set `manifestURLDefault = "https://shll.ai/versions.json"` and `manifestURLs = []string{manifestURLDefault}` (removing `manifestURLFallback`), while retaining `FetchManifest`'s loop over `manifestURLs` and `SetTransportForTest`.
**Why**: Eliminates the guaranteed 404 probe against retired `hexokit.com/versions.json` (1 HTTPS GET per `check-updates` run instead of 2) without breaking `SetTransportForTest` consumers or removing the multi-URL fallback test seam if a future migration ever needs it.
**Rejected**: Collapsing `manifestURLs` to a scalar `manifestURL` string (unnecessary churn in tests and loses the clean ordered-list seam).
*Introduced by*: 261217-qtdv-shll-ai-primary-drop-tap-ci

#### Retire Homebrew tap CI while keeping `sahil87/homebrew-tap` frozen
**Decision**: Delete the `Update Homebrew tap` step from `.github/workflows/release.yml` and delete `.github/formula-template.rb`.
**Why**: `shll v0.3.10+` installs and upgrades directly from GitHub Releases and `sahil87/homebrew-tap` is already frozen at `shll 0.3.12` + `hexokit 3.44.0` as the permanent bridge for legacy Homebrew users; continuing to push formulas risks clobbering the bridge and maintains `HOMEBREW_TAP_TOKEN` for zero benefit.
**Rejected**: Gating the tap push behind a manual input flag (leaves dead formula template and secret overhead in CI).
*Introduced by*: 261217-qtdv-shll-ai-primary-drop-tap-ci

### Deprecated Requirements

#### Two-Host Production Manifest List (`hexokit.com` Primary + `shll.ai` Fallback)
**Reason**: `sahil87/shll` now directly owns and publishes `https://shll.ai/versions.json` via GitHub Pages (P1 + G1), and `hexokit-site` retires `https://hexokit.com/versions.json`.
**Migration**: `manifestURLDefault` points directly to `https://shll.ai/versions.json` as the sole production entry in `manifestURLs`.

#### Release-Time Homebrew Tap Push (`Formula/shll.rb`)
**Reason**: Direct GitHub Release installation replaces Homebrew distribution; `sahil87/homebrew-tap` is frozen at `shll 0.3.12`.
**Migration**: Users install and upgrade via `curl -fsSL https://shll.ai/install | sh` and `shll update`.

## Tasks

### Phase 2: Core Implementation

- [x] T001 Update `src/internal/versions/versions.go` (`manifestURLDefault = "https://shll.ai/versions.json"`, remove `manifestURLFallback`, `manifestURLs = []string{manifestURLDefault}`, doc comments) and `src/internal/versions/versions_test.go` (`TestSetTransportForTest_CollapsesToSingleURL` + stale cutover comment) <!-- R1 -->
- [x] T002 [P] Update CLI help strings, farewell message, and test expectations/comments in `src/cmd/shll/check_updates.go`, `src/cmd/shll/check_updates_test.go`, `src/cmd/shll/update.go`, `src/cmd/shll/uninstall.go`, and `src/cmd/shll/uninstall_test.go` to `shll.ai` <!-- R2 -->
- [x] T003 [P] Remove the `Update Homebrew tap` step from `.github/workflows/release.yml` and delete `.github/formula-template.rb` <!-- R4 -->

### Phase 4: Polish

- [x] T004 Update `docs/site/skill.md` (and sync `src/cmd/shll/skill/skill.md` via `./scripts/sync-standards.sh`), `README.md`, `docs/site/install.md`, and `docs/site/workflows.md` from `hexokit.com/{versions.json,install}` to `shll.ai/{versions.json,install}`, then run full verification (`just test`, `go vet`, `gofmt`, `node --test site/build.test.mjs`) <!-- R3 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/versions/versions.go` defines `manifestURLDefault = "https://shll.ai/versions.json"`, sets `manifestURLs = []string{manifestURLDefault}`, and has no `manifestURLFallback` constant or `hexokit.com` reference
- [x] A-002 R2: `src/cmd/shll/check_updates.go`, `src/cmd/shll/update.go`, and `src/cmd/shll/uninstall.go` reference `shll.ai/versions.json` and `https://shll.ai/install` with no `hexokit.com/versions.json` or `hexokit.com/install` strings
- [x] A-003 R3: `docs/site/skill.md` and synced `src/cmd/shll/skill/skill.md`, plus `README.md`, `docs/site/install.md`, and `docs/site/workflows.md`, use `shll.ai/versions.json` and `https://shll.ai/install` while preserving `hexokit.com` website/docs/telemetry URLs
- [x] A-004 R4: `.github/workflows/release.yml` builds and publishes the GitHub Release without any `Update Homebrew tap` step or `HOMEBREW_TAP_TOKEN` reference

### Behavioral Correctness

- [x] A-005 R1: `src/internal/versions/versions_test.go` passes `TestSetTransportForTest_CollapsesToSingleURL` asserting the single-element production `manifestURLs` (`manifestURLDefault`) and all manifest fetch tests pass
- [x] A-006 R2: `src/cmd/shll/uninstall_test.go` and `src/cmd/shll/check_updates_test.go` pass asserting `curl -fsSL https://shll.ai/install | sh` and manifest resolution behavior

### Removal Verification

- [x] A-007 R1: `manifestURLFallback` and `https://hexokit.com/versions.json` are completely removed from `src/`
- [x] A-008 R4: `.github/formula-template.rb` is deleted and no references to `formula-template.rb` or `homebrew-tap` remain in `.github/workflows/release.yml`

### Scenario Coverage

- [x] A-009 R3: `just test` (covering both `src` and `src/telemetry` Go modules, including `TestShllSkillEmbedMatchesCanonical`), `go vet`, and `node --test site/build.test.mjs` all pass cleanly

### Edge Cases & Error Handling

- [x] A-010 R1: `SetTransportForTest` restores the 1-element production `manifestURLs` slice cleanly without out-of-bounds indexing and `FetchManifest` still returns `ErrUnavailable` on non-200, malformed JSON, or unsupported schema

### Code Quality

- [x] A-011 Pattern consistency: Changes follow surrounding Go/YAML conventions, named constants (`manifestURLDefault`, `sourceFlagUsage`, `shllFarewellMsg`) are preserved without magic strings, and `gofmt -l .` in `src` reports no unformatted files
- [x] A-012 No unnecessary duplication: `internal/releases` continues delegating manifest resolution to `versions.FetchManifest` with no duplicated manifest URL constants

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Retain `manifestURLs` as a 1-element `[]string{manifestURLDefault}` slice and keep `FetchManifest`'s slice loop and multi-URL seam tests intact | Explicitly matches Step P2 item 1 (`manifestURLs = []string{manifestURLDefault}`) and keeps `SetTransportForTest` and existing fallback loop tests working without churn | S:95 R:95 A:95 D:95 |
| 2 | Certain | Keep `https://hexokit.com` website/docs/toolkit/commands links and `https://telemetry.hexokit.com` links untouched when updating `README.md` and `docs/site/` | Per the locked plan, `hexokit.com` remains the website and documentation domain; only distribution plumbing (`/versions.json`, `/install`, `/link`) moves to `shll.ai` | S:95 R:95 A:95 D:95 |

2 assumptions (2 certain, 0 confident, 0 tentative).
