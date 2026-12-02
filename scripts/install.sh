#!/bin/sh
# HexoKit toolkit bootstrap — served at https://hexokit.com/install
# (shll.ai/install is a byte copy). With no tool arguments it converges the
# whole toolkit; name tools to converge only those.
#
#   curl -fsSL https://hexokit.com/install | sh                  # the whole toolkit
#   curl -fsSL https://hexokit.com/install | sh -s -- hexokit    # minimal: shll + HexoKit
#   curl -fsSL https://hexokit.com/install | sh -s -- hop wt     # converge a subset
#
# This script owns the whole pre-brew phase: it preflights what the install
# needs (git/CLT and curl; tmux on macOS; on Linux before Homebrew, its apt
# prerequisites and a sudo check), bootstraps Homebrew headlessly when it's
# absent, and then solves the circularity that shll cannot trust/install
# its own Homebrew formula before it exists — and, when shll is already
# brew-installed, upgrades it first so a stale shll never drives the
# install. Everything else — the tool
# roster, subset filtering, per-formula trust for the other tools, graceful
# skips — lives in `shll install` / `shll update`, which this script hands
# off to.
#
# The hand-off converges the machine to *complete and current*: `shll
# install "$@"` fills the gaps (all args verbatim — tool names and flags),
# then `exec shll update <tools>` upgrades the already-installed tools.
# Only tool names ride the update pass — install-only flags like
# --no-agent-setup are filtered out (generic `-*` match). Updating runs
# each tool's own update contract — side effects included, e.g. run-kit
# restarting its daemon. Freshly installed tools are cheap no-op updates.
# A failed install stops the bootstrap (`set -e`), so the update pass
# never runs over a broken install.
#
# The whole body is wrapped in functions and only run via `main "$@"` on the
# last line, so a truncated download (a partial pipe) defines nothing
# runnable.
set -eu

# Homebrew's Linux prefix — the folder its installer needs sudo to create.
# Defined once (tests point it at a scratch folder).
LINUXBREW_PREFIX=/home/linuxbrew/.linuxbrew

# Homebrew's documented Linux prerequisites, in the order they are reported.
APT_PREREQS="build-essential procps file git curl"

# Phase-line helpers: one colored `→`/`✓` line as each of the script's three
# phases (preflight → brew bootstrap → shll handoff) starts/finishes. Color
# only on a stdout tty with NO_COLOR unset; piped output gets the plain
# glyph lines with zero escape sequences. Kept dumb by design — no scroll
# regions, no percentages.
color_on() {
    [ -t 1 ] && [ -z "${NO_COLOR:-}" ]
}

phase_start() {
    if color_on; then
        printf '\033[36m→ %s\033[0m\n' "$1"
    else
        printf '→ %s\n' "$1"
    fi
}

phase_done() {
    if color_on; then
        printf '\033[32m✓ %s\033[0m\n' "$1"
    else
        printf '✓ %s\n' "$1"
    fi
}

# OSC 9;4 progress hint (state 3 = indeterminate, 0 = clear) — a single
# printf, tty-gated, harmless on non-supporting terminals.
osc_progress() {
    if [ -t 1 ]; then
        printf '\033]9;4;%s;0\033\\' "$1"
    fi
}

# The startup file brew's shellenv line is persisted in. It must run BEFORE
# every toolkit block that depends on — or reorders — PATH:
#   - shll's `# >>> shll >>>` block (`shll setup shell`) calls `shll`, which
#     lives in the brew prefix;
#   - run-kit's `# >>> rk tmux guard >>>` block (`rk agent setup`) prepends
#     its tmux shims dir, and `brew shellenv` ALWAYS prepends brew's bin, so
#     a shellenv line that runs after the guard puts brew's tmux back in
#     front of the shim (`rk doctor` FAILs "tmux-guard shim").
# Hence:
#   zsh, Linux  → ${ZDOTDIR:-$HOME}/.zshenv — read first by every zsh (login
#                 or not, interactive or not), where rk writes its guard.
#   zsh, macOS  → ${ZDOTDIR:-$HOME}/.zprofile — Homebrew's documented spot:
#                 macOS's /etc/zprofile runs path_helper AFTER .zshenv, which
#                 would demote brew's bin behind /usr/bin in login shells.
#   bash        → the file shll wires (resolveRcFile): ~/.bash_profile on
#                 macOS, ~/.bashrc elsewhere — the same file rk guards.
# Prints nothing for any other shell (shll supports neither).
brew_rc_file() {
    case "$(basename "${SHELL:-}")" in
        zsh)
            if [ "$(uname -s)" = Darwin ]; then
                printf '%s\n' "${ZDOTDIR:-$HOME}/.zprofile"
            else
                printf '%s\n' "${ZDOTDIR:-$HOME}/.zshenv"
            fi
            ;;
        bash)
            if [ "$(uname -s)" = Darwin ]; then
                printf '%s\n' "$HOME/.bash_profile"
            else
                printf '%s\n' "$HOME/.bashrc"
            fi
            ;;
    esac
}

# Persist `eval "$(<brew> shellenv)"` (see brew_rc_file for where and why), so
# brew and every brew-installed tool (shll included) resolve in future
# shells. When a shll or rk tmux-guard block already exists in that file — a
# re-run — the line is inserted above the first of them; otherwise it is
# appended, and the hand-off's `shll install` (shll setup shell, rk agent
# setup) appends its blocks after it. Idempotent: a file that already
# mentions `brew shellenv` is left alone. The target is created when missing,
# except a macOS ~/.bash_profile (see below). Never fatal: on any write
# failure, a missing ~/.bash_profile, or an unsupported shell it falls back
# to printing the line.
persist_brew_shellenv() {
    brew_bin=$1
    line="eval \"\$($brew_bin shellenv)\""
    rc=$(brew_rc_file)

    if [ -z "$rc" ]; then
        echo "Homebrew installed. To make brew (and the installed tools) resolvable in future shells,"
        echo "add this line to your shell startup file:"
        echo "  $line"
        return 0
    fi

    # zsh: `shll setup shell` wires ~/.zshrc but refuses to create it, and a
    # fresh account often has none — create it empty so the wiring lands.
    if [ "$(basename "${SHELL:-}")" = zsh ] && [ ! -e "${ZDOTDIR:-$HOME}/.zshrc" ]; then
        (: >>"${ZDOTDIR:-$HOME}/.zshrc") 2>/dev/null || true
    fi

    # macOS bash: never create ~/.bash_profile — a new one would make login
    # bash skip ~/.profile (bash reads only the first of .bash_profile /
    # .bash_login / .profile). rk's guard follows the same rule.
    if [ "$rc" = "$HOME/.bash_profile" ] && [ ! -e "$rc" ]; then
        echo "Homebrew installed. To make brew (and the installed tools) resolvable in future shells,"
        echo "add this line to your shell startup file:"
        echo "  $line"
        return 0
    fi

    if [ -f "$rc" ] && grep -q 'brew shellenv' "$rc"; then
        echo "Homebrew installed; $rc already loads brew shellenv."
        return 0
    fi

    comment="# Homebrew (added by the shll installer)"
    blocks='^# >>> (shll|shll shell-init|rk tmux guard) >>>'
    if [ -f "$rc" ] && grep -Eq "$blocks" "$rc"; then
        # Rewrite through cat > "$rc" (not mv) so a dotfile-manager symlink
        # and the file's permissions survive.
        tmp=$(mktemp) || tmp=""
        if [ -n "$tmp" ] &&
            awk -v c="$comment" -v l="$line" -v re="$blocks" '
                !done && $0 ~ re { print c; print l; print ""; done = 1 }
                { print }
            ' "$rc" >"$tmp" &&
            (cat "$tmp" >"$rc") 2>/dev/null; then
            rm -f "$tmp"
            echo "Homebrew installed; added its shellenv line to $rc (above the toolkit blocks)."
            return 0
        fi
        [ -n "$tmp" ] && rm -f "$tmp"
    else
        # Append, creating the file if absent. Lead with a newline only when
        # the file doesn't already end in one.
        lead=""
        if [ -s "$rc" ] && [ -n "$(tail -c 1 "$rc")" ]; then
            lead="
"
        fi
        if (printf '%s%s\n%s\n' "$lead" "$comment" "$line" >>"$rc") 2>/dev/null; then
            echo "Homebrew installed; added its shellenv line to $rc."
            return 0
        fi
    fi

    echo "Homebrew installed, but $rc could not be updated. Add this line to it yourself:" >&2
    echo "  $line" >&2
}

# Print the Homebrew prerequisites (APT_PREREQS) this apt machine is missing,
# space-separated and in order; empty when none. git and curl count when they
# are on PATH (a source-built git is fine), the rest by their dpkg status.
apt_missing_prereqs() {
    missing=""
    for pkg in $APT_PREREQS; do
        case "$pkg" in
            git | curl)
                if command -v "$pkg" >/dev/null 2>&1; then
                    continue
                fi
                ;;
            *)
                if dpkg-query -W -f='${Status}' "$pkg" 2>/dev/null | grep -q 'install ok installed'; then
                    continue
                fi
                ;;
        esac
        missing="${missing:+$missing }$pkg"
    done
    printf '%s\n' "$missing"
}

# Install the given space-separated prerequisites. Only called when sudo is
# passwordless. `apt-get update` first: fresh images can ship empty package
# lists. A failed update only warns (one broken third-party repo shouldn't
# block it); under `set -e` a failing install aborts with apt's own error.
install_apt_prereqs() {
    echo "Installing Homebrew's Linux prerequisites: sudo apt-get install -y $1"
    sudo apt-get -qq update || echo "apt-get update failed — trying the install with the existing package lists." >&2
    # $1 is a package list: word-split on purpose.
    # shellcheck disable=SC2086
    sudo env DEBIAN_FRONTEND=noninteractive apt-get install -y $1
}

# Passwordless sudo, probed without ever prompting: `sudo -n` fails instead of
# asking for a password. Never `sudo -v` — the installer stays
# non-interactive, under `curl | sh` and over ssh alike.
sudo_ok() {
    command -v sudo >/dev/null 2>&1 && sudo -n true >/dev/null 2>&1
}

linuxbrew_prefix_writable() {
    [ -d "$LINUXBREW_PREFIX" ] && [ -w "$LINUXBREW_PREFIX" ] && [ -x "$LINUXBREW_PREFIX" ]
}

# The sudo check's report entry: both ways out, with the exact commands. The
# sudoers file name is fixed and dot-free (sudo silently skips sudoers.d files
# whose name contains a dot). chmod 755 on the parent: under a restrictive
# umask `sudo mkdir -p` leaves it unreadable to the user (see the umask 022
# note in main).
print_sudo_help() {
    user=$(id -un)
    group=$(id -gn)
    parent=$(dirname "$LINUXBREW_PREFIX")
    cat >&2 <<EOF
  - sudo — Homebrew installs to $LINUXBREW_PREFIX on Linux, and creating it
    needs sudo without a password: Homebrew's headless installer cannot
    prompt for one. Do one of these (an administrator can), then re-run:
      1. Allow passwordless sudo (remove the file again after the install):
           echo '$user ALL=(ALL) NOPASSWD: ALL' | sudo tee /etc/sudoers.d/hexokit-install >/dev/null
           sudo chmod 0440 /etc/sudoers.d/hexokit-install
         afterwards: sudo rm /etc/sudoers.d/hexokit-install
      2. Or create Homebrew's folder yourself, owned by you:
           sudo mkdir -p $LINUXBREW_PREFIX
           sudo chown -R $user:$group $parent
           sudo chmod 755 $parent
EOF
}

# Probe what the install needs BEFORE the Homebrew step and report every
# problem at once, each with its fix — never fail on the first one. On macOS
# the git probe is `xcode-select -p`, never `command -v git`: the CLT shim at
# /usr/bin/git false-positives when the Command Line Tools are not installed.
#
# Linux before Homebrew (brew absent) adds two checks:
#   - apt machines: Homebrew's prerequisites (APT_PREREQS). With passwordless
#     sudo they are installed right here; otherwise they are reported as ONE
#     `sudo apt-get install -y <missing>` line, which replaces the per-tool
#     git/curl lines. Other distros keep the per-tool lines.
#   - sudo: brew.sh under NONINTERACTIVE=1 only tries `sudo -n` to create
#     LINUXBREW_PREFIX, so without passwordless sudo it dies with a bare
#     "Insufficient permissions". Pass when `sudo -n true` works or the prefix
#     already exists writable by the user; otherwise report both ways out and
#     stop. Root skips the check: it can create the prefix itself.
#
# Fatality matrix:
#   curl missing                       -> fatal (brew.sh and brew both need it)
#   git  missing, Linux, no brew       -> fatal (brew.sh's Linux prerequisite)
#   git  missing, Linux, brew present  -> warn-only
#   git  missing, macOS, brew present  -> fatal (brew's git/tap operations need
#                                         the real CLT)
#   git  missing, macOS, no brew       -> informational only (the NONINTERACTIVE
#                                         brew.sh bootstrap below installs the
#                                         CLT itself via softwareupdate)
#   build-essential/procps/file missing
#        (apt, no brew, no sudo)       -> warn-only (the apt line is the fix;
#                                         Homebrew's bottles install without them)
#   sudo not passwordless and no
#        writable prefix (Linux, no
#        brew, not root)               -> fatal
#   tmux missing, macOS                -> warn-only, never fatal (run-kit runtime
#                                         dep, not an install prerequisite)
#   tmux, Linux                        -> not probed: the hexokit formula depends
#                                         on tmux and brings a current one (apt's
#                                         can be too old — 3.3a on Debian 12)
preflight() {
    os=$(uname -s)

    brew_present=0
    if command -v brew >/dev/null 2>&1; then
        brew_present=1
    fi

    linux_bootstrap=0
    passwordless_sudo=0
    if [ "$os" != Darwin ] && [ "$brew_present" -eq 0 ]; then
        linux_bootstrap=1
        if sudo_ok; then
            passwordless_sudo=1
        fi
    fi

    apt_prereqs=0
    prereqs_missing=""
    if [ "$linux_bootstrap" -eq 1 ] && command -v apt-get >/dev/null 2>&1; then
        apt_prereqs=1
        prereqs_missing=$(apt_missing_prereqs)
        if [ -n "$prereqs_missing" ] && [ "$passwordless_sudo" -eq 1 ]; then
            install_apt_prereqs "$prereqs_missing"
            prereqs_missing=$(apt_missing_prereqs)
        fi
    fi

    git_ok=0
    curl_ok=0
    tmux_ok=1
    case "$os" in
        Darwin)
            if xcode-select -p >/dev/null 2>&1; then
                git_ok=1
            fi
            if ! command -v tmux >/dev/null 2>&1; then
                tmux_ok=0
            fi
            ;;
        *)
            if command -v git >/dev/null 2>&1; then
                git_ok=1
            fi
            ;;
    esac
    if command -v curl >/dev/null 2>&1; then
        curl_ok=1
    fi

    sudo_blocked=0
    if [ "$linux_bootstrap" -eq 1 ] && [ "$passwordless_sudo" -eq 0 ] &&
        [ "$(id -u)" -ne 0 ] && ! linuxbrew_prefix_writable; then
        sudo_blocked=1
    fi

    if [ -z "$prereqs_missing" ] && [ "$git_ok" -eq 1 ] && [ "$curl_ok" -eq 1 ] &&
        [ "$tmux_ok" -eq 1 ] && [ "$sudo_blocked" -eq 0 ]; then
        return 0
    fi

    echo "Preflight found problems:" >&2
    if [ "$apt_prereqs" -eq 1 ]; then
        # git and curl are part of the prerequisites here — one line for all.
        if [ -n "$prereqs_missing" ]; then
            echo "  - Homebrew's Linux prerequisites: $prereqs_missing" >&2
            echo "    fix: sudo apt-get install -y $prereqs_missing" >&2
        fi
    else
        if [ "$git_ok" -eq 0 ]; then
            case "$os" in
                Darwin)
                    echo "  - git (Xcode Command Line Tools) — fix: xcode-select --install" >&2
                    ;;
                *)
                    echo "  - git — fix: sudo apt-get install -y git   (Debian/Ubuntu; use your package manager otherwise)" >&2
                    ;;
            esac
        fi
        if [ "$curl_ok" -eq 0 ]; then
            case "$os" in
                Darwin)
                    echo "  - curl — fix: install curl (it ships with macOS; a missing curl means a broken PATH)" >&2
                    ;;
                *)
                    echo "  - curl — fix: sudo apt-get install -y curl   (Debian/Ubuntu; use your package manager otherwise)" >&2
                    ;;
            esac
        fi
    fi
    if [ "$tmux_ok" -eq 0 ]; then
        echo "  - tmux — fix: brew install tmux   (once this run has put Homebrew in place)" >&2
    fi
    if [ "$sudo_blocked" -eq 1 ]; then
        print_sudo_help
    fi

    fatal=$sudo_blocked
    if [ "$curl_ok" -eq 0 ]; then
        fatal=1
    fi
    if [ "$git_ok" -eq 0 ]; then
        case "$os" in
            Darwin)
                if [ "$brew_present" -eq 1 ]; then
                    fatal=1
                else
                    echo "Note: the Homebrew bootstrap below installs the Command Line Tools (git) itself." >&2
                fi
                ;;
            *)
                if [ "$brew_present" -eq 0 ]; then
                    fatal=1
                fi
                ;;
        esac
    fi
    if [ "$fatal" -eq 1 ]; then
        echo "Fix the problems above and re-run this script." >&2
        exit 1
    fi
    # Everything left is warn-only: macOS tmux (run-kit's runtime dependency,
    # not an install prerequisite) and apt prerequisites other than git/curl.
}

# Homebrew 6.0+ requires a persisted trust record before a tap formula's
# sandboxed install (or upgrade) may run. Detect the trust subcommand by
# capability probe (never a version-floor check) — pre-6.0 brews have no
# `brew trust` and no trust requirement, so skip the step silently there.
# Re-trusting an already-trusted formula is a no-op.
trust_shll() {
    if "$BREW" trust --help >/dev/null 2>&1; then
        "$BREW" trust --formula sahil87/tap/shll
    fi
}

main() {
    phase_start "preflight"
    preflight
    phase_done "preflight"

    phase_start "brew bootstrap"
    # Bootstrap Homebrew headlessly when absent. brew.sh is bash-only, so the
    # (POSIX sh) bootstrap invokes it via /bin/bash — present on fresh macOS
    # and Ubuntu images. Proven headless on macOS (including the CLT install
    # via softwareupdate) and on Linux (the preflight above has already
    # guaranteed git, brew.sh's Linux prerequisite). Under `set -eu` a failing
    # installer aborts the script with the installer's own error output.
    bootstrapped=0
    if ! command -v brew >/dev/null 2>&1; then
        echo "Homebrew not found — installing it with the official installer (NONINTERACTIVE=1)..."
        osc_progress 3
        # umask 022: brew.sh creates its prefix via sudo, and sudo ORs the
        # caller's umask into its own — a restrictive login umask (Ubuntu
        # 26.04 desktops ship 0007) leaves /home/linuxbrew root-owned 0750,
        # and brew.sh then fails at its own `cd` into the prefix.
        (umask 022 && NONINTERACTIVE=1 /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)")
        osc_progress 0
        bootstrapped=1
    fi

    # Resolve the absolute brew path once and use it for every brew call: a
    # fresh brew install is not on PATH in this process.
    if [ "$bootstrapped" -eq 0 ]; then
        BREW=$(command -v brew)
    else
        BREW=""
        for candidate in \
            /opt/homebrew/bin/brew \
            /usr/local/bin/brew \
            "$LINUXBREW_PREFIX/bin/brew"
        do
            if [ -x "$candidate" ]; then
                BREW=$candidate
                break
            fi
        done
        if [ -z "$BREW" ]; then
            echo "Homebrew bootstrap finished, but no brew executable was found at the known install prefixes" >&2
            echo "(/opt/homebrew/bin/brew, /usr/local/bin/brew, $LINUXBREW_PREFIX/bin/brew)." >&2
            exit 1
        fi

        # The freshly installed shll will live in the brew prefix, so bring
        # brew onto this process's PATH before the shll hand-off — otherwise
        # `shll install` fails with command-not-found on every bootstrap
        # run.
        eval "$("$BREW" shellenv)"

        # Kill the brew-not-on-PATH trap for the user's *next* shell too.
        # `shll setup shell` (run by the hand-off below) writes an
        # unguarded `eval "$(shll shell-init <shell>)"` into the rc file;
        # without brew's shellenv ahead of it every new shell fails with
        # `command not found: shll`. shll setup shell wires shll's own init,
        # not brew's, so the installer that put brew there persists it —
        # ahead of rk's tmux guard too (see brew_rc_file).
        persist_brew_shellenv "$BREW"
    fi
    phase_done "brew bootstrap"

    phase_start "shll handoff"
    if ! command -v shll >/dev/null 2>&1; then
        echo "shll not found — installing sahil87/tap/shll via Homebrew..."
        trust_shll
        "$BREW" install sahil87/tap/shll
    elif "$BREW" list --versions sahil87/tap/shll >/dev/null 2>&1; then
        # shll is already installed: upgrade it first, so a stale shll never
        # drives the install (an old shll rejects roster names it predates —
        # shll <= v0.1.33 rejects `hexokit`). `shll update` below upgrades shll
        # too, but only after `shll install` has already parsed the args. An
        # already-current formula is a no-op (brew exits 0). Gated on brew
        # managing shll: a non-brew shll on PATH (a `just install` dev build)
        # is left alone.
        echo "shll found — upgrading sahil87/tap/shll via Homebrew..."
        trust_shll
        "$BREW" upgrade sahil87/tap/shll
    fi

    # Hand off to shll for the rest of the roster — converge to complete and
    # current: install the missing tools, then upgrade the installed ones
    # (running each tool's own update contract, e.g. run-kit's daemon
    # restart; freshly installed tools are cheap no-op updates). ALL args
    # pass verbatim to `shll install` (tool names and flags — its
    # `--no-*` flag surface is public bootstrap surface); under `set -e` a
    # failed install stops the bootstrap and skips the update pass.
    shll install "$@"

    # Only tool names ride the update pass: install-only flags (e.g.
    # --no-agent-setup) are not `shll update` flags, so forward the
    # positional tool subset and drop every dash-prefixed arg. The filter
    # is a generic `-*` match — no flag-name knowledge enters the script.
    n=$#
    while [ "$n" -gt 0 ]; do
        arg=$1
        shift
        case "$arg" in
            -*) ;;
            *) set -- "$@" "$arg" ;;
        esac
        n=$((n - 1))
    done
    exec shll update "$@"
}

main "$@"
