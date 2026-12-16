# Intake: Direct GitHub Release Installer & Updater (Option 2)

**Change**: 261216-tc6j-direct-github-release-installer
**Created**: 2026-12-16

## Origin

> Execute step S1 (Option 2 Direct GitHub Release installer/updater: parallel downloads, SHA256 verify, atomic swap, managed tmux >= 3.8, PostUpdate hook, headless rk-desktop skip token, legacy Brew keg cleanup, direct scripts/install.sh preserving main "$@" anchor, checksums.txt in release.yml, updated standards/update.md + install-composition.md) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-fast-host-link-and-direct-install.md. Read the whole plan first (Decisions and Rules bind you), then implement only the S1 Brief.

Initiated as a one-shot `/fab-new` targeting **Step S1** of the cross-repo plan `26-12-16-fast-host-link-and-direct-install.md` (authored from a `/fab-discuss` session on 2026-12-16). Prerequisite **T1** (`261216-6eh4-tmux-static-build-workflow` — static/self-contained `tmux 3.8a` release workflow) is already merged in this repository.

## Why

1. **Homebrew in the critical path causes hangs, bloat, and friction on fresh machines.** Every HexoKit toolkit CLI (`shll`, `hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`) is already distributed as a prebuilt static binary on GitHub Releases, while `rk-desktop` and `code-server` already bypass Homebrew. Keeping Homebrew as `shll`'s primary install/update backend triggers multi-minute GitHub API / CDN stalls, requires passwordless `sudo` + `build-essential` on Linux and CLT/Homebrew bootstrap on macOS, runs 7 separate sequential `brew` invocations, unlinks kegs during upgrades, and slows fresh host onboarding to 5–10 minutes.
2. **Stock OS `tmux` versions diverge across hosts.** HexoKit is raising its `tmux` floor from `3.4` to `3.8` (`H4`), and stock Linux distros (e.g., Debian 12's `3.3a`) and fresh macOS machines do not ship `tmux >= 3.8`. Under direct installs without Homebrew, `shll` must provision a managed, SHA256-verified prebuilt static `tmux >= 3.8` binary from `sahil87/shll`'s `tmux-v3.8a` release whenever no `tmux >= 3.8` is already on `PATH`.
3. **Headless Linux VMs must skip `rk-desktop`.** `H2` adds a headless Linux refusal to `xk desktop status`/`install` when no graphical display is set; `shll` must recognize that refusal token so `shll install` and `shll update` skip `rk-desktop` cleanly instead of failing.
4. **Why Option 2 (direct GitHub Releases in `shll`) over alternatives.** Replacing Homebrew with a parallel, SHA256-verified, atomically swapped direct-download engine in `shll` eliminates `sudo`, Ruby/Homebrew bootstrap, and multi-minute unlink windows, cuts fresh toolkit installs to ~10–15 seconds, and lets all sub-tools flip `<tool> update` to delegate *up* to `shll update <tool>` (Wave 4: `H4`, `U1`–`U6`) with zero duplicated download logic.

## What Changes

### 1. Managed Install Layout (`src/internal/releases/` + `src/cmd/shll/`)

Zero Homebrew, zero `sudo`. Managed root resolves from:

- `SHLL_HOME` if set and non-empty (test/override seam), else
- `${XDG_DATA_HOME:-$HOME/.local/share}/shll`

Directory layout under the managed root:

```
<shll-home>/
├── bin/
│   ├── shll    -> ../libexec/shll/current/shll
│   ├── hexokit -> ../libexec/hexokit/current/hexokit
│   ├── xk      -> ../libexec/hexokit/current/hexokit
│   ├── rk      -> ../libexec/hexokit/current/hexokit
│   ├── run-kit -> ../libexec/hexokit/current/hexokit
│   ├── fab     -> ../libexec/fab-kit/current/fab
│   ├── fab-kit -> ../libexec/fab-kit/current/fab-kit
│   ├── gig     -> ../libexec/gig/current/gig
│   ├── wt      -> ../libexec/wt/current/wt
│   ├── idea    -> ../libexec/idea/current/idea
│   ├── tu      -> ../libexec/tu/current/tu
│   ├── hop     -> ../libexec/hop/current/hop
│   └── tmux    -> ../libexec/tmux/current/tmux    (only when shll-managed)
└── libexec/
    └── <tool>/
        ├── <version>/    # extracted release contents (preserves multi-file bundles like tu's vendor/ + tu.default.conf)
        └── current -> <version>   # relative symlink flipped atomically via symlink + rename(2)
```

Atomic swap invariants:
- Extract verified tarball into a temporary staging directory under `libexec/<tool>/` (same filesystem as `current`, guaranteeing atomic `rename(2)` with no `EXDEV`).
- Move staging dir into `libexec/<tool>/<version>/` (replacing any stale dir for the same version cleanly).
- Atomically flip `libexec/<tool>/current` by creating a temporary symlink in `libexec/<tool>/` pointing to `<version>` and calling `os.Rename` over `current`.
- Atomically create/update each `bin/<cmd>` symlink pointing to `../libexec/<tool>/current/<bin>` via temp symlink + `os.Rename` (<1 ms, zero dangling-path window).
- Prune older version directories under `libexec/<tool>/` after the swap succeeds.
- Installed version detection for a managed tool reads the `libexec/<tool>/current` symlink target (e.g., `0.6.4`) and verifies the primary binary exists; no database or state file is created (Constitution II).

### 2. Exact Roster Packaging Spec (`src/cmd/shll/tools.go`)

Extend `Tool` with direct-release packaging metadata (keeping `Roster` order and `len(Roster) == 8` intact so `TestRosterOrder` and `TestShllSelf_NotInRoster` remain satisfied):

| Entry | Repo (`sahil87/<repo>`) | Tarball Pattern (`{os}`, `{arch}`) | Extracted Binaries / Bundle | Symlinks in `bin/` | Post-Swap Hook |
|---|---|---|---|---|---|
| `shll` (self) | `shll` | `shll-{os}-{arch}.tar.gz` | `shll` | `shll` | — |
| `hexokit` | `hexokit` | `hexokit-{os}-{arch}.tar.gz` | `hexokit` | `hexokit`, `xk`, `rk`, `run-kit` | `hexokit update --post-swap` *(fallback: `hexokit daemon restart --if-running` if `--post-swap` not in `hexokit update --help`)* |
| `rk-desktop` | `hexokit` | *(delegated)* | `rk desktop install` / `update` | *(managed by `rk desktop`)* | — |
| `fab-kit` | `fab-kit` | `brew-{os}-{arch}.tar.gz` | `fab`, `fab-kit` | `fab`, `fab-kit` | — |
| `gig` | `gig` | `gig-{os}-{arch}.tar.gz` | `gig` | `gig` | — |
| `wt` | `wt` | `wt-{os}-{arch}.tar.gz` | `wt` | `wt` | — |
| `idea` | `idea` | `idea-{os}-{arch}.tar.gz` | `idea` | `idea` | — |
| `tu` | `tu` | `tu-go-{os}-{arch}.tar.gz` | `tu`, `vendor/`, `tu.default.conf` (all preserved in `libexec/tu/<ver>/`) | `tu` → `../libexec/tu/current/tu` | — |
| `hop` | `hop` | `hop-{os}-{arch}.tar.gz` | `hop` | `hop` | — |
| `tmux` *(managed dep, not in `Roster`)* | `shll` (tag `tmux-v3.8a`) | `tmux-3.8a-{os}-{arch}.tar.gz` | `tmux` | `tmux` | — |

Platform identifiers: `darwin`/`linux` × `amd64`/`arm64` (derived from `runtime.GOOS`/`runtime.GOARCH`, overridable via test seams).

### 3. Download, Verification & Concurrency Engine (`src/internal/releases/`)

New internal package `src/internal/releases/` keeping `net/http` isolated out of `src/cmd/shll/` (preserving `TestCmdShllNoNetHTTP` and Constitution I):

- **Release resolution**:
  - Primary: GitHub Releases API `GET https://api.github.com/repos/sahil87/<repo>/releases/latest` (or `/releases/tags/<tag>` for pinned releases like `tmux-v3.8a`). Sends `Accept: application/vnd.github+json` and, when `GITHUB_TOKEN` or `GH_TOKEN` is set in the environment, `Authorization: Bearer <token>` to avoid unauthenticated rate limits.
  - Fallback (when GitHub API fails / 403 rate-limited / 5xx): consult `versions.FetchManifest(ctx)` (`https://hexokit.com/versions.json` → `https://shll.ai/versions.json`), resolve the latest version tag `v<latest>`, and construct direct asset URLs `https://github.com/sahil87/<repo>/releases/download/v<ver>/<asset>` (not subject to API rate limits).
- **Strict SHA256 verification (fail closed)**:
  - Primary digest source: GitHub Release API asset `digest` field (`"sha256:<64-hex>"`) when present on the matching tarball asset.
  - Secondary digest source (when API `digest` is empty or on the `versions.json` fallback path): fetch `checksums.txt` (falling back to `SHA256SUMS` if `checksums.txt` returns 404) from the same release and parse `<64-hex>  <filename>` / `<64-hex> <filename>` / `<64-hex> *<filename>`.
  - Compute SHA256 while streaming the tarball download to a temp file; compare constant-time/exact hex lowercase. **Fail closed** on mismatch, malformed checksum, or missing digest — delete temp file and return a clear error without touching `libexec/` or `bin/`.
- **Bounded retries & timeouts**:
  - Custom `http.Transport` / client with 30s connect + TLS + response-header timeout and 5m per-download body timeout (using `context.WithTimeout` per attempt).
  - Up to 3 retries with exponential backoff (e.g., 500ms, 1s, 2s; swappable sleep seam for tests) on HTTP 5xx, 429, or transient network errors; never retry 4xx (except 429) or checksum mismatches.
- **Safe tar.gz extraction**:
  - Pure Go (`compress/gzip` + `archive/tar`) — no external `tar` subprocess required inside `shll`.
  - Reject path traversal (`..` segments, absolute paths, symlink targets escaping the extract directory).
  - Preserve file permissions (ensuring declared binary files are executable `0o755`) and symlinks within the bundle.
  - Support both flat tarballs (`<bin>` at archive root) and single-prefix-dir tarballs if encountered, while preserving nested dirs like `tu`'s `vendor/`.
- **Parallel worker pool**:
  - Download, verify, and stage target tools concurrently with bounded concurrency (`defaultConcurrency = 4`).
  - Return results indexed in deterministic caller/roster order; perform atomic swaps cleanly and report progress clearly.
- **Test seams**: swappable API base URL, download base URL, HTTP client, manifest fetcher, backoff sleep, GOOS/GOARCH, and `SHLL_HOME` so every happy path, retry, fallback, checksum mismatch, and atomic swap is unit-tested offline via `httptest.Server`.

### 4. Managed `tmux >= 3.8` Provisioning

- Constants: `tmuxMinMajor = 3`, `tmuxMinMinor = 8`, `tmuxReleaseTag = "tmux-v3.8a"`, `tmuxReleaseVersion = "3.8a"`, `tmuxTarballPattern = "tmux-3.8a-{os}-{arch}.tar.gz"`.
- Version parser: parse `tmux -V` output (e.g., `tmux 3.8`, `tmux 3.8a`, `tmux next-3.9` → major, minor) via simple numeric parsing; check `major > 3 || (major == 3 && minor >= 8)`.
- Provisioning decision (`ensureTmux`):
  1. Check `tmux` on `PATH` (via `proc.Run(ctx, "tmux", "-V")` bounded by `versionTimeout` and `proc.Path("tmux")`).
  2. If a non-managed `tmux` on `PATH` already satisfies `>= 3.8` → reuse system `tmux` (no download).
  3. Else if `<shll-home>/bin/tmux` exists and satisfies `>= 3.8` → already provisioned (no download).
  4. Else → download `tmux-3.8a-{os}-{arch}.tar.gz` from `sahil87/shll` release `tmux-v3.8a`, verify SHA256, install atomically into `libexec/tmux/3.8a/` + `bin/tmux`.
- `shll doctor` surfaces `tmux` status:
  - Reports `tmux` version and source (`system` vs `shll-managed`).
  - `OK` when `tmux >= 3.8` is runnable; `FAIL` with suggestion `run 'shll install'` when missing or `< 3.8`.
  - Additive `source` (`"system"` / `"shll-managed"`, `omitempty`) on `doctorResult` in `--json` so existing consumers continue to parse unchanged.

### 5. Headless Linux `rk-desktop` Skip (`src/cmd/shll/tools.go`)

- Extend `isRkDesktopRefusal(out []byte)` to recognize both:
  - `rkDesktopRefusalToken = "rk desktop is macOS-only"` (existing)
  - `rkDesktopHeadlessLinuxToken = "requires a graphical display on Linux"` (from `H2`'s `errDesktopHeadlessLinux`)
- Both `shll install` and `shll update` already route `rk desktop status` non-zero refusals through `isRkDesktopRefusal` → `installRefused` → clean skip-with-note (`note: rk-desktop skipped — ...`).

### 6. CLI Commands: `install`, `update`, `uninstall`, `check-updates`, `changelog`, `doctor`

- **`shll install`** (`src/cmd/shll/install.go`):
  - Drops the `hasBrew` requirement completely (zero `brew` prerequisite).
  - Keeps rejecting positional tool names (`installToolNamesRejected`).
  - Keeps `--no-trust` flag as an accepted compatibility no-op.
  - Ensures managed `tmux >= 3.8` (unless `--dry-run`, which previews it).
  - Identifies missing direct roster tools (not installed in `<shll-home>/libexec/<tool>/current` and not runnable on `PATH`), downloads/verifies them in parallel (concurrency 4), and atomically installs them.
  - Runs delegated `rk-desktop` install (`rk desktop install`, skipped with note on platform/headless refusal or missing `rk`).
  - Runs `runPostInstallSetup` (`shll setup shell` + `shll setup agent --yes`, honoring `--no-shell-setup` / `--no-agent-setup`, skipped under `--dry-run`).
  - `--dry-run` previews the planned direct installs, managed `tmux` (if needed), and delegated `rk-desktop` without writes.
- **`shll update [tool...]`** (`src/cmd/shll/update.go`):
  - Drops the `hasBrew` requirement completely.
  - Works with no args (whole roster + `shll` self + `tmux >= 3.8` check) or named targets (`shll update hexokit`, `shll update shll`, `shll update gig wt`, plus legacy aliases `rk`/`run-kit` → `hexokit`).
  - Single parallel pass (concurrency 4) resolves latest versions and downloads/verifies only tools that are missing, outdated (`installed < latest`), or migrating from a legacy Homebrew install into `<shll-home>`.
  - Atomically swaps each downloaded tool (including `shll` self-upgrade via `libexec/shll/current` + `bin/shll`).
  - Runs `PostUpdate` hook after swapping `hexokit`:
    - Capability-probe `<shll-bin>/hexokit update --help` (via `internal/proc`) for `--post-swap`.
    - If present: run `<shll-bin>/hexokit update --post-swap` (streamed, null stdin).
    - Fallback (older `hexokit` pre-`H4`): run `<shll-bin>/hexokit daemon restart --if-running`.
  - **Major-version & tmux session-cycling guard (`--allow-major` flag — added per plan update `c6fb22729`)**:
    - Add `--allow-major` bool flag on `shll update`.
    - Before swapping `hexokit` across a **major version boundary** (`major(latest) > major(installed)`, e.g. `3.x → 4.x`) **OR** before installing managed `tmux 3.8+` while any live tmux server on the host is running `< 3.8`:
      - If `--allow-major` is **NOT** passed: **refuse without mutating `hexokit`, `tmux`, or any other binary** (exit non-zero with a clear, prompt-free message on stderr conforming to `standards/update.md`'s no-interactive-prompt rule: *"HexoKit v\<latest\> is a major release requiring tmux >= 3.8 and will cycle all running tmux sessions on this computer. Run `shll update --allow-major` (or confirm the major-update prompt in HexoKit) only when you are ready to cycle all sessions."*). On a fresh machine with no existing `hexokit` and no live `< 3.8` tmux servers, the guard does NOT trigger.
      - If `--allow-major` **IS** passed:
        1. Best-effort pre-cycle layout snapshot: if `hexokit`/`xk` is installed and daemon is running, trigger a fresh layout snapshot (best-effort, bounded timeout, non-fatal — never killing `rk-daemon` synchronously before swap completes).
        2. Download & atomically swap managed `tmux >= 3.8` (if system tmux `< 3.8` — also included when `hexokit` crosses a major boundary even in targeted `shll update hexokit --allow-major`) and all target binaries into `<shll-home>/bin`.
        3. **Detached session cycle (`SysProcAttr{Setsid: true}` via `proc.StartDetached`):** if live `< 3.8` tmux servers exist (including `rk-daemon`, which may host the `rk-jobs` pane running `shll update`!), spawn a detached helper (`shll _cycle-tmux`, `Hidden: true`) that waits briefly, kills non-`rk-daemon` `< 3.8` servers first (allowing HexoKit's snapshotter to tombstone them), then cleanly stops `rk-daemon` (`hexokit daemon stop` + `tmux -L rk-daemon kill-server`), and starts `<new-hexokit> daemon start --if-not-running` (or runs `hexokit update --post-swap` with `<shll-home>/bin` prepended to `PATH`) so the daemon boots on the new managed `tmux >= 3.8` + new `hexokit` binary without killing the upgrade mid-flight.
  - **Legacy Homebrew migration cleanup**: when `hasBrew(ctx)` is true, for each direct tool (and `shll`) now managed under `<shll-home>/bin/`, check `brew list --formula --versions sahil87/tap/<tool>`; if installed, run `brew uninstall --ignore-dependencies sahil87/tap/<tool>` (printing a migration note, best-effort — warn on failure, never fail the update) so stale `/opt/homebrew/bin/<tool>` or `/home/linuxbrew/.linuxbrew/bin/<tool>` symlinks cannot shadow `<shll-home>/bin/<tool>`.
  - Runs delegated `rk-desktop` (`rk desktop install` if absent and supported, `rk desktop update` if installed; skips cleanly on macOS-only or headless Linux refusal).
  - Refreshes placed agent skills (`refreshPlacedAgentSkills`) at end of run.
  - Adds `--setup`, `--no-shell-setup`, and `--no-agent-setup` flags on `shll update`: when `--setup` is passed (used by `scripts/install.sh`'s single-pass converge), runs `runPostInstallSetup` (honoring `--no-shell-setup`/`--no-agent-setup`) instead of only the placement-gated skill refresh; manual `shll update` without `--setup` preserves the existing opt-in skill refresh contract.
  - Preserves `--dry-run`, `--yes`/`-y` compatibility flag, OSC 9;4 progress, summary tail, and `What changed:` release digest (`printUpdateDigest`).
- **`shll uninstall`** (`src/cmd/shll/uninstall.go`):
  - Drops the mandatory `hasBrew` gate.
  - Inventories direct-managed tools (including managed `tmux` and `shll` itself under `<shll-home>/libexec` + `bin`) AND, when `brew` is present, any remaining legacy `sahil87/tap/*` Homebrew formulas.
  - Removes managed `bin/` symlinks and `libexec/` directories (pruning empty `bin/`, `libexec/`, and `<shll-home>` dirs), and uninstalls any legacy Homebrew formulas in one `brew uninstall --ignore-dependencies ...` call.
  - Preserves confirmation prompt (`Proceed? [y/N]`), non-TTY refusal without `--yes`, `--dry-run`, `rk-desktop`/daemon/shell cleanup guidance, and farewell message.
- **`shll check-updates` & `shll changelog`** (`src/cmd/shll/check_updates.go`, `src/cmd/shll/changelog.go`):
  - Drop the mandatory `hasBrew` gate so both commands work on Brew-free machines!
  - Resolve installed versions via a unified helper: check direct managed `libexec/<tool>/current` symlink first, then `<tool> --version` probe (or `shllSelfVersion()` for `shll`), falling back to `brew list` only if `brew` is present and the tool is not directly managed.
- **`shll doctor`** (`src/cmd/shll/doctor.go`):
  - Drops the brew-trust WARN for direct-managed tools (only applies the brew-trust check when a tool is Homebrew-managed under `/Cellar/` and `brew` is present).
  - Updates `suggestUnreportableFmt` to suggest `shll update` / `shll install` (instead of `brew reinstall`).
  - Adds the `tmux >= 3.8` check showing version and source (`system` vs `shll-managed`).

### 7. PATH & `rk tmux guard` Ordering (`shll shell-init` & `shll setup shell`)

- **`shll shell-init <shell>`** (`src/cmd/shll/shell_init.go`):
  - Before emitting per-tool init blocks, emits an eval-safe, idempotent POSIX shell snippet that:
    1. Prepends `${XDG_DATA_HOME:-$HOME/.local/share}/shll/bin` (or `$SHLL_HOME/bin` if `SHLL_HOME` was used) to `PATH` only if not already present.
    2. If `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` is already in `PATH` and not first, keeps it ahead of `shll/bin` so `rk doctor`'s tmux-guard shim invariant is always preserved even when managed `tmux` lives in `shll/bin`.
  - Still remains 100% eval-safe (no ANSI, no non-shell diagnostics on stdout, valid for both `zsh` and `bash`).
- **`shll setup shell`** (`src/cmd/shll/shell_setup.go`):
  - Updates the `# >>> shll >>>` managed rc block to ensure `${XDG_DATA_HOME:-$HOME/.local/share}/shll/bin` is on `PATH` (preserving `rk/shims` ahead of `shll/bin` when present) **before** `eval "$(shll shell-init <shell>)"`, so fresh login/interactive shells resolve `shll` itself without Homebrew's `brew shellenv`.
  - Keeps sentinel migration from legacy `# >>> shll shell-init >>>`, idempotent rewrites, symlink preservation, `--print`, `--uninstall`, and `--rc-file`.

### 8. Direct `scripts/install.sh`, Tests & CI Workflows

- **`scripts/install.sh`** (rewritten to clean ~90-line POSIX `sh`):
  - Preflight checks `curl` and `tar` only — zero `sudo`, zero `git`, zero `build-essential`, zero Homebrew, zero CLT bootstrap.
  - Detects OS (`Darwin` → `darwin`, `Linux` → `linux`) and arch (`x86_64|amd64` → `amd64`, `arm64|aarch64` → `arm64`).
  - Downloads `shll-${os}-${arch}.tar.gz` and `checksums.txt` from `${SHLL_RELEASE_BASE_URL:-https://github.com/sahil87/shll/releases/latest/download}`.
  - Verifies SHA256 using `sha256sum` or `shasum -a 256` (fail closed on mismatch, missing entry, or missing hash tool).
  - Extracts `shll` atomically into `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin/shll` (and sets up `PATH` for the current process).
  - For fresh zsh accounts lacking `~/.zshrc`, creates an empty `~/.zshrc` so `shll setup shell` can wire it cleanly.
  - Preserves flag forwarding (`--no-agent-setup`, `--no-shell-setup`, `--dry-run`) and the ignored-positional-tool-names notice.
  - Runs ONE unified converge step: `exec "$SHLL_BIN" update --setup "$@"`.
  - **CRITICAL INVARIANT**: Last non-empty line MUST remain verbatim `main "$@"` so `hexokit-site`'s `scripts/check-install.mjs` deploy guard passes unchanged.
- **`.github/workflows/release.yml`**:
  - Right after `Cross-compile`, generate `dist/checksums.txt`:
    ```bash
    (cd dist && LC_ALL=C sha256sum shll-*.tar.gz > checksums.txt)
    ```
  - Include `dist/checksums.txt` in `softprops/action-gh-release` `files:` alongside `dist/*.tar.gz`.
  - Keep the existing `Update Homebrew tap` step intact during the transition window so legacy Homebrew users can upgrade to the migration-capable `shll` release.
- **Installer tests & `.github/workflows/installer.yml`**:
  - Update shell test scripts (`scripts/test-install-rc.sh` / new `scripts/test-install.sh`) to cover the direct installer: `curl`/`tar` preflight, OS/arch mapping, SHA256 pass + fail-closed mismatch, atomic install into `SHLL_HOME`, `main "$@"` last-line anchor check, flag forwarding, ignored-tool-names notice, and POSIX `sh`/`dash`/`shellcheck` conformance.
  - Update `.github/workflows/installer.yml` so the `debian12` job verifies a completely Brew-free, `sudo`-free, `tmux`-free container install succeeds directly!

### 9. Toolkit Standards (`docs/site/standards/` + `src/cmd/shll/standards/`)

- Update `docs/site/standards/update.md`:
  - Document Option 2 direct GitHub Release installation and flipped delegation: `shll` owns binary download, SHA256 verification, atomic swap into `shll/libexec` + `shll/bin`, and optional `PostUpdate` hooks (`hexokit update --post-swap`).
  - Document each sub-tool's standalone `<tool> update` delegating *up* to `shll update <tool>` (with `/Cellar/` Homebrew fallback only when `shll` is absent, and retaining `--skip-brew-update` as a compatibility no-op).
  - Document the release `checksums.txt` artifact requirement alongside platform `.tar.gz` tarballs.
  - Update scope to include all 7 direct CLI tools (`hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`).
- Update `docs/site/standards/install-composition.md`:
  - Document direct GitHub Release installation via `shll install` / `shll update` into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/` as the primary install path (no Homebrew prerequisite, managed `tmux >= 3.8`, headless Linux `rk-desktop` skip, legacy Homebrew tap formula cleanup).
  - Update missing-sibling hint guidance (`shll install` instead of `brew install sahil87/tap/<tool>`).
- Run `./scripts/sync-standards.sh` (`just sync-standards`) to update `src/cmd/shll/standards/update.md` and `src/cmd/shll/standards/install-composition.md` and update `standardsRoster` descriptions in `src/cmd/shll/standards.go` as needed so `TestStandardsEmbedMatchesCanonical` passes.

## Affected Memory

- `internal/releases`: (new) Direct GitHub Release download, SHA256 verification, `versions.json` fallback, bounded retries, safe tar.gz extraction, atomic symlink swap, and parallel worker pool in `src/internal/releases/`.
- `cli/commands`: (modify) Update hardcoded `Roster` packaging metadata (`Tarball`, `Binaries`, `PostUpdate`), `shllSelf` packaging, managed `tmux >= 3.8` metadata, and `rk-desktop` headless Linux refusal token.
- `cli/install`: (modify) Direct parallel GitHub Release install without Homebrew prerequisite, managed `tmux >= 3.8` provisioning, headless Linux `rk-desktop` skip, compatibility `--no-trust` no-op, and post-install shell/agent setup.
- `cli/update`: (modify) Direct parallel GitHub Release update with atomic swap, `PostUpdate` hook (`hexokit update --post-swap` + daemon-restart fallback), legacy Homebrew formula cleanup, `--setup` single-pass converge mode, and headless Linux `rk-desktop` skip.
- `cli/uninstall`: (modify) Direct-managed layout removal (`libexec/` + `bin/` + managed `tmux` + `shll`) without requiring Homebrew, plus legacy Homebrew formula cleanup when `brew` is present.
- `cli/doctor`: (modify) Managed `tmux >= 3.8` version & source (`system` vs `shll-managed`) check, direct-install repair hints, and Brew-trust check scoped to Homebrew-managed installs only.
- `cli/shell-init`: (modify) Idempotent `shll/bin` PATH prepending preserving `rk/shims` tmux-guard ordering ahead of per-tool init blocks.
- `cli/setup`: (modify) Updated `# >>> shll >>>` rc-file block prepending `shll/bin` (preserving `rk/shims` ordering) before `eval "$(shll shell-init <shell>)"`.
- `cli/check-updates`: (modify) Brew-free installed-version resolution (direct layout / `--version` probe with optional brew fallback).
- `cli/changelog`: (modify) Brew-free installed-version resolution for no-range specs.
- `cli/standards-content`: (modify) Updated `update` and `install-composition` standards for Option 2 direct installs, flipped delegation, `PostUpdate` hooks, `checksums.txt`, and managed `tmux >= 3.8`.
- `ci/install-bootstrap`: (modify) Brew-free, sudo-free ~90-line direct POSIX `scripts/install.sh`, `checksums.txt` SHA256 verification, single-pass `shll update --setup`, `main "$@"` anchor, and updated installer CI workflow/tests.
- `ci/release-workflow`: (modify) `dist/checksums.txt` generation and release upload in `.github/workflows/release.yml`.

## Impact

- **New internal package**: `src/internal/releases/` (`releases.go`, `extract.go`, `layout.go`, `tmux.go`, and comprehensive `*_test.go` files) — keeps `net/http` isolated out of `src/cmd/shll/`.
- **Modified CLI files**: `src/cmd/shll/tools.go`, `install.go`, `update.go`, `uninstall.go`, `doctor.go`, `shell_init.go`, `shell_setup.go`, `check_updates.go`, `changelog.go`, `brew.go`, `root.go`, `ui.go`, `standards.go`, `version.go` and their `*_test.go` suites.
- **Modified scripts & CI**: `scripts/install.sh`, `scripts/test-install-*.sh`, `.github/workflows/release.yml`, `.github/workflows/installer.yml`, `scripts/demo.sh` (verify `FAKE_TOOLS` / `TestDemoFakeToolsCoverRoster` stays green).
- **Modified standards & embeds**: `docs/site/standards/update.md`, `docs/site/standards/install-composition.md`, `src/cmd/shll/standards/update.md`, `src/cmd/shll/standards/install-composition.md`.
- **External contracts preserved**:
  - `hexokit-site`'s `scripts/check-install.mjs` (`main "$@"` final non-empty line in `scripts/install.sh`).
  - `TestCmdShllNoNetHTTP` (no `net/http` or `os/exec` imports in non-test `src/cmd/shll/*.go`).
  - `TestStandardsEmbedMatchesCanonical` (canonical `docs/site/standards/*.md` byte-identical to embedded copies).
  - `TestRosterOrder` and `TestShllSelf_NotInRoster` (`Roster` stays the 8 managed tools in importance-descending order).
  - `rk doctor` tmux-guard shim PATH ordering (`~/.local/share/rk/shims` stays ahead of `shll/bin`).

## Open Questions

None — all architectural and behavioral decisions are specified in `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-fast-host-link-and-direct-install.md` (Decisions Already Taken + S1 specification).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Option 2 direct GitHub Releases into `${XDG_DATA_HOME:-$HOME/.local/share}/shll` (`SHLL_HOME` override) with `libexec/<tool>/<ver>/`, atomic `current` symlink flip, and `bin/` symlinks | Binding plan decision (26-12-16-fast-host-link-and-direct-install.md § Decisions & § S1.1) | S:95 R:80 A:95 D:95 |
| 2 | Certain | Isolate download/verification/extraction/concurrency engine in `src/internal/releases/` | Plan § S1.2 + codebase invariant `TestCmdShllNoNetHTTP` forbidding `net/http` in `src/cmd/shll/` | S:95 R:90 A:95 D:95 |
| 3 | Certain | Exact roster packaging table (`brew-{os}-{arch}.tar.gz` for `fab-kit`, `tu-go-{os}-{arch}.tar.gz` with `vendor/`+`tu.default.conf` for `tu`, `hexokit`/`xk`/`rk`/`run-kit` symlinks for `hexokit`, `tmux-v3.8a` for managed `tmux`) | Binding plan table (§ S1.1 & § S1.3) verified against every repo's formula template and T1 workflow | S:95 R:85 A:95 D:95 |
| 4 | Certain | `shll shell-init` and `shll setup shell` prepend `shll/bin` idempotently while keeping `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` ahead of `shll/bin` whenever present | Plan § S1.5 & § S1.6 + existing `rk doctor` tmux-guard ordering invariant documented in `scripts/install.sh` | S:90 R:85 A:90 D:85 |
| 5 | Certain | Drop mandatory `hasBrew` gate from `check-updates` and `changelog`, resolving installed versions from direct layout / `--version` first with optional brew fallback | Necessary for Brew-free machines installed via Option 2 to run `shll check-updates` and `shll changelog` without failing | S:80 R:85 A:90 D:85 |
| 6 | Certain | Retain `Update Homebrew tap` job in `.github/workflows/release.yml` alongside new `dist/checksums.txt` upload | Existing Homebrew users need the transition release to migrate cleanly to direct installs; keeping tap push is additive and non-breaking | S:80 R:95 A:90 D:85 |
| 7 | Certain | Keep `--no-trust` flag on `shll install` as an accepted compatibility no-op | Prevents breaking existing scripts/CI callers during the transition off Homebrew | S:80 R:95 A:90 D:90 |
| 8 | Certain | Primary SHA256 verification uses GitHub Release API asset `digest` (`sha256:<hex>`) with `checksums.txt` → `SHA256SUMS` fallback, failing closed if no digest is found | Plan § S1.2; works immediately for sibling repos whose `release.yml` doesn't upload `checksums.txt` until Wave 4 (`U1`–`U6`) | S:85 R:85 A:90 D:85 |
| 9 | Confident | `scripts/install.sh` invokes `exec "$SHLL_BIN" update --setup "$@"` (adding `--setup`, `--no-shell-setup`, `--no-agent-setup` to `shll update`) so fresh installs converge in one pass while manual `shll update` keeps opt-in agent-skill semantics | Plan § S1.6 calls for one unified converge pass; `--setup` preserves the existing manual-update opt-in contract while letting `install.sh` forward `--no-agent-setup`/`--no-shell-setup` | S:75 R:85 A:80 D:75 |
| 10 | Confident | `hexokit` PostUpdate hook (`hexokit update --post-swap`, fallback `hexokit daemon restart --if-running`) runs when `hexokit` was swapped (installed, upgraded, or migrated from Homebrew) | Avoids unnecessary daemon restarts on no-op updates while always restarting/updating post-swap; `rk-desktop` runs its own delegated roster entry independently | S:75 R:85 A:80 D:75 |
| 11 | Confident | `shll doctor` reports `tmux >= 3.8` as a row with version and additive JSON `source` field (`"system"` or `"shll-managed"`), FAILing when missing or `< 3.8` | Plan § S1.3; additive JSON field preserves compatibility with existing `shll doctor --json` consumers | S:75 R:85 A:80 D:75 |
| 12 | Certain | Implement `--allow-major` refusal guard, best-effort pre-cycle layout snapshot, and detached `SysProcAttr{Setsid: true}` session-cycle helper (`shll _cycle-tmux`, `Hidden: true`, launched via `proc.StartDetached`) on `shll update` | Binding plan update `c6fb22729` (§ S1.5); reuses existing `proc.StartDetached` (`Setsid: true`) without adding any visible top-level subcommand (Constitution I & VII) | S:95 R:85 A:95 D:90 |

12 assumptions (9 certain, 3 confident, 0 tentative, 0 unresolved).
