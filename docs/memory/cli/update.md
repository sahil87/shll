---
type: memory
description: "`shll update` — Brew-free parallel GitHub Release upgrades/installs/migrations into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/`, unconditional managed `sahil87/tmux` install and upgrades, `--allow-major` session-cycle guard + detached `shll _cycle-tmux`, `PostUpdate` hooks (`hexokit update --post-swap` + daemon-restart fallback), legacy Homebrew cleanup, `--setup` mode, release digest, and agent-skill refresh."
---
# cli/update

`shll update [tool...]` resolves the latest GitHub Releases in parallel via GitHub `/releases/latest` redirects (no GitHub API quota, no `versions.json` fallback), SHA256-verifies downloads fail closed against `checksums.txt`, atomically swaps binaries into `<shll-home>`, runs tool `PostUpdate` hooks, optionally cleans up legacy Homebrew formulas, refreshes placed agent skills (or runs full setup under `--setup`), and prints the `What changed:` release digest.

Source: `src/cmd/shll/update.go`, `src/cmd/shll/cycle_tmux.go`, `src/cmd/shll/direct.go`, and [`internal/releases`](/internal/releases.md).

## Flags & targets

- **Positional targets (`[tool...]`)**: zero args selects `shll` self, managed `sahil87/tmux` install/upgrade, and the whole `Roster`. Named args accept any canonical `Roster` tool, `shll`, and legacy aliases `rk`/`run-kit` (mapped to `hexokit` with a `note: <alias> is now hexokit` notice). Unknown targets fail before any network or disk work (`errSilent`, exit 1).
- **`--dry-run`**: previews planned downloads, `PostUpdate` hooks, delegated `rk-desktop`, legacy `brew uninstall --ignore-dependencies` cleanups, and skill-refresh/setup steps with zero writes.
- **`--allow-major`**: confirms major HexoKit upgrades (`major(latest) > major(installed)`) and cycling live `< 3.8` tmux servers on the host.
- **`--setup`**, **`--no-shell-setup`**, **`--no-agent-setup`**: when `--setup` is set (used by `scripts/install.sh` as a single converge pass), runs `runPostInstallSetup` instead of only `refreshPlacedAgentSkills`.
- **`--yes` / `-y`**: accepted compatibility no-op (updates run prompt-free unconditionally).

## Behavior contract

1. **Resolve targets & home.** Validate args via `resolveTargets(args)` and resolve `<shll-home>` via `releases.ManagedHomeWithEnv(env)`. Print alias notices and `Checking installed shll tools…`.
2. **Inventory & parallel release resolution.**
   - Direct candidates (`shllSelf` when whole-roster or `shll` selected, managed `tmux` via `releases.TmuxSpec()` with `hasDirect: tmuxSt.Managed` and `beforeVer: tmuxSt.ManagedVersion` when whole-roster, and each `directManaged()` target) resolve concurrently via `releases.ResolveAll`.
   - Before-version for each non-`tmux` candidate (`directOrLegacyBeforeVersion`): reads `libexec/<tool>/current` first; if absent, checks legacy Homebrew (`probeInstalledVersion` via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1` when `hasLegacyBrewTap(ctx)` reports `sahil87/tap` tapped), `shllSelfVersion()` (for non-dev `shll`), or `<tool> --version` on `PATH`. On hosts without `sahil87/tap` tapped, a single quiet `brew tap` check short-circuits all per-formula legacy probes. (371o)
   - For `isTmux`: scheduled in `swaps` if `!hasDirect` (unconditional install over stock system `tmux >= 3.8` or missing `tmux`) or `releases.CompareTmuxVersion(resolved.Version, beforeVer) > 0` (upgrades e.g. `3.8a` → `3.8a-hk1` or `3.8a-hk1` → `3.8a-hk2`, skipping swap when already at latest). Non-`tmux` candidates schedule in `swaps` if `!hasDirect` (missing or migrating from Homebrew into `<shll-home>`) or `changelog.CompareVer(resolved.Version, beforeVer) > 0`.
   - If `hexokit` is targeted across a major boundary (`beforeVer != ""` and `isMajorIncrease(beforeVer, resolved.Version)`) and `!wholeRoster`, `shll` also probes `probeTmuxStatus(ctx, home)` and resolves `releases.TmuxSpec()`, scheduling managed `tmux` in `swaps` when `!tmuxSt.Managed` or `releases.CompareTmuxVersion(rel.Version, tmuxSt.ManagedVersion) > 0`.
3. **`--allow-major` refusal guard & live `< 3.8` tmux discovery.**
   - Whenever `hexokitMajorCrossing || tmuxInSwaps`, `probeLiveOldTmuxServersFn(ctx, env)` scans `${TMUX_TMPDIR:-/tmp}/tmux-<uid>` (skipping dirs, hidden entries, and `.lock` files) and probes each socket via `tmux -L <name> display-message -p #{version}` (bounded by `versionTimeout`). Servers parsing below `3.8` (`releases.TmuxSocketVersionMeetsFloor`) are collected in `oldTmuxServers`.
   - Guard triggers when `hexokitMajorCrossing || (tmuxInSwaps && len(oldTmuxServers) > 0)`. Fresh hosts (`beforeVer == ""` and no live `< 3.8` servers) never trigger it.
   - Without `--allow-major`: `--dry-run` appends `majorDryRunNote`; live runs refuse before any download or mutation, printing a prompt-free stderr diagnostic naming `--allow-major` and session cycling, and exit 1 (`errSilent`).
   - With `--allow-major` and `len(oldTmuxServers) > 0`: runs best-effort `snapshotHexokitBeforeCycle` (`daemon status` → `mux snapshot --help` → `mux snapshot save` or `list` fallback) before swapping.
4. **Parallel downloads, atomic swaps & `PostUpdate` hooks.**
   - `releases.InstallAll` downloads, SHA256-verifies, extracts, and atomically swaps `swaps` (concurrency 4) while reporting determinate OSC 9;4 progress on stderr.
   - When `len(sw.tool.PostUpdate) > 0`: if `hexokit` swapped and a detached tmux cycle is scheduled (`len(oldTmuxServers) > 0 && opts.allowMajor`), the synchronous `PostUpdate` hook is deferred to the detached helper so stopping `rk-daemon` cannot kill `shll update` mid-flight. Otherwise `runPostUpdateHook` probes `<home>/bin/hexokit update --help` for `--post-swap` and invokes `<home>/bin/hexokit update --post-swap` (falling back to `daemon restart --if-running` on older `hexokit`) with `prependPathEnv(home)`.
5. **Best-effort legacy Homebrew cleanup.** Gated on the invocation's `hasLegacyBrewTap(ctx)` (`brew tap` via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1`): when `sahil87/tap` is tapped, for each direct candidate verified under `<home>/libexec/`, `cleanupLegacyBrewFormulas` checks `probeInstalledVersion` (captured stderr, `HOMEBREW_NO_AUTO_UPDATE=1`) and runs `brew uninstall --ignore-dependencies <formula>` with `HOMEBREW_NO_AUTO_UPDATE=1` (printing a migration note on success or a non-fatal warning on failure). When `sahil87/tap` is absent, zero per-formula `brew list` or `brew uninstall` probes execute. (371o)
6. **Delegated `rk-desktop` leg.** Re-probes `delegatedInstallStateForHome(ctx, home, t)` (after `hexokit` swapped): skips macOS-only or headless Linux refusals (`isRkDesktopRefusal`), runs `rk desktop install` if absent, or `rk desktop update` if present.
7. **Setup / skill refresh, summary tail, digest & detached cycle.**
   - If `opts.setup`: runs `runPostInstallSetup` (even when `total == 0 && len(legacyCleanups) == 0`). Otherwise runs `refreshPlacedAgentSkills` (also on the `total == 0 && len(legacyCleanups) == 0` early return). `refreshPlacedAgentSkills` augments `PATH` (keeping `rk/shims` + `shll/bin` ahead and appending existing missing fallback dirs `$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`) via `buildAgentSetupPath` / `proc.RunForegroundEnv` so daemon-triggered updates under a minimal `PATH` preserve agent hooks ([cli/setup §Fallback PATH augmentation](/cli/setup.md#fallback-path-augmentation)).
   - Prints `printSummaryTail` and `printUpdateDigest` (concurrent `changelog.FetchAll` + shared `renderReleases`).
   - If a detached cycle is scheduled (`len(oldTmuxServers) > 0 && opts.allowMajor && !tmuxSwapFailed`), spawns hidden detached `shll _cycle-tmux` via `proc.StartDetached` (`SysProcAttr{Setsid: true}`).

## Detached session cycle (`shll _cycle-tmux`)

`newCycleTmuxCmd()` (`Hidden: true`, excluded from `--help` and `shll help-dump`) executes `runCycleTmux` (`src/cmd/shll/cycle_tmux.go`):

1. Sleeps `--delay` (default `1s`) so the parent `shll update` process finishes cleanly.
2. With `PATH=<shll-home>/bin:<existing PATH>` (`prependPathEnv`), stops the HexoKit daemon first (`hexokit daemon stop`) whenever `(opts.restartDaemon || hasRkDaemon) && opts.hexokit != ""`.
3. Kills all non-`rk-daemon` `< 3.8` tmux servers (`tmux -L <name> kill-server` via `internal/proc`) and, when `rk-daemon` was in the target list, runs `tmux -L rk-daemon kill-server`.
4. Polls `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` (via shared `tmuxSocketDir`) every `100ms` up to `5s` (`waitForSocketsExit`) until all killed server sockets disappear; timeout expiry is non-fatal so daemon restart still proceeds, while context cancellation aborts immediately without starting the daemon.
5. Starts `hexokit daemon start --if-not-running`, and if `--run-post-swap` is set and `--post-swap` appears in `hexokit update --help`, runs `hexokit update --post-swap`.

## Design Decisions

### Gate legacy Homebrew probes on `brew tap` with `HOMEBREW_NO_AUTO_UPDATE=1`

**Decision**: Probe tap presence once via `proc.RunCapturedEnv(ctx, []string{"HOMEBREW_NO_AUTO_UPDATE=1"}, "brew", "tap")` looking for an exact trimmed line equal to `sahil87/tap`, and skip all per-formula `brew list`/`brew uninstall` probes whenever `sahil87/tap` is absent or `brew` is missing. Per-formula and trust probes also run via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1`.
**Why**: `brew tap` runs on Homebrew's pure-Bash path (~10 ms) with zero Ruby startup or API download and captures stderr, while matching modern Homebrew's own requirement (Homebrew refuses to resolve `sahil87/tap/<name>` without that tap). Omitting `HOMEBREW_NO_INSTALL_FROM_API=1` is deliberate because modern Homebrew reacts to that variable by git-cloning the 1.5 GB `homebrew/core` tap.
**Rejected**: `brew list --formula --versions --full-name` (invalid usage — Homebrew rejects `--full-name` and `--versions` as mutually exclusive); passing `HOMEBREW_NO_INSTALL_FROM_API=1` (clones 1.5 GB `homebrew/core`); probing each `sahil87/tap/<name>` formula unconditionally (downloads API metadata and prints repeated "No available formula" stderr errors on fresh/non-tap hosts).
*Introduced by*: 261217-371o-quiet-brew-probe-no-tap

### Stop HexoKit daemon before killing user tmux servers in `_cycle-tmux`

**Decision**: Stop the HexoKit daemon (`hexokit daemon stop`) before invoking `tmux -L <s> kill-server` on `< 3.8` servers, then poll `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` every `100ms` up to `5s` for killed sockets to vanish before starting the fresh daemon.
**Why**: Killing a `< 3.8` tmux server while an unpatched HexoKit daemon's `-CC` control client is attached can hang server exit indefinitely and leave the socket wedged; `snapshotHexokitBeforeCycle` has already saved recovery state synchronously before `_cycle-tmux` spawns, and `daemon stop` cleanly detaches control clients and records its shutdown cohort. Bounded socket-exit polling prevents slow-exiting servers from colliding with fresh daemon startup without ever deadlocking restart if a socket lingers.
**Rejected**: Killing non-daemon servers before stopping the daemon (reproduces the cross-version `-CC` hang on hosts upgrading older daemons); unbounded waiting for socket unlink (could leave the daemon stopped indefinitely if a single socket fails to unlink).
*Introduced by*: 261217-xc4y-cycle-tmux-stop-daemon-first

### Prompt-free `--allow-major` guard and detached `Setsid` cycle helper

**Decision**: Refuse major `hexokit` upgrades or live `< 3.8` tmux replacements prompt-free unless `--allow-major` is supplied, and execute live server cycling from a hidden `proc.StartDetached` (`SysProcAttr{Setsid: true}`) child (`shll _cycle-tmux`).
**Why**: Interactive prompts on `update` violate `standards/update.md` and hang unattended panes; killing `rk-daemon` synchronously from a pane inside `rk-jobs` would terminate `shll update` mid-flight.
**Rejected**: Interactive confirmation on stdin (breaks prompt-free update contract) or synchronous `daemon stop` before swaps complete (kills the upgrade process hosting itself in `rk-jobs`).
*Introduced by*: 261216-tc6j-direct-github-release-installer

### Single-pass converge via `shll update --setup`

**Decision**: Add `--setup`, `--no-shell-setup`, and `--no-agent-setup` to `shll update` while keeping manual `shll update` gated on `refreshPlacedAgentSkills`.
**Why**: Lets `scripts/install.sh` converge fresh and existing machines in a single `exec "$shll_home/bin/shll" update --setup "$@"` pass without forcing unsolicited agent-skill placement during manual `shll update`.
**Rejected**: Running `shll install` followed by `shll update` (duplicate probing/work) or placing skills unconditionally on manual `shll update`.
*Introduced by*: 261216-tc6j-direct-github-release-installer

## Cross-references

- Direct release engine: [`internal/releases`](/internal/releases.md).
- Detached process start (`StartDetached`, `RunCapturedEnv`): [`internal/proc`](/internal/proc.md).
- Release digest & shared renderer: [`internal/changelog`](/internal/changelog.md), [`cli/changelog`](/cli/changelog.md).
- Post-update agent refresh & `--setup`: [`cli/setup`](/cli/setup.md), [`cli/install`](/cli/install.md).
