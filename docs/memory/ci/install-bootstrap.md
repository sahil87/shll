---
type: memory
description: "`scripts/install.sh` — the `curl … | sh` toolkit bootstrap served at hexokit.com/install: POSIX-sh, truncation-guarded, owns the pre-brew phase (git/curl/tmux preflight, headless Homebrew bootstrap, `$BREW` + shellenv), capability-probed tap-trust, installs a missing shll or `brew upgrade`s a brew-managed one, tty-gated phase lines + OSC 9;4, then `shll install \"$@\"` + `exec shll update` (tool names only). Load-bearing — hexokit-site raw-fetches it from `main`."
---
# ci/install-bootstrap

The copy-paste install one-liner. Source: `scripts/install.sh`.

```sh
curl -fsSL https://hexokit.com/install | sh                # the whole toolkit
curl -fsSL https://hexokit.com/install | sh -s -- hexokit   # minimal: shll + HexoKit
curl -fsSL https://hexokit.com/install | sh -s -- hop wt   # converge a subset
```

## Overview

`scripts/install.sh` is a POSIX-sh bootstrap that owns the whole **pre-brew phase**: it preflights the dependencies the install needs (git/CLT, curl, tmux), bootstraps Homebrew headlessly when absent, then solves the circularity that `shll` cannot trust/install its own Homebrew formula before that binary exists on `PATH` — and, when shll is already brew-installed, upgrades it first, so a stale shll never parses the bootstrap's args. Once `shll` is present and current it **converges the machine to complete and current**: `shll install "$@"` fills the gaps, then `exec shll update` (tool names only) upgrades the already-installed tools — running each tool's own update contract, side effects included (e.g. hexokit's daemon restart); freshly installed tools are cheap no-op updates. Both verbs own all the post-brew intelligence — roster knowledge, subset filtering, per-formula trust for the other six tools, graceful skips (Constitution III — wrap, don't reinvent). The script carries none of that logic. The script's three phases (preflight → brew bootstrap → shll handoff) announce themselves with tty-gated `→`/`✓` phase lines.

**The intended outcome is a fully wired machine.** `shll install` auto-runs `shll setup shell` and `shll setup agent --yes` in-process at the end of every non-dry-run install (see [cli/install §the post-install auto-run steps](/cli/install.md#the-post-install-auto-run-steps-and-the-next-steps-block)), so the curl-bootstrap user normally lands with shell integration and agent harnesses wired — not with nudges to ignore. Both steps are best-effort: a failure warns and falls back to that step's manual nudge, never failing the install. The opt-out flags ride the script's verbatim arg passthrough **into `shll install`**: `curl -fsSL https://hexokit.com/install | sh -s -- --no-agent-setup` → `shll install --no-agent-setup` — and that flag passthrough is public surface alongside the tool-name subset args. Only the tool names ride the update pass: install-only flags are not `shll update` flags, so the script filters every dash-prefixed arg out of the update argv (generic `-*` match — no flag-name knowledge in the script).

## Behavior contract

The body is wrapped `main() { … }; main "$@"` and runs `set -eu`. Each of the three phases below prints a `→ {phase}` line as it starts and a `✓ {phase}` line as it completes (the handoff phase prints `→` only — `exec` replaces the process), via the `phase_start`/`phase_done` helpers: color (cyan `→`, green `✓`) only when stdout is a tty (`test -t 1`) and `NO_COLOR` is unset; piped output gets the plain glyph lines with zero escape sequences. In `main`'s evaluation order:

1. **Preflight — platform-correct probes, one consolidated report.** Before any Homebrew check, `preflight()` probes:
   - **git** — Darwin: `xcode-select -p >/dev/null 2>&1` (the real CLT presence check; `command -v git` is never used on macOS because the CLT shim at `/usr/bin/git` false-positives when the Command Line Tools are not installed). Linux: `command -v git`.
   - **curl** — `command -v curl` (brew.sh and brew both need it).
   - **tmux** — `command -v tmux`.

   Every miss is collected and printed **all at once** to stderr as a single consolidated block, each line carrying a per-platform fix command (macOS git/CLT → `xcode-select --install`; Linux → `sudo apt-get install -y <pkg>` with a generic package-manager fallback; tmux → `brew install tmux` once Homebrew is in place) — never fail-on-first. Then the fatality matrix applies:
   - **curl missing → fatal** (exit 1 after the report; brew.sh and brew both require it).
   - **git missing → fatal on Linux when brew is absent** (brew.sh's Linux prerequisite); **fatal on macOS when brew is already present** (brew's git/tap operations need the real CLT); **informational-only on macOS when brew is absent** — the `NONINTERACTIVE=1` bootstrap installs the CLT itself via `softwareupdate`, so the script prints a note saying so instead of failing.
   - **tmux missing → warn-only, never fatal** — tmux is hexokit's *runtime* dependency, not an install prerequisite (Constitution V); the warning carries the fix command so a fresh-VM user learns about it at install time, not at first `rk` use.
2. **Homebrew bootstrap when absent.** If `command -v brew` fails, print a progress line and run the official installer headlessly: `NONINTERACTIVE=1 /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"`. Unconditional — no opt-in flag (stdin is the pipe, so nothing can prompt; positional args are the `shll install` subset, so a flag would collide with tool names). brew.sh is bash-only, so the POSIX-sh script invokes it via `/bin/bash -c` — bash is present on fresh macOS and Ubuntu images. The installer runs in a `(umask 022 && …)` subshell: brew.sh creates its prefix via sudo, which ORs the caller's umask into its own, so a restrictive login umask (Ubuntu 26.04 desktops ship `0007`) would leave `/home/linuxbrew` root-owned `0750` and brew.sh would fail at its own `cd` into the prefix. Under `set -eu` a failing installer aborts the script with the installer's own error output — the same surface-the-error tolerance as the trust/install steps. The installer call is bracketed by the `osc_progress` helper — OSC `9;4;3` (indeterminate) before and OSC `9;4;0` (clear) after, tty-gated (`test -t 1`), single `printf` each, harmless on non-supporting terminals; when brew is already present the block (and its OSC) never runs.
3. **Absolute `$BREW` for the rest of the run.** A fresh brew install is not on `PATH` in the running process, so the script resolves `BREW` once — `command -v brew` when brew was already present; post-bootstrap, the first executable among `/opt/homebrew/bin/brew` (Apple Silicon), `/usr/local/bin/brew` (Intel macOS), `/home/linuxbrew/.linuxbrew/bin/brew` (Linux); if no candidate is executable, a clear error and exit 1 (never a silent bare-`brew` failure). Every subsequent brew call (trust probe, `brew trust`, `brew install`, `brew list`, `brew upgrade`) goes through `"$BREW"`.
4. **shellenv — post-bootstrap only.** After a bootstrap, `eval "$("$BREW" shellenv)"` runs in-process before the shll hand-off (the freshly installed `shll` lives in the brew prefix and is otherwise command-not-found), and `persist_brew_shellenv` writes the line (e.g. `eval "$(/opt/homebrew/bin/brew shellenv)"`, under a `# Homebrew (added by the shll installer)` comment) into the startup file `brew_rc_file` picks: zsh → `${ZDOTDIR:-$HOME}/.zshenv` on Linux, `${ZDOTDIR:-$HOME}/.zprofile` on macOS (Homebrew's own recommendation — Terminal opens login shells, and the daemon autostart's `zsh -lc` reads it; macOS's `/etc/zprofile` path_helper runs after `.zshenv` and would demote brew's bin behind `/usr/bin`); bash → `~/.bash_profile` on macOS / `~/.bashrc` elsewhere (shll's `resolveRcFile`). The line MUST run before two toolkit blocks: shll's block (its unguarded `eval "$(shll shell-init <shell>)"` needs brew on `PATH` — otherwise `shll: command not found`, sahil87/hexokit#1028) and run-kit's `# >>> rk tmux guard >>>` block, which rk writes to `.zshenv` (`brew shellenv` re-prepends brew's bin unless `PATH` already *starts* with it, so running after the guard puts brew's `tmux` ahead of the shim and `rk doctor` FAILs "tmux-guard shim" — the reason Linux zsh targets `.zshenv`, not `.zshrc`). So it is inserted above the first `# >>> shll >>>` / legacy `# >>> shll shell-init >>>` / `# >>> rk tmux guard >>>` block in that file, otherwise appended (the hand-off's `shll setup shell` and `rk agent setup` then append their blocks after it). A missing target is created — except a macOS `~/.bash_profile`, never created (a new one would make login bash skip `~/.profile`; rk follows the same rule), where the line is printed instead. For zsh a missing `.zshrc` is also created empty, which unblocks `shll setup shell` (it refuses to create rc files). On macOS zsh the rk guard (`.zshenv`) still runs before `.zprofile` — run-kit's documented login-profile limitation. Idempotent (a target that already mentions `brew shellenv` is untouched), symlink- and mode-preserving (rewrite via `cat >`, never `mv`), and never fatal: an unsupported shell, a missing macOS `~/.bash_profile`, or an unwritable target falls back to printing the line. When brew was already on `PATH`, no bootstrap runs and no startup file is touched. Covered by `scripts/test-install-rc.sh` and `.github/workflows/installer.yml` (Ubuntu + macOS, including a brew-hidden bootstrap end-to-end).
5. **Trust-then-install shll when missing.** If `command -v shll` fails, print one progress line (`shll not found — installing sahil87/tap/shll via Homebrew...`) to stdout, run `trust_shll`, then `"$BREW" install sahil87/tap/shll` (a fresh install is already current — no upgrade).
6. **Trust-then-upgrade shll when present and brew-managed.** If `command -v shll` succeeds and `"$BREW" list --versions sahil87/tap/shll` exits 0, print one progress line (`shll found — upgrading sahil87/tap/shll via Homebrew...`) to stdout, run `trust_shll`, then `"$BREW" upgrade sahil87/tap/shll`. An already-current formula is a no-op (brew warns `already installed` and exits 0); brew's own auto-update inside `brew upgrade` refreshes the tap, so the script runs no explicit `brew update`. A shll on `PATH` that brew does not manage (e.g. a `just install` dev build at `~/.local/bin/shll`) fails the `list` probe and is left alone — no line, no further brew call. The gate checks that brew manages shll, not that the `PATH`-resolved `shll` is brew's: a non-brew shll that shadows a brew-installed one still drives the hand-off (its brew copy is upgraded underneath it). That is a deliberate dev setup, and the script runs whatever `shll` `PATH` resolves.
   - **`trust_shll` — capability-probed trust, shared by both branches.** `"$BREW" trust --help >/dev/null 2>&1` gates the trust step. On success run `"$BREW" trust --formula sahil87/tap/shll` (re-trusting an already-trusted formula is a no-op — `Already trusted formula`, exit 0); on non-zero (pre-6.0 Homebrew has no `brew trust` and no trust requirement) skip it silently. Running it before the upgrade covers a formula installed under a pre-6.0 brew and upgraded under a 6.0+ one. This mirrors the Go probe `brewTrustAvailable` (`src/cmd/shll/brew.go:67`) — **the probe is the contract, never a version-floor check**. See [cli/install §Per-formula trust before install](/cli/install.md#per-formula-trust-before-install).
   - Under `set -e`, a failing `brew trust`, `brew install`, or `brew upgrade` aborts the script with brew's own error output — no swallowing, and `shll install` never runs. That surface-the-error tolerance is intentional.
7. **Convergence hand-off — install, then update.** `shll install "$@"` runs first with every arg forwarded verbatim: tool names (e.g. `hop wt`) as the install subset, and flags (e.g. `sh -s -- --no-shell-setup --no-agent-setup`) straight through to `shll install`'s own flag parsing. Under `set -e` a failing install exits the script with install's status — the update pass never runs over a broken install. Then the script rebuilds the positional params keeping only non-dash args (a generic `case $arg in -*) ;;` rotate-filter — no flag-name knowledge) and ends with `exec shll update "$@"`, so already-installed tools are upgraded through their own `update` contracts (e.g. hexokit's daemon restart); freshly installed tools are cheap no-op updates. Each verb validates the names itself (`resolveTargets`; the legacy aliases `rk` and `run-kit` resolve to `hexokit`). The script contains zero roster/subset/per-tool-trust logic — and zero wiring logic: the auto `setup shell`/`setup agent` steps live in `shll install`, inherited here by the hand-off.

## Requirements

### Requirement: Truncation-safe, non-interactive POSIX bootstrap
The script SHALL be POSIX `sh` (it is piped to `sh`, not bash), wrap its entire body in `main() { … }` invoked only by a final `main "$@"`, and be fully non-interactive (stdin is the pipe; nothing prompts). It SHALL pass `sh -n` (and shellcheck when available). The Homebrew installer it invokes is bash-only and runs via `/bin/bash -c` — the outer script itself stays sh.

#### Scenario: Truncated download executes nothing
- **GIVEN** a partial pipe delivers only the leading portion of the script
- **WHEN** `sh` reads it
- **THEN** because `main "$@"` is the sole invocation and the last line, a partial body defines a function but never runs it — nothing half-formed executes

### Requirement: Preflight probes git, curl, and tmux before any Homebrew check
The script SHALL run a preflight first: git probed via `xcode-select -p` on Darwin (never `command -v git` — the `/usr/bin/git` CLT shim false-positives) and `command -v git` on Linux; curl and tmux via `command -v`. Every miss SHALL be reported in one consolidated stderr block with a per-platform fix command — never fail-on-first. Exit semantics: curl missing is fatal; git missing is fatal on Linux-without-brew and on macOS-with-brew, informational-only on macOS-without-brew (the bootstrap installs the CLT itself); tmux missing is warn-only.

#### Scenario: fresh macOS with neither CLT nor Homebrew
- **GIVEN** `xcode-select -p` fails and `brew` is not on `PATH`
- **WHEN** the preflight runs
- **THEN** the consolidated report lists git/CLT with `xcode-select --install`, an informational note says the Homebrew bootstrap installs the CLT itself, and the script proceeds to the bootstrap rather than exiting

#### Scenario: only tmux missing
- **GIVEN** git and curl are present and tmux is not
- **WHEN** the preflight completes
- **THEN** a warning with the tmux fix command is printed and the script proceeds (exit path unaffected)

### Requirement: Bootstrap Homebrew headlessly when absent
When `command -v brew` fails, the script SHALL print a progress line and run `NONINTERACTIVE=1 /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"` — unconditionally, no opt-in flag. Afterward it SHALL resolve `BREW` to an absolute path (`command -v brew`, else the first executable of `/opt/homebrew/bin/brew`, `/usr/local/bin/brew`, `/home/linuxbrew/.linuxbrew/bin/brew`; none found → clear error and exit 1), use `"$BREW"` for every brew call, `eval "$("$BREW" shellenv)"` in-process before the hand-off, and persist the shellenv line in the user's shell startup file (`.zshenv` for Linux zsh, `.zprofile` for macOS zsh, `.bashrc` / `.bash_profile` for bash) above any shll or rk tmux-guard block — creating a missing file except a macOS `~/.bash_profile`, and printing the line instead for other shells, that missing `~/.bash_profile`, or an unwritable file. The installer SHALL run under `umask 022`. When brew is already present, no bootstrap runs and the rc file is untouched.

#### Scenario: brew absent on a fresh machine
- **GIVEN** preflight passed and `command -v brew` fails
- **WHEN** `main` reaches the brew step
- **THEN** the official installer runs headlessly, `$BREW` resolves to the installed prefix's `brew`, shellenv is eval'd in-process, and the shellenv line is written into the startup file above the shll and rk tmux-guard blocks, so a new shell resolves `shll`, `brew` and the tools, with rk's tmux shim still ahead of brew's bin

### Requirement: Upgrade an already-installed brew-managed shll before the hand-off
When `shll` is on `PATH` and `"$BREW" list --versions sahil87/tap/shll` exits 0, the script SHALL run the capability-probed trust step and then `"$BREW" upgrade sahil87/tap/shll` before `shll install "$@"`. A shll brew does not manage SHALL be left alone; a missing shll SHALL take the trust + `brew install` path with no upgrade. A failing upgrade SHALL abort the script before `shll install`.

#### Scenario: stale brew-managed shll
- **GIVEN** brew manages an installed shll that predates the current roster (e.g. v0.1.33, which rejects `hexokit`)
- **WHEN** the script is run as `sh -s -- hexokit`
- **THEN** it runs `brew trust --formula sahil87/tap/shll` (when `brew trust --help` succeeds), `brew upgrade sahil87/tap/shll`, then `shll install hexokit` on the upgraded binary, then `exec shll update hexokit`

#### Scenario: non-brew shll on PATH
- **GIVEN** the shll on `PATH` is a dev build and `brew list --versions sahil87/tap/shll` fails
- **WHEN** the hand-off runs
- **THEN** no trust, upgrade, or install brew call is made and `shll install "$@"` runs on that binary

#### Scenario: upgrade fails
- **GIVEN** `brew upgrade sahil87/tap/shll` exits non-zero
- **WHEN** the upgrade branch runs
- **THEN** the script exits non-zero with brew's error output and neither `shll install` nor `shll update` runs

### Requirement: Converge install-then-update, delegating all intelligence to `shll install` / `shll update`
The hand-off SHALL be `shll install "$@"` (all args verbatim) followed by `exec shll update` with the tool names only — every dash-prefixed arg filtered out of the update argv by a generic `-*` match, never by flag-name knowledge. A failed `shll install` SHALL stop the bootstrap (under `set -e` the script exits with install's status; the update pass is skipped). The script SHALL NOT duplicate roster knowledge, subset filtering, per-formula trust for the other tools, graceful skips, or the post-install wiring (the `setup shell`/`setup agent` auto-runs — `shll install` runs them; the script inherits the behavior and forwards the `--no-*` opt-out flags verbatim to install).

#### Scenario: subset rides both verbs
- **GIVEN** the script is invoked as `sh -s -- hop wt`
- **WHEN** it reaches the hand-off
- **THEN** it runs `shll install hop wt`, then `exec shll update hop wt` — the subset is installed and updated, and the script itself carries no roster/subset logic

#### Scenario: flags reach install only
- **GIVEN** the script is invoked as `sh -s -- --no-agent-setup`
- **WHEN** it reaches the hand-off
- **THEN** `shll install --no-agent-setup` runs (the opt-out step is skipped; its nudge prints instead), the flag is filtered from the update argv, and `exec shll update` runs bare — no unknown-flag failure

#### Scenario: failed install skips the update pass
- **GIVEN** `shll install` exits non-zero (any per-tool failure)
- **WHEN** the hand-off sequence evaluates
- **THEN** the script exits with install's status and `shll update` never runs — fail-visible, no silent partial convergence

### Requirement: Phase lines and OSC 9;4 progress, tty-gated, kept dumb
The script SHALL announce its three phases (preflight → brew bootstrap → shll handoff) with `→` start / `✓` completion lines on stdout — colored only when stdout is a tty and `NO_COLOR` is unset; plain glyphs otherwise — and SHALL bracket the Homebrew installer with OSC `9;4;3` / `9;4;0` (tty-gated, single `printf` each). No scroll regions, no percentages, no tmux passthrough. Piped output SHALL carry zero escape sequences.

#### Scenario: piped output stays escape-free
- **GIVEN** the script's output is piped (non-tty)
- **WHEN** it runs
- **THEN** the phase lines print as plain `→`/`✓` glyphs with no ANSI color and no OSC sequence is emitted

## The hexokit.com raw-fetch URL contract

`scripts/install.sh` on `main` is what hexokit.com serves at `hexokit.com/install`. The site repo's (`sahil87/hexokit-site`) deploy fetches `https://raw.githubusercontent.com/sahil87/shll/main/scripts/install.sh` into its `public/install` with a fail-hard `curl -f`. The served script's no-args behavior matches the raw script — it converges the whole roster in one command, with no second step; tool arguments pass through unchanged, and `sh -s -- hexokit` is the documented minimal install. How the site composes the served file is hexokit-site's concern (its `docs/memory/build-deploy/install-endpoint.md`). `shll.ai/install` is a byte copy of hexokit.com's composed file, refreshed by the redirect stub's deploy (D4 of the rebrand plan — the endpoint is baked into shipped binaries and never lapses). The script's header comment names hexokit.com as the served host and shows the whole-toolkit, minimal (`hexokit`), and subset invocations.

**The path is load-bearing.** Renaming or moving `scripts/install.sh` breaks the site deploy (the raw-fetch 404s). This is why the local dev script lives at a different path — see [The local dev script](#the-local-dev-script).

## The local dev script

`scripts/install-local.sh` is the **local dev install script** (bash: `./scripts/build.sh`, then copy `./bin/shll` to `~/.local/bin/shll`), delegated to by the `justfile` `install` recipe — `just install` builds and installs the binary locally. The bootstrap owns the pinned `scripts/install.sh` path (see the URL contract above). (m1zt)

## Design Decisions

### The bare one-liner installs the whole toolkit
**Decision**: With no tool arguments the one-liner — raw or as served at hexokit.com — converges the full roster plus shell and agent setup; `sh -s -- hexokit` is the documented way to install less. shll's install prose teaches one command, never "bootstrap, then `shll install`".
**Why**: On four real machine setups people skipped the second `shll install` step, leaving `wt` missing and `rk riff` failing.
**Rejected**: Keeping hexokit.com's product-first default (shll + HexoKit) with a printed "now run `shll install`" hint — the hint was already printed and still missed.
*Introduced by*: 261202-6xhb-install-prose-one-command

### Script owns the pre-brew phase; `shll install` / `shll update` own everything post-brew
**Decision**: All logic that must run before brew and shll exist — preflight probes, the headless Homebrew bootstrap, `$BREW`/shellenv handling, and the shll self-trust/install — lives in `scripts/install.sh`; the script then hands off to `shll install "$@"` + `exec shll update <tools>`. Roster knowledge, subset filtering, per-formula trust for the other tools, and graceful skips stay in Go.
**Why**: Keeps all post-brew intelligence versioned and tested in Go (Constitution III). The pre-brew steps are exactly the circularity carve-out the thin-bootstrap design grants the script — `shll install` cannot probe-or-bootstrap Homebrew because the user cannot have `shll` without Homebrew having worked.
**Rejected**: (a) Teaching `shll install` to bootstrap brew — unreachable code (you cannot have shll without brew having worked). (b) A fat script re-implementing roster logic — violates Constitution III and would drift from `shll install`.
*Introduced by*: `m1zt`; extended from the shll-self bootstrap to the full pre-brew phase by 260817-nava-install-bootstrap-gaps

### Capability probe for trust, not a version check
**Decision**: `brew trust --help` exit 0 gates the trust step.
**Why**: Mirrors the codebase contract `brewTrustAvailable` ("the probe is the contract"); pre-6.0 brews have no `brew trust` and need no trust.
**Rejected**: Parsing `brew --version` for a 6.0 floor — brittle and off-contract.
*Introduced by*: `m1zt`

### Bootstrap Homebrew headlessly when absent
**Decision**: The script installs Homebrew headlessly (`NONINTERACTIVE=1` brew.sh, invoked via `/bin/bash -c`, from the official raw URL) when absent — reversing the earlier require-Homebrew-and-exit stance (m1zt).
**Why**: Fresh-VM testing (2026-08-17) proved the official installer runs fully headless on macOS (including the CLT install via `softwareupdate`) and on Linux (given git) — removing the original "large, surprising side effect" objection. The hard stop also contradicted the "clean machine to wired toolkit" promise, and the brew-not-on-PATH trap made even the manual path fail on re-run.
**Rejected**: Keeping the https://brew.sh pointer + exit 1 — proven to be the single biggest fresh-VM friction point.
*Introduced by*: 260817-nava-install-bootstrap-gaps

### Upgrade an already-installed shll in the bootstrap, gated on brew management
**Decision**: When shll is on `PATH` and brew manages `sahil87/tap/shll`, the script trust-probes and runs `brew upgrade sahil87/tap/shll` before `shll install "$@"`; the trust probe lives in one `trust_shll` helper shared with the fresh-install branch.
**Why**: The installed shll parses the bootstrap's args before anything else can upgrade it, so a stale shll rejects roster names it predates (shll ≤ v0.1.33 rejects `hexokit`) and forces site-side workarounds. The script already owns installing shll itself, so upgrading it belongs here too. `shll update` upgrades shll as well, but it runs after `shll install` has already parsed the args.
**Rejected**: (a) Upgrading inside `shll install` — the running binary is the stale one and cannot fix its own arg parsing. (b) An unconditional `brew upgrade` — it errors under `set -e` on a non-brew dev shll. (c) Per-rename guards in the hexokit.com epilogue — a workaround for every future roster change.
*Introduced by*: 260929-6ywy-install-sh-upgrade-stale-shll

### Convergence lives in the script as two steps, not in `shll install` semantics
**Decision**: The bootstrap converges the machine (install missing, then update installed) by running `shll install "$@"` then `exec shll update <tools>` in the script — `install` and `update` stay distinct verbs with unchanged semantics.
**Why**: Preserves the layering contract (script owns pre-brew, shll owns post-brew, no roster knowledge in the script) and each verb's spec-locked behavior; the double pass over freshly installed tools is a cheap no-op update by design. A failed install stops the bootstrap fail-visibly rather than updating over a broken install.
**Rejected**: Teaching `shll install` to also upgrade — inverts install's skip-already-installed spec lock and blurs the two lifecycle verbs.
*Introduced by*: 260820-bau2-install-sh-convergence

### Flags are install-only at the hand-off; the update argv is filtered generically
**Decision**: All args pass verbatim to `shll install`; before `exec shll update` the script drops every dash-prefixed arg by a generic `case … -*)` rotate-filter, forwarding tool names only.
**Why**: Install-only flags (`--no-trust`/`--no-shell-setup`/`--no-agent-setup`) are not `shll update` flags — verbatim two-verb passthrough made the documented `sh -s -- --no-agent-setup` invocation fail with cobra's unknown-flag error *after* a successful install. The `-*` match needs no flag-name knowledge, so the script cannot drift from either verb's flag surface.
**Rejected**: (a) Verbatim passthrough to both verbs — the silent-breakage path above. (b) Enumerating install's flag names in the script — flag knowledge would drift (Constitution III layering). (c) Making `shll update` accept-and-ignore the `--no-*` flags — a Go surface change for a script-local concern.
*Introduced by*: 260820-bau2-install-sh-convergence

### Phase lines and OSC go to stdout under a single tty gate
**Decision**: The `→`/`✓` phase lines and the OSC 9;4 bracket print to stdout — color gated on `test -t 1` AND `NO_COLOR` unset (one `color_on` helper), OSC gated on `test -t 1` alone; no tmux passthrough, no trap to clear OSC on installer failure.
**Why**: The script's informational lines already go to stdout, and one gate decision keeps the script dumb; tmux passthrough and failure-path OSC cleanup are Go-side sophistication (most terminals clear the indicator at the next prompt).
**Rejected**: stderr emission mirroring `shll update`'s Go-side OSC — the script has no stderr-progress convention, and splitting streams adds logic for no user benefit.
*Introduced by*: 260820-bau2-install-sh-convergence

## Test gate

Behavior is verified by inspection and a syntax/lint gate — no Go changes, no CI wiring:

- `sh -n scripts/install.sh` (and `dash -n`) — the enforceable gate.
- shellcheck when available (an apply/review gate, deliberately **not** wired into CI — adding a workflow would be scope expansion with no requirement behind it).
- The runtime paths (preflight matrix, brew-absent bootstrap, the shll handoff branches — missing → install, brew-managed → upgrade, non-brew → left alone, upgrade failure → abort — arg pass-through and the update-argv `-*` filter, phase-line/OSC gating) are verified by reading the script — plus the filter loop, the shll handoff branches (stub `brew`/`shll` on a scratch `PATH`, asserting the recorded call order), and piped-output escape-freedom exercised in isolation with scratch scripts — not by executing brew. The heavy runtime claim — `NONINTERACTIVE=1` brew.sh fully headless, including the CLT install via `softwareupdate` — is validated by fresh-VM testing (2026-08-17), which the script encodes rather than re-derives.

## Cross-references

- The delegation target and the trust contract it mirrors: [cli/install](/cli/install.md) (esp. [§the curl \| sh upstream entry point](/cli/install.md#the-curl--sh-upstream-entry-point) and [§Per-formula trust before install](/cli/install.md#per-formula-trust-before-install)).
- The Go trust capability probe this script mirrors: `brewTrustAvailable` in `src/cmd/shll/brew.go`.
- User-facing docs leading with the one-liner: `README.md` (`## Install`), `docs/site/install.md` (Bootstrap via Homebrew), `docs/site/workflows.md` (fresh-machine walkthrough).
- Constitution III (Wrap, Don't Reinvent — all post-brew intelligence stays in `shll install`), V (Graceful Degradation — trust degrades to skip on pre-6.0; tmux-missing warns rather than blocks), VI (Thin Justfile — the renamed dev script keeps logic in `scripts/`).
