# Plan: Managed Custom `sahil87/tmux` Distribution (`SH1`)

**Change**: `261216-ey4d-shll-managed-custom-tmux`
**Intake**: `intake.md`

## Requirements

### internal/releases: `sahil87/tmux` Release Source & Version Comparison

#### R1: Source managed `tmux` from `sahil87/tmux` GitHub Releases with dynamic `{version}` tarball naming and fallback
`internal/releases` MUST configure `TmuxSpec()` to resolve from `sahil87/tmux` (`Repo: "tmux"`, `Tag: ""`) via `/releases/latest`, substituting `{version}`, `{os}`, and `{arch}` into `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"` using `PlatformVersionTarball`. When GitHub Releases API resolution fails and `versions.json` lacks a `tmux` entry, `ResolveRelease` MUST fall back to `FallbackTag: "v3.8a-hk1"` / `FallbackVersion: "3.8a-hk1"` direct download URLs with fail-closed `checksums.txt` SHA256 verification.

- **GIVEN** `sahil87/tmux`'s `/releases/latest` endpoint returns tag `v3.8a-hk2` with asset `tmux-3.8a-hk2-linux-amd64.tar.gz` and a SHA256 digest
- **WHEN** `releases.ResolveRelease(ctx, releases.TmuxSpec())` runs on `linux/amd64`
- **THEN** it resolves `Version: "3.8a-hk2"`, `Tag: "v3.8a-hk2"`, `TarballName: "tmux-3.8a-hk2-linux-amd64.tar.gz"`, and verifies the digest before extraction

- **GIVEN** GitHub Releases API returns HTTP 403 rate-limit and `versions.json` has no `tmux` entry
- **WHEN** `releases.ResolveRelease(ctx, releases.TmuxSpec())` runs on `linux/amd64`
- **THEN** it falls back to `https://github.com/sahil87/tmux/releases/download/v3.8a-hk1/tmux-3.8a-hk1-linux-amd64.tar.gz` and verifies SHA256 fail-closed against `checksums.txt`

#### R2: Tmux-aware version comparison supporting upstream letters and `-hkN` suffixes
`internal/releases` SHALL expose `CompareTmuxVersion(a, b string) int` (returning `-1`, `0`, or `+1`) comparing `<major>.<minor><letter>[-hk<N>]` numerically by major, minor, upstream letter suffix, and optional `-hkN` patch integer (`0` when absent), while `ParseTmuxVersion`, `TmuxVersionMeetsFloor`, and `TmuxSocketVersionMeetsFloor` MUST accept `-hkN`-suffixed versions (e.g. `3.8a-hk1`) as satisfying `>= 3.8`.

- **GIVEN** version strings `"3.8"`, `"3.8a"`, `"3.8a-hk1"`, `"3.8a-hk2"`, `"3.8a-hk10"`, `"3.8b-hk1"`, `"3.9-hk1"`
- **WHEN** `CompareTmuxVersion` compares adjacent pairs and equal versions
- **THEN** strict ordering `3.8 < 3.8a < 3.8a-hk1 < 3.8a-hk2 < 3.8a-hk10 < 3.8b-hk1 < 3.9-hk1` holds and equal pairs return `0`
- **AND** `TmuxVersionMeetsFloor("tmux 3.8a-hk1\n")` returns `("3.8a-hk1", true)`

### cli/direct: Managed-First `tmux` Probing & Isolated `hexokit_features` Probe

#### R3: Prefer managed `tmux` over system `PATH` `tmux` and probe `#{hexokit_features}` safely
`probeTmuxStatus(ctx, home)` in `src/cmd/shll/direct.go` MUST check `<home>/libexec/tmux/current/tmux` BEFORE non-managed `PATH` `tmux`, setting `Managed: true`, `ManagedVersion`, `Source: "shll-managed"`, and probing `HexokitFeatures` via `probeTmuxFeatures`. `probeTmuxFeatures(ctx, binPath)` MUST execute exclusively through `internal/proc` (Constitution I) with an explicit argument slice targeting an isolated temporary socket (`-S <tmpDir>/probe.sock -f /dev/null start-server ; display-message -p #{hexokit_features} ; kill-server`), scrubbed `TMUX`/`TMUX_PANE` env, bounded timeout (`versionTimeout`), and `defer os.RemoveAll(tmpDir)`, degrading to `nil` on error or empty output (Constitution V).

- **GIVEN** both stock `/usr/bin/tmux` (`3.8a`) and managed `<home>/libexec/tmux/3.8a-hk1/tmux` exist
- **WHEN** `probeTmuxStatus(ctx, home)` runs
- **THEN** it returns `Managed: true`, `Source: "shll-managed"`, `Version: "3.8a-hk1"`, and `HexokitFeatures: ["option-notify", "no-target", "no-pty"]`

- **GIVEN** only stock `/usr/bin/tmux` (`3.8a`) exists (no managed `tmux`)
- **WHEN** `probeTmuxStatus(ctx, home)` runs
- **THEN** it returns `Managed: false`, `Source: "system"`, `Version: "3.8a"`, `MeetsFloor: true`, and `HexokitFeatures: nil` with zero leftover probe socket files

### cli/install: Unconditional Managed `sahil87/tmux` Provisioning

#### R4: Install `sahil87/tmux` unconditionally in `shll install`
`shll install` MUST install `sahil87/tmux` into `<home>/libexec/tmux/<ver>/` + atomic `current` symlink + `bin/tmux` whenever `!tmuxSt.Managed`, even when a stock system `tmux >= 3.8` exists on `PATH`. When managed `tmux` is already installed and no roster tools are missing, `shll install` MUST remain idempotent (`All shll tools already installed.`). Dry-run preview MUST display the `sahil87/tmux` tarball.

- **GIVEN** stock `/usr/bin/tmux` reports `tmux 3.8a` and `<home>/libexec/tmux/current` does not exist
- **WHEN** `shll install` runs
- **THEN** it downloads, SHA256-verifies, and atomically installs `sahil87/tmux` into `<home>/libexec/tmux/<ver>/` + `current` + `bin/tmux`

- **GIVEN** managed `<home>/libexec/tmux/3.8a-hk1/tmux` and all roster tools are already installed
- **WHEN** `shll install` runs
- **THEN** it downloads nothing and prints `All shll tools already installed.`

### cli/update: Managed `sahil87/tmux` Installation & Upgrades

#### R5: Install and upgrade managed `sahil87/tmux` in `shll update`
Whole-roster `shll update` (no positional args) MUST always resolve `releases.TmuxSpec()` alongside the roster. It MUST swap managed `tmux` whenever `!tmuxSt.Managed` (unconditional install over stock `tmux >= 3.8` or missing `tmux`) OR `releases.CompareTmuxVersion(resolved.Version, beforeVer) > 0` (upgrading e.g. `3.8a` → `3.8a-hk1` or `3.8a-hk1` → `3.8a-hk2`), and MUST skip the swap when already at the latest version. Targeted `shll update hexokit` crossing a major version boundary MUST also ensure managed `sahil87/tmux` is installed/up-to-date. The `--allow-major` refusal guard MUST remain scoped to `hexokitMajorCrossing || (tmuxInSwaps && len(oldTmuxServers) > 0)` (live `< 3.8` servers).

- **GIVEN** only stock system `tmux 3.8a` is installed, no live `< 3.8` tmux servers exist, and `sahil87/tmux` latest is `v3.8a-hk1`
- **WHEN** `shll update` runs without `--allow-major`
- **THEN** it installs managed `tmux 3.8a-hk1` into `<home>/libexec/tmux/3.8a-hk1/` + `current` + `bin/tmux` without refusing

- **GIVEN** managed `tmux` is at `3.8a-hk1` and `sahil87/tmux` latest is `v3.8a-hk2`
- **WHEN** `shll update` runs
- **THEN** it atomically upgrades managed `tmux` to `3.8a-hk2` and prunes the old version dir

- **GIVEN** managed `tmux` is already at `3.8a-hk1` and `sahil87/tmux` latest is `v3.8a-hk1`
- **WHEN** `shll update` runs
- **THEN** `tmux` is not swapped (no download)

### cli/doctor: Surface `tmux` Source & `hexokit_features`

#### R6: Report managed `tmux` version, source, and `hexokit_features` in `shll doctor`
`shll doctor` MUST add an additive `HexokitFeatures []string` field (`json:"hexokit_features,omitempty"`) to `doctorResult`, populate it on the `tmux` row from `probeTmuxStatus`, render text detail on an `OK` `tmux` row as `<source> (hexokit_features: <comma-joined>)` when features are non-empty or `<source>` when empty, and preserve `OK` status (exit 0) for stock system `tmux >= 3.8` without features and `FAIL` status (exit 1) for missing or `< 3.8` `tmux`.

- **GIVEN** managed `tmux 3.8a-hk1` reports `hexokit_features` = `option-notify,no-target,no-pty`
- **WHEN** `shll doctor` and `shll doctor --json` run
- **THEN** text output prints `shll-managed (hexokit_features: option-notify,no-target,no-pty)` on the `tmux` row
- **AND** JSON output emits `"source": "shll-managed"` and `"hexokit_features": ["option-notify", "no-target", "no-pty"]`

- **GIVEN** stock system `tmux 3.8a` reports empty `#{hexokit_features}`
- **WHEN** `shll doctor` and `shll doctor --json` run
- **THEN** text output prints `OK`, `3.8a`, and `system` (no parenthesized features), JSON omits `hexokit_features`, and exit code is 0

### ci & standards: Retire `shll`-Side `tmux-build` Workflow & Update Standards/E2E

#### R7: Remove obsolete `shll` tmux-build workflow/scripts and sync standards & installer CI
`sahil87/shll` MUST remove `.github/workflows/tmux-build.yml`, `scripts/build-tmux-linux.sh`, `scripts/build-tmux-darwin.sh`, `scripts/tmux-deps.sh`, and `scripts/test-tmux-build.sh`. `.github/workflows/installer.yml` MUST assert managed `sahil87/tmux` (`/shll/bin/tmux`, `tmux 3.8a-hk`, `shll-managed`, `option-notify,no-target,no-pty`). `docs/site/standards/install-composition.md` and its embedded byte-identical copy `src/cmd/shll/standards/install-composition.md` MUST document unconditional managed `sahil87/tmux` installation and upgrades.

- **GIVEN** the repository after SH1
- **WHEN** checking `.github/workflows/` and `scripts/`
- **THEN** `tmux-build.yml`, `build-tmux-linux.sh`, `build-tmux-darwin.sh`, `tmux-deps.sh`, and `test-tmux-build.sh` no longer exist
- **AND** `standards_test.go` passes confirming `docs/site/standards/install-composition.md` and `src/cmd/shll/standards/install-composition.md` are byte-identical

### Design Decisions

#### Source managed `tmux` from `sahil87/tmux` `/releases/latest` with `v3.8a-hk1` fallback
**Decision**: Configure `releases.TmuxSpec()` with `Repo: "tmux"`, `Tag: ""`, `FallbackTag: "v3.8a-hk1"`, `FallbackVersion: "3.8a-hk1"`, and `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"`.
**Why**: Allows `shll update` to pick up newer `sahil87/tmux` patch releases (`v3.8a-hk2`, `v3.9-hk1`) automatically while still installing `v3.8a-hk1` with fail-closed `checksums.txt` SHA256 verification when GitHub API is rate-limited and `versions.json` does not list `tmux`.
**Rejected**: Pinning `Tag: "v3.8a-hk1"` (prevents automatic `shll update` upgrades when `sahil87/tmux` cuts newer releases) or keeping `tmux-build.yml` inside `sahil87/shll` (duplicates the fork's release CI and pollutes `sahil87/shll` releases).
*Introduced by*: 261216-ey4d-shll-managed-custom-tmux

#### Isolated temp-socket probe for `#{hexokit_features}`
**Decision**: Probe `#{hexokit_features}` via `internal/proc` using `tmux -S <tmpDir>/probe.sock -f /dev/null start-server ; display-message -p #{hexokit_features} ; kill-server` with `TMUX`/`TMUX_PANE` scrubbed and `defer os.RemoveAll(tmpDir)`.
**Why**: `tmux display-message -p` requires a tmux server; an ephemeral `-S` socket inside `os.MkdirTemp` works when no server is running, never touches live user or `rk-daemon` servers, and leaves zero socket residue in `/tmp/tmux-<uid>/`.
**Rejected**: Using `-L <name>` (leaves stale socket entries in `/tmp/tmux-<uid>/`), connecting to an existing server (fails when no server is running or queries the wrong binary's server), or inferring features solely from `-V` string matching (violates Constitution III — probe capabilities from the binary rather than hardcoding version tables).
*Introduced by*: 261216-ey4d-shll-managed-custom-tmux

### Deprecated Requirements

#### Reusing stock system `tmux >= 3.8` without installing managed `tmux`
**Reason**: Stock Homebrew/apt `tmux 3.8a` lacks `sahil87/tmux`'s `hexokit_features` (`option-notify`, `no-target`, `no-pty`), leaving hosts on 12-second polling and PTY workarounds.
**Migration**: `shll install` and `shll update` install `sahil87/tmux` unconditionally into `<shll-home>/libexec/tmux/current/tmux` + `bin/tmux`; `shll doctor` still reports stock system `tmux >= 3.8` as `OK` (`source: "system"`) for graceful degradation on hosts before running `shll install`.

#### Hosting `tmux-v*` static builds inside `sahil87/shll`
**Reason**: `sahil87/tmux` now owns the 4-platform static build and GitHub Release workflow (`v3.8a-hk1`+).
**Migration**: Managed `tmux` downloads directly from `sahil87/tmux` GitHub Releases.

## Tasks

### Phase 1: Release Engine (`src/internal/releases/`)

- [x] T001 Update `src/internal/releases/tmux.go`, `src/internal/releases/releases.go`, `src/internal/releases/tmux_test.go`, and `src/internal/releases/releases_test.go` to point `TmuxSpec()` at `sahil87/tmux` `/releases/latest` with `FallbackTag: "v3.8a-hk1"` / `FallbackVersion: "3.8a-hk1"`, add `PlatformVersionTarball` supporting `{version}` in `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"`, add `CompareTmuxVersion`, and cover with unit tests <!-- R1 --> <!-- R2 -->

### Phase 2: Managed-First Probing & Unconditional Install/Update (`src/cmd/shll/`)

- [x] T002 Update `src/cmd/shll/direct.go` and `src/cmd/shll/direct_test.go` so `probeTmuxStatus` checks `<home>/libexec/tmux/current/tmux` before system `PATH` `tmux`, carries `Managed`/`ManagedVersion`/`HexokitFeatures`, and adds `probeTmuxFeatures` via `internal/proc` with an isolated `-S <tmpDir>/probe.sock` invocation and scrubbed `TMUX`/`TMUX_PANE` env <!-- R3 -->
- [x] T003 Update `src/cmd/shll/install.go`, `src/cmd/shll/root.go`, and `src/cmd/shll/install_test.go` to install `sahil87/tmux` unconditionally when `!tmuxSt.Managed`, update dry-run preview/help copy, and update the fake release server and unit tests <!-- R4 -->
- [x] T004 Update `src/cmd/shll/update.go` and `src/cmd/shll/update_test.go` to always resolve `sahil87/tmux` in whole-roster `shll update` (and targeted major `hexokit` updates), install unconditionally when `!tmuxSt.Managed`, upgrade using `releases.CompareTmuxVersion`, preserve the `--allow-major` guard for live `< 3.8` servers, and add unit tests <!-- R5 -->

### Phase 3: Doctor Output (`src/cmd/shll/`)

- [x] T005 Update `src/cmd/shll/doctor.go` and `src/cmd/shll/doctor_test.go` to add `HexokitFeatures []string` (`json:"hexokit_features,omitempty"`) to `doctorResult`, populate it in `evaluateTmux`, render `<source> (hexokit_features: ...)` in `renderDoctorText` when present, update help text, and add text/JSON/precedence unit tests <!-- R6 -->

### Phase 4: CI Cleanup, Installer E2E & Standards Sync

- [x] T006 [P] Remove `.github/workflows/tmux-build.yml`, `scripts/build-tmux-linux.sh`, `scripts/build-tmux-darwin.sh`, `scripts/tmux-deps.sh`, and `scripts/test-tmux-build.sh`; update `.github/workflows/installer.yml` assertions for managed `sahil87/tmux` + `hexokit_features`; update `docs/site/standards/install-composition.md` and byte-identical `src/cmd/shll/standards/install-composition.md`; verify `go test -race ./...` across `src` and `src/telemetry` <!-- R7 -->

## Execution Order

- T001 blocks T002, T003, T004, T005 (shared `releases` constants, `TmuxSpec`, `PlatformVersionTarball`, `CompareTmuxVersion`)
- T002 blocks T003, T004, T005 (`tmuxStatus` fields `Managed`, `ManagedVersion`, `HexokitFeatures` and managed-first `probeTmuxStatus`)
- T006 is independent of T002–T005 and runs final full-repo `go test -race ./...` verification after all edits

## Acceptance

### Functional Completeness

- [x] A-001 R1: `releases.TmuxSpec()` targets `sahil87/tmux` `/releases/latest` with `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"`, `PlatformVersionTarball` substitutes `{version}`/`{os}`/`{arch}`, and GitHub API failure falls back to `v3.8a-hk1` / `3.8a-hk1` with fail-closed `checksums.txt` SHA256 verification
- [x] A-002 R2: `releases.CompareTmuxVersion` orders `<major>.<minor><letter>[-hk<N>]` accurately (`3.8 < 3.8a < 3.8a-hk1 < 3.8a-hk2 < 3.8a-hk10 < 3.8b-hk1 < 3.9-hk1`) and `ParseTmuxVersion`/`TmuxVersionMeetsFloor`/`TmuxSocketVersionMeetsFloor` accept `-hkN` versions
- [x] A-003 R3: `probeTmuxStatus` checks managed `<home>/libexec/tmux/current/tmux` before system `PATH` `tmux` and probes `#{hexokit_features}` via `internal/proc` using an isolated temp socket (`-S <tmpDir>/probe.sock`, scrubbed `TMUX`/`TMUX_PANE`, cleaned up via `defer os.RemoveAll`)
- [x] A-004 R4: `shll install` installs `sahil87/tmux` unconditionally into `libexec/tmux/<ver>/` + `current` + `bin/tmux` when `!tmuxSt.Managed`, even when stock system `tmux >= 3.8` is on `PATH`, and stays idempotent when already managed
- [x] A-005 R5: Whole-roster `shll update` (and targeted major `hexokit` update) installs `sahil87/tmux` when unmanaged, upgrades managed `tmux` via `CompareTmuxVersion` when a newer `sahil87/tmux` release exists, skips swap when already up to date, and keeps the `--allow-major` guard scoped to live `< 3.8` servers and `hexokit` major crossings
- [x] A-006 R6: `shll doctor` renders `<source> (hexokit_features: option-notify,no-target,no-pty)` in text mode and `"hexokit_features": ["option-notify", "no-target", "no-pty"]` in `--json` mode when features are present, and omits features while keeping `OK` (exit 0) for stock system `tmux >= 3.8`
- [x] A-007 R7: `.github/workflows/installer.yml` asserts managed `sahil87/tmux` + `hexokit_features`, and `docs/site/standards/install-composition.md` matches `src/cmd/shll/standards/install-composition.md` byte-for-byte with updated unconditional `sahil87/tmux` prose

### Behavioral Correctness

- [x] A-008 R4: Stock system `tmux >= 3.8` no longer suppresses managed `tmux` installation during `shll install` or `shll update`
- [x] A-009 R5: Upgrading from `3.8a` to `3.8a-hk1` or from `3.8a-hk1` to `3.8a-hk2` triggers an atomic swap in `shll update` (unlike `changelog.CompareVer` which compared them as equal)
- [x] A-010 R3: When both managed `tmux` and stock system `tmux >= 3.8` exist, `probeTmuxStatus` and `shll doctor` report `shll-managed` (not `system`)

### Removal Verification

- [x] A-011 R7: `.github/workflows/tmux-build.yml`, `scripts/build-tmux-linux.sh`, `scripts/build-tmux-darwin.sh`, `scripts/tmux-deps.sh`, and `scripts/test-tmux-build.sh` are deleted and no live code or workflow references `tmux-v3.8a` or `tmux-build.yml`

### Scenario Coverage

- [x] A-012 R1: Unit tests exercise `ResolveRelease` for `sahil87/tmux` `/releases/latest` (including `v3.8a-hk1` and `v3.8a-hk2`) and API-failure fallback to `v3.8a-hk1` + `checksums.txt`
- [x] A-013 R4: Unit tests in `install_test.go` verify unconditional managed `tmux` install over stock system `tmux 3.8a` and idempotent re-run when already managed
- [x] A-014 R5: Unit tests in `update_test.go` verify unconditional install over stock `3.8a` without `--allow-major`, upgrade `3.8a` → `3.8a-hk1` and `3.8a-hk1` → `3.8a-hk2`, up-to-date no-op, and `--allow-major` refusal when live `< 3.8` servers exist
- [x] A-015 R6: Unit tests in `doctor_test.go` verify text and JSON rendering for managed `tmux` with `hexokit_features`, managed precedence over system `tmux`, and stock system `tmux 3.8a` without features

### Edge Cases & Error Handling

- [x] A-016 R3: `probeTmuxFeatures` degrades gracefully to `nil` on subprocess failure, non-zero exit, timeout, or empty output without failing `shll doctor` or leaving temp socket files behind
- [x] A-017 R1: Missing or mismatched SHA256 digest during `sahil87/tmux` download fails closed without mutating `libexec/tmux/current` or `bin/tmux`

### Code Quality

- [x] A-018 Pattern consistency: New code follows naming, error-handling, and structural patterns of `internal/releases` and `cmd/shll`, with `gofmt` clean and `go vet ./...` + `go test -race ./...` green in both `src` and `src/telemetry`
- [x] A-019 No unnecessary duplication: Existing `internal/proc`, `internal/releases` layout/extraction/verification, and `doctor.go` rendering helpers are reused without duplication
- [x] A-020 Named constants: Repo slug, fallback tag/version, tarball pattern, and doctor detail strings use named constants (no magic strings or hardcoded `/opt/homebrew`/`/usr/local` paths)
- [x] A-021 Focused functions: New/edited functions stay concise and single-purpose without god functions (>50 lines without clear reason)

### Security

- [x] A-022 R3: All new subprocess calls (`probeTmuxFeatures`) route exclusively through `internal/proc` using `exec.CommandContext` with explicit argument slices and bounded timeouts — zero raw `os/exec` or shell strings in `src/cmd/shll/`, and zero `net/http` imports in `src/cmd/shll/` (`TestCmdShllNoNetHTTP` passes)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/internal/releases/releases.go:146-147` (`ToolSpec.Tag`, `ToolSpec.Version`, plus their branches at `240-247`, `280-282`, and `300-302`) — originally introduced solely for `TmuxSpec()`'s pinned `tmux-v3.8a` tag; now that `TmuxSpec()` resolves `/releases/latest` with `FallbackTag`/`FallbackVersion`, no production code or test sets `ToolSpec.Tag` or `ToolSpec.Version`.

## Deferred Findings

- should-fix — `docs/memory/cli/commands.md:97` — still references `tmux-v3.8a` for managed `tmux` (not listed in `intake.md` `## Affected Memory`); update alongside the listed memory files during hydrate.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Source managed `tmux` from `sahil87/tmux` `/releases/latest` with dynamic `{version}` tarball pattern and `v3.8a-hk1`/`3.8a-hk1` fallback | Locked by plan Decisions & SH1 Spec; live release verified on GitHub | S:95 R:90 A:95 D:95 |
| 2 | Certain | Install `sahil87/tmux` unconditionally into `<home>/libexec/tmux/<ver>/` + `current` + `bin/tmux` and prefer managed `tmux` over system `tmux` | Locked by plan Decisions & SH1 Spec | S:95 R:85 A:95 D:95 |
| 3 | Certain | Use dedicated `releases.CompareTmuxVersion` (`<major>.<minor><letter>[-hk<N>]`) for managed `tmux` upgrade checks in `shll update` | Required because `changelog.CompareVer` treats `3.8a` == `3.8a-hk1` == `3.8a-hk2` | S:90 R:90 A:95 D:90 |
| 4 | Certain | Probe `#{hexokit_features}` via `internal/proc` with ephemeral `-S <tmpDir>/probe.sock`, render `<source> (hexokit_features: ...)` in text and additive `hexokit_features` (`omitempty`) in `--json`, keeping stock `tmux >= 3.8` as `OK` | Verified zero residue locally; preserves Constitution I, III, V and existing `doctor` exit semantics | S:80 R:85 A:80 D:75 |
| 5 | Certain | Retire `.github/workflows/tmux-build.yml` and `scripts/{build-tmux-linux,build-tmux-darwin,tmux-deps,test-tmux-build}.sh` | Matches plan Decisions & SH1 Spec; verified zero references in `justfile` or `ci.yml` | S:85 R:85 A:85 D:80 |

5 assumptions (5 certain, 0 confident, 0 tentative).
