---
type: memory
description: "`shll update` — Brew-free parallel GitHub Release upgrades/installs/migrations into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/`, self-update swap-first `syscall.Exec` handoff (`SHLL_REEXEC=1`), unconditional managed `shllai/tmux` install and upgrades, `--allow-major` session-cycle guard + detached `shll _cycle-tmux`, `PostUpdate` hooks, legacy Homebrew cleanup, `--setup` mode, release digest, and agent-scoped skill refresh."
---
# cli/update

`shll update [tool...]` resolves the latest GitHub Releases in parallel via GitHub `/releases/latest` redirects (no GitHub API quota, no `versions.json` fallback), SHA256-verifies downloads fail closed against `checksums.txt`, atomically swaps binaries into `<shll-home>`, runs tool `PostUpdate` hooks, optionally cleans up legacy Homebrew formulas, refreshes placed agent skills (or runs full setup under `--setup`), and prints the `What changed:` release digest.

Source: `src/cmd/shll/update.go`, `src/cmd/shll/cycle_tmux.go`, `src/cmd/shll/direct.go`, and [`internal/releases`](/internal/releases.md).

## Flags & targets

- **Positional targets (`[tool...]`)**: zero args selects `shll` self (`shllai/shll-cli`), managed `shllai/tmux` install/upgrade, and the whole `Roster`. Named args accept any canonical `Roster` tool, `shll`, and legacy aliases `rk`/`run-kit` (mapped to `hexokit` with a `note: <alias> is now hexokit` notice). Unknown targets fail before any network or disk work (`errSilent`, exit 1). (6sn4)
- **`--dry-run`**: previews planned downloads, `PostUpdate` hooks, delegated `rk-desktop`, legacy `brew uninstall --ignore-dependencies` cleanups, shell setup, and agent-relevant skill-refresh/setup steps with zero writes and zero self-re-exec.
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
3. **Self-update swap-first & `SHLL_REEXEC=1` handoff.** (yh04)
   - Immediately after resolving `directCandidates` into `swaps` — and before probing live tmux servers, `rk-desktop`, legacy Brew cleanups, or the `--allow-major` refusal guard — when `!opts.dryRun && env("SHLL_REEXEC") != "1"` and `shll (self)` is in `swaps`, `swapSelfAndReexec` downloads, SHA256-verifies, and atomically swaps **only `shll (self)`** first (leaving every other target untouched).
   - If the self-swap fails, `shll` logs `shll update: shll (self): <err>` to stderr and returns `errSilent` without attempting re-exec.
   - On success, `shll` prints a one-line handoff message to stdout (`Updated shll <before> -> <after> — re-running with the new shll to finish updating...`, or `Installed shll <after> — re-running with the new shll to finish updating...` when `beforeVer == ""`) and invokes `reexecSelfFn` (`proc.ExecSelf`) on `<shll-home>/bin/shll` with original `os.Args` and `os.Environ()` carrying a single deduplicated `SHLL_REEXEC=1` entry.
   - On `proc.ErrExecUnsupported` (non-Unix), `shll` prints `Action required: shll updated itself — re-run 'shll update' to complete the remaining updates.` to stdout and returns `nil`. On any other exec error, `shll` logs the error to stderr, prints the action-required notice to stdout, and returns `errSilent`.
   - When `SHLL_REEXEC=1` is already set (`reexeced == true`), `shll` skips the self-reexec branch (max 1 re-exec) and carries `reexeced` into pass 2's agent-skill refresh and `ensureUpdateShellWiring` first-direct-install check (`selfFirstDirect || reexeced`).
4. **`--allow-major` refusal guard & live `< 3.8` tmux discovery.**
   - Whenever `hexokitMajorCrossing || tmuxInSwaps`, `probeLiveOldTmuxServersFn(ctx, env)` scans `${TMUX_TMPDIR:-/tmp}/tmux-<uid>` (skipping dirs, hidden entries, and `.lock` files) and probes each socket via `tmux -L <name> display-message -p #{version}` (bounded by `versionTimeout`). Servers parsing below `3.8` (`releases.TmuxSocketVersionMeetsFloor`) are collected in `oldTmuxServers`.
   - Guard triggers when `hexokitMajorCrossing || (tmuxInSwaps && len(oldTmuxServers) > 0)`. Fresh hosts (`beforeVer == ""` and no live `< 3.8` servers) never trigger it.
   - Without `--allow-major`: `--dry-run` appends `majorDryRunNote`; live runs refuse before any download or mutation, printing a prompt-free stderr diagnostic naming `--allow-major`, session cycling, and automatic snapshot/restore with a brief disconnect (without promising a HexoKit UI major-update prompt), and exit 1 (`errSilent`). (lrge)
   - With `--allow-major` and `len(oldTmuxServers) > 0`: runs best-effort `snapshotHexokitBeforeCycle` (`daemon status` → `mux snapshot --help` → `mux snapshot save` or `list` fallback) before swapping.
5. **Parallel downloads, atomic swaps & `PostUpdate` hooks.**
   - `releases.InstallAll` downloads, SHA256-verifies, extracts, and atomically swaps `swaps` (concurrency 4) while reporting determinate OSC 9;4 progress on stderr.
   - When `len(sw.tool.PostUpdate) > 0`: if `hexokit` swapped and a detached tmux cycle is scheduled (`len(oldTmuxServers) > 0 && opts.allowMajor`), the synchronous `PostUpdate` hook is deferred to the detached helper so stopping `rk-daemon` cannot kill `shll update` mid-flight. Otherwise `runPostUpdateHook` probes `<home>/bin/hexokit update --help` for `--post-swap` and invokes `<home>/bin/hexokit update --post-swap` (falling back to `daemon restart --if-running` on older `hexokit`) with `prependPathEnv(home)`.
6. **Best-effort legacy Homebrew cleanup.** Gated on the invocation's `hasLegacyBrewTap(ctx)` (`brew tap` via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1`): when `sahil87/tap` is tapped, for each direct candidate verified under `<home>/libexec/`, `cleanupLegacyBrewFormulas` checks `probeInstalledVersion` (captured stderr, `HOMEBREW_NO_AUTO_UPDATE=1`) and runs `brew uninstall --ignore-dependencies <formula>` with `HOMEBREW_NO_AUTO_UPDATE=1` (printing a migration note on success or a non-fatal warning on failure). When `sahil87/tap` is absent, zero per-formula `brew list` or `brew uninstall` probes execute. (371o)
7. **Delegated `rk-desktop` leg.** Re-probes `delegatedInstallStateForHome(ctx, home, t)` (after `hexokit` swapped): skips macOS-only or headless Linux refusals (`isRkDesktopRefusal`), runs `rk desktop install` if absent, or `rk desktop update` if present.
8. **Setup / scoped skill refresh, summary tail, digest & detached cycle.**
   - If `opts.setup`: runs `runPostInstallSetup` unconditionally (even when `total == 0 && len(legacyCleanups) == 0`).
   - Otherwise (non-`--setup`): runs `ensureUpdateShellWiring` and invokes `refreshPlacedAgentSkills` only when an agent-relevant tool (`shll`, `hexokit`, `gig`, `fab-kit` via `isAgentRelevantTool`) swapped successfully (including `reexeced == true` on pass 2 after a pass-1 `shll` self-swap, even if pass 2 has `total == 0`) or `migratedFromBrew == true`. Updates touching only `tmux`, `wt`, `idea`, `tu`, `hop`, or no-op runs (`total == 0 && !reexeced`) skip `refreshPlacedAgentSkills`. `--dry-run` (`previewDirectUpdate`) applies the same gate for its `Then: shll setup agent --yes` preview line. (yh04)
   - `refreshPlacedAgentSkills` augments `PATH` (keeping `rk/shims` + `shll/bin` ahead and appending existing missing fallback dirs `$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`) via `buildAgentSetupPath` / `proc.RunForegroundEnv` so daemon-triggered updates under a minimal `PATH` preserve agent hooks ([cli/setup §Fallback PATH augmentation](/cli/setup.md#fallback-path-augmentation)).
   - Prints `printSummaryTail` and `printUpdateDigest` (concurrent `changelog.FetchAll` + shared `renderReleases`).
   - If a detached cycle is scheduled (`len(oldTmuxServers) > 0 && opts.allowMajor && !tmuxSwapFailed`), spawns hidden detached `shll _cycle-tmux` via `proc.StartDetached` (`SysProcAttr{Setsid: true}`) and prints `note: cycling & restoring < 3.8 tmux servers (<servers>) in background...`. (lrge)

## Detached session cycle (`shll _cycle-tmux`)

`newCycleTmuxCmd()` (`Hidden: true`, excluded from `--help` and `shll help-dump`) executes `runCycleTmux` (`src/cmd/shll/cycle_tmux.go`):

1. Sleeps `--delay` (default `1s`) so the parent `shll update` process finishes cleanly.
2. With `PATH=<shll-home>/bin:<existing PATH>` (`prependPathEnv`), stops the HexoKit daemon first (`hexokit daemon stop`) whenever `(opts.restartDaemon || hasRkDaemon) && opts.hexokit != ""`.
3. Kills all non-`rk-daemon` `< 3.8` tmux servers (`tmux -L <name> kill-server` via `internal/proc`) and, when `rk-daemon` was in the target list, runs `tmux -L rk-daemon kill-server`.
4. Polls `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` (via shared `tmuxSocketDir`) every `100ms` up to `5s` (`waitForSocketsExit`) until all killed server sockets disappear; timeout expiry is non-fatal so daemon restart still proceeds, while context cancellation aborts immediately without starting the daemon.
5. Starts `hexokit daemon start --if-not-running`, and if `--run-post-swap` is set and `--post-swap` appears in `hexokit update --help`, runs `hexokit update --post-swap`.
6. When `opts.restartDaemon && opts.hexokit != ""`, invokes `restoreCycledServers` (`hexokit mux snapshot restore <server> --resume` via `proc.RunCapturedEnv` with `pathEnv` and a bounded 45 s per-server timeout `cycleTmuxRestoreTimeout`) for each cycled non-`rk-daemon` server in order. Per-server restore failures are non-fatal so remaining servers still restore and pre-cycle snapshots stay available in HexoKit's Recovery UI. (lrge)

## Design Decisions

### Auto-restore cycled non-daemon servers at the end of `_cycle-tmux`

**Decision**: After `hexokit daemon start --if-not-running` (and optional `hexokit update --post-swap`) completes in `runCycleTmux`, invoke `hexokit mux snapshot restore <server> --resume` via `proc.RunCapturedEnv` with `pathEnv` (`<shll-home>/bin` prepended) and a 45 s per-server timeout (`cycleTmuxRestoreTimeout`) for every cycled non-daemon server, treating per-server errors as non-fatal.
**Why**: Running restore inside the already-detached helper with `pathEnv` recreates every cycled user workspace server directly on managed `tmux >= 3.8` instead of stranding users in an empty sidebar until they manually click Restore in HexoKit's Recovery UI, while keeping Recovery snapshots intact on any per-server failure.
**Rejected**: Leaving restore to HexoKit's `daemon.autorestore` setting (off by default and boot-scoped) or aborting remaining server restores on the first error (one failing workspace would block healthy workspaces from returning).
*Introduced by*: 261217-lrge-cycle-tmux-auto-restore-and-copy

### Swap `shll (self)` first and re-exec before `--allow-major` evaluation

**Decision**: When `shll (self)` is in `swaps`, `SHLL_REEXEC != "1"`, and `!opts.dryRun`, download/verify/swap only `shll (self)` first and hand off via `proc.ExecSelf` (`syscall.Exec` on Unix) before evaluating `--allow-major` or touching any other target.
**Why**: Eliminates the multi-run `shll update` convergence loop so newly shipped updater logic (managed `tmux`, `_cycle-tmux`, updated refusal copy and flags) executes on the very first invocation. Running before `--allow-major` ensures self-updates are not blocked and the new binary evaluates `--allow-major` with its latest messaging.
**Rejected**: Swapping `shll` in the same `InstallAll` batch as other targets (old in-memory binary skips newly shipped steps) or gating self-update behind `--allow-major` (leaves users on stale refusal copy and flags).
*Introduced by*: 261217-yh04-update-self-reexec-scoped-agent-setup

### Scope `refreshPlacedAgentSkills` to agent-relevant swaps and carry `SHLL_REEXEC=1` across handoff

**Decision**: On non-`--setup` `shll update` runs, invoke `refreshPlacedAgentSkills` only when `{shll, hexokit, gig, fab-kit}` actually swapped (including pass 2 with `SHLL_REEXEC=1` after a pass-1 self-swap) or `migratedFromBrew` is true, and mirror the predicate in `--dry-run` preview.
**Why**: Avoids tearing down and re-installing all 6 agent harnesses' hooks on `tmux`-only, `wt`/`tu`/`hop`-only, or no-op updates while ensuring a `shll`-only self-update still refreshes newly updated embedded skill bytes on pass 2.
**Rejected**: Running `refreshPlacedAgentSkills` unconditionally on every `shll update` (excessive hook churn) or omitting the `reexeced` carry-over (would skip skill refresh when `shll` itself was the only updated tool).
*Introduced by*: 261217-yh04-update-self-reexec-scoped-agent-setup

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
