# Intake: Managed Custom `sahil87/tmux` Distribution (`SH1`)

**Change**: `261216-ey4d-shll-managed-custom-tmux`
**Created**: 2026-12-16

## Origin

> Execute step SH1 (Point managed tmux installer at sahil87/tmux releases v3.8a-hk1, install unconditionally into shll/libexec/tmux/current/tmux + bin/tmux, surface hexokit_features in shll doctor) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-zero-overhead-ipc-and-custom-tmux.md. Read the whole plan first (Decisions, Rules, and SH1 Spec bind you), then implement only SH1.

Initiated as a one-shot operator execution of step **SH1** from `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-zero-overhead-ipc-and-custom-tmux.md`, coordinated with `S1` (`261216-tc6j-direct-github-release-installer`, merged in `#138` at `e9a8e41`) and `TM1` (`sahil87/tmux` release `v3.8a-hk1`, live on GitHub Releases with all four static platform tarballs and `checksums.txt`).

All high-level design decisions are locked in the plan's **Decisions Already Taken**, **Operator Unattended Execution Rules**, and **SH1 Spec**.

## Why

1. **Stock `tmux 3.8a` lacks HexoKit's custom control-mode extensions.** `S1` (`261216-tc6j-direct-github-release-installer`) currently sources stock `tmux 3.8a` from a pinned `tmux-v3.8a` release hosted inside `sahil87/shll` and skips managed installation whenever stock system `tmux >= 3.8` (e.g., Homebrew `tmux 3.8a`) is already on `PATH`. Because stock `tmux` lacks `option-notify` (`%option-changed`), `no-target`, and `no-pty`, hosts with stock `tmux >= 3.8` fall back to 12-second polling and PTY/anchor-session workarounds instead of HexoKit's sub-millisecond event path (`P5`).
2. **`sahil87/tmux` now owns the custom fork and 4-platform static CI release pipeline.** `TM1` published `sahil87/tmux` release `v3.8a-hk1` with static/self-contained binaries (`tmux-3.8a-hk1-{os}-{arch}.tar.gz` + `checksums.txt` + GitHub Release API `digest` fields) exposing `#{hexokit_features}` = `option-notify,no-target,no-pty`. Keeping a separate `tmux-build.yml` workflow and `tmux-v*` releases inside `sahil87/shll` duplicates maintenance and drifts from the custom fork.
3. **Managed `tmux` must stay upgradable and diagnosable.** Because `sahil87/tmux` will ship future patch releases (`v3.8a-hk2`, `v3.9-hk1`, etc.), `shll update` must detect and upgrade managed `tmux` alongside the roster (which `changelog.CompareVer` cannot do today because it ignores letter and `-hkN` suffixes), and `shll doctor` must surface both the active `tmux` version/source and its probed `hexokit_features` so users and CI can verify custom-tmux readiness at a glance.

## What Changes

### 1. Point `internal/releases` managed `tmux` at `sahil87/tmux` Releases (`src/internal/releases/tmux.go`, `src/internal/releases/releases.go`)

- **Update constants and `TmuxSpec()` in `src/internal/releases/tmux.go`**:
  - Source repo: `TmuxRepo = "tmux"` (resolving `sahil87/tmux`, instead of `"shll"`).
  - Default/fallback release constants:
    - `TmuxFallbackTag = "v3.8a-hk1"` (replacing `TmuxReleaseTag = "tmux-v3.8a"`, or keep `TmuxReleaseTag = "v3.8a-hk1"` as the fallback tag)
    - `TmuxFallbackVersion = "3.8a-hk1"` (`TmuxReleaseVersion = "3.8a-hk1"`)
    - `TmuxTarballPattern = "tmux-{version}-{os}-{arch}.tar.gz"` (dynamic `{version}` placeholder matching `sahil87/tmux`'s release asset naming, e.g. `tmux-3.8a-hk1-linux-amd64.tar.gz`, `tmux-3.8a-hk1-darwin-arm64.tar.gz`, and future `v3.8a-hk2` releases).
  - `TmuxSpec()` returns:
    ```go
    ToolSpec{
        Name:            TmuxBinaryName,
        Repo:            TmuxRepo,           // "tmux" -> github.com/sahil87/tmux
        FallbackTag:     TmuxReleaseTag,     // "v3.8a-hk1" (API-failure fallback)
        FallbackVersion: TmuxReleaseVersion, // "3.8a-hk1"
        TarballPattern:  TmuxTarballPattern, // "tmux-{version}-{os}-{arch}.tar.gz"
        Binaries:        []string{TmuxBinaryName},
        Symlinks:        []SymlinkSpec{{LinkName: TmuxBinaryName, TargetBin: TmuxBinaryName}},
    }
    ```
    With `Tag: ""` so `ResolveRelease` queries `GET /repos/sahil87/tmux/releases/latest` first!

- **Support `{version}` tarball placeholder & fallback tag in `src/internal/releases/releases.go`**:
  - Add `FallbackTag` and `FallbackVersion` fields on `ToolSpec`.
  - Add `PlatformVersionTarball(pattern, version string) string` substituting `{version}`, `{os}`, and `{arch}` (while keeping `PlatformTarball(pattern)` working for patterns without `{version}`).
  - In `resolveViaGitHubAPI`: determine `ver` from `gh.TagName` (`strings.TrimPrefix(strings.TrimSpace(gh.TagName), "v")` unless `spec.Version != ""`), then compute `tarballName = PlatformVersionTarball(spec.TarballPattern, ver)` before scanning `gh.Assets` for the matching tarball, `checksums.txt`, and `SHA256SUMS`.
  - In `ResolveRelease` fallback path (when GitHub Releases API fails or is rate-limited):
    1. If `spec.Tag != ""` (explicit pinned tag): fall back to `directReleaseURLs` using `spec.Tag` / `spec.Version` and `PlatformVersionTarball(spec.TarballPattern, ver)`.
    2. Otherwise, try `manifestFetcher(ctx)` (`versions.json`). If the manifest has an entry for `spec.Name` / `spec.Repo`, use `PlatformVersionTarball(spec.TarballPattern, ver)`.
    3. If `manifestFetcher` fails or does not list `spec.Name`/`spec.Repo` (e.g. `tmux` is not in `versions.json`) AND `spec.FallbackTag != ""`: fall back cleanly to `directReleaseURLs(spec, spec.FallbackTag, fallbackVer, PlatformVersionTarball(spec.TarballPattern, fallbackVer))` so `shll install` / `shll update` still succeeds via direct GitHub Release download + `checksums.txt` SHA256 verification even under GitHub API rate limiting.

- **Add `CompareTmuxVersion(a, b string) int` in `src/internal/releases/tmux.go`**:
  - `changelog.CompareVer` only parses leading integers per dot-component, so `CompareVer("3.8a-hk1", "3.8a") == 0` and `CompareVer("3.8a-hk2", "3.8a-hk1") == 0`.
  - Implement `CompareTmuxVersion(a, b string) int` (returning `-1`, `0`, or `+1`) parsing `<major>.<minor><letter>[-hk<N>]` (stripping optional leading `v` or `next-`):
    - Compare `major` numerically, then `minor` numerically, then trailing upstream letter suffix lexicographically (`""` < `"a"` < `"b"`), then optional `-hk<N>` patch integer numerically (`0` when absent, so `3.8a` < `3.8a-hk1` < `3.8a-hk2` < `3.8a-hk10` < `3.8b-hk1` < `3.9-hk1`).
    - Verify `ParseTmuxVersion`, `TmuxVersionMeetsFloor`, and `TmuxSocketVersionMeetsFloor` parse `3.8a-hk1` (`tmux 3.8a-hk1\n`) cleanly (`ver="3.8a-hk1"`, `major=3`, `minor=8`, `meets=true`).

### 2. Unconditional Managed `tmux` Installation & Preference (`src/cmd/shll/direct.go`, `src/cmd/shll/install.go`)

- **Prefer managed `tmux` over system `tmux` in `probeTmuxStatus` (`src/cmd/shll/direct.go`)**:
  - Extend `tmuxStatus`:
    ```go
    type tmuxStatus struct {
        Installed       bool
        Managed         bool     // true when <home>/libexec/tmux/current/tmux is installed
        Version         string   // active tmux version (managed preferred over system)
        ManagedVersion  string   // version from managed libexec/tmux/current when Managed == true
        MeetsFloor      bool
        Source          string   // releases.TmuxSourceManaged | releases.TmuxSourceSystem | ""
        BinPath         string
        HexokitFeatures []string // parsed comma-separated #{hexokit_features} (nil on stock tmux)
    }
    ```
  - Check **managed `tmux` FIRST** (`releases.InstalledVersion(home, releases.TmuxBinaryName, releases.TmuxBinaryName)`):
    - If present, probe `<home>/bin/tmux -V` (falling back to `managedVer` if `proc.ErrNotFound` in unit tests) and set `Installed: true`, `Managed: true`, `ManagedVersion: ver`, `Version: ver`, `MeetsFloor: meets`, `Source: releases.TmuxSourceManaged`, `BinPath: managedBin`, and `HexokitFeatures: probeTmuxFeatures(ctx, managedBin)`.
  - Only when managed `tmux` is **not** installed under `home`, fall back to probing non-managed `PATH` `tmux` (`proc.Path("tmux")` where `!isUnderDir(sysPath, home)`), setting `Managed: false`, `Source: releases.TmuxSourceSystem`, `BinPath: sysPath`, and `HexokitFeatures: probeTmuxFeatures(ctx, sysPath)`.

- **Implement `probeTmuxFeatures(ctx context.Context, binPath string) []string` (`src/cmd/shll/direct.go`)**:
  - Routes through `internal/proc` (Constitution I — explicit argv slice, no shell string, bounded by `versionTimeout`).
  - Creates a temporary directory `os.MkdirTemp("", "shll-tmux-probe-*")` with `defer os.RemoveAll(tmpDir)` and socket path `filepath.Join(tmpDir, "probe.sock")` so probing NEVER touches any live user/daemon tmux server and leaves zero socket files in `/tmp/tmux-<uid>/`.
  - Runs `proc.RunCapturedEnv` (with `TMUX` and `TMUX_PANE` scrubbed from env, or clean env) invoking:
    ```go
    binPath, "-S", sockPath, "-f", "/dev/null",
        "start-server", ";",
        "display-message", "-p", "#{hexokit_features}", ";",
        "kill-server"
    ```
  - Trims stdout, splits on `","`, trims each token, drops empties → e.g. `[]string{"option-notify", "no-target", "no-pty"}`.
  - On any error, non-zero exit, timeout, or empty output (stock tmux), returns `nil` silently (Constitution V: graceful degradation).

- **Install `sahil87/tmux` unconditionally in `shll install` (`src/cmd/shll/install.go`)**:
  - Change `needsTmux := !tmuxSt.MeetsFloor` to `needsTmux := !tmuxSt.Managed` so `shll install` downloads and installs `sahil87/tmux` into `<home>/libexec/tmux/<ver>/` + atomic `current` symlink + `bin/tmux` even when stock Homebrew/apt `tmux >= 3.8` is already on `PATH`.
  - Update `installDirectPreviewRows` to render `download tmux-3.8a-hk1-{os}-{arch}.tar.gz (sahil87/tmux)` (using `releases.PlatformVersionTarball(releases.TmuxTarballPattern, releases.TmuxReleaseVersion)` and `sahil87/tmux`).
  - Update `newInstallCmd().Long` and `root.go` short description to reflect unconditional managed `sahil87/tmux` installation.

### 3. Upgrade Managed `tmux` in `shll update` (`src/cmd/shll/update.go`)

- **Whole-roster `shll update` (no args)**:
  - **Always** add `tmux` as a direct candidate using `releases.TmuxSpec()` (with `tool: Tool{Name: releases.TmuxBinaryName, Repo: releases.TmuxRepo}`):
    - `hasDirect`: `tmuxSt.Managed`
    - `beforeVer`: `tmuxSt.ManagedVersion` (empty when `!tmuxSt.Managed`, so migrating from stock system `tmux 3.8a` or installing on a fresh host logs `installed tmux 3.8a-hk1`; upgrading `3.8a` → `3.8a-hk1` or `3.8a-hk1` → `3.8a-hk2` logs `updated tmux <ver>`).
  - **Swap condition for `c.isTmux`**:
    ```go
    if c.isTmux {
        if !c.hasDirect || releases.CompareTmuxVersion(c.resolved.Version, c.beforeVer) > 0 {
            c.needsSwap = true
            swaps = append(swaps, *c)
        }
    }
    ```
    - When managed `tmux` is absent (`!hasDirect`): installs `sahil87/tmux` unconditionally (even if stock system `tmux >= 3.8` exists).
    - When managed `tmux` is older (e.g. S1's `3.8a` vs `3.8a-hk1`, or `3.8a-hk1` vs `3.8a-hk2`): upgrades atomically into `libexec/tmux/<new-ver>/` + flips `current` + prunes old version dir.
    - When managed `tmux` is already at latest (`3.8a-hk1` == `3.8a-hk1`): `CompareTmuxVersion` returns `0` → no download/swap (idempotent).
- **Targeted `shll update hexokit` crossing a major boundary**:
  - When `hexokitMajorCrossing && !hasTmuxCandidate`, probe `tmuxSt := probeTmuxStatus(ctx, home)` and if `!tmuxSt.Managed` (or resolved `sahil87/tmux` is newer than `tmuxSt.ManagedVersion`), include `tmux` in `swaps`.
- **`--allow-major` guard preservation**:
  - Unchanged invariant: `majorGuardTriggered := hexokitMajorCrossing || (tmuxInSwaps && len(oldTmuxServers) > 0)`. Hosts with no live `< 3.8` tmux servers (including hosts running stock `tmux 3.8a`) install/upgrade `sahil87/tmux` smoothly without requiring `--allow-major`; hosts with live `< 3.8` tmux servers remain protected by `--allow-major` + pre-cycle snapshot + detached `shll _cycle-tmux`.
- **Update `newUpdateCmd().Long`** to document managed `sahil87/tmux` installation and upgrades.

### 4. Surface Managed `tmux` Version + `hexokit_features` in `shll doctor` (`src/cmd/shll/doctor.go`)

- **Extend `doctorResult`** with additive JSON field:
  ```go
  HexokitFeatures []string `json:"hexokit_features,omitempty"`
  ```
- **In `evaluateTmux(ctx, home)`**:
  - Populate `HexokitFeatures: st.HexokitFeatures` on the `tmux` row when `st.Installed && st.MeetsFloor` (and when `st.Installed && !st.MeetsFloor` if ever non-empty).
  - Keep `Status: markerOK` when `st.Installed && st.MeetsFloor` (whether `shll-managed` or stock `system`), `Status: markerFail` when missing or `< 3.8`.
- **In `renderDoctorText`**:
  - On an `OK` row with `r.Source != ""`:
    - If `len(r.HexokitFeatures) > 0`: render `detail` as `fmt.Sprintf("%s (hexokit_features: %s)", r.Source, strings.Join(r.HexokitFeatures, ","))`:
      ```
      tmux       OK    3.8a-hk1  shll-managed (hexokit_features: option-notify,no-target,no-pty)
      ```
    - If `len(r.HexokitFeatures) == 0`: render `detail` as `r.Source` (`system` or `shll-managed`), preserving existing output for stock tmux.
- **In `--json` output**:
  ```json
  {
    "tool": "tmux",
    "status": "OK",
    "version": "3.8a-hk1",
    "source": "shll-managed",
    "hexokit_features": ["option-notify", "no-target", "no-pty"],
    "on_path": true,
    "version_ok": true,
    "shell_init": false,
    "wired": false,
    "suggestion": ""
  }
  ```
- **Update `newDoctorCmd().Long`** to document that `doctor` reports `tmux` version, source (`shll-managed` or `system`), and `hexokit_features` when supported.

### 5. Retire Obsolete `shll`-Side `tmux-build` Workflow & Update Installer E2E + Standards

- **Remove obsolete `tmux` build files from `sahil87/shll`** (now owned by `sahil87/tmux`):
  - `.github/workflows/tmux-build.yml`
  - `scripts/build-tmux-linux.sh`
  - `scripts/build-tmux-darwin.sh`
  - `scripts/tmux-deps.sh`
  - `scripts/test-tmux-build.sh`
- **Update `.github/workflows/installer.yml`**:
  - Update the macOS/Ubuntu and Debian 12 assertions to verify `/shll/bin/tmux`, `tmux 3.8a-hk`, `shll-managed`, and `hexokit_features: option-notify,no-target,no-pty` in `shll doctor` output.
- **Update Toolkit Standard (`docs/site/standards/install-composition.md` and byte-identical embedded copy `src/cmd/shll/standards/install-composition.md`)**:
  - Update the "Managed `tmux >= 3.8`" bullet to state that `shll` installs custom `sahil87/tmux` unconditionally into `libexec/tmux/<ver>/` + `current` + `bin/tmux` (even when stock system `tmux >= 3.8` exists on `PATH`, so `hexokit_features` are always available) and `shll update` upgrades managed `tmux` when a newer `sahil87/tmux` release exists.
  - Keep `src/cmd/shll/standards/install-composition.md` synced byte-for-byte with `docs/site/standards/install-composition.md` (verified by `standards_test.go`).

### 6. Comprehensive Unit Tests (`go test -race ./...`)

- `src/internal/releases/tmux_test.go`:
  - `ParseTmuxVersion` / `TmuxVersionMeetsFloor` / `TmuxSocketVersionMeetsFloor` with `3.8a-hk1`, `3.8a-hk2`.
  - `CompareTmuxVersion` table test covering `3.8` < `3.8a` < `3.8a-hk1` < `3.8a-hk2` < `3.8a-hk10` < `3.8b-hk1` < `3.9-hk1`, equal versions, `v` prefix, `next-` prefix.
  - `TmuxSpec()` assertions (`Repo == "tmux"`, `Tag == ""`, `FallbackTag == "v3.8a-hk1"`, `TarballPattern == "tmux-{version}-{os}-{arch}.tar.gz"`).
- `src/internal/releases/releases_test.go`:
  - `ResolveRelease` resolving `sahil87/tmux` `/releases/latest` with dynamic `{version}` tarball substitution (e.g. `v3.8a-hk1` and newer `v3.8a-hk2`).
  - `ResolveRelease` API-failure fallback to `FallbackTag` (`v3.8a-hk1`) + `checksums.txt` when `versions.json` lacks `tmux`.
- `src/cmd/shll/direct_test.go`:
  - `probeTmuxStatus` preferring managed `tmux` (`3.8a-hk1`) even when stock system `tmux 3.8a` is on `PATH`.
  - `probeTmuxFeatures` parsing `"option-notify,no-target,no-pty\n"`, returning `nil` on empty output (stock tmux) or proc error, and cleaning up the temp socket dir.
- `src/cmd/shll/install_test.go`:
  - Replace `TestInstall_ReusesSystemTmux38WithoutDownload` with `TestInstall_InstallsManagedTmuxUnconditionallyOverSystem38` proving `shll install` downloads and installs `sahil87/tmux` (`3.8a-hk1`) into `libexec/tmux/3.8a-hk1/` + `current` + `bin/tmux` even when system `/usr/bin/tmux` reports `tmux 3.8a`.
  - Verify idempotency when managed `tmux` is already installed (`All shll tools already installed.`).
  - Update fake release server in `install_test.go` to serve `sahil87/tmux` `/releases/latest` with `v3.8a-hk1` / `tmux-3.8a-hk1-linux-amd64.tar.gz`.
- `src/cmd/shll/update_test.go`:
  - Whole-roster `shll update` installs managed `sahil87/tmux` unconditionally when only stock system `tmux 3.8a` is present (and does NOT require `--allow-major` when no `< 3.8` servers are live).
  - Whole-roster `shll update` upgrades old managed `tmux 3.8a` → `3.8a-hk1`, upgrades `3.8a-hk1` → `3.8a-hk2` when a newer `sahil87/tmux` release exists, and skips swap when already at latest `3.8a-hk1`.
  - Existing `--allow-major` guard tests for live `< 3.8` servers continue passing.
- `src/cmd/shll/doctor_test.go`:
  - Managed `sahil87/tmux 3.8a-hk1` reports `OK`, `source: "shll-managed"`, `hexokit_features: ["option-notify", "no-target", "no-pty"]` in `--json` and `shll-managed (hexokit_features: option-notify,no-target,no-pty)` in text output.
  - Managed `tmux` takes precedence over stock system `tmux 3.8a` when both exist.
  - Stock system `tmux 3.8a` without `hexokit_features` reports `OK`, `source: "system"`, omitted `hexokit_features` in `--json`, and plain `system` in text output.

## Affected Memory

- `internal/releases`: (modify) Update managed `tmux` metadata to `sahil87/tmux` `/releases/latest` + `v3.8a-hk1` fallback, dynamic `{version}` tarball pattern, and `CompareTmuxVersion`.
- `cli/install`: (modify) Document unconditional managed `sahil87/tmux` installation regardless of stock system `tmux >= 3.8`.
- `cli/update`: (modify) Document unconditional managed `sahil87/tmux` installation and version-compared upgrades alongside the roster on `shll update`.
- `cli/doctor`: (modify) Document managed-first `tmux` probing, isolated `#{hexokit_features}` probe, text detail rendering, and additive `hexokit_features` JSON field.
- `cli/standards-content`: (modify) Reflect updated `install-composition` standard wording for unconditional `sahil87/tmux`.
- `ci/release-workflow`: (modify) Remove the retired `shll`-side `tmux-build.yml` section and note that `sahil87/tmux` owns static `tmux` builds and releases.
- `ci/install-bootstrap`: (modify) Note updated `installer.yml` assertions verifying managed `sahil87/tmux` and `hexokit_features`.

## Impact

- **Go packages**: `src/internal/releases/` (`tmux.go`, `releases.go`, tests), `src/cmd/shll/` (`direct.go`, `install.go`, `update.go`, `doctor.go`, `root.go`, `standards/install-composition.md`, tests).
- **Standards & Docs**: `docs/site/standards/install-composition.md`, memory files listed above.
- **CI & Scripts**: remove `.github/workflows/tmux-build.yml` and `scripts/{build-tmux-linux,build-tmux-darwin,tmux-deps,test-tmux-build}.sh`; update `.github/workflows/installer.yml`.
- **Dependencies**: zero new Go module dependencies; consumes live `sahil87/tmux` GitHub Releases (`v3.8a-hk1`+).
- **Constitution conformance**:
  - Principle I (Security First): `probeTmuxFeatures` routes exclusively through `internal/proc` with explicit argument slices and a bounded timeout; zero `net/http` in `src/cmd/shll/`.
  - Principle II (No Database, No State): installed tmux version and `hexokit_features` are re-derived at request time from disk symlinks and live binary probes.
  - Principle V (Graceful Degradation): stock tmux without `hexokit_features` degrades cleanly with empty feature list; GitHub API failures degrade to `v3.8a-hk1` fallback with fail-closed `checksums.txt` SHA256 verification.

## Open Questions

None — all design decisions are locked in `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-zero-overhead-ipc-and-custom-tmux.md` and verified against the live `sahil87/tmux` `v3.8a-hk1` release and `shll` `main` (`e9a8e41`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Source managed `tmux` from `sahil87/tmux` GitHub Releases (`/releases/latest`, asset pattern `tmux-{version}-{os}-{arch}.tar.gz` + `checksums.txt`, with `v3.8a-hk1` / `3.8a-hk1` fallback when GitHub API is unavailable) | Locked by plan Decisions & SH1 Spec; live `v3.8a-hk1` release verified on `sahil87/tmux` with all 4 tarballs, API digests, and `checksums.txt` | S:95 R:90 A:95 D:95 |
| 2 | Certain | Install `sahil87/tmux` unconditionally into `<shll-home>/libexec/tmux/<ver>/` + atomic `current` symlink + `bin/tmux` even when stock system `tmux >= 3.8` exists on `PATH`, and prefer managed `tmux` over system `tmux` in `probeTmuxStatus` | Locked by plan Decisions & SH1 Spec so `hexokit_features` are always active | S:95 R:85 A:95 D:95 |
| 3 | Certain | Use a dedicated `releases.CompareTmuxVersion` comparator (`<major>.<minor><letter>[-hk<N>]`) in `shll update` instead of `changelog.CompareVer` | Verified `changelog.CompareVer` ignores letter and `-hkN` suffixes (treating `3.8a` == `3.8a-hk1` == `3.8a-hk2`); required for SH1's "upgrade managed `tmux` alongside the roster when a newer `sahil87/tmux` release exists" | S:90 R:90 A:95 D:90 |
| 4 | Certain | Probe `#{hexokit_features}` in `shll doctor` via `internal/proc` using an isolated temp socket (`-S <tmpDir>/probe.sock -f /dev/null start-server ; display-message -p #{hexokit_features} ; kill-server`, scrubbed `TMUX`/`TMUX_PANE`, `defer os.RemoveAll`), render text detail as `<source> (hexokit_features: ...)` when non-empty, add `hexokit_features` (`omitempty`) to `--json`, and keep stock system `tmux >= 3.8` as `OK` | Verified locally against `tmux 3.8a` that `-S <tmpDir>/probe.sock` leaves zero socket residue and never touches live servers; keeping stock system `tmux >= 3.8` `OK` preserves graceful degradation (Constitution V) and existing `doctor` exit-code semantics | S:80 R:85 A:80 D:75 |
| 5 | Certain | Remove `.github/workflows/tmux-build.yml` and `scripts/{build-tmux-linux,build-tmux-darwin,tmux-deps,test-tmux-build}.sh` from `shll` | Matches plan Decisions ("`sahil87/tmux` owns its own 4-platform static release CI, keeps `sahil87/shll` releases pure") and SH1 Spec ("instead of building/hosting `tmux-v*` inside `sahil87/shll`"); verified nothing in `justfile` or `ci.yml` references them | S:85 R:85 A:85 D:80 |
| 6 | Certain | Keep `--allow-major` refusal guard scoped to live `< 3.8` tmux servers and `hexokit` major crossings, so hosts running stock `tmux 3.8a` or no live servers install/upgrade `sahil87/tmux` smoothly without requiring `--allow-major` | Matches existing `probeLiveOldTmuxServersFn` contract in `cycle_tmux.go` (`< 3.8` floor); avoids unnecessary upgrade friction when migrating stock `3.8a` hosts to `3.8a-hk1` | S:80 R:85 A:90 D:85 |
| 7 | Certain | Produce PR evidence per `fab/project/context.md` (`just demo standards --before` for the `install-composition.md` standard change and any CLI demo / test citations) | Required by `fab/project/context.md` and `docs/site/standards/pr-evidence.md` | S:90 R:95 A:95 D:90 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
