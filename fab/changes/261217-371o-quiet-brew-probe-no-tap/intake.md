# Intake: Quiet Brew Probe When Tap Absent

**Change**: 261217-371o-quiet-brew-probe-no-tap
**Created**: 2026-12-17

## Origin

> Avoid Homebrew API download and "No available formula" error spam on fresh installs when sahil87/tap is not tapped. Observed live in hexokit-site refresh-help.yml (ubuntu-latest with Homebrew installed, no sahil87/tap) — same state as every fresh macOS user running curl -fsSL https://shll.ai/install | sh: Homebrew downloads API data and prints 10 "No available formula with the name sahil87/tap/<name>" errors. Root cause: src/cmd/shll/brew.go:134 probeInstalledVersion() calls proc.Run(ctx, "brew", "list", "--formula", "--versions", "sahil87/tap/<name>") once per tool in directOrLegacyBeforeVersion() and again in cleanupLegacyBrewFormulas() (direct.go:217), inheriting stderr and without HOMEBREW_NO_AUTO_UPDATE=1 / HOMEBREW_NO_INSTALL_FROM_API=1. Fix: Replace the 10 per-formula probes on fresh/non-tap machines with a single quiet check (e.g. probe once with proc.RunCapturedEnv + HOMEBREW_NO_AUTO_UPDATE=1 + HOMEBREW_NO_INSTALL_FROM_API=1, e.g. "brew list --formula --versions --full-name" or checking "brew tap" / Cellar first; keep stderr captured so brew never prints "No available formula" to the user terminal). If no sahil87/tap formulas are installed (or sahil87/tap is not tapped), skip per-formula brew list/uninstall probes completely (0 brew error spam, 0 API downloads). Add unit tests covering: (a) brew present without sahil87/tap -> silent fast-path, zero per-formula probes, (b) brew present with legacy sahil87/tap formulas -> detected and cleaned up as before. Run through /fab-fff.

Conversational confirmation & live-Homebrew findings:
- User shared a live screenshot of `shll update` on a Linux host with Homebrew installed and no `sahil87/tap` tapped, showing 8 consecutive `Error: No available formula with the name "sahil87/tap/<name>". This command requires the tap sahil87/tap.` blocks emitted from `update.go:321–330` right between `note: rk-desktop skipped` and `[1/8] shll (self)` (followed by another pass in `cleanupLegacyBrewFormulas`).
- User confirmed that `shll` is moving out of the Homebrew ecosystem and all remaining `brew` calls exist strictly as a legacy migration bridge for users upgrading from older `sahil87/tap` installs.
- Live verification against Homebrew 7.0.21 on this machine revealed two critical Homebrew constraints that shape the exact command/env:
  1. `HOMEBREW_NO_INSTALL_FROM_API=1` MUST NOT be set — on modern Homebrew, disabling the API causes Homebrew to git-clone the full 1.5 GB `homebrew/core` tap. Use `HOMEBREW_NO_AUTO_UPDATE=1` only.
  2. `brew list --formula --versions --full-name` is invalid (`Error: Invalid usage: Options --full-name and --versions are mutually exclusive.`).
  3. `HOMEBREW_NO_AUTO_UPDATE=1 brew tap` runs via Homebrew's fast pure-Bash command path (~10 ms), starts no Ruby interpreter, triggers no API download, and directly answers whether `sahil87/tap` is tapped (modern Homebrew refuses to resolve `sahil87/tap/<name>` without that tap anyway).

## Why

1. **Pain point**: Every fresh macOS/Linux user who already has Homebrew installed (without `sahil87/tap`), as well as CI runners like GitHub Actions `ubuntu-latest` (observed in `hexokit-site` `refresh-help.yml`) and direct-installed Linux hosts running `shll update`, gets hit with Homebrew API downloads and 8–24 noisy 4-line `Error: No available formula with the name "sahil87/tap/<name>". This command requires the tap sahil87/tap.` error blocks dumped straight to their terminal stderr.
2. **Consequence of not fixing**: Every `shll update` (including the converge pass inside `curl -fsSL https://shll.ai/install | sh`), `shll uninstall`, `shll check-updates`, and `shll changelog` appears broken to new users, adds multi-second latency per run from repeated Ruby `brew list` startups and API fetches, and pollutes CI logs.
3. **Why this approach over alternatives**:
   - `brew tap` with `HOMEBREW_NO_AUTO_UPDATE=1` via `proc.RunCapturedEnv` executes in ~10 ms (pure Bash path in Homebrew), never downloads API metadata, never clones `homebrew/core`, and captures both stdout and stderr.
   - Because `shll` is completely out of the Homebrew ecosystem except for legacy `sahil87/tap` migration/cleanup, checking tap presence once cleanly separates the 99% non-tap fast path (0 per-formula probes, 0 error spam, 0 API downloads) from the legacy-migration path (unchanged behavior for users who actually have `sahil87/tap` tapped).
   - Switching `probeInstalledVersion` itself from `proc.Run` (stderr inherited) to `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1` provides defense in depth so even on hosts where `sahil87/tap` IS tapped, a missing formula or brew warning never leaks to user stderr.

## What Changes

### 1. Quiet Homebrew environment & tap-presence probe (`src/cmd/shll/brew.go`)

- Add a named environment slice:
  ```go
  // brewQuietEnv suppresses Homebrew's automatic update check on read-only probes
  // and legacy cleanup calls. Intentionally omits HOMEBREW_NO_INSTALL_FROM_API=1
  // because modern Homebrew reacts to that flag by git-cloning homebrew/core (~1.5GB).
  var brewQuietEnv = []string{"HOMEBREW_NO_AUTO_UPDATE=1"}
  ```
- Add `checkLegacyBrewTap(ctx context.Context) (bool, error)`:
  - Invokes `proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, "tap")`.
  - If `errors.Is(runErr, proc.ErrNotFound)` → returns `(false, nil)` (Homebrew not installed).
  - If `runErr != nil` → returns `(false, fmt.Errorf(brewInventoryCommandErrorFmt, brewBinary+" tap", runErr))`.
  - If `code != 0` → returns `(false, inventoryExitError([]string{"tap"}, code, diagnostic))`.
  - If `code == 0` → scans newline-separated lines of stdout (each trimmed with `strings.TrimSpace`) and returns `(true, nil)` if any line equals `tapName` (`"sahil87/tap"`), else `(false, nil)`.
- Add `hasLegacyBrewTap(ctx context.Context) bool`:
  - Best-effort helper calling `checkLegacyBrewTap(ctx)` and returning `tapped && err == nil`.
- Add `newLegacyBrewTapChecker(ctx context.Context) func() bool`:
  - Per-invocation, concurrency-safe (`sync.Once`) lazy wrapper around `hasLegacyBrewTap(ctx)` — scoped strictly to one command invocation (no package-level state, honoring Constitution II).
- Update `probeInstalledVersion(ctx context.Context, formula string) (installed bool, version string)`:
  - Replace `proc.Run(ctx, brewBinary, "list", "--formula", "--versions", formula)` with `proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, "list", "--formula", "--versions", formula)`.
  - Return `(true, parseBrewVersion(string(out)))` only when `runErr == nil && code == 0`; otherwise `(false, "")`. Stderr is always captured and never leaked.
- Update `probeSuiteFormula(ctx, formula)` to call `proc.RunCapturedEnv(ctx, brewQuietEnv, brewBinary, args...)`.
- Update `installedTapFormulae(ctx, formulas)`:
  - Call `checkLegacyBrewTap(ctx)` first.
  - If `err != nil`, return `(nil, err)` (preserves `shll uninstall`'s fail-closed inventory check when Homebrew is broken/unreadable).
  - If `!tapped`, return `(map[string]string{}, nil)` immediately (zero per-formula probes).
- Update `brewTrustAvailable` and `brewTrustList` to use `proc.RunCapturedEnv(ctx, brewQuietEnv, ...)`.
- Remove now-unused `hasBrew(ctx)` once all callers migrate to `hasLegacyBrewTap` / `checkLegacyBrewTap`.

### 2. Gate legacy Homebrew probes across command callers

- **`src/cmd/shll/update.go`**:
  - Replace `brewPresent := hasBrew(ctx)` with `hasLegacyTap := hasLegacyBrewTap(ctx)` once near the start of `runUpdateWithOptions`.
  - Pass `hasLegacyTap` into `directOrLegacyBeforeVersion`, gate the `legacyCleanups` scan on `hasLegacyTap`, and gate `cleanupLegacyBrewFormulas` on `hasLegacyTap`.
  - On a machine with `brew` present and no `sahil87/tap`: `shll update` executes **1** `brew tap` call (quiet, captured, `HOMEBREW_NO_AUTO_UPDATE=1`) and **0** `brew list` / `brew uninstall` calls.
- **`src/cmd/shll/direct.go`**:
  - `cleanupLegacyBrewFormulas`: replace `!hasBrew(ctx)` guard with `!hasLegacyBrewTap(ctx)` so direct callers (and tests) also take the silent fast-path when `sahil87/tap` is not tapped; run `brew uninstall` via `runStreamedChildEnv(ctx, stdout, stderr, brewQuietEnv, brewBinary, "uninstall", "--ignore-dependencies", formula)`.
  - `probeInstalledVersionAny`: add a `hasLegacyTap func() bool` parameter (or internal helper `probeInstalledVersionAnyWithTap(ctx, home, t, hasLegacyTap)` with `probeInstalledVersionAny` delegating with `nil` → `hasLegacyBrewTap`), checking `hasLegacyTap()` instead of `hasBrew(ctx)` before calling `probeInstalledVersion`.
- **`src/cmd/shll/uninstall.go`**:
  - Remove the redundant `hasBrew(ctx)` pre-check and call `installedTapFormulae(ctx, suiteFormulae())` directly (which handles both absent `brew` and absent `sahil87/tap` via `checkLegacyBrewTap`, while preserving fail-closed error handling when `brew tap` or `brew list` fails).
  - Run `brew uninstall` via `runStreamedChildEnv(ctx, stdout, stderr, brewQuietEnv, argv...)`.
- **`src/cmd/shll/check_updates.go` & `src/cmd/shll/changelog.go`**:
  - Create one `hasLegacyTap := newLegacyBrewTapChecker(ctx)` per command run and pass it into `probeInstalledVersionAny`. When all tools resolve from `<shll-home>` or `PATH`, **0** brew calls occur; when any tool falls back to brew, `brew tap` runs **at most once** across all targets and skips per-formula `brew list` calls if `sahil87/tap` is absent.

### 3. Unit tests

- Update existing legacy-Homebrew test fakes in `direct_test.go`, `update_test.go`, `uninstall_test.go`, `check_updates_test.go`, and `changelog_test.go` so mocks simulating an existing `sahil87/tap` install also answer `brew tap` with `"sahil87/tap\n"`.
- Add dedicated unit tests covering:
  - **(a) Brew present without `sahil87/tap`**:
    - `checkLegacyBrewTap` / `hasLegacyBrewTap` with `brew tap` returning empty output or unrelated taps (e.g. `homebrew/cask\n`) → returns `false`, invokes `TransportCaptureAll` with `HOMEBREW_NO_AUTO_UPDATE=1`.
    - `shll update` with `brew` present and no `sahil87/tap` → silent fast-path, exactly 1 `brew tap` call, **0** `brew list` or `brew uninstall` calls, empty stderr.
    - `cleanupLegacyBrewFormulas` with `brew` present and no `sahil87/tap` → silent fast-path, 0 `brew list` / `brew uninstall` calls.
    - `shll uninstall` with `brew` present and no `sahil87/tap` → silent fast-path, 0 `brew list` / `brew uninstall` calls.
    - `shll check-updates` and `shll changelog` with `brew` present and no `sahil87/tap` → at most 1 `brew tap` call, 0 `brew list` calls.
  - **(b) Brew present with legacy `sahil87/tap` formulas**:
    - `shll update`, `cleanupLegacyBrewFormulas`, and `shll uninstall` detect legacy formulas and clean them up as before.
    - `probeInstalledVersion` uses `TransportCaptureAll` + `HOMEBREW_NO_AUTO_UPDATE=1` and returns `(false, "")` on non-zero exit code without leaking stderr.
  - **(c) Error & missing-brew edge cases**:
    - `checkLegacyBrewTap` returns `(false, nil)` on `proc.ErrNotFound`.
    - `installedTapFormulae` returns a descriptive error (fail-closed) when `brew tap` exits non-zero or errors.

## Affected Memory

- `cli/update`: (modify) Document single `brew tap` (`HOMEBREW_NO_AUTO_UPDATE=1`, captured stderr) fast-path gating legacy before-version, cleanup preview, and `cleanupLegacyBrewFormulas`.
- `cli/uninstall`: (modify) Document `installedTapFormulae` gating on `checkLegacyBrewTap` (`brew tap`) before per-formula probes.
- `cli/commands`: (modify) Update `brew.go` helper summary (`checkLegacyBrewTap`, `hasLegacyBrewTap`, `newLegacyBrewTapChecker`, `brewQuietEnv`, removal of `hasBrew`).
- `cli/check-updates`: (modify) Update brew fallback documentation from `hasBrew` to lazy per-invocation `sahil87/tap` check.
- `cli/changelog`: (modify) Update brew fallback documentation from `hasBrew` to lazy per-invocation `sahil87/tap` check.

## Impact

- Code files: `src/cmd/shll/brew.go`, `src/cmd/shll/direct.go`, `src/cmd/shll/update.go`, `src/cmd/shll/uninstall.go`, `src/cmd/shll/check_updates.go`, `src/cmd/shll/changelog.go`.
- Test files: `src/cmd/shll/brew_test.go`, `src/cmd/shll/direct_test.go`, `src/cmd/shll/update_test.go`, `src/cmd/shll/uninstall_test.go`, `src/cmd/shll/check_updates_test.go`, `src/cmd/shll/changelog_test.go`.
- No CLI flags, subcommands, exit codes, or external dependencies added or changed.
- All subprocess calls remain routed through `internal/proc` (Constitution I), stateless across invocations (Constitution II), shelling out to `brew` rather than parsing formula files (Constitution III).

## Open Questions

None.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `HOMEBREW_NO_AUTO_UPDATE=1` only (omit `HOMEBREW_NO_INSTALL_FROM_API=1`) | Verified live on Homebrew 7.0.21: `HOMEBREW_NO_INSTALL_FROM_API=1` triggers a 1.5 GB git clone of `homebrew/core`; `brew tap` with `HOMEBREW_NO_AUTO_UPDATE=1` completes in ~10 ms with zero API download. User approved this adjustment. | S:95 R:90 A:95 D:95 |
| 2 | Certain | Gate legacy brew probes via `brew tap` checking for `sahil87/tap` instead of `brew list --formula --versions --full-name` | Verified live on Homebrew 7.0.21: `--full-name` and `--versions` are mutually exclusive; modern Homebrew refuses to resolve `sahil87/tap/<name>` without the tap anyway; `brew tap` is pure Bash (~10 ms). User approved this design. | S:95 R:90 A:95 D:95 |
| 3 | Certain | Scope lazy `sync.Once` tap checker (`newLegacyBrewTapChecker`) strictly to a single command invocation | Honors Constitution II (no state persisted or cached between invocations) while keeping concurrent `check-updates`/`changelog` sweeps to at most one `brew tap` subprocess. | S:85 R:95 A:95 D:90 |
| 4 | Confident | Remove `hasBrew` once all call sites migrate to `checkLegacyBrewTap` / `hasLegacyBrewTap` | Every `hasBrew` caller in `src/cmd/shll/` exists solely to guard legacy `sahil87/tap` probes/cleanups; removing it avoids dead code while `checkLegacyBrewTap` handles `proc.ErrNotFound` directly. | S:80 R:90 A:90 D:85 |
| 5 | Confident | Preserve fail-closed inventory error in `installedTapFormulae` when `brew tap` fails with non-zero exit / non-ErrNotFound error | Matches `cli/uninstall` contract ("Unreadable Homebrew inventory aborts before any removal"), whereas absent brew (`proc.ErrNotFound`) and untapped `sahil87/tap` return an empty map cleanly. | S:80 R:85 A:90 D:85 |

5 assumptions (3 certain, 2 confident, 0 tentative, 0 unresolved).
