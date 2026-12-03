---
type: memory
description: "`scripts/install.sh` — POSIX toolkit bootstrap served at hexokit.com/install. Covers preflight, headless Homebrew and shellenv, per-formula trust using shll’s direct tap dependencies, metadata pinning, and the flags-only hand-off to `shll install` followed by bare `shll update`."
---
# ci/install-bootstrap

The copy-paste install one-liner. Source: `scripts/install.sh`.

```sh
curl -fsSL https://hexokit.com/install | sh
```

## Overview

The script preflights the machine, bootstraps Homebrew when needed, and prepares shll itself. It then runs `shll install` to complete and wire the suite and `shll update` to upgrade installed tools through their own update commands. The three phases are preflight, Homebrew bootstrap, and shll hand-off.

`shll install` runs [shell and agent setup](/cli/install.md#the-post-install-auto-run-steps-and-the-next-steps-block) on its non-preview outcome paths. The bootstrap forwards install flags such as `--no-agent-setup` in invocation order.

## Behavior contract

The body is wrapped `main() { … }; main "$@"` and runs `set -eu`. Each of the three phases below prints a `→ {phase}` line as it starts and a `✓ {phase}` line as it completes (the handoff phase prints `→` only — `exec` replaces the process), via the `phase_start`/`phase_done` helpers: color (cyan `→`, green `✓`) only when stdout is a tty (`test -t 1`) and `NO_COLOR` is unset; piped output gets the plain glyph lines with zero escape sequences. In `main`'s evaluation order:

1. **Preflight — platform-correct probes, one consolidated report.** Before any Homebrew check, `preflight()` probes:
   - **git** — Darwin: `xcode-select -p >/dev/null 2>&1` (the real CLT presence check; `command -v git` is never used on macOS because the CLT shim at `/usr/bin/git` false-positives when the Command Line Tools are not installed). Linux: `command -v git`.
   - **curl** — `command -v curl` (brew.sh and brew both need it).
   - **tmux** — macOS only, `command -v tmux`. Linux never probes or mentions tmux: the hexokit formula depends on tmux and brings a current one, and apt's can be too old (3.3a on Debian 12).
   - **Homebrew's apt prerequisites** — Linux, brew absent, `apt-get` on `PATH`: the `APT_PREREQS` list `build-essential procps file git curl`, git/curl by `command -v`, the rest by `dpkg-query -W -f='${Status}'` containing `install ok installed` (`apt_missing_prereqs`). When `sudo -n true` succeeds, `install_apt_prereqs` installs the missing ones right there — prints `Installing Homebrew's Linux prerequisites: sudo apt-get install -y <missing>`, runs `sudo apt-get -qq update` (a failure only warns) then `sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y <missing>` (a failure aborts under `set -e` with apt's error) — and re-probes. Otherwise the missing ones are reported as **one** entry (`Homebrew's Linux prerequisites: <missing>` / `fix: sudo apt-get install -y <missing>`), which replaces the per-tool git/curl lines on apt machines. Linux without `apt-get` keeps the per-tool lines.
   - **sudo** — Linux, brew absent, not root: passes when `sudo -n true` succeeds (`sudo_ok` — `sudo -n` fails instead of prompting; the script never runs `sudo -v`) or when `LINUXBREW_PREFIX` (`/home/linuxbrew/.linuxbrew`, defined once at the top of the script) exists and is writable and searchable by the user (`linuxbrew_prefix_writable`: `-d`, `-w`, `-x`, Homebrew's own test). Otherwise `print_sudo_help` adds an entry naming both ways out with the user and group filled in from `id -un` / `id -gn`: (1) passwordless sudo via `echo '<user> ALL=(ALL) NOPASSWD: ALL' | sudo tee /etc/sudoers.d/hexokit-install`, `sudo chmod 0440 …` and `sudo rm …` after the install; (2) pre-creating the prefix with `sudo mkdir -p /home/linuxbrew/.linuxbrew`, `sudo chown -R <user>:<group> /home/linuxbrew`, `sudo chmod 755 /home/linuxbrew`. The sudoers file name is fixed and dot-free (sudo silently skips sudoers.d names containing a dot); the `chmod 755` covers a restrictive umask leaving the parent unreadable. Root skips the check — it can create the prefix itself.

   Every problem is collected and printed **all at once** to stderr under `Preflight found problems:`, each with its fix (macOS git/CLT → `xcode-select --install`; non-apt Linux → `sudo apt-get install -y <pkg>` with a generic package-manager fallback; macOS tmux → `brew install tmux` once Homebrew is in place) — never fail-on-first. A fatal report ends `Fix the problems above and re-run this script.` and exits 1, within seconds and before brew.sh ever runs. The fatality matrix:
   - **curl missing → fatal** (brew.sh and brew both require it).
   - **git missing → fatal on Linux when brew is absent** (brew.sh's Linux prerequisite); **warn-only on Linux when brew is present**; **fatal on macOS when brew is already present** (brew's git/tap operations need the real CLT); **informational-only on macOS when brew is absent** — the `NONINTERACTIVE=1` bootstrap installs the CLT itself via `softwareupdate`, so the script prints a note saying so instead of failing.
   - **build-essential / procps / file missing (apt, no brew, no passwordless sudo) → warn-only** — the apt line is the fix; Homebrew's bottles install without them.
   - **sudo check failed → fatal.**
   - **tmux missing on macOS → warn-only, never fatal** — tmux is hexokit's *runtime* dependency, not an install prerequisite (Constitution V).
2. **Homebrew bootstrap when absent.** If `command -v brew` fails, print a progress line and run the official installer headlessly: `NONINTERACTIVE=1 /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"`. The bootstrap runs automatically when Homebrew is absent. brew.sh is bash-only, so the POSIX-sh script invokes it via `/bin/bash -c` — bash is present on fresh macOS and Ubuntu images. The installer runs in a `(umask 022 && …)` subshell: brew.sh creates its prefix via sudo, which ORs the caller's umask into its own, so a restrictive login umask (Ubuntu 26.04 desktops ship `0007`) would leave `/home/linuxbrew` root-owned `0750` and brew.sh would fail at its own `cd` into the prefix. Under `set -eu` a failing installer aborts the script with the installer's own error output — the same surface-the-error tolerance as the trust/install steps. The installer call is bracketed by the `osc_progress` helper — OSC `9;4;3` (indeterminate) before and OSC `9;4;0` (clear) after, tty-gated (`test -t 1`), single `printf` each, harmless on non-supporting terminals; when brew is already present the block (and its OSC) never runs.
3. **Absolute `$BREW` for the rest of the run.** A fresh brew install is not on `PATH` in the running process, so the script resolves `BREW` once — `command -v brew` when brew was already present; post-bootstrap, the first executable among `/opt/homebrew/bin/brew` (Apple Silicon), `/usr/local/bin/brew` (Intel macOS), `$LINUXBREW_PREFIX/bin/brew` (Linux); if no candidate is executable, a clear error and exit 1 (never a silent bare-`brew` failure). Every subsequent brew call (trust probe, `brew trust`, `brew install`, `brew list`, `brew upgrade`) goes through `"$BREW"`.
4. **shellenv — post-bootstrap only.** After a bootstrap, `eval "$("$BREW" shellenv)"` runs in-process before the shll hand-off (the freshly installed `shll` lives in the brew prefix and is otherwise command-not-found), and `persist_brew_shellenv` writes the line (e.g. `eval "$(/opt/homebrew/bin/brew shellenv)"`, under a `# Homebrew (added by the shll installer)` comment) into the startup file `brew_rc_file` picks: zsh → `${ZDOTDIR:-$HOME}/.zshenv` on Linux, `${ZDOTDIR:-$HOME}/.zprofile` on macOS (Homebrew's own recommendation — Terminal opens login shells, and the daemon autostart's `zsh -lc` reads it; macOS's `/etc/zprofile` path_helper runs after `.zshenv` and would demote brew's bin behind `/usr/bin`); bash → `~/.bash_profile` on macOS / `~/.bashrc` elsewhere (shll's `resolveRcFile`). The line MUST run before two toolkit blocks: shll's block (its unguarded `eval "$(shll shell-init <shell>)"` needs brew on `PATH` — otherwise `shll: command not found`, sahil87/hexokit#1028) and run-kit's `# >>> rk tmux guard >>>` block, which rk writes to `.zshenv` (`brew shellenv` re-prepends brew's bin unless `PATH` already *starts* with it, so running after the guard puts brew's `tmux` ahead of the shim and `rk doctor` FAILs "tmux-guard shim" — the reason Linux zsh targets `.zshenv`, not `.zshrc`). So it is inserted above the first `# >>> shll >>>` / legacy `# >>> shll shell-init >>>` / `# >>> rk tmux guard >>>` block in that file, otherwise appended (the hand-off's `shll setup shell` and `rk agent setup` then append their blocks after it). A missing target is created — except a macOS `~/.bash_profile`, never created (a new one would make login bash skip `~/.profile`; rk follows the same rule), where the line is printed instead. For zsh a missing `.zshrc` is also created empty, which unblocks `shll setup shell` (it refuses to create rc files). On macOS zsh the rk guard (`.zshenv`) still runs before `.zprofile` — run-kit's documented login-profile limitation. Idempotent (a target that already mentions `brew shellenv` is untouched), symlink- and mode-preserving (rewrite via `cat >`, never `mv`), and never fatal: an unsupported shell, a missing macOS `~/.bash_profile`, or an unwritable target falls back to printing the line. When brew was already on `PATH`, no bootstrap runs and no startup file is touched. Covered by `scripts/test-install-rc.sh` and `.github/workflows/installer.yml` (Ubuntu + macOS, including a brew-hidden bootstrap end-to-end).
5. **Prepare shll.** If `shll` is absent from `PATH`, run `trust_shll` and `brew_shll install sahil87/tap/shll`. If `shll` is on `PATH` and `brew list --versions sahil87/tap/shll` succeeds, run `trust_shll` and `brew_shll upgrade sahil87/tap/shll`. This is a name-based presence check. The hand-off invokes whichever `shll` resolves on `PATH`, including a dev build that shadows a brew keg.
   - `trust_shll` gates on `brew trust --help` with both streams suppressed. When available, it reads `brew tap`. If `sahil87/tap` already exists, it refreshes with `brew update --quiet`; otherwise it clones with `HOMEBREW_NO_AUTO_UPDATE=1 brew tap sahil87/tap`.
   - Trust `sahil87/tap/shll` with `brew trust --formula`, then read `brew deps --direct sahil87/tap/shll`. Trust each `sahil87/tap/` dependency in the reported order. Empty successful output is valid. A failed read prints `could not read sahil87/tap/shll dependencies — brew deps exited <status>` and stops before installing or upgrading shll. The script also stops on a failed trust, install, or upgrade command.
   - `brew_shll` sets `HOMEBREW_NO_AUTO_UPDATE=1` on the shll install or upgrade only after `trust_shll` completes dependency discovery and trust. When the trust capability is absent, `brew_shll` uses Homebrew's normal auto-update behavior.
6. **Hand off to shll.** Keep dash-prefixed arguments in order for `shll install`. If the invocation includes any other argument, print `note: tool names are ignored — the toolkit installs as a whole` once to stderr. After a successful install run `exec shll update` with no arguments. Under `set -e`, an install failure stops the bootstrap with the install status.

## Requirements

### Requirement: Truncation-safe, non-interactive POSIX bootstrap
The script SHALL be POSIX `sh` (it is piped to `sh`, not bash), wrap its entire body in `main() { … }` invoked only by a final `main "$@"`, and be fully non-interactive (stdin is the pipe; nothing prompts). It SHALL pass `sh -n` (and shellcheck when available). The Homebrew installer it invokes is bash-only and runs via `/bin/bash -c` — the outer script itself stays sh.

#### Scenario: Truncated download executes nothing
- **GIVEN** a partial pipe delivers only the leading portion of the script
- **WHEN** `sh` reads it
- **THEN** because `main "$@"` is the sole invocation and the last line, a partial body defines a function but never runs it — nothing half-formed executes

### Requirement: Preflight probes what the install needs before any Homebrew check
The script SHALL run a preflight first: git probed via `xcode-select -p` on Darwin (never `command -v git` — the `/usr/bin/git` CLT shim false-positives) and `command -v git` on Linux; curl via `command -v`; tmux via `command -v` on macOS only — Linux SHALL NOT probe or mention tmux. Every problem SHALL be reported in one consolidated stderr block with its fix — never fail-on-first. Exit semantics: curl missing is fatal; git missing is fatal on Linux-without-brew and on macOS-with-brew, warn-only on Linux-with-brew, informational-only on macOS-without-brew (the bootstrap installs the CLT itself); macOS tmux missing is warn-only.

#### Scenario: fresh macOS with neither CLT nor Homebrew
- **GIVEN** `xcode-select -p` fails and `brew` is not on `PATH`
- **WHEN** the preflight runs
- **THEN** the consolidated report lists git/CLT with `xcode-select --install`, an informational note says the Homebrew bootstrap installs the CLT itself, and the script proceeds to the bootstrap rather than exiting

#### Scenario: only tmux missing on macOS
- **GIVEN** macOS with git and curl present and tmux not
- **WHEN** the preflight completes
- **THEN** a warning with the tmux fix command is printed and the script proceeds (exit path unaffected)

#### Scenario: tmux missing on Linux
- **GIVEN** Linux without tmux
- **WHEN** the preflight runs
- **THEN** nothing mentions tmux — never an `apt-get install tmux` hint

### Requirement: Homebrew's Linux prerequisites on apt machines
On Linux with brew absent and `apt-get` on `PATH`, the preflight SHALL check `build-essential procps file git curl` (git/curl by `command -v`, the rest by dpkg status). When `sudo -n true` succeeds it SHALL install the missing ones (`apt-get update`, warn-only on failure, then `apt-get install -y`, fatal on failure) and carry on; otherwise it SHALL report them as one `sudo apt-get install -y <missing>` line replacing the per-tool git/curl lines. Without passwordless sudo, missing git or curl stays fatal and missing build-essential/procps/file alone is warn-only. Linux without `apt-get`, and Linux with brew present, keep the per-tool behavior.

#### Scenario: passwordless sudo installs the prerequisites
- **GIVEN** Debian 12 with none of the five prerequisites and passwordless sudo
- **WHEN** the installer runs
- **THEN** it installs all five through `sudo apt-get install -y build-essential procps file git curl` and bootstraps Homebrew without printing a problem report

#### Scenario: no sudo prints one apt line
- **GIVEN** Ubuntu without git and with password sudo
- **WHEN** the installer runs
- **THEN** the report carries `fix: sudo apt-get install -y git` and no separate git line

### Requirement: Stop before Homebrew without passwordless sudo, never prompting
On Linux with brew absent and a non-root user, the preflight SHALL pass the sudo check only when `sudo -n true` succeeds or `/home/linuxbrew/.linuxbrew` exists writable and searchable by the user. Otherwise it SHALL report both ways out with exact commands (passwordless sudo via `/etc/sudoers.d/hexokit-install`; pre-creating the prefix owned by the user) and exit 1 before brew.sh runs. The script SHALL NOT run `sudo -v` or any sudo call that can prompt.

#### Scenario: password sudo over non-interactive ssh
- **GIVEN** a fresh Ubuntu VM whose sudo needs a password
- **WHEN** `ssh vm 'sh -s' < scripts/install.sh` runs
- **THEN** the script exits 1 within seconds naming both ways out, and `/home/linuxbrew` is never created

#### Scenario: pre-created prefix
- **GIVEN** the same machine with `/home/linuxbrew/.linuxbrew` owned by the user
- **WHEN** the installer runs
- **THEN** the sudo check passes and brew.sh installs into the existing prefix

### Requirement: Bootstrap Homebrew headlessly when absent
When `command -v brew` fails, the script SHALL print a progress line and run `NONINTERACTIVE=1 /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"` — unconditionally, no opt-in flag. Afterward it SHALL resolve `BREW` to an absolute path (`command -v brew`, else the first executable of `/opt/homebrew/bin/brew`, `/usr/local/bin/brew`, `/home/linuxbrew/.linuxbrew/bin/brew`; none found → clear error and exit 1), use `"$BREW"` for every brew call, `eval "$("$BREW" shellenv)"` in-process before the hand-off, and persist the shellenv line in the user's shell startup file (`.zshenv` for Linux zsh, `.zprofile` for macOS zsh, `.bashrc` / `.bash_profile` for bash) above any shll or rk tmux-guard block — creating a missing file except a macOS `~/.bash_profile`, and printing the line instead for other shells, that missing `~/.bash_profile`, or an unwritable file. The installer SHALL run under `umask 022`. When brew is already present, no bootstrap runs and the rc file is untouched.

#### Scenario: brew absent on a fresh machine
- **GIVEN** preflight passed and `command -v brew` fails
- **WHEN** `main` reaches the brew step
- **THEN** the official installer runs headlessly, `$BREW` resolves to the installed prefix's `brew`, shellenv is eval'd in-process, and the shellenv line is written into the startup file above the shll and rk tmux-guard blocks, so a new shell resolves `shll`, `brew` and the tools, with rk's tmux shim still ahead of brew's bin

### Requirement: Trust the formula metadata used for install and upgrade

Both shll preparation paths SHALL complete the capability-gated trust step before the brew write. The step SHALL refresh an existing tap before discovery, trust shll before its direct same-tap dependencies, and stop on a failed dependency read. The install or upgrade SHALL reuse the metadata read for trust when the step runs.

#### Scenario: Reinstall with an existing tap

- **GIVEN** the tap exists and shll is absent from `PATH`
- **WHEN** the bootstrap installs shll on a brew that supports trust
- **THEN** it refreshes the tap before reading dependencies and pins the shll install to that metadata

#### Scenario: Dependency lookup fails

- **GIVEN** `brew deps --direct sahil87/tap/shll` exits nonzero
- **WHEN** the bootstrap prepares shll
- **THEN** it prints the dependency-read diagnostic and exits before the shll install or upgrade

### Requirement: Hand off to whole-suite install and update

The bootstrap SHALL preserve dash-prefixed arguments for `shll install`, issue one stderr note if any names were ignored, and run `exec shll update` without arguments after a successful install.

#### Scenario: Tool names interleaved with flags

- **GIVEN** the script receives `hop --no-agent-setup wt --no-shell-setup`
- **WHEN** the hand-off runs
- **THEN** it prints one ignored-names note, runs `shll install --no-agent-setup --no-shell-setup`, and runs `exec shll update` after the install succeeds

### Requirement: Phase lines and OSC 9;4 progress, tty-gated, kept dumb
The script SHALL announce its three phases (preflight → brew bootstrap → shll handoff) with `→` start / `✓` completion lines on stdout — colored only when stdout is a tty and `NO_COLOR` is unset; plain glyphs otherwise — and SHALL bracket the Homebrew installer with OSC `9;4;3` / `9;4;0` (tty-gated, single `printf` each). No scroll regions, no percentages, no tmux passthrough. Piped output SHALL carry zero escape sequences.

#### Scenario: piped output stays escape-free
- **GIVEN** the script's output is piped (non-tty)
- **WHEN** it runs
- **THEN** the phase lines print as plain `→`/`✓` glyphs with no ANSI color and no OSC sequence is emitted

## The hexokit.com raw-fetch URL contract

`sahil87/hexokit-site` fetches `https://raw.githubusercontent.com/sahil87/shll/main/scripts/install.sh` into its `public/install` with `curl -f`. The endpoint serves the whole-toolkit bootstrap. `shll.ai/install` is a byte copy of the composed endpoint. The raw source path is part of the deployment contract.

## The local dev script

`scripts/install-local.sh` is the **local dev install script** (bash: `./scripts/build.sh`, then copy `./bin/shll` to `~/.local/bin/shll`), delegated to by the `justfile` `install` recipe — `just install` builds and installs the binary locally. The bootstrap owns the pinned `scripts/install.sh` path (see the URL contract above). (m1zt)

## Design Decisions

### Whole-suite bootstrap in one command

**Decision**: The one-liner prepares Homebrew and shll, then runs `shll install` and `shll update` for the suite. Shell and agent wiring belong to `shll install`.
**Why**: The one-liner reaches a complete installation without relying on a user to run a separate install step.
**Rejected**: A bootstrap that stops once shll is on `PATH` can leave required roster tools missing.
*Introduced by*: 261202-6xhb-install-prose-one-command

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

### Prepare brew-managed shll before the hand-off

**Decision**: Upgrade brew-managed shll on the `PATH`-present branch before either hand-off command. Use the same `trust_shll` helper for install and upgrade.
**Why**: The installed shll must support the current whole-suite hand-off. Establishing dependency trust here also gives users a recovery path when they skip the trust-support release.
**Rejected**: An unconditional `brew upgrade` fails when the only shll is a dev build. Delegating self-preparation to `shll install` assumes the binary can perform it.
*Introduced by*: 260929-6ywy-install-sh-upgrade-stale-shll

### Keep formula metadata consistent through the Homebrew write

**Decision**: Refresh an existing tap before reading direct dependencies. Set `HOMEBREW_NO_AUTO_UPDATE=1` on the shll install or upgrade after successful trust setup.
**Why**: A stale tap can hide dependencies, and an auto-update between trust and the brew write can introduce formulas outside the trust set.
**Rejected**: Relying on the install or upgrade's auto-update to refresh metadata after trust discovery.
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

### Forward flags to install and run update without arguments

**Decision**: Keep dash-prefixed arguments for `shll install` and discard tool names with a single stderr note. Run bare `shll update` after a successful install.
**Why**: Older one-liners that pass names can converge the whole suite. The shell script needs no roster or flag-name knowledge, and install opt-outs reach the command that handles them.
**Rejected**: Verbatim argument passthrough makes legacy names fail `shll install` validation. Passing install flags to `shll update` can make an otherwise successful bootstrap fail.
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

### The installer never prompts for a sudo password
**Decision**: The sudo check only runs `sudo -n true`. Without passwordless sudo or a pre-created, user-owned `/home/linuxbrew/.linuxbrew`, the installer stops before Homebrew and prints both ways out.
**Why**: brew.sh under `NONINTERACTIVE=1` never prompts either, so a password typed for the script would not carry through it. Staying non-interactive keeps `curl | sh` (stdin is the pipe) and non-interactive ssh runs predictable. Without the check, brew.sh's bare `Insufficient permissions` error names neither way out.
**Rejected**: `sudo -v` once when a terminal is present, as `rk daemon autostart on` does for lingering. The user declined it.
*Introduced by*: 261202-p9i8-linux-install-preflight-sudo-check

### The sudo failure joins the consolidated preflight report
**Decision**: The sudo check is evaluated in `preflight()` and printed in the same report as missing prerequisites. It is fatal, but only after the whole report prints.
**Why**: This follows the script's standing "report every miss at once" rule. A fresh Ubuntu VM missing git and passwordless sudo learns both from one run.
**Rejected**: A separate stop just before brew.sh. A preflight failure would hide it until a second run.
*Introduced by*: 261202-p9i8-linux-install-preflight-sudo-check

### tmux is never probed on Linux
**Decision**: The Linux preflight says nothing about tmux.
**Why**: The hexokit formula depends on tmux and installs a current one. Apt's tmux is too old for HexoKit on Debian 12 (3.3a), so an `apt-get install tmux` hint did harm. A subset install without hexokit does not need tmux at all.
**Rejected**: An informational "the formula brings one" note. It misleads subset installs that skip hexokit.
*Introduced by*: 261202-p9i8-linux-install-preflight-sudo-check

### Phase lines and OSC go to stdout under a single tty gate
**Decision**: The `→`/`✓` phase lines and the OSC 9;4 bracket print to stdout — color gated on `test -t 1` AND `NO_COLOR` unset (one `color_on` helper), OSC gated on `test -t 1` alone; no tmux passthrough, no trap to clear OSC on installer failure.
**Why**: The script's informational lines already go to stdout, and one gate decision keeps the script dumb; tmux passthrough and failure-path OSC cleanup are Go-side sophistication (most terminals clear the indicator at the next prompt).
**Rejected**: stderr emission mirroring `shll update`'s Go-side OSC — the script has no stderr-progress convention, and splitting streams adds logic for no user benefit.
*Introduced by*: 260820-bau2-install-sh-convergence

## Test gate

The script has no Go code. It is gated by `.github/workflows/installer.yml`, which runs only when `scripts/install.sh`, `scripts/test-install-rc.sh`, `scripts/test-install-trust.sh`, or the workflow itself changes (it needs the network, so it stays out of `ci.yml`'s ci-gate):

- **`rc-file`** (Ubuntu + macOS): `shellcheck -s sh -S warning` on the installer and its two test scripts (Ubuntu), then `scripts/test-install-rc.sh` under `sh`, and under `dash` on Ubuntu. That file tests `persist_brew_shellenv`'s rc-file edits and new-shell resolution against a real brew. It also tests the Linux preflight under stub `uname`/`id`/`sudo`/`apt-get`/`dpkg-query` on a PATH holding only the stub dir, with `LINUXBREW_PREFIX` pointed at a scratch folder. The preflight cases cover: one apt line plus both ways out with only `sudo -n true` ever called; auto-install under passwordless sudo; warn-only build tools; fatal curl; silent pass with no Linux tmux line; the per-tool line on non-apt distros; and root skipping the sudo check.
- **`bootstrap-e2e`** (Ubuntu + macOS): runs the installer with brew hidden from a bare PATH, so it takes the bootstrap branch (runners have passwordless sudo), and asserts that a new terminal resolves `shll` and `rk`.
- **`debian12`** (a `debian:12` container with a non-root user): without sudo rights the installer must exit non-zero quickly with the apt line and both ways out, and Homebrew must never run. With passwordless sudo it must install all five prerequisites itself and finish `hexokit --no-agent-setup`. A new zsh must then resolve `rk` and brew's `tmux` (not apt's 3.3a).
- **Dependency trust tests** run `sh scripts/test-install-trust.sh` on both platforms in the `rc-file` job. The stubbed Homebrew cases cover dependency lookup failure before install or upgrade, an empty successful result, mixed-tap dependency filtering and trust order, refresh and pinning for an existing tap, legacy Homebrew without the trust command, and flags-only forwarding with a single ignored-names note.

## Cross-references

- The delegation target and the trust contract it mirrors: [cli/install](/cli/install.md) (esp. [§the curl \| sh upstream entry point](/cli/install.md#the-curl--sh-upstream-entry-point) and [§Per-formula trust before install](/cli/install.md#per-formula-trust-before-install)).
- The Go trust capability probe this script mirrors: `brewTrustAvailable` in `src/cmd/shll/brew.go`.
- User-facing docs leading with the one-liner: `README.md` (`## Install`), `docs/site/install.md` (Bootstrap via Homebrew), `docs/site/workflows.md` (fresh-machine walkthrough).
- Constitution III (Wrap, Don't Reinvent — all post-brew intelligence stays in `shll install`), V (Graceful Degradation — trust degrades to skip on pre-6.0; macOS tmux-missing warns rather than blocks), VI (Thin Justfile — the dev script keeps logic in `scripts/`).
