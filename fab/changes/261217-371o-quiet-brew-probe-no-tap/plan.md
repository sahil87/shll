# Plan: Quiet Brew Probe When Tap Absent

**Change**: 261217-371o-quiet-brew-probe-no-tap
**Intake**: `intake.md`

## Requirements

### Design Decisions

#### Gate legacy Homebrew probes on `brew tap` with `HOMEBREW_NO_AUTO_UPDATE=1`
**Decision**: Probe tap presence once via `proc.RunCapturedEnv(ctx, []string{"HOMEBREW_NO_AUTO_UPDATE=1"}, "brew", "tap")` looking for an exact line equal to `sahil87/tap`, and skip all per-formula `brew list`/`brew uninstall` probes whenever `sahil87/tap` is not tapped or `brew` is absent.
**Why**: `brew tap` uses Homebrew's fast pure-Bash command path (~10 ms), triggers no Ruby startup or API download, captures stderr, and directly mirrors modern Homebrew's own requirement (Homebrew refuses to resolve `sahil87/tap/<name>` without that tap). Omitting `HOMEBREW_NO_INSTALL_FROM_API=1` is deliberate because modern Homebrew reacts to that variable by git-cloning the 1.5 GB `homebrew/core` tap.
**Rejected**: `brew list --formula --versions --full-name` (invalid usage — Homebrew rejects `--full-name` and `--versions` as mutually exclusive); passing `HOMEBREW_NO_INSTALL_FROM_API=1` (clones 1.5 GB `homebrew/core`); probing each `sahil87/tap/<name>` formula unconditionally (downloads API metadata and spams 8–24 "No available formula" stderr errors on fresh/non-tap hosts).
*Introduced by*: 261217-371o-quiet-brew-probe-no-tap

### Deprecated Requirements

#### `hasBrew` pre-check for legacy tap probes
**Reason**: Presence of the `brew` binary alone does not mean `sahil87/tap` is tapped; checking `brew --version` still caused every fresh macOS/Linux host with Homebrew installed to run 8–24 per-formula `brew list` probes against an untapped `sahil87/tap`.
**Migration**: Replaced by `checkLegacyBrewTap` / `hasLegacyBrewTap` / `newLegacyBrewTapChecker` in `src/cmd/shll/brew.go`, which handle missing `brew` (`proc.ErrNotFound`) and untapped `sahil87/tap` in one quiet `brew tap` call.

### Homebrew Legacy Probes: Quiet Fast-Path & Tap Guard

#### R1: Quiet Homebrew tap-presence probe and environment
`src/cmd/shll/brew.go` SHALL define a named `brewQuietEnv = []string{"HOMEBREW_NO_AUTO_UPDATE=1"}` (omitting `HOMEBREW_NO_INSTALL_FROM_API=1`) and provide `checkLegacyBrewTap(ctx) (bool, error)`, `hasLegacyBrewTap(ctx) bool`, and `newLegacyBrewTapChecker(ctx) func() bool` (per-invocation `sync.Once`, zero global state). `checkLegacyBrewTap` SHALL execute `brew tap` via `proc.RunCapturedEnv` with `brewQuietEnv`, returning `(false, nil)` when `brew` is missing (`proc.ErrNotFound`), `(false, err)` on non-zero exit or non-`ErrNotFound` transport failure, `(true, nil)` when a trimmed output line equals `tapName` (`sahil87/tap`), and `(false, nil)` otherwise.

- **GIVEN** `brew` is on `PATH` and `brew tap` exits 0 without a `sahil87/tap` line
- **WHEN** `checkLegacyBrewTap(ctx)` is called
- **THEN** it executes `brew tap` via `TransportCaptureAll` with `HOMEBREW_NO_AUTO_UPDATE=1`
- **AND** it returns `(false, nil)` with zero stderr leaked to the parent terminal

- **GIVEN** `brew` is not on `PATH` (`proc.ErrNotFound`)
- **WHEN** `checkLegacyBrewTap(ctx)` is called
- **THEN** it returns `(false, nil)`

- **GIVEN** `brew tap` exits non-zero (e.g. exit code 2) or returns a non-`ErrNotFound` transport error
- **WHEN** `checkLegacyBrewTap(ctx)` is called
- **THEN** it returns `(false, err)` with a non-nil error and `hasLegacyBrewTap(ctx)` degrades safely to `false`

#### R2: Quiet per-formula and trust probes
`probeInstalledVersion(ctx, formula)` SHALL invoke `brew list --formula --versions <formula>` via `proc.RunCapturedEnv` with `brewQuietEnv` (never `proc.Run`, so stderr never inherits the user terminal) and return `(true, parseBrewVersion(string(out)))` only when `runErr == nil && code == 0`, else `(false, "")`. `probeSuiteFormula`, `brewTrustAvailable`, and `brewTrustList` SHALL likewise pass `brewQuietEnv` via `proc.RunCapturedEnv`.

- **GIVEN** `brew list --formula --versions sahil87/tap/wt` exits 1 with an error message on stderr
- **WHEN** `probeInstalledVersion(ctx, "sahil87/tap/wt")` is called
- **THEN** it returns `(false, "")` using `TransportCaptureAll` with `HOMEBREW_NO_AUTO_UPDATE=1`
- **AND** nothing is written to the parent stderr

- **GIVEN** `brew list --formula --versions sahil87/tap/hexokit` exits 0 with `"hexokit 3.0.0\n"`
- **WHEN** `probeInstalledVersion(ctx, "sahil87/tap/hexokit")` is called
- **THEN** it returns `(true, "3.0.0")`

#### R3: Single-check fast-path in `shll update` and `cleanupLegacyBrewFormulas`
`runUpdateWithOptions` (`src/cmd/shll/update.go`) SHALL call `hasLegacyBrewTap(ctx)` once per invocation and gate `directOrLegacyBeforeVersion`, the `legacyCleanups` scan, and `cleanupLegacyBrewFormulas` on that boolean. `cleanupLegacyBrewFormulas` (`src/cmd/shll/direct.go`) SHALL guard on `len(formulas) == 0 || !hasLegacyBrewTap(ctx)` and invoke `brew uninstall --ignore-dependencies <formula>` with `brewQuietEnv` via `runStreamedChildEnv`.

- **GIVEN** `brew` is on `PATH` without `sahil87/tap` tapped
- **WHEN** `shll update` runs
- **THEN** `brew tap` is invoked exactly once with `TransportCaptureAll` and `HOMEBREW_NO_AUTO_UPDATE=1`
- **AND** zero `brew list` and zero `brew uninstall` subprocesses are spawned, and stderr contains no Homebrew errors

- **GIVEN** `brew` is on `PATH` with `sahil87/tap` tapped and legacy `sahil87/tap/wt` installed
- **WHEN** `shll update wt` (or `cleanupLegacyBrewFormulas`) runs
- **THEN** `sahil87/tap/wt` is detected and uninstalled via `brew uninstall --ignore-dependencies sahil87/tap/wt` with `HOMEBREW_NO_AUTO_UPDATE=1`

#### R4: Tap-gated fail-closed inventory in `installedTapFormulae` / `shll uninstall`
`installedTapFormulae(ctx, formulas)` (`src/cmd/shll/brew.go`) SHALL call `checkLegacyBrewTap(ctx)` before any per-formula probe: returning `(nil, err)` on error, `(map[string]string{}, nil)` immediately when `sahil87/tap` is not tapped (zero per-formula probes), and probing each formula when tapped. `runUninstall` (`src/cmd/shll/uninstall.go`) SHALL call `installedTapFormulae(ctx, suiteFormulae())` directly (removing its separate `hasBrew` pre-check) and run `brew uninstall` with `brewQuietEnv` via `runStreamedChildEnv`.

- **GIVEN** `brew` is on `PATH` without `sahil87/tap` tapped
- **WHEN** `shll uninstall` runs
- **THEN** `installedTapFormulae` returns an empty map after one `brew tap` check and invokes zero `brew list` or `brew uninstall` calls

- **GIVEN** `brew tap` fails with a non-zero exit code during `shll uninstall`
- **WHEN** `installedTapFormulae` runs
- **THEN** it returns a non-nil error and `shll uninstall` aborts before removing any files

#### R5: Lazy per-invocation tap check in `probeInstalledVersionAny` (`check-updates` and `changelog`)
`probeInstalledVersionAny` (`src/cmd/shll/direct.go`) SHALL gate its optional Homebrew fallback on a `hasLegacyTap func() bool` predicate (defaulting to `hasLegacyBrewTap(ctx)` when nil) instead of `hasBrew(ctx)`. `resolveCheckUpdates` (`src/cmd/shll/check_updates.go`) and `resolveChangelog` (`src/cmd/shll/changelog.go`) SHALL pass one `newLegacyBrewTapChecker(ctx)` per command invocation so non-tap hosts execute `brew tap` at most once (zero times when all tools resolve directly or on `PATH`) and execute zero per-formula `brew list` probes. Unused `hasBrew` SHALL be removed from `src/cmd/shll/brew.go`.

- **GIVEN** `brew` is on `PATH` without `sahil87/tap` tapped and no direct/PATH tools are installed
- **WHEN** `shll check-updates` or bare `shll changelog` runs
- **THEN** `brew tap` runs at most once across all concurrent target goroutines
- **AND** zero `brew list` subprocesses are invoked

## Tasks

### Phase 1: Core Implementation

- [x] T001 Add `brewQuietEnv`, `checkLegacyBrewTap`, `hasLegacyBrewTap`, `newLegacyBrewTapChecker`, quiet `probeInstalledVersion`/`probeSuiteFormula`/trust probes, tap-gated `installedTapFormulae`, and remove `hasBrew` in `src/cmd/shll/brew.go` <!-- R1, R2, R4, R5 -->
- [x] T002 Wire tap-presence fast-path and `brewQuietEnv` into `src/cmd/shll/update.go`, `src/cmd/shll/direct.go`, `src/cmd/shll/uninstall.go`, `src/cmd/shll/check_updates.go`, and `src/cmd/shll/changelog.go` <!-- R3, R4, R5 -->

### Phase 2: Tests & Verification

- [x] T003 Update existing legacy-Homebrew mock runners in `src/cmd/shll/direct_test.go`, `src/cmd/shll/update_test.go`, `src/cmd/shll/uninstall_test.go`, `src/cmd/shll/check_updates_test.go`, and `src/cmd/shll/changelog_test.go` to handle `brew tap` <!-- R1, R3, R4, R5 -->
- [x] T004 Add unit tests for (a) brew present without `sahil87/tap` fast-path (zero per-formula probes, empty stderr), (b) brew present with legacy `sahil87/tap` formulas detected/cleaned up quietly, and (c) `checkLegacyBrewTap` missing-brew and error handling across `src/cmd/shll/brew_test.go`, `src/cmd/shll/direct_test.go`, `src/cmd/shll/update_test.go`, `src/cmd/shll/uninstall_test.go`, `src/cmd/shll/check_updates_test.go`, and `src/cmd/shll/changelog_test.go` <!-- R1, R2, R3, R4, R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `checkLegacyBrewTap`, `hasLegacyBrewTap`, and `newLegacyBrewTapChecker` exist in `src/cmd/shll/brew.go`, run `brew tap` via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1` (without `HOMEBREW_NO_INSTALL_FROM_API=1`), and match `tapName` by trimmed line equality
- [x] A-002 R2: `probeInstalledVersion`, `probeSuiteFormula`, `brewTrustAvailable`, and `brewTrustList` run via `proc.RunCapturedEnv` with `brewQuietEnv`, never inheriting parent stderr
- [x] A-003 R3: `shll update` and `cleanupLegacyBrewFormulas` gate legacy Homebrew probes on `sahil87/tap` presence and pass `brewQuietEnv` to `brew uninstall`
- [x] A-004 R4: `installedTapFormulae` gates on `checkLegacyBrewTap` and `shll uninstall` passes `brewQuietEnv` to `brew uninstall`
- [x] A-005 R5: `probeInstalledVersionAny`, `resolveCheckUpdates`, and `resolveChangelog` use a per-invocation `newLegacyBrewTapChecker` instead of `hasBrew`

### Behavioral Correctness

- [x] A-006 R3: On a host with `brew` on `PATH` and `sahil87/tap` absent, `shll update` runs exactly 1 `brew tap` call, 0 `brew list` calls, 0 `brew uninstall` calls, and emits zero Homebrew stderr
- [x] A-007 R3: On a host with `brew` on `PATH` and `sahil87/tap` tapped with legacy formulas installed, legacy formulas are still detected for before-version/dry-run and uninstalled during cleanup

### Removal Verification

- [x] A-008 R5: Unused `hasBrew` function has been removed from `src/cmd/shll/brew.go` with zero remaining call sites

### Scenario Coverage

- [x] A-009 R1: Unit tests exercise `brew` present without `sahil87/tap`, `brew` present with `sahil87/tap`, and `brew` absent (`proc.ErrNotFound`) across `brew_test.go`, `direct_test.go`, `update_test.go`, `uninstall_test.go`, `check_updates_test.go`, and `changelog_test.go`

### Edge Cases & Error Handling

- [x] A-010 R4: Unit tests verify that `installedTapFormulae` fails closed when `brew tap` exits non-zero or returns a non-`ErrNotFound` error, while `hasLegacyBrewTap` degrades safely to `false`

### Code Quality

- [x] A-011 Pattern consistency: All subprocess invocations route through `internal/proc`, env vars/constants are named (no magic strings), and no state persists across command invocations (Constitutions I, II, III)
- [x] A-012 No unnecessary duplication: Tap-presence checking and `brewQuietEnv` are single-sourced in `src/cmd/shll/brew.go` and reused across all callers; all `go test ./...` tests pass

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change replaces `hasBrew` (already removed under Removal Verification) with `checkLegacyBrewTap` / `hasLegacyBrewTap` / `newLegacyBrewTapChecker` without making additional existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Add `hasLegacyTap func() bool` directly to `probeInstalledVersionAny` (defaulting to `hasLegacyBrewTap(ctx)` when nil) | Avoids an unused wrapper function while letting concurrent sweeps (`check-updates`, `changelog`) share one per-invocation `newLegacyBrewTapChecker`. | S:90 R:95 A:95 D:95 |
| 2 | Confident | Also pass `brewQuietEnv` to `brewTrustAvailable`, `brewTrustList`, and legacy `brew uninstall` calls | Consistent `HOMEBREW_NO_AUTO_UPDATE=1` across every remaining legacy brew subprocess in `shll`, preventing surprise auto-updates during `doctor`, `update` cleanup, or `uninstall`. | S:80 R:95 A:90 D:90 |

2 assumptions (1 certain, 1 confident, 0 tentative).
