# Intake: Linux install preflight — Homebrew prerequisites, sudo check, no apt tmux

**Change**: 261202-p9i8-linux-install-preflight-sudo-check
**Created**: 2026-12-03

## Origin

> Execute step X2 (Linux install preflight: prerequisites, sudo check, no apt tmux) of the plan at
> /Users/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-02-install-preflight-and-socket-dir.md. Read the
> whole plan first (Decisions and Rules bind you), then implement only the X2 Brief. The user answered the
> plan's open question: NO - do not run sudo -v; print the message naming both ways out and stop.

One-shot `/fab-new`, driven by a cross-repo plan doc that lives in the **hexokit** checkout
(`~/code/sahil87/hexokit/fab/plans/sahil/26-12-02-install-preflight-and-socket-dir.md`, "the plan"). The plan
closes lifetracker `hexokit_todo.md` items **2** (Homebrew's Linux prerequisites aren't installed or named) and
**3** (install fails without passwordless sudo, with no guidance). Sibling steps H7 (hexokit socket folder) and
X3 (roster `ShellInit` for hexokit, also shll) are **not** part of this change.

Binding decisions from the plan's "Decisions already taken" table (not to be reopened):

| Decision | Choice |
|---|---|
| Missing Homebrew prerequisites on Debian/Ubuntu | Print one `sudo apt-get install -y …` line for whatever is missing. Run it automatically only when `sudo -n true` succeeds |
| Homebrew step without sudo | Stop before the Homebrew step with a message naming both ways out: passwordless sudo, or pre-creating `/home/linuxbrew/.linuxbrew` owned by the user |
| tmux on Linux | The installer never suggests `apt-get install tmux`. The hexokit formula depends on tmux and installs a current one |

**Open question answered by the user (at invocation): NO.** The installer SHALL NOT run `sudo -v` (or any
prompting sudo) even when a terminal is present. It prints the message naming both ways out and exits non-zero.

Plan rules that bind this change: one agent per VM (X2 uses the **Ubuntu VM** only); a VM step starts from the
snapshot, never deletes/retakes it, and shuts the VM down when done; never change anything on the host or a fleet
machine; update memory/spec files touched in the same change; docs describing toolkit behavior are checked against
`shll standards` (here: `docs/site/standards/`). Merge mode is not set by the plan — resolve it the usual way and
confirm with the user.

## Why

1. **Item 2 — prerequisites.** Homebrew on Linux documents `build-essential procps curl file git` as
   prerequisites. Today `preflight()` (`scripts/install.sh`) probes only git, curl and tmux. On Debian 12 —
   the one distro where these are genuinely missing on fresh images — the install proceeds into brew.sh without
   them and the user is never told. Nothing installs them even when the user has passwordless sudo and the
   script could just do it.
2. **Item 3 — sudo.** `main()` goes straight from preflight to
   `NONINTERACTIVE=1 /bin/bash -c "$(curl … Homebrew/install/HEAD/install.sh)"`. With `NONINTERACTIVE=1`,
   brew.sh only ever tries `sudo -n`, so on a fresh Ubuntu VM with password sudo it exits 1 immediately with
   only `Insufficient permissions to install Homebrew to "/home/linuxbrew/.linuxbrew".` — no guidance on what to
   do (earlier plan row U3). The user has to know Homebrew internals to recover.
3. **tmux.** On Linux a missing tmux prints `tmux — fix: sudo apt-get install -y tmux`. On Debian 12 that
   installs tmux 3.3a, which is too old for HexoKit; the hexokit formula depends on tmux and installs a current
   one, so the advice is actively harmful.

If not fixed: fresh-Linux installs keep failing with an opaque Homebrew error, and users following the script's
own advice install a tmux HexoKit can't use. `hexokit.com/install` serves this script (byte copy, raw-fetched
from shll `main` at site deploy), so this is the first-run experience of the whole toolkit on Linux.

Why this approach: the decisions above were taken in the earlier plan and the todo item; the user explicitly chose
"no `sudo -v`" over prompting for the password — keeping the installer non-interactive and predictable under
`curl | sh` (stdin is the pipe) and over non-interactive ssh.

## What Changes

All production changes are in `scripts/install.sh` (POSIX sh, `set -eu`, must keep ending in `main "$@"` — the
hexokit.com deploy and `scripts/test-install-rc.sh` both cut that last line). Scope gate for the two new
behaviors: **Linux only, and only when Homebrew is not installed yet** (`brew_present=0`). macOS behavior and
Linux-with-brew behavior are unchanged except for the tmux line (below).

### 1. Homebrew prerequisites on apt machines

When `uname -s` is not Darwin, brew is absent, and `command -v apt-get` succeeds:

- Check the five Homebrew prerequisites: `build-essential`, `procps`, `file`, `git`, `curl`.
  - `git` and `curl`: by command presence (`command -v`), as today — a source-built git counts.
  - `build-essential`, `procps`, `file`: by dpkg status, e.g.
    `dpkg-query -W -f='${Status}' "$pkg" 2>/dev/null | grep -q 'install ok installed'`.
- Collect the missing ones in that fixed order and report them as **one** line, inside the existing consolidated
  stderr report (replacing the per-tool git/curl lines on apt machines), e.g.:

  ```
  Preflight found missing dependencies:
    - Homebrew's Linux prerequisites: build-essential procps git
      fix: sudo apt-get install -y build-essential procps git
  ```

- **When `sudo -n true` succeeds**: run the install automatically and carry on — print what is being run, then
  `sudo apt-get update` followed by `sudo DEBIAN_FRONTEND=noninteractive apt-get install -y <missing>`
  (fresh container/VM images can have empty apt lists, so the install alone can fail). After a successful
  install the prerequisites count as present (git/curl no longer fatal). Under `set -e` a failing apt run aborts
  with apt's own error.
- **When `sudo -n true` fails**: the line is printed (no auto-run). Fatality: missing `git` or `curl` stays
  fatal exactly as today (brew.sh's hard prerequisites); missing `build-essential` / `procps` / `file` alone is
  **not** fatal (warn with the fix line) — a user who pre-created the prefix can still install from bottles, and
  the sudo check (§2) is what stops the no-sudo case.
- **Non-apt Linux distros** (no `apt-get`): keep today's per-tool git/curl lines and fatality unchanged.
- **Linux with brew already present**: unchanged (today's per-tool lines; git missing is warn-only there).

### 2. sudo check before the Homebrew step

On Linux with brew absent, the script SHALL pass the sudo check if **either**:

- `sudo -n true` succeeds (passwordless sudo, or a still-valid cached timestamp), **or**
- `/home/linuxbrew/.linuxbrew` exists and is writable by the current user (`[ -d … ] && [ -w … ]`).

Otherwise it SHALL exit non-zero **before** the `NONINTERACTIVE=1` Homebrew step, within seconds, with a message
on stderr that names **both ways out** with the exact commands (current user/group substituted via
`id -un` / `id -gn`). It SHALL NOT run `sudo -v` or anything else that could prompt (user's answer to the open
question). Indicative wording (apply may polish, but both options and the exact commands are required):

```
Homebrew installs to /home/linuxbrew/.linuxbrew on Linux, and creating it needs sudo. sudo here asks for a
password, and Homebrew's headless installer cannot prompt for one. Fix one of these, then re-run:

  1. Allow passwordless sudo (remove the file again after the install):
       echo '<user> ALL=(ALL) NOPASSWD: ALL' | sudo tee /etc/sudoers.d/hexokit-install >/dev/null
       sudo chmod 0440 /etc/sudoers.d/hexokit-install
     afterwards: sudo rm /etc/sudoers.d/hexokit-install

  2. Or pre-create the Homebrew folder, owned by you:
       sudo mkdir -p /home/linuxbrew/.linuxbrew
       sudo chown -R <user>:<group> /home/linuxbrew
       sudo chmod 755 /home/linuxbrew
```

Notes on the commands:
- A fixed sudoers.d filename (`hexokit-install`, no dot) — sudo silently ignores sudoers.d files whose name
  contains a `.`, which a `<user>`-derived name (e.g. `first.last`) would hit.
- `chmod 755 /home/linuxbrew`: under a restrictive umask (Ubuntu 26.04 desktops ship `0007`; see the existing
  `umask 022` comment) `sudo mkdir -p` leaves `/home/linuxbrew` `0770`, and the existing `(umask 022 && …)`
  subshell only covers brew.sh's own mkdir.

**Placement**: the check is evaluated in the preflight phase and its failure is reported in the same consolidated
stderr report as the prerequisites (keeping the script's "report every miss at once, never fail-on-first"
principle), so one run tells the user everything. It is fatal. Because §1's auto-install requires `sudo -n`,
an auto-install success implies the sudo check passes.

### 3. tmux on Linux

Drop the tmux probe/line on Linux entirely ("say nothing"): never suggest `apt-get install tmux`. Rationale: when
hexokit is installed the formula brings a current tmux; when it isn't (a subset like `sh -s -- hop wt`), tmux
isn't needed. The macOS `brew install tmux` line is out of scope and stays as is.

### 4. Comments, tests, CI

- **Fatality-matrix comment** above `preflight()`: rewrite to cover the apt prerequisites row (auto-install when
  `sudo -n`; git/curl fatal, build-essential/procps/file warn), the sudo check row (fatal unless `sudo -n` or a
  writable prefix), tmux-on-Linux removed. Update the script's header comment ("preflights … git/CLT, curl,
  tmux") to match.
- **`scripts/test-install-rc.sh`**: add cases for the new logic using stub executables on a scratch `PATH`
  (`apt-get`, `dpkg-query`, `sudo`, `uname`, `id`) and a scratch prefix path, sourcing the functions the same
  way the file already does (`sed '$d'` cut). At minimum: (a) apt + missing packages + `sudo -n` fails → one
  `sudo apt-get install -y …` line listing exactly the missing ones; (b) apt + `sudo -n` succeeds → apt-get is
  invoked with the missing list and the run continues; (c) no sudo, no prefix → non-zero exit, message contains
  both ways out, and `sudo -v` is never invoked; (d) writable prefix, no sudo → passes; (e) Linux preflight
  never mentions `apt-get install -y tmux`. To make the prefix testable without root, factor the path into one
  place (a variable/function) the test can point at a scratch folder — not a new user-facing env var unless
  needed. The file name and header description may need widening since it now covers more than rc files.
- **`.github/workflows/installer.yml`**: keep `shellcheck` and both shells green. Add a **Debian 12 container**
  case (`container: debian:12` on ubuntu-latest) — the one distro where the prerequisites are really missing
  and apt's tmux is too old (3.3a), and there is no Debian 12 VM. The container starts as root without sudo, so
  the job sets up a non-root user. Two scenarios: (1) that user **without** sudo → the installer exits non-zero
  quickly and stderr names both ways out; (2) that user **with** passwordless sudo → preflight auto-installs the
  prerequisites, the bootstrap completes (`hexokit --no-agent-setup`), and in a new shell `rk` resolves and the
  resolved `tmux` is brew's (not 3.3a). The workflow's `paths:` filters already cover `install.sh`,
  `test-install-rc.sh` and itself (update if the test file is renamed).

### 5. User-facing docs

`README.md` (line ~25, "The script preflights what the install needs — git …, curl, and tmux"),
`docs/site/install.md` and `docs/site/workflows.md` describe the preflight. Update them to say: on Debian/Ubuntu
the script installs Homebrew's prerequisites itself when it has passwordless sudo (else prints the one apt line),
and on Linux without passwordless sudo it stops before Homebrew with the two ways out. Drop any tmux-via-apt
implication. Check these edits against `docs/site/standards/` (`readme-extraction.md`, `install-composition.md`)
per the constitution's Toolkit Standards section.

### 6. Verification (apply/review, operator on the Mac mini)

**Ubuntu VM** (`Ubuntu 26.04 ARM64 Fresh`) from its snapshot, running the branch's script without a terminal:
`ssh vm 'sh -s' < scripts/install.sh`.
- With password sudo: prints the early message and exits non-zero within seconds.
- With passwordless sudo: completes, and `rk doctor` passes.
- Shut the VM down. Never delete or retake the snapshot. The VM's harness fix-ups (no sshd, expired `parallels`
  password, password sudo, missing git/tmux) are in the earlier plan's "Harness setup in the Ubuntu VM"
  paragraph (`~/code/sahil87/hexokit/fab/plans/sahil/26-12-02-install-and-autostart-fixes.md`): install
  `openssh-server` as root via `prlctl exec`, reset password aging with `chage`, use a throwaway key. Note the
  snapshot lacks git — the no-sudo run should list `git` (and whatever else is missing) on the apt line and
  still print the sudo message in the same report.

## Affected Memory

- `ci/install-bootstrap`: (modify) preflight section and "Preflight probes git, curl, and tmux" requirement —
  apt prerequisite check + auto-install under `sudo -n`, the sudo check (pass conditions, fatal message with both
  ways out, no `sudo -v`), tmux probe dropped on Linux; updated fatality matrix; Design Decision for "no `sudo -v`"
  and "report sudo failure in the consolidated preflight report"; test coverage notes (new stub tests, Debian 12
  container job); description frontmatter (`git/curl/tmux preflight` wording).

## Impact

- `scripts/install.sh` — `preflight()` (new apt/sudo branches, tmux Linux line removed), likely small new helper
  functions (e.g. prerequisite probe, sudo check, message printer), header + fatality-matrix comments. `main()`
  flow unchanged apart from preflight's richer outcome.
- `scripts/test-install-rc.sh` — new stub-based cases (possibly renamed/broadened).
- `.github/workflows/installer.yml` — new Debian 12 container job; path filters if the test file is renamed.
- `README.md`, `docs/site/install.md`, `docs/site/workflows.md` — preflight prose.
- `docs/memory/ci/install-bootstrap.md` — hydrate.
- No Go code changes; no CLI surface change in the `shll` binary.
- Downstream: hexokit.com serves this file only after a hexokit-site redeploy (plan step R1, user-gated) — not
  part of this change.

## Open Questions

None blocking. Items deliberately left out (plan's "Not in this plan"): bash users on Linux (`brew_rc_file`
writing `~/.bashrc`), rk's `InstallHint` tmux suggestion (hexokit repo), the macOS tmux line.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Never run `sudo -v` or any prompting sudo; on failure print the two-ways-out message and exit non-zero | User answered the plan's open question explicitly at invocation: "NO" | S:100 R:85 A:100 D:100 |
| 2 | Certain | Prereq set is `build-essential procps file git curl`; one `sudo apt-get install -y <missing>` line; auto-run only when `sudo -n true` succeeds; non-apt distros keep per-tool lines | Plan decision table + X2 brief, verbatim | S:95 R:80 A:95 D:90 |
| 3 | Certain | sudo check passes on `sudo -n true` OR an existing, user-writable `/home/linuxbrew/.linuxbrew`; otherwise exit non-zero before the `NONINTERACTIVE=1` step | X2 brief, verbatim | S:95 R:80 A:95 D:90 |
| 4 | Certain | New behavior gated to Linux AND brew absent; macOS and Linux-with-brew unchanged (except the tmux line) | X2 brief: "Linux only, and only when Homebrew is not installed yet" | S:90 R:85 A:90 D:90 |
| 5 | Confident | Linux tmux: say nothing (drop the probe/line) rather than print a "the formula brings one" note | Brief allows either; a note would mislead on subset installs that skip hexokit (tmux not needed there) | S:70 R:90 A:75 D:60 |
| 6 | Confident | git/curl detected by `command -v`; build-essential/procps/file by `dpkg-query` status | Matches today's probes (source-built git counts); build-essential is a metapackage with no command | S:60 R:90 A:80 D:70 |
| 7 | Confident | Auto-install runs `sudo apt-get update` before `apt-get install -y` (with `DEBIAN_FRONTEND=noninteractive`); the printed fix line stays the single install line | Fresh container images (the new Debian 12 CI case) have empty apt lists, so install alone fails; decision text fixes only the printed line | S:55 R:85 A:75 D:65 |
| 8 | Confident | Without sudo: missing git/curl stay fatal (as today); missing build-essential/procps/file alone are warn-only | Keeps today's matrix; the sudo check already stops no-sudo users unless they pre-created the prefix, who can still install bottles | S:50 R:85 A:65 D:55 |
| 9 | Confident | sudo-check failure is reported inside the consolidated preflight report (one run shows prereqs + sudo) rather than as a separate stop at the brew step | Script's existing "report every miss at once" principle; still "before the Homebrew step" as the brief requires | S:60 R:85 A:75 D:65 |
| 10 | Confident | Message commands: fixed `/etc/sudoers.d/hexokit-install` (0440, remove after) for way 1; `mkdir -p` + `chown -R <user>:<group> /home/linuxbrew` + `chmod 755 /home/linuxbrew` for way 2, with user/group substituted | Dotted sudoers.d names are silently ignored; restrictive umask leaves `/home/linuxbrew` 0770 (existing umask comment) | S:55 R:90 A:70 D:60 |
| 11 | Confident | Debian 12 CI job runs in `container: debian:12` with a created non-root user, covering both the no-sudo fast-fail and the passwordless full bootstrap (tmux from brew) | Brief asks for a Debian 12 container case if the workflow can run one (GitHub Actions can); containers start as root without sudo | S:65 R:85 A:70 D:60 |
| 12 | Confident | Prefix path factored into one place so tests can point it at a scratch folder; no new user-facing env var unless needed | Test needs a writable/unwritable prefix without root; keeps surface minimal (Constitution VII spirit) | S:50 R:90 A:70 D:65 |
| 13 | Confident | Update README.md, docs/site/install.md, docs/site/workflows.md preflight prose, checked against docs/site/standards | Plan rule 7 + constitution Toolkit Standards; those three files describe the preflight today | S:65 R:90 A:80 D:75 |

13 assumptions (4 certain, 9 confident, 0 tentative, 0 unresolved).
