# Plan: Direct GitHub Release Installer & Updater (Option 2)

**Change**: 261216-tc6j-direct-github-release-installer
**Intake**: `intake.md`

## Requirements

### Internal Releases Engine: Layout, Download, Verification & Atomic Swap

#### R1: Managed Direct-Install Directory Layout
`shll` SHALL manage direct-installed tools under `${SHLL_HOME}` when set and non-empty, or `${XDG_DATA_HOME:-$HOME/.local/share}/shll` otherwise, with `bin/` for user-facing symlinks and `libexec/<tool>/<version>/` + `libexec/<tool>/current` for versioned bundles. `shll` SHALL NOT create any database or persistent cache file; installed version state SHALL be derived directly from the `libexec/<tool>/current` symlink target and on-disk binary presence.

- **GIVEN** `SHLL_HOME=/tmp/test-shll` is set in the environment
- **WHEN** `shll` resolves its managed root and installs `tu` version `0.8.0`
- **THEN** extracted files (`tu`, `vendor/`, `tu.default.conf`) live under `/tmp/test-shll/libexec/tu/0.8.0/`
- **AND** `/tmp/test-shll/libexec/tu/current` is a relative symlink pointing to `0.8.0`
- **AND** `/tmp/test-shll/bin/tu` is a relative symlink pointing to `../libexec/tu/current/tu`

#### R2: GitHub Releases Resolution, Auth & `versions.json` Fallback
`src/internal/releases` SHALL resolve a tool's latest release via `GET https://api.github.com/repos/sahil87/<repo>/releases/latest` (and `/releases/tags/<tag>` for pinned tags such as `tmux-v3.8a`), sending `Authorization: Bearer <token>` whenever `GITHUB_TOKEN` or `GH_TOKEN` is set. If the GitHub Releases API returns an error or rate-limit (403/429/5xx/network error), `src/internal/releases` SHALL fall back to `versions.FetchManifest(ctx)` (`https://hexokit.com/versions.json` → `https://shll.ai/versions.json`) and construct direct download URLs at `https://github.com/sahil87/<repo>/releases/download/v<ver>/<asset>`. All `net/http` usage MUST remain isolated inside `src/internal/` (never imported by non-test `src/cmd/shll/*.go`).

- **GIVEN** `api.github.com` returns HTTP 403 rate-limit
- **WHEN** `releases` resolves the latest release for `wt`
- **THEN** it falls back to `versions.FetchManifest` to obtain the latest version `v<ver>`
- **AND** downloads the platform tarball and checksum file from `https://github.com/sahil87/wt/releases/download/v<ver>/`

#### R3: Strict Fail-Closed SHA256 Verification & Bounded Retries
`src/internal/releases` SHALL verify every downloaded tarball's SHA256 digest before extracting or swapping. Digest lookup SHALL check the GitHub Release API asset `digest` field (`sha256:<64-hex>`) first, then a `checksums.txt` asset, then `SHA256SUMS` as fallback. On SHA256 mismatch, malformed checksum, or missing digest, installation MUST fail closed, remove temporary files, and leave existing `libexec/` and `bin/` untouched. HTTP requests MUST enforce bounded timeouts (30s connect/TLS/response-header timeout, 5m body read timeout) and retry transient network / 5xx / 429 failures up to 3 times with exponential backoff without retrying 4xx (other than 429) or checksum mismatches.

- **GIVEN** a downloaded tarball whose computed SHA256 does not match the release digest
- **WHEN** `releases` verifies the download
- **THEN** it returns a checksum mismatch error, deletes the temp file, and leaves `libexec/<tool>/current` and `bin/<cmd>` unchanged
- **AND** does not retry the checksum mismatch

#### R4: Safe Tarball Extraction, Atomic Symlink Swap & Parallel Worker Pool
`src/internal/releases` SHALL extract `.tar.gz` archives in pure Go (`compress/gzip` + `archive/tar`), rejecting path traversal (`..`, absolute paths, or symlinks escaping the extract root) and preserving executable permissions (`0o755` for declared binaries) and bundle subdirectories. Staging MUST occur inside `libexec/<tool>/` on the same filesystem so `os.Rename` flips `libexec/<tool>/current` and each `bin/<cmd>` symlink atomically via temp-symlink + `rename(2)`, then prunes obsolete version directories. Multi-tool downloads and verifications MUST execute concurrently through a bounded worker pool (default concurrency 4) returning results in deterministic input order.

- **GIVEN** 7 roster tools targeted for install or update
- **WHEN** the parallel worker pool downloads and verifies them
- **THEN** at most 4 downloads run concurrently
- **AND** each tool's `libexec/<tool>/current` and `bin/<cmd>` symlinks flip atomically via `rename(2)` with older version directories pruned afterward
- **AND** any tarball containing `../evil` is rejected before writing outside the staging directory

### Managed `tmux >= 3.8` & Roster Packaging

#### R5: Roster Packaging Metadata & Headless Linux `rk-desktop` Skip
`src/cmd/shll/tools.go` SHALL declare direct-release packaging specs for `shll` (self) and all 7 direct roster tools (`hexokit` → `hexokit-{os}-{arch}.tar.gz` with symlinks `hexokit`, `xk`, `rk`, `run-kit` and `PostUpdate` hook; `fab-kit` → `brew-{os}-{arch}.tar.gz` with `fab`, `fab-kit`; `gig` → `gig-{os}-{arch}.tar.gz`; `wt` → `wt-{os}-{arch}.tar.gz`; `idea` → `idea-{os}-{arch}.tar.gz`; `tu` → `tu-go-{os}-{arch}.tar.gz` preserving `vendor/` + `tu.default.conf`; `hop` → `hop-{os}-{arch}.tar.gz`), keeping `Roster` order and `len(Roster) == 8` intact (`rk-desktop` remains delegated). `isRkDesktopRefusal` SHALL match both `"rk desktop is macOS-only"` and `"requires a graphical display on Linux"`.

- **GIVEN** `rk desktop status` exits non-zero with `"xk desktop requires a graphical display on Linux (no DISPLAY or WAYLAND_DISPLAY set; pass --force to install anyway)"`
- **WHEN** `shll install` or `shll update` probes `rk-desktop`
- **THEN** `delegatedInstallState` classifies it as `installRefused` and skips `rk-desktop` cleanly with a note instead of failing the run

#### R6: Managed `tmux >= 3.8` Provisioning & `shll doctor` Visibility
`shll` SHALL enforce a `tmux >= 3.8` floor during `shll install` and whole-roster `shll update`: if a non-managed `tmux` on `PATH` or an already-managed `<shll-home>/bin/tmux` reports version `>= 3.8`, `shll` SHALL reuse it without downloading; otherwise `shll` SHALL download `tmux-3.8a-{os}-{arch}.tar.gz` from `sahil87/shll` release `tmux-v3.8a`, verify SHA256, and atomically install it into `libexec/tmux/3.8a/` + `bin/tmux`. `shll doctor` SHALL report a `tmux` row showing version and source (`system` vs `shll-managed`, with additive JSON `source` field) and FAIL when `tmux` is missing or `< 3.8`.

- **GIVEN** a Linux machine whose `/usr/bin/tmux -V` prints `tmux 3.3a` and no managed `tmux` exists
- **WHEN** `shll install` or `shll update` runs
- **THEN** `shll` downloads and verifies `tmux-3.8a-linux-<arch>.tar.gz` from release `tmux-v3.8a` and installs `<shll-home>/bin/tmux`
- **AND** `shll doctor` reports `tmux` as `OK` with version `3.8a` and source `shll-managed`

### CLI Commands: Brew-Free Direct Operations & Legacy Homebrew Cleanup

#### R7: Direct `shll install` Without Homebrew Prerequisite
`shll install` SHALL install missing direct roster tools in parallel and ensure managed `tmux >= 3.8` with zero `brew` prerequisite, keep rejecting positional tool names, accept `--no-trust` as a compatibility no-op, run delegated `rk-desktop` when supported, run `runPostInstallSetup` (honoring `--no-shell-setup` / `--no-agent-setup`), and support `--dry-run` without writing to disk.

- **GIVEN** a machine with no `brew` binary on `PATH`
- **WHEN** `shll install` runs
- **THEN** it installs `tmux >= 3.8` (if needed) and all missing direct roster tools into `<shll-home>` in parallel, skips `rk-desktop` cleanly if refused, wires shell + agent setup, and exits `0`

#### R8: Direct `shll update`, `PostUpdate` Hook & Legacy Homebrew Cleanup
`shll update [tool...]` SHALL work with zero `brew` prerequisite, supporting no args (whole roster + `shll` self + `tmux >= 3.8`) or named targets (including `shll` and legacy aliases `rk`/`run-kit` → `hexokit`). It SHALL resolve latest versions and download/verify only missing, outdated (`installed < latest`), or legacy-Homebrew-migrating tools in parallel, atomically swap them (including `shll` self), and run `hexokit`'s `PostUpdate` hook after swapping `hexokit` (`hexokit update --post-swap` when `--post-swap` appears in `hexokit update --help`, else fallback `hexokit daemon restart --if-running`). When `brew` is on `PATH` and `brew list --formula --versions sahil87/tap/<tool>` finds a legacy tap formula for a tool now installed into `<shll-home>/bin`, `shll update` SHALL run `brew uninstall --ignore-dependencies sahil87/tap/<tool>` best-effort with a migration note. `shll update` SHALL also accept `--setup`, `--no-shell-setup`, and `--no-agent-setup` (running `runPostInstallSetup` when `--setup` is set, while preserving placement-gated `refreshPlacedAgentSkills` when `--setup` is false).

- **GIVEN** an existing Homebrew installation with `sahil87/tap/hexokit` and `sahil87/tap/wt` installed and `brew` on `PATH`
- **WHEN** `shll update` runs
- **THEN** `shll` downloads and atomically installs direct binaries into `<shll-home>`, invokes `hexokit`'s post-swap hook, uninstalls legacy `sahil87/tap/hexokit` and `sahil87/tap/wt` with `--ignore-dependencies` and a migration note, and prints the summary tail and `What changed:` digest

#### R9: Brew-Free `shll uninstall`, `shll check-updates`, `shll changelog` & `shll doctor`
`shll uninstall` SHALL work without `brew` by removing direct-managed `bin/` symlinks and `libexec/` directories (including managed `tmux` and `shll` itself) and, when `brew` is present, also uninstalling any remaining `sahil87/tap/*` Homebrew formulas in one call — preserving `--dry-run`, `--yes`, non-TTY confirmation refusal, and cleanup guidance. `shll check-updates` and `shll changelog` SHALL drop their mandatory `hasBrew` gate and resolve installed versions from the direct managed layout / `--version` probe first, falling back to `brew list` only if `brew` is present. `shll doctor` SHALL skip brew-trust checks for direct-managed tools (checking brew trust only for Homebrew `/Cellar/` tools) and emit direct-install repair hints (`shll install`/`shll update`) instead of `brew reinstall`.

- **GIVEN** a Brew-free machine with direct-managed tools under `<shll-home>`
- **WHEN** the user runs `shll check-updates`, `shll changelog`, `shll doctor`, and `shll uninstall --yes`
- **THEN** none of the commands fail with a `"requires Homebrew"` error
- **AND** `shll check-updates` and `shll changelog` read installed versions from `<shll-home>/libexec/<tool>/current` / `--version`
- **AND** `shll uninstall --yes` removes the managed `bin/` and `libexec/` entries cleanly

### Shell Integration: PATH & `rk tmux guard` Ordering

#### R10: `shll shell-init` and `shll setup shell` PATH Ordering Invariant
`shll shell-init <shell>` SHALL emit an eval-safe, idempotent POSIX shell snippet before per-tool init blocks that prepends `${XDG_DATA_HOME:-$HOME/.local/share}/shll/bin` (or `$SHLL_HOME/bin` when `SHLL_HOME` is set) to `PATH` if not already present, while keeping `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` ahead of `shll/bin` whenever `rk/shims` is present in `PATH`. `shll setup shell` SHALL write that same idempotent PATH + `rk/shims`-ordering guard inside the `# >>> shll >>>` rc block immediately before `eval "$(shll shell-init <shell>)"` so fresh shells resolve `shll` without Homebrew's `brew shellenv`.

- **GIVEN** a shell where `$HOME/.local/share/rk/shims` is already on `PATH` (from `~/.zshenv` or earlier in `~/.bashrc`)
- **WHEN** `eval "$(shll shell-init zsh)"` or the `# >>> shll >>>` rc block executes
- **THEN** `$HOME/.local/share/shll/bin` is added to `PATH` once (idempotent on re-eval)
- **AND** `$HOME/.local/share/rk/shims` remains earlier in `PATH` than `$HOME/.local/share/shll/bin`
- **AND** `shll shell-init` stdout remains 100% eval-safe in both `zsh` and `bash`

### Bootstrap Script, Release Workflow & Standards

#### R11: Direct POSIX `scripts/install.sh` Preserving `main "$@"` Anchor
`scripts/install.sh` SHALL be rewritten as a clean ~90-line POSIX `sh` bootstrap (`set -eu`) with zero Homebrew, zero `sudo`, zero `git`, zero `build-essential`, and zero CLT logic: preflight checks `curl` and `tar` only; detects `darwin`/`linux` × `amd64`/`arm64`; downloads `shll-{os}-{arch}.tar.gz` and `checksums.txt` from `${SHLL_RELEASE_BASE_URL:-https://github.com/sahil87/shll/releases/latest/download}`; verifies SHA256 via `sha256sum` or `shasum -a 256` (failing closed on mismatch/missing); atomically installs `shll` into `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin/shll`; creates an empty `~/.zshrc` for fresh zsh accounts; preserves flag forwarding and the ignored-tool-names notice; and runs ONE unified converge step `exec "$SHLL_BIN" update --setup "$@"`. Its last non-empty line MUST remain verbatim `main "$@"`.

- **GIVEN** a fresh Linux container with `curl` and `tar` only (no `sudo`, no `brew`, no `git`, no `tmux`)
- **WHEN** `sh scripts/install.sh --no-agent-setup` runs
- **THEN** preflight passes, `shll` is downloaded, SHA256-verified against `checksums.txt`, installed into `shll/bin/shll`, and executed via `shll update --setup --no-agent-setup`
- **AND** `tail -n 1 scripts/install.sh` equals `main "$@"` (satisfying `hexokit-site`'s `check-install.mjs`)

#### R12: `checksums.txt` in `.github/workflows/release.yml` & Updated Installer CI
`.github/workflows/release.yml` SHALL generate `dist/checksums.txt` (`LC_ALL=C sha256sum shll-*.tar.gz > checksums.txt`) after cross-compiling and attach `dist/checksums.txt` alongside `dist/*.tar.gz` in the GitHub Release, while keeping the existing Homebrew tap update job intact during the transition window. Installer unit tests (`scripts/test-install-rc.sh` / `scripts/test-install.sh`) and `.github/workflows/installer.yml` SHALL verify the direct Brew-free, `sudo`-free installer under `sh`, `dash`, `shellcheck`, and a clean Debian 12 container without `sudo` or Homebrew.

- **GIVEN** `.github/workflows/release.yml` runs on a `v*` tag
- **WHEN** `Cross-compile` finishes
- **THEN** `dist/checksums.txt` contains SHA256 lines for all 4 `shll-{os}-{arch}.tar.gz` tarballs and is included in `softprops/action-gh-release` `files:`

#### R13: Updated Toolkit Standards (`update.md` & `install-composition.md`)
`docs/site/standards/update.md` and `docs/site/standards/install-composition.md` SHALL be updated to document Option 2 direct GitHub Release installs, flipped `<tool> update` → `shll update <tool>` delegation (with `/Cellar/` Homebrew fallback only when `shll` is absent and `--skip-brew-update` retained as a no-op), `PostUpdate` hooks (`hexokit update --post-swap`), release `checksums.txt` requirements, managed `tmux >= 3.8`, and headless Linux `rk-desktop` skip. `scripts/sync-standards.sh` MUST be run so `src/cmd/shll/standards/*.md` match byte-for-byte (`TestStandardsEmbedMatchesCanonical` green), and `standardsRoster` descriptions in `src/cmd/shll/standards.go` SHALL reflect the updated contracts.

- **GIVEN** `docs/site/standards/update.md` and `docs/site/standards/install-composition.md` are updated and synced
- **WHEN** `go test ./...` runs in `src/`
- **THEN** `TestStandardsEmbedMatchesCanonical` and `TestStandardsRosterIntegrity` pass

#### R14: Major-Version & Live `< 3.8` `tmux` Session-Cycling Guard (`--allow-major`)
`shll update` SHALL accept a `--allow-major` boolean flag. Before downloading or mutating any binary when (a) `hexokit` would cross a major version boundary (`major(latest) > major(installed)` with a non-empty installed version, e.g. `3.x → 4.x`) OR (b) `shll update` would install managed `tmux >= 3.8` while any live `tmux` server socket on the host reports a server version `< 3.8`:
- When `--allow-major` is **NOT** passed, `shll update` MUST refuse without mutating `hexokit`, `tmux`, or any other binary, exit non-zero (`errSilent`), and print a clear, prompt-free diagnostic on stderr naming `--allow-major` and warning that all running tmux sessions on this computer will cycle. On a brand-new host with no existing `hexokit` and no live `< 3.8` tmux servers, the guard MUST NOT trigger.
- When `--allow-major` **IS** passed:
  1. Trigger a best-effort, bounded pre-cycle layout snapshot when `hexokit` is installed and its daemon is running (never killing `rk-daemon` synchronously before swaps finish).
  2. Download and atomically swap managed `tmux >= 3.8` (ensured even for targeted `shll update hexokit --allow-major` when system tmux `< 3.8`) and all target binaries into `<shll-home>/bin`.
  3. When live `< 3.8` tmux servers exist, spawn a detached (`SysProcAttr{Setsid: true}` via `proc.StartDetached`) hidden helper (`shll _cycle-tmux`, `Hidden: true`) that sleeps briefly so the parent exits cleanly, kills non-`rk-daemon` `< 3.8` tmux servers first (allowing HexoKit's snapshotter to tombstone them), then stops `rk-daemon` (`hexokit daemon stop` + `tmux -L rk-daemon kill-server`), and starts `<new-hexokit> daemon start --if-not-running` (plus post-swap legs) with `<shll-home>/bin` prepended to `PATH` so killing an old `rk-daemon` hosting the `rk-jobs` pane never terminates the upgrade mid-flight.

- **GIVEN** an existing host running `hexokit 3.44.0` or a live `tmux 3.5a` server
- **WHEN** `shll update` or `shll update hexokit` runs without `--allow-major` against `hexokit 4.0.0` (or while installing managed `tmux 3.8a`)
- **THEN** `shll update` exits non-zero with a prompt-free stderr refusal naming `--allow-major` and session cycling, without downloading or mutating any binary
- **WHEN** `shll update --allow-major` runs on the same host
- **THEN** `shll` performs a best-effort pre-cycle snapshot, swaps managed `tmux 3.8a` + binaries atomically, and spawns the detached `Setsid: true` `shll _cycle-tmux` helper via `proc.StartDetached` to cycle the `< 3.8` servers and restart the HexoKit daemon on managed `tmux 3.8a`

### Non-Goals

- Modifying sibling repositories (`hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `hexokit-site`) — those are separate plan steps (`H4`, `U1`–`U6`, `L1`, `RS1`).
- Retiring the Homebrew tap formula update job in `.github/workflows/release.yml` — kept during the transition window so existing Homebrew users receive the migration-capable `shll` release.
- Removing `tmux-build.yml` or changing `tmux-v3.8a` tarball format — already delivered by T1.

### Design Decisions

#### Direct Release Engine Isolated in `src/internal/releases`
**Decision**: Implement all GitHub Release API queries, `versions.json` fallback, HTTP retries, SHA256 verification, pure-Go tar.gz extraction, atomic symlink swaps, managed layout resolution, and parallel worker pool inside `src/internal/releases/`.
**Why**: Preserves `TestCmdShllNoNetHTTP` (no `net/http` or `os/exec` imports in non-test `src/cmd/shll/*.go`) and gives clean `httptest.Server` + `t.TempDir()` offline unit testability.
**Rejected**: Placing HTTP/download code directly in `src/cmd/shll/` (violates `TestCmdShllNoNetHTTP` and Constitution I separation) or shelling out to `curl`/`tar` from Go (adds external tool dependencies and harder error/checksum control).
*Introduced by*: 261216-tc6j-direct-github-release-installer

#### Single-Pass Converge via `shll update --setup`
**Decision**: Add `--setup`, `--no-shell-setup`, and `--no-agent-setup` flags to `shll update` so `scripts/install.sh` finishes with a single `exec "$SHLL_BIN" update --setup "$@"` pass.
**Why**: Converges missing installs, outdated upgrades, managed `tmux >= 3.8`, legacy Homebrew cleanup, and shell+agent wiring in one pass while keeping manual `shll update` (without `--setup`) faithful to its opt-in agent-skill refresh contract.
**Rejected**: Calling `shll install "$@"` followed by `exec shll update` (performs redundant double probing/work) or forcing agent-setup on every manual `shll update` (breaks the existing opt-in guarantee).
*Introduced by*: 261216-tc6j-direct-github-release-installer

#### Re-Hoisting `rk/shims` Ahead of `shll/bin` in Shell Init & RC Block
**Decision**: Both `shll shell-init <shell>` and `shll setup shell`'s `# >>> shll >>>` block prepend `shll/bin` idempotently and, whenever `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` is present in `PATH` but not first, re-prepend `rk/shims` ahead of `shll/bin`.
**Why**: Managed `tmux` lives in `shll/bin`, and `rk tmux guard` may run earlier (e.g., in `~/.zshenv` before `~/.zshrc`); re-hoisting `rk/shims` guarantees `rk doctor`'s tmux-guard shim ordering invariant holds regardless of rc-file ordering.
**Rejected**: Blindly prepending `shll/bin` to `PATH` (puts managed `tmux` ahead of `rk/shims`, causing `rk doctor` to FAIL).
*Introduced by*: 261216-tc6j-direct-github-release-installer

### Deprecated Requirements

#### Mandatory Homebrew Prerequisite on `install`, `update`, `uninstall`, `check-updates`, `changelog`
**Reason**: Option 2 replaces Homebrew with direct GitHub Release installs as `shll`'s primary backend so fresh Linux and macOS hosts install without `sudo`, CLT, or Homebrew.
**Migration**: `shll` installs and updates directly into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/` and automatically uninstalls legacy `sahil87/tap/*` Homebrew formulas during `shll update` / `shll uninstall` when `brew` is present.

#### Per-Formula `brew trust` Ceremony During `shll install` and `shll update`
**Reason**: Direct GitHub Release downloads verify SHA256 digests directly instead of running Homebrew formulas.
**Migration**: `--no-trust` remains accepted on `shll install` as a no-op for script compatibility; `shll doctor` runs brew-trust checks only for legacy Homebrew `/Cellar/` tools when `brew` is present.

## Tasks

### Phase 1: Setup & Direct Release Engine (`src/internal/releases/`)

- [x] T001 Implement managed layout resolution (`SHLL_HOME` / `${XDG_DATA_HOME:-$HOME/.local/share}/shll`), installed-version lookup from `libexec/<tool>/current`, atomic symlink swap (`symlink` + `rename(2)`), old-version pruning, and managed removal helpers in `src/internal/releases/layout.go` with unit tests in `src/internal/releases/layout_test.go` <!-- R1 --> <!-- rework: remove unused ListManagedTools, use ToolVersionDir in AtomicSwap or remove it, add ManagedHomeWithEnv(env) so ManagedHome delegates to it -->
- [x] T002 Implement pure-Go safe `.tar.gz` extraction (path-traversal rejection, symlink escape validation, executable permission preservation, multi-file bundle support for `tu`) in `src/internal/releases/extract.go` with unit tests in `src/internal/releases/extract_test.go` <!-- R4 -->
- [x] T003 Implement GitHub Releases API resolver (`GITHUB_TOKEN`/`GH_TOKEN` bearer auth, `/releases/latest` + `/releases/tags/<tag>`), `versions.FetchManifest` fallback to direct release URLs, fail-closed SHA256 verification (asset `digest` → `checksums.txt` → `SHA256SUMS`), bounded HTTP timeouts (30s header / 5m body) + 3 retries with exponential backoff, and bounded parallel worker pool (concurrency 4) in `src/internal/releases/releases.go` with offline `httptest.Server` tests in `src/internal/releases/releases_test.go` <!-- R2, R3, R4 -->
- [x] T004 [P] Implement `tmux -V` parser and `>= 3.8` floor comparison + managed `tmux-v3.8a` release spec helpers in `src/internal/releases/tmux.go` with unit tests in `src/internal/releases/tmux_test.go` <!-- R6 -->

### Phase 2: Roster Packaging, Managed `tmux` & Core CLI Commands

- [x] T005 Update `Tool` and `shllSelf` in `src/cmd/shll/tools.go` with direct-release packaging specs (exact tarball patterns, extracted binaries, `bin/` symlinks, `PostUpdate` hook metadata for `hexokit`), extend `isRkDesktopRefusal` with `rkDesktopHeadlessLinuxToken` (`"requires a graphical display on Linux"`), and add shared installed-version / managed-home helpers in `src/cmd/shll/direct.go` with tests in `src/cmd/shll/tools_test.go` and `src/cmd/shll/direct_test.go` <!-- R1, R5, R6 --> <!-- rework: replace duplicated managedHomeFromEnv with releases.ManagedHomeWithEnv(env); prepend <shll-home>/bin to PATH in runPostUpdateHook -->
- [x] T006 Rewrite `shll install` in `src/cmd/shll/install.go` to drop the `hasBrew` gate, ensure managed `tmux >= 3.8`, install missing direct roster tools in parallel via `internal/releases`, skip refused `rk-desktop` (macOS-only + headless Linux), keep `--no-trust` as compatibility no-op, support `--dry-run`, and run `runPostInstallSetup`, updating `src/cmd/shll/install_test.go` <!-- R5, R6, R7 -->
- [x] T007 Rewrite `shll update` in `src/cmd/shll/update.go` to drop the `hasBrew` gate, resolve + download/verify missing/outdated/migrating direct tools + `shll` self + managed `tmux >= 3.8` in parallel, atomically swap binaries, invoke `hexokit`'s `PostUpdate` hook (`hexokit update --post-swap` with `hexokit daemon restart --if-running` fallback), perform best-effort legacy Homebrew `brew uninstall --ignore-dependencies sahil87/tap/<tool>` cleanup when `brew` is present, add `--setup`/`--no-shell-setup`/`--no-agent-setup`, and preserve `--dry-run`, digest, and progress UX, updating `src/cmd/shll/update_test.go` <!-- R5, R6, R8 --> <!-- rework: run refreshPlacedAgentSkills on manual shll update when total == 0 && len(legacyCleanups) == 0 -->
- [x] T008 Update `shll uninstall` in `src/cmd/shll/uninstall.go` to drop the mandatory `hasBrew` gate, remove direct-managed `bin/` + `libexec/` entries (including managed `tmux` and `shll`), and uninstall any legacy `sahil87/tap/*` Homebrew formulas when `brew` is present, updating `src/cmd/shll/uninstall_test.go` <!-- R9 -->

### Phase 3: Integration Commands & Shell Ordering

- [x] T009 [P] Update `shll check-updates` (`src/cmd/shll/check_updates.go`) and `shll changelog` (`src/cmd/shll/changelog.go`) to drop the mandatory `hasBrew` gate and resolve installed versions from direct managed layout / `--version` first (optional `brew` fallback), updating `src/cmd/shll/check_updates_test.go` and `src/cmd/shll/changelog_test.go` <!-- R9 -->
- [x] T010 [P] Update `shll doctor` (`src/cmd/shll/doctor.go`) to report `tmux >= 3.8` with version and source (`system` vs `shll-managed`, additive JSON `source` field), scope brew-trust warnings to Homebrew `/Cellar/` tools only, and update unreportable repair hints, updating `src/cmd/shll/doctor_test.go` <!-- R6, R9 -->
- [x] T011 [P] Update `shll shell-init` (`src/cmd/shll/shell_init.go`) and `shll setup shell` (`src/cmd/shll/shell_setup.go`) to idempotently prepend `shll/bin` to `PATH` while preserving `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` ahead of `shll/bin`, updating `src/cmd/shll/shell_init_test.go` and `src/cmd/shll/shell_setup_test.go` <!-- R10 -->
- [x] T012 Update root/subcommand help text in `src/cmd/shll/root.go` and `src/cmd/shll/ui.go` (and `scripts/demo.sh` / `src/cmd/shll/brew.go` cleanup of dead brew helpers) so CLI help, dry-run headers, and `TestDemoFakeToolsCoverRoster` stay accurate and green <!-- R7, R8, R9 -->

### Phase 4: Bootstrap Script, CI Workflows & Standards

- [x] T013 Rewrite `scripts/install.sh` to the ~90-line Brew-free, `sudo`-free direct POSIX installer (`curl` + `tar` preflight, SHA256 verification against `checksums.txt`, atomic install into `shll/bin/shll`, `exec "$SHLL_BIN" update --setup "$@"`, preserving verbatim `main "$@"` last line), update installer tests (`scripts/test-install-rc.sh` / `scripts/test-install-trust.sh`), and update `.github/workflows/installer.yml` <!-- R11, R12 --> <!-- rework: fix greedy sed version extraction on line 115 for multi-digit major versions -->
- [x] T014 [P] Update `.github/workflows/release.yml` to generate and upload `dist/checksums.txt` alongside `dist/*.tar.gz` while keeping the Homebrew tap update step intact <!-- R12 -->
- [x] T015 [P] Update `docs/site/standards/update.md` and `docs/site/standards/install-composition.md` for Option 2 direct installs, flipped delegation, `PostUpdate` hooks, `checksums.txt`, managed `tmux >= 3.8`, and headless Linux `rk-desktop` skip; run `./scripts/sync-standards.sh` to sync `src/cmd/shll/standards/*.md` and update descriptions in `src/cmd/shll/standards.go` <!-- R13 -->
- [x] T017 Implement `--allow-major` refusal guard (HexoKit major boundary `major(latest) > major(installed)` + live `< 3.8` tmux server socket discovery via `internal/proc` with test seam), best-effort pre-cycle layout snapshot, and detached `SysProcAttr{Setsid: true}` session-cycle helper (`shll _cycle-tmux`, `Hidden: true`, launched via `proc.StartDetached`) in `src/cmd/shll/cycle_tmux.go`, `src/cmd/shll/update.go`, `src/cmd/shll/root.go`, and `src/internal/releases/tmux.go` with unit tests in `src/cmd/shll/cycle_tmux_test.go` and `src/cmd/shll/update_test.go` <!-- R14 -->
- [x] T018 Update `docs/site/standards/update.md` to document `--allow-major` refusal/session-cycle contract, re-run `./scripts/sync-standards.sh`, and re-run full verification (`just test`, `gofmt -l`, `go vet`, `shellcheck` + `sh scripts/test-install-*.sh`, `just build`) <!-- R13, R14 -->
- [x] T016 Run full verification (`just test`, `gofmt -l`, `go vet`, `shellcheck` + `sh scripts/test-install-*.sh`, `just build`) and fix any regressions <!-- R1, R2, R3, R4, R5, R6, R7, R8, R9, R10, R11, R12, R13 -->

## Execution Order

- T001, T002, T003, T004 establish `src/internal/releases/` and block Phase 2 (`T005`–`T008`) and Phase 3 (`T009`–`T012`).
- T005 establishes roster packaging metadata and shared direct-install helpers in `src/cmd/shll/`, blocking `T006`, `T007`, `T008`, `T009`, `T010`.
- `T009`, `T010`, `T011` touch disjoint files and can execute in parallel after `T005`.
- `T013`, `T014`, `T015` touch scripts, CI workflows, and standards documents independently; `T016` runs last after all tasks complete.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/releases/layout.go` resolves `SHLL_HOME` / `${XDG_DATA_HOME:-$HOME/.local/share}/shll`, installs into `libexec/<tool>/<ver>/` with relative `current` and `bin/<cmd>` symlinks, derives installed version from `current`, and prunes old versions without creating any state/DB file
- [x] A-002 R2: `src/internal/releases/releases.go` queries GitHub Releases API (with `GITHUB_TOKEN`/`GH_TOKEN` when set) and falls back to `versions.FetchManifest` + direct release download URLs when the API fails
- [x] A-003 R3: `src/internal/releases/releases.go` enforces fail-closed SHA256 verification (asset `digest` → `checksums.txt` → `SHA256SUMS`), 30s header / 5m body timeouts, and up to 3 exponential-backoff retries on transient errors
- [x] A-004 R4: `src/internal/releases/extract.go` and `releases.go` extract `.tar.gz` safely in pure Go (rejecting path traversal / escaping symlinks, preserving multi-file bundles like `tu`), swap symlinks atomically via `rename(2)`, and run parallel downloads with concurrency 4
- [x] A-005 R5: `src/cmd/shll/tools.go` declares the exact packaging specs for `shll` and all 7 direct roster tools (`Roster` order and length 8 preserved) and `isRkDesktopRefusal` matches both macOS-only and headless Linux refusal tokens
- [x] A-006 R6: `shll install` and `shll update` provision managed `tmux 3.8a` from `tmux-v3.8a` whenever no `tmux >= 3.8` exists (reusing existing `>= 3.8` without downloading), and `shll doctor` reports `tmux` version + source (`system` vs `shll-managed`)
- [x] A-007 R7: `shll install` installs missing tools + managed `tmux >= 3.8` without requiring `brew`, accepts `--no-trust` as no-op, skips refused `rk-desktop`, supports `--dry-run`, and runs post-install shell + agent setup
- [x] A-008 R8: `shll update` updates/installs/migrates direct tools + `shll` self without requiring `brew`, executes `hexokit`'s `PostUpdate` hook (`hexokit update --post-swap` with `daemon restart --if-running` fallback), cleans up legacy `sahil87/tap/*` Homebrew formulas when `brew` is present, and supports `--setup`/`--no-shell-setup`/`--no-agent-setup`
- [x] A-009 R9: `shll uninstall`, `shll check-updates`, `shll changelog`, and `shll doctor` operate cleanly without `brew` on direct-managed installations while still handling legacy Homebrew formulas when `brew` is present
- [x] A-010 R10: `shll shell-init <shell>` and `shll setup shell` idempotently prepend `shll/bin` to `PATH` while keeping `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` ahead of `shll/bin` whenever present
- [x] A-011 R11: `scripts/install.sh` is a direct POSIX `sh` bootstrap (~90 lines, `curl` + `tar` preflight only, SHA256 verification against `checksums.txt`, atomic install into `shll/bin/shll`, `exec "$SHLL_BIN" update --setup "$@"`) whose last non-empty line is verbatim `main "$@"`
- [x] A-012 R12: `.github/workflows/release.yml` generates and uploads `dist/checksums.txt` alongside `dist/*.tar.gz`, and `.github/workflows/installer.yml` + shell test scripts validate the direct Brew-free, `sudo`-free installer
- [x] A-013 R13: `docs/site/standards/update.md` and `docs/site/standards/install-composition.md` reflect Option 2 direct installs, flipped delegation, `PostUpdate` hooks, `checksums.txt`, managed `tmux >= 3.8`, and `--allow-major` session-cycle protection, and are byte-identical to `src/cmd/shll/standards/*.md`
- [x] A-034 R14: `shll update` refuses without mutating any binary (exit non-zero, prompt-free stderr naming `--allow-major`) when `hexokit` would cross a major version boundary (`major(latest) > major(installed)`) or when installing managed `tmux >= 3.8` while live `< 3.8` tmux servers exist, and does NOT trigger on a fresh machine with no existing `hexokit` and no live `< 3.8` tmux servers
- [x] A-035 R14: `shll update --allow-major` performs a best-effort pre-cycle layout snapshot when the HexoKit daemon is running, swaps managed `tmux >= 3.8` + binaries atomically, and spawns detached `shll _cycle-tmux` via `proc.StartDetached` (`SysProcAttr{Setsid: true}`) when live `< 3.8` tmux servers exist
- [x] A-036 R14: `shll _cycle-tmux` is `Hidden: true` (excluded from `--help` and `shll help-dump`), kills non-`rk-daemon` `< 3.8` tmux servers before stopping `rk-daemon`, and restarts `hexokit daemon start --if-not-running` with `<shll-home>/bin` prepended to `PATH`
- [x] A-037 R14: Unit tests verify major-version boundary detection (`3.44.0 → 4.0.0` vs `3.43.4 → 3.44.0` vs fresh `"" → 4.0.0`), live `< 3.8` tmux server refusal without `--allow-major`, `--allow-major` pre-cycle snapshot + detached spawn argv, and `runCycleTmux` ordering (non-`rk-daemon` first, `rk-daemon` last, daemon restart with `shll/bin` on `PATH`)

### Behavioral Correctness

- [x] A-014 R8: `shll update hexokit` runs `hexokit update --post-swap` when `--post-swap` is advertised in `hexokit update --help`, and falls back to `hexokit daemon restart --if-running` on older `hexokit` binaries
- [x] A-015 R8: Manual `shll update` (without `--setup`) preserves the opt-in agent-skill invariant (only refreshes already-placed skills), whereas `shll update --setup` runs full `runPostInstallSetup`
- [x] A-016 R10: Sourcing `eval "$(shll shell-init zsh)"` or `eval "$(shll shell-init bash)"` twice does not duplicate `shll/bin` in `PATH` and keeps `rk/shims` earlier than `shll/bin`

### Removal Verification

- [x] A-017 R7: No mandatory `hasBrew` failure path remains in `shll install`, `shll update`, `shll uninstall`, `shll check-updates`, or `shll changelog`
- [x] A-018 R11: All Homebrew bootstrap, `sudo` preflight, `apt-get` prerequisite install, and CLT/shellenv logic is removed from `scripts/install.sh`

### Scenario Coverage

- [x] A-019 R2: Unit tests verify GitHub API happy path, `GITHUB_TOKEN`/`GH_TOKEN` header injection, and automatic fallback to `versions.json` + direct download URLs on API 403/500
- [x] A-020 R3: Unit tests verify SHA256 verification via API `digest`, `checksums.txt`, and `SHA256SUMS`, fail-closed behavior on mismatch/missing digest, and retry backoff on 503/network error
- [x] A-021 R4: Unit tests verify multi-file bundle preservation (`tu` with `vendor/` + `tu.default.conf`), atomic symlink swap leaving old version pruned, parallel worker concurrency bound, and path-traversal rejection
- [x] A-022 R5: Unit tests verify headless Linux `rk-desktop` refusal causes clean skip-with-note in both `shll install` and `shll update`
- [x] A-023 R6: Unit tests verify `tmux >= 3.8` system reuse, managed `tmux 3.8a` download when system `tmux < 3.8` or absent, and `shll doctor` `tmux` text + `--json` output
- [x] A-024 R8: Unit tests verify legacy Homebrew `brew uninstall --ignore-dependencies sahil87/tap/<tool>` cleanup on migration and non-fatal warning when legacy brew uninstall fails
- [x] A-025 R11: Shell tests verify `scripts/install.sh` preflight (`curl`/`tar`), OS/arch detection, SHA256 pass and fail-closed mismatch, flag forwarding, ignored-tool-names notice, and `main "$@"` last-line anchor under `sh` and `dash`

### Edge Cases & Error Handling

- [x] A-026 R3: A partial or failed download for one tool in a parallel batch does not corrupt other tools or leave dangling symlinks in `bin/` or `libexec/`
- [x] A-027 R9: `shll uninstall` refuses non-TTY stdin without `--yes` and cleans up cleanly even when `shll` removes its own `bin/shll` symlink and `libexec/shll/` directory

### Code Quality

- [x] A-028 Pattern consistency: New Go code and tests follow existing `shll` naming, error-handling, named-constant, and test-seam conventions (`internal/proc`, `internal/changelog`, `internal/versions`)
- [x] A-029 No unnecessary duplication: Version comparison reuses `internal/changelog.CompareVer`/`NormalizeVer` and manifest fallback reuses `internal/versions.FetchManifest`
- [x] A-030 Subprocess isolation (Constitution I): Every external command invocation in `src/cmd/shll/` routes through `internal/proc`; `TestCmdShllNoNetHTTP` passes (no `os/exec` or `net/http` imports in non-test `src/cmd/shll/*.go`)
- [x] A-031 Named constants & focused functions: No magic strings/timeouts or monolithic >50-line god functions without clear justification; no hardcoded `/opt/homebrew` or `/usr/local` paths
- [x] A-032 Full test suite green: `just test` (both `src/` and `src/telemetry/`), `gofmt -l`, `go vet`, `TestStandardsEmbedMatchesCanonical`, and `TestDemoFakeToolsCoverRoster` all pass

### Security

- [x] A-033 R3, R4: All downloaded archives are SHA256-verified (fail closed) prior to extraction, tar extraction rejects `..`/absolute/escaping-symlink entries, and `scripts/install.sh` verifies `shll` SHA256 before executing it

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/cmd/shll/install.go:333-338` (`installArgv`) — former Homebrew/delegated install argv helper now has zero call sites after `shll install` moved to direct releases
- `src/cmd/shll/update.go:21,660-680` (`skipBrewUpdateFlag`, `toolSupportsSkipFlag`, `appendArg`) — former `--skip-brew-update` capability probe and slice-copy helper now have zero call sites after `shll update` moved to direct releases

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Isolate all HTTP download, checksum verification, tar.gz extraction, atomic layout swap, and parallel worker logic in `src/internal/releases/` | Required by plan § S1.2 and enforced by existing `TestCmdShllNoNetHTTP` guard | S:95 R:90 A:95 D:95 |
| 2 | Certain | Managed root resolves `SHLL_HOME` if non-empty, else `${XDG_DATA_HOME:-$HOME/.local/share}/shll`, deriving installed versions from `libexec/<tool>/current` with zero DB/state files | Plan § S1.1 + Constitution II (stateless) | S:95 R:85 A:95 D:95 |
| 3 | Certain | Preserve `Roster` order and `len(Roster) == 8` (`tmux` is a managed runtime dependency outside `Roster`, `shll` remains `shllSelf`) | Preserves `TestRosterOrder`, `TestShllSelf_NotInRoster`, and `shll list`/`version` roster contracts | S:90 R:90 A:95 D:95 |
| 4 | Certain | Retain `Update Homebrew tap` job in `.github/workflows/release.yml` alongside `dist/checksums.txt` upload and keep `--no-trust` on `shll install` as a no-op | Smooth transition for existing Homebrew users and automation scripts | S:80 R:95 A:90 D:85 |
| 5 | Confident | Add `--setup`, `--no-shell-setup`, and `--no-agent-setup` to `shll update` so `scripts/install.sh` converges in a single `exec "$SHLL_BIN" update --setup "$@"` pass while manual `shll update` keeps opt-in agent-skill semantics | Satisfies plan § S1.6 single-pass converge without regressing opt-in agent-setup contract on manual updates | S:75 R:85 A:80 D:75 |
| 6 | Confident | Trigger `hexokit` `PostUpdate` hook (`hexokit update --post-swap` with `daemon restart --if-running` fallback) whenever `hexokit` is swapped (installed, upgraded, or migrated from Homebrew) | Preserves daemon restart / post-swap leg without needlessly restarting an already up-to-date daemon | S:75 R:85 A:80 D:75 |
| 7 | Confident | Add `tmux` row to `shll doctor` with additive `source` (`"system"` / `"shll-managed"`) field on JSON items | Plan § S1.3; additive JSON keeps existing consumers compatible | S:75 R:85 A:80 D:75 |
| 8 | Certain | Implement `--allow-major` guard, best-effort pre-cycle snapshot, and detached `shll _cycle-tmux` (`Hidden: true`, launched via `proc.StartDetached` with `SysProcAttr{Setsid: true}`) per urgent plan update `c6fb22729` | Plan § S1.5; reuses `internal/proc.StartDetached`, preserves Constitution I & VII, and guarantees `rk-daemon` cycling never kills `shll update` mid-flight | S:95 R:85 A:95 D:90 |

8 assumptions (5 certain, 3 confident, 0 tentative).
