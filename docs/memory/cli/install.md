---
type: memory
description: "`shll install` — Brew-free parallel GitHub Release install and repair into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/`, unconditional managed `sahil87/tmux` provisioning, delegated `rk-desktop` install with macOS-only and headless Linux skips, `--dry-run`, and automatic shell and agent setup."
---
# cli/install

`shll install` installs or repairs the whole toolkit directly from GitHub Releases without Homebrew or `sudo`. It provisions custom `sahil87/tmux` unconditionally into `<shll-home>/libexec/tmux/<ver>/` + `bin/tmux`, downloads and SHA256-verifies missing direct roster tools in parallel, delegates `rk-desktop` to `rk desktop install`, and runs post-install shell and agent wiring.

Source: `src/cmd/shll/install.go`, shared helpers in `src/cmd/shll/direct.go`, and the release engine in [`internal/releases`](/internal/releases.md).

## The `curl | sh` upstream entry point

The [bootstrap](/ci/install-bootstrap.md) downloads and verifies `shll` directly from GitHub Releases and finishes with a single `exec "$shll_home/bin/shll" update --setup "$@"` pass forwarding dash-prefixed flags such as `--no-agent-setup` and `--no-shell-setup`.

```sh
curl -fsSL https://hexokit.com/install | sh
curl -fsSL https://hexokit.com/install | sh -s -- --no-agent-setup
```

## Behavior contract

`runInstall(ctx, env, stdout, stderr, dryRun, noTrust, noShellSetup, noAgentSetup, args)`:

1. **Validate arguments and resolve root.** Positional arguments fail before any probe with `shll install: tool names are no longer accepted — the toolkit installs as a whole; run 'shll install'` (`errSilent`, exit 1). `--no-trust` is accepted as a compatibility no-op. Resolves `<shll-home>` via `releases.ManagedHomeWithEnv(env)` and prints `shll — already present / self-managed` (`shllSelfInstallNote`) to stdout.
2. **Probe `tmux` and roster.**
   - `probeTmuxStatus(ctx, home)` checks `<home>/libexec/tmux/current/tmux` first and falls back to non-managed `tmux` on `PATH`; `needsTmux := !tmuxSt.Managed` adds `releases.TmuxSpec()` (`sahil87/tmux`) unconditionally whenever managed `tmux` is absent (even when stock system `tmux >= 3.8` exists on `PATH`, so `hexokit_features` are always available).
   - Each `directManaged()` roster tool is checked via `isDirectToolInstalled(ctx, home, t)` (`libexec/<tool>/current` or `<tool> --version` on `PATH`).
   - Delegated `rk-desktop` probes via `delegatedInstallStateForHome(ctx, home, t)` (`<home>/bin/rk desktop status` if present, else `rk desktop status`). If `hexokit` is missing and `rk` is not yet on `PATH`, `rk-desktop` is deferred to re-probe after the direct phase installs `hexokit`. Platform (`rk desktop is macOS-only`) or headless Linux (`requires a graphical display on Linux`) refusals emit `note: rk-desktop skipped — ...` and never fail the run.
3. **Short-circuit when nothing is missing.** Prints `All shll tools already installed.` and (when `!dryRun`) runs `runPostInstallSetup` before returning `nil`.
4. **Dry-run preview (`--dry-run`).** Prints `Would install N tools:` with aligned rows (`download <tarball>` for direct tools, `download tmux-<latest>-<os>-<arch>.tar.gz (sahil87/tmux)` via `PlatformVersionTarball` with the `<latest>` placeholder for `tmux`, `rk desktop install` for `rk-desktop`) with zero disk, network, or setup writes.
5. **Parallel direct install + delegated phase.**
   - Direct requests (`tmux` + missing roster tools) execute concurrently via `releases.InstallAll` (bounded concurrency 4, fail-closed SHA256 verification, atomic `rename(2)` swaps into `libexec/<tool>/current` and `bin/`). Per-tool headers (`▸ [N/M]` / `==> [N/M]`) and determinate OSC 9;4 progress on stderr report outcomes in roster order.
   - Delegated tools re-probe after `hexokit` lands, then invoke `resolveDelegatedArgv(home, t.Install)` via `runStreamedChild`.
6. **Summary tail & post-install setup.** Prints `printSummaryTail` (`Done — N of M tools succeeded in <dur>.` or `X succeeded, Y failed in <dur> — see above.`), then runs `runPostInstallSetup(ctx, env, stdout, stderr, color, noShellSetup, noAgentSetup)` regardless of `anyFailed`. Returns `errSilent` (exit 1) if any tool install failed, else `nil`.

## Post-install auto-run (`runPostInstallSetup`)

1. **Shell wiring**: gated on `resolveWiringFact(env)` (`shellResolved && !corrupt && !wired`). Unless `--no-shell-setup` is passed, invokes `runShellSetupDefault` in-process and queues an `exec $SHELL` reminder on success; failures warn and fall back to the `shll setup shell` nudge without failing `shll install`.
2. **Agent wiring**: unless `--no-agent-setup` is passed, invokes `runAgentSetup(ctx, env, stdout, stderr, false, false, true)` in-process (places `shll-toolkit` skills and delegates `hexokit agent teardown --yes` + `hexokit agent setup --yes`). Placement failures warn and fall back to the `shll setup agent` nudge without failing `shll install`.

## Design Decisions

### Parallel direct GitHub Release installs without Homebrew

**Decision**: `shll install` uses `releases.InstallAll` (concurrency 4, fail-closed SHA256 verification, atomic symlink swap) into `SHLL_HOME` / `${XDG_DATA_HOME:-$HOME/.local/share}/shll` and drops the `hasBrew` requirement.
**Why**: Eliminates `sudo`, Linuxbrew/CLT bootstraps, and sequential `brew install` stalls on fresh hosts while preserving atomic swaps and multi-file bundles such as `tu`.
**Rejected**: Keeping Homebrew as a prerequisite (breaks Brew-free containers and causes multi-minute stalls).
*Introduced by*: 261216-tc6j-direct-github-release-installer

### Recognize headless Linux `rk-desktop` refusal by token

**Decision**: `isRkDesktopRefusal` matches both `rkDesktopRefusalToken` (`"rk desktop is macOS-only"`) and `rkDesktopHeadlessLinuxToken` (`"requires a graphical display on Linux"`).
**Why**: Headless Linux hosts without `DISPLAY`/`WAYLAND_DISPLAY` skip `rk-desktop` cleanly with a note instead of downloading an unusable desktop shell or failing the suite install.
**Rejected**: Hardcoding `runtime.GOOS` or display-env checks in `shll` (coupling shll to upstream `rk desktop` eligibility rules).
*Introduced by*: 261216-tc6j-direct-github-release-installer

## Cross-references

- Managed layout, extraction, verification, and `tmux` spec: [`internal/releases`](/internal/releases.md).
- Roster & packaging metadata: [`cli/commands`](/cli/commands.md#hardcoded-tool-roster).
- Post-install wiring commands: [`cli/setup`](/cli/setup.md).
- Upstream curl bootstrap: [`ci/install-bootstrap`](/ci/install-bootstrap.md).
