# Plan: Linux install preflight — Homebrew prerequisites, sudo check, no apt tmux

**Change**: 261202-p9i8-linux-install-preflight-sudo-check
**Intake**: `intake.md`

## Requirements

### Installer: Homebrew prerequisites on apt machines

#### R1: Probe Homebrew's Linux prerequisites and report one apt line
When the OS is not Darwin, brew is absent, and `apt-get` is on `PATH`, `preflight()` SHALL check the five
Homebrew prerequisites in this fixed order: `build-essential`, `procps`, `file`, `git`, `curl` — `git` and `curl`
by `command -v`, the other three by dpkg status (`dpkg-query -W -f='${Status}' <pkg>` containing
`install ok installed`). The missing ones SHALL be reported as one entry in the consolidated stderr report, with
one fix line `sudo apt-get install -y <missing, space-separated, in order>`. On apt machines this entry REPLACES
the per-tool git/curl lines.

- **GIVEN** Linux, no brew, apt-get present, `build-essential` and `git` missing, passwordless sudo unavailable
- **WHEN** the installer runs
- **THEN** stderr carries `sudo apt-get install -y build-essential git` exactly once
- **AND** no separate `git — fix:` line is printed

#### R2: Auto-install the prerequisites under passwordless sudo
When R1 finds missing packages and `sudo -n true` succeeds, the script SHALL print the install it is running to
stdout, run `sudo apt-get update` then `sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y <missing>`,
re-probe, and carry on. A failing apt run aborts the script (`set -e`) with apt's own error.

- **GIVEN** Linux, no brew, apt-get present, `procps` missing, `sudo -n true` succeeds
- **WHEN** the installer runs
- **THEN** apt-get is invoked via sudo with `install -y procps` and preflight passes without printing the
  missing-dependency report

#### R3: Fatality on apt and non-apt Linux is unchanged in spirit
Without passwordless sudo, a missing `git` or `curl` SHALL stay fatal (exit 1 after the report), and a missing
`build-essential` / `procps` / `file` alone SHALL be warn-only. On Linux without `apt-get`, the per-tool git/curl
lines and their fatality SHALL be unchanged. On Linux with brew already present, behavior SHALL be unchanged
(no prerequisite probe, no sudo check; git missing stays warn-only).

- **GIVEN** Linux, no brew, apt-get present, only `file` missing, no sudo, a user-writable Homebrew prefix
- **WHEN** the installer runs
- **THEN** the apt line is printed and preflight returns success

### Installer: sudo check

#### R4: Stop before the Homebrew step unless sudo is passwordless or the prefix is pre-created
On Linux with brew absent and a non-root user, the script SHALL pass the sudo check if `sudo -n true` succeeds or
the Homebrew prefix (`/home/linuxbrew/.linuxbrew`, held in one variable) exists and is writable by the current
user. Otherwise it SHALL report, inside the consolidated preflight report on stderr, a message naming BOTH ways
out with exact commands (user and group substituted from `id -un` / `id -gn`):
(1) passwordless sudo via `/etc/sudoers.d/hexokit-install` (mode 0440, with the `sudo rm` to undo it), and
(2) pre-creating the prefix: `sudo mkdir -p /home/linuxbrew/.linuxbrew`,
`sudo chown -R <user>:<group> /home/linuxbrew`, `sudo chmod 755 /home/linuxbrew` — and exit non-zero before the
`NONINTERACTIVE=1` Homebrew step. The script SHALL NOT run `sudo -v` or any sudo invocation that can prompt.

- **GIVEN** Linux, no brew, sudo requires a password, no `/home/linuxbrew/.linuxbrew`
- **WHEN** the installer runs (with or without a terminal)
- **THEN** it exits non-zero within seconds, stderr names both ways out with the commands, and brew.sh never runs
- **AND** sudo is only ever invoked as `sudo -n true`

- **GIVEN** the same machine but `/home/linuxbrew/.linuxbrew` exists and is owned by the user
- **WHEN** the installer runs
- **THEN** the sudo check passes

### Installer: tmux

#### R5: No tmux probe on Linux
On Linux the preflight SHALL NOT probe tmux nor print any tmux line (never `apt-get install tmux`). The macOS tmux
line is unchanged.

- **GIVEN** Linux without tmux
- **WHEN** the installer runs
- **THEN** no output mentions tmux

### Installer: comments, tests, CI, docs

#### R6: Comments describe the new matrix
The header comment and the fatality-matrix comment above `preflight()` SHALL describe the apt prerequisite row,
the sudo-check row and the Linux tmux removal. The script SHALL still end in `main "$@"`.

- **GIVEN** the edited script
- **WHEN** a reader opens the preflight comment
- **THEN** every fatal/warn/auto-install case implemented is listed

#### R7: Stub-based tests cover the new branches
`scripts/test-install-rc.sh` SHALL exercise the preflight under stub `uname`/`apt-get`/`dpkg-query`/`sudo` on a
scratch-only `PATH` (so real git/curl/tmux don't leak in), covering: apt line content with no sudo (R1), auto-install
under `sudo -n` (R2), git fatal / file warn-only (R3), sudo blocked → non-zero with both ways out and no
`sudo -v` (R4), writable prefix passes (R4), no tmux mention on Linux (R5). It SHALL run under `sh` and `dash` and
pass `shellcheck -s sh -S warning`.

- **GIVEN** the test script
- **WHEN** `sh scripts/test-install-rc.sh` runs on macOS or Linux
- **THEN** all new cases pass alongside the existing rc-file cases

#### R8: Debian 12 container job in the installer workflow
`.github/workflows/installer.yml` SHALL gain a job running in `debian:12` that creates a non-root user and runs
the branch's script (1) without sudo — asserting a non-zero exit and both ways out on stderr — and (2) with
passwordless sudo — asserting the prerequisites get installed, the bootstrap completes for
`hexokit --no-agent-setup`, and in a new shell `rk` resolves and `tmux` resolves to brew's, not apt's 3.3a.

- **GIVEN** a PR touching `scripts/install.sh`
- **WHEN** the Installer workflow runs
- **THEN** the Debian 12 job passes

#### R9: User-facing docs match the new behavior
`README.md`, `docs/site/install.md` and `docs/site/workflows.md` SHALL describe the Debian/Ubuntu prerequisite
auto-install (or the printed apt line) and the passwordless-sudo requirement with its two ways out on Linux, and
SHALL NOT imply tmux comes from apt. Edits SHALL conform to `docs/site/standards/` (readme-extraction,
install-composition).

- **GIVEN** a Linux reader of the install docs
- **WHEN** they read the preflight paragraph
- **THEN** they learn about the sudo requirement before running the one-liner

### Non-Goals

- Prompting for a sudo password (`sudo -v`) — user answered the plan's open question "NO".
- macOS behavior, including its `brew install tmux` line.
- `brew_rc_file` for bash on Linux, rk's `InstallHint` (plan "Not in this plan").
- Auto-installing prerequisites as root without sudo, or on non-apt distros.

### Design Decisions

#### No password prompt in the installer
**Decision**: The sudo check only ever runs `sudo -n true`; without passwordless sudo or a pre-created prefix the
installer stops with the two ways out.
**Why**: Keeps `curl | sh` and non-interactive ssh runs predictable and non-interactive; matches brew.sh's own
`NONINTERACTIVE=1` behavior, which never prompts. User decision on the plan's open question.
**Rejected**: `sudo -v` when a terminal is present (like `rk daemon autostart on`) — declined by the user.
*Introduced by*: 261202-p9i8-linux-install-preflight-sudo-check

#### sudo failure reported in the consolidated preflight report
**Decision**: The sudo check is evaluated in `preflight()` and printed with the missing prerequisites, then exits.
**Why**: The script's standing rule is "report every miss at once"; one run shows the user everything to fix.
**Rejected**: A separate stop right before brew.sh — would make a fresh VM need two failed runs to learn both.
*Introduced by*: 261202-p9i8-linux-install-preflight-sudo-check

#### tmux is never probed on Linux
**Decision**: Linux preflight says nothing about tmux.
**Why**: The hexokit formula depends on tmux and brings a current one; apt's (3.3a on Debian 12) is too old; a
subset install without hexokit doesn't need tmux.
**Rejected**: An informational "the formula brings one" note — misleading for subset installs.
*Introduced by*: 261202-p9i8-linux-install-preflight-sudo-check

## Tasks

### Phase 2: Core Implementation

- [x] T001 `scripts/install.sh`: add `LINUXBREW_PREFIX` (used by the sudo check and the brew candidate list), helpers `apt_missing_prereqs`, `sudo_ok`, `linuxbrew_prefix_writable`, `print_sudo_help`; rework `preflight()` for the apt prerequisite probe + auto-install, sudo check (root skipped), Linux tmux removal, consolidated report and fatality; rewrite the header and fatality-matrix comments <!-- R1 R2 R3 R4 R5 R6 -->
- [x] T002 `scripts/test-install-rc.sh`: add stub-PATH preflight cases for R1–R5 (scratch prefix via `LINUXBREW_PREFIX`), widen the header description; run under sh and dash locally, shellcheck <!-- R7 -->

### Phase 3: Integration & Edge Cases

- [x] T003 `.github/workflows/installer.yml`: add the `debian12` container job (non-root user; no-sudo fast-fail scenario; passwordless-sudo full bootstrap asserting `rk` and brew's `tmux`) <!-- R8 -->
- [x] T004 [P] `README.md`, `docs/site/install.md`, `docs/site/workflows.md`: preflight prose — prerequisite auto-install/apt line, Linux passwordless-sudo requirement and the two ways out; checked against `docs/site/standards/` <!-- R9 -->
- [x] T005 Verify on the `Ubuntu 26.04 ARM64 Fresh` VM from its snapshot (`ssh vm 'sh -s' < scripts/install.sh`): password sudo → early message, non-zero exit within seconds; passwordless sudo → completes and `rk doctor` passes; shut the VM down; never delete/retake the snapshot <!-- R2 R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: On apt Linux without brew, missing prerequisites appear as one `sudo apt-get install -y …` line in the fixed order, replacing per-tool git/curl lines
- [x] A-002 R2: With `sudo -n true` succeeding, the script runs `apt-get update` + `apt-get install -y <missing>` via sudo, re-probes, and continues
- [x] A-003 R4: Without passwordless sudo and without a writable prefix, the script exits non-zero before brew.sh with both ways out and exact commands; it never runs `sudo -v`
- [x] A-004 R5: Linux preflight never mentions tmux
- [x] A-005 R6: Header and fatality-matrix comments match the implementation; the script still ends in `main "$@"`
- [x] A-006 R7: The new stub-based test cases exist and pass under sh and dash; shellcheck clean at warning level
- [x] A-007 R8: The installer workflow has a Debian 12 container job covering both scenarios
- [x] A-008 R9: README and docs/site describe the prerequisite and sudo behavior, conforming to the standards

### Behavioral Correctness

- [x] A-009 R3: Missing git/curl without sudo stays fatal; missing build-essential/procps/file alone is warn-only; non-apt Linux and Linux-with-brew paths are unchanged

### Scenario Coverage

- [x] A-010 R4: Ubuntu VM with password sudo — non-interactive ssh run prints the early message and exits non-zero within seconds
- [x] A-011 R2: Ubuntu VM with passwordless sudo — run completes and `rk doctor` passes

### Edge Cases & Error Handling

- [x] A-012 R4: A pre-created, user-writable `/home/linuxbrew/.linuxbrew` passes the sudo check without sudo; a root user skips the sudo check
- [x] A-013 R2: A failing apt run aborts the script with apt's error (no silent continue)

### Code Quality

- [x] A-014 Pattern consistency: New shell code follows the script's existing style (POSIX sh, functions only, stderr for problems, dash-safe)
- [x] A-015 No unnecessary duplication: git/curl probing is not duplicated between the apt and per-tool paths beyond what the report needs
- [x] A-016 Readability: `preflight()` stays readable — new logic lives in small named helpers, no god function
- [x] A-017 No magic strings: the Homebrew prefix and the prerequisite list are each defined once

### Security

- [x] A-018 R4: The suggested sudoers line uses a fixed dot-free filename, mode 0440, and tells the user how to remove it; the script itself never edits sudoers

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `.github/workflows/installer.yml` bootstrap-e2e step "Install zsh + tmux (Ubuntu)" — `tmux` in that apt line may now be redundant: Linux preflight no longer probes tmux, and the hexokit formula depends on tmux and installs brew's (the debian12 job proves it). Keep only if the e2e intentionally exercises an apt tmux alongside brew's.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Root on Linux skips the sudo check | Root can create the prefix itself; without the skip a root user would get a misleading "allow passwordless sudo" message | S:40 R:90 A:70 D:65 |
| 2 | Confident | Auto-install uses `sudo env DEBIAN_FRONTEND=noninteractive apt-get …` rather than `sudo VAR=… apt-get` | Command-line env assignment through sudo depends on sudoers SETENV; `env` works under any `ALL` rule | S:40 R:90 A:75 D:70 |
| 3 | Confident | Prefix held in a top-level `LINUXBREW_PREFIX` variable assigned in the script (overrides any env value) | Tests repoint it after sourcing; no user-facing env surface | S:50 R:90 A:75 D:70 |
| 4 | Confident | Tasks grouped into 5 file-scoped units (light lane) | Each is one focused session; the orchestrator holds the full context | S:60 R:90 A:80 D:70 |

4 assumptions (0 certain, 4 confident, 0 tentative).

## Apply Notes

- **Debian 12 (local, `docker run debian:12`, arm64)**: the new `debian12` job's steps all pass — no-sudo run exits non-zero naming both ways out with Homebrew never run; passwordless run auto-installs `build-essential procps file git curl`, bootstraps, and a new zsh resolves `/home/linuxbrew/.linuxbrew/bin/rk` and brew's `tmux 3.8`.
- **Ubuntu 26.04 ARM64 VM (snapshot `1ce77717`)**, `ssh vm 'sh -s' < scripts/install.sh`, no TTY:
  - Password sudo: exit 1 in 0s; report lists `git` on the apt line plus the sudo entry with both ways out; `/home/linuxbrew` never created.
  - Passwordless sudo (VM-only sudoers file): preflight auto-installed `git`, Homebrew bootstrapped, all formulae installed by 01:54:40 (~1 min). The local ssh stopped receiving output after `Trusted formula: sahil87/tap/shll` and never returned although no installer process remained in the VM — not reproduced on re-runs (they returned in 25s / 9s); cause not determined.
  - Whole-toolkit re-run exits 1 because **rk-desktop** fails: its arm64 AppImage needs `libz.so`, absent on this image — pre-existing hexokit-desktop issue, outside X2.
  - `sh -s -- hexokit`: exit 0; in a new interactive bash `rk doctor` → "All checks passed" (tmux → the rk shim, tmux 3.8). VM shut down; snapshot intact.
