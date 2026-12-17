#!/bin/sh
# Tests scripts/install.sh's preflight, OS/arch mapping, PATH ordering,
# fresh-zsh .zshrc creation, and main "$@" anchor under POSIX sh / dash.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
test_sh=$(command -v "${TEST_SH:-sh}")
work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT

if [ "$(tail -n 1 "$here/install.sh")" != 'main "$@"' ]; then
    echo "FAIL: install.sh must end with 'main \"\$@\"'" >&2
    exit 1
fi
sed '$d' "$here/install.sh" >"$work/fns.sh"

fails=0
pass() { echo "ok   - $1"; }
fail() { echo "FAIL - $1" >&2; fails=$((fails + 1)); }

# 1. preflight fails when curl or tar is absent (with no sudo/brew/git checks).
stubs=$work/stubs
setup_stubs() {
    rm -rf "$stubs"
    mkdir -p "$stubs"
    for cmd in awk tr sed basename mkdir mv ln rm chmod mktemp head; do
        ln -s "$(command -v "$cmd")" "$stubs/$cmd"
    done
    printf '#!/bin/sh\necho Linux\n' >"$stubs/uname"
    chmod +x "$stubs/uname"
}

setup_stubs
printf '#!/bin/sh\nexit 0\n' >"$stubs/tar"
printf '#!/bin/sh\nexit 0\n' >"$stubs/sha256sum"
chmod +x "$stubs/tar" "$stubs/sha256sum"
# Modify uname -m to return x86_64.
printf '#!/bin/sh\ncase "$1" in -s) echo Linux ;; -m) echo x86_64 ;; esac\n' >"$stubs/uname"
chmod +x "$stubs/uname"

rc=0
PATH="$stubs" "$test_sh" -c '. "$0"; preflight' "$work/fns.sh" >"$work/out" 2>"$work/err" || rc=$?
if [ "$rc" -ne 0 ] && grep -q 'curl' "$work/err" && ! grep -qi 'sudo\|homebrew\|build-essential' "$work/err"; then
    pass "preflight: reports missing curl without brew/sudo noise"
else
    fail "preflight: missing curl (rc=$rc)"; cat "$work/err" >&2
fi

# 2. preflight passes with only curl, tar, sha256sum (no git, no sudo, no brew).
printf '#!/bin/sh\nexit 0\n' >"$stubs/curl"
chmod +x "$stubs/curl"
for pair in "Darwin arm64 darwin arm64" "Darwin x86_64 darwin amd64" "Linux x86_64 linux amd64" "Linux aarch64 linux arm64"; do
    # shellcheck disable=SC2086
    set -- $pair
    sys=$1 mach=$2 want_os=$3 want_arch=$4
    printf '#!/bin/sh\ncase "$1" in -s) echo %s ;; -m) echo %s ;; esac\n' "$sys" "$mach" >"$stubs/uname"
    chmod +x "$stubs/uname"
    got=$(PATH="$stubs" "$test_sh" -c '. "$0"; preflight; printf "%s %s\n" "$os" "$arch"' "$work/fns.sh")
    if [ "$got" = "$want_os $want_arch" ]; then
        pass "platform mapping: $sys/$mach -> $want_os/$want_arch"
    else
        fail "platform mapping: $sys/$mach got '$got' want '$want_os $want_arch'"
    fi
done

# 3. Unsupported arch fails cleanly.
printf '#!/bin/sh\ncase "$1" in -s) echo Linux ;; -m) echo sparc64 ;; esac\n' >"$stubs/uname"
chmod +x "$stubs/uname"
rc=0
PATH="$stubs" "$test_sh" -c '. "$0"; preflight' "$work/fns.sh" >"$work/out" 2>"$work/err" || rc=$?
if [ "$rc" -ne 0 ] && grep -q 'Unsupported architecture' "$work/err"; then
    pass "platform mapping: unsupported arch fails closed"
else
    fail "platform mapping: unsupported arch"; cat "$work/err" >&2
fi

# 4. ensure_path prepends shll/bin idempotently and preserves rk/shims ahead.
got=$(HOME=/u XDG_DATA_HOME="" SHLL_EXTRA_PATH="" "$test_sh" -c '
    . "$0"
    PATH="/u/.local/share/rk/shims:/usr/bin:/bin"
    ensure_path "/u/.local/share/shll/bin"
    ensure_path "/u/.local/share/shll/bin"
    printf "%s\n" "$PATH"
' "$work/fns.sh")
if [ "$got" = "/u/.local/share/rk/shims:/u/.local/share/shll/bin:/usr/bin:/bin" ]; then
    pass "ensure_path: idempotent and keeps rk/shims ahead of shll/bin"
else
    fail "ensure_path: got '$got'"
fi

# 4b. ensure_path appends existing standard user/Homebrew bin dirs behind rk/shims and shll/bin,
#     skips nonexistent dirs, and does not duplicate dirs already in PATH.
ep_home="$work/ep-home"
ep_brew1="$work/ep-brew1"
ep_brew2="$work/ep-brew2"
ep_missing="$work/ep-missing"
mkdir -p "$ep_home/.local/bin" "$ep_brew1" "$ep_brew2"
got=$(HOME="$ep_home" XDG_DATA_HOME="" SHLL_EXTRA_PATH="$ep_brew1:$ep_missing:$ep_brew2" EP_BREW2="$ep_brew2" "$test_sh" -c '
    . "$0"
    PATH="$HOME/.local/share/rk/shims:/usr/bin:/bin:$EP_BREW2"
    ensure_path "$HOME/.local/share/shll/bin"
    ensure_path "$HOME/.local/share/shll/bin"
    printf "%s\n" "$PATH"
' "$work/fns.sh")
want="$ep_home/.local/share/rk/shims:$ep_home/.local/share/shll/bin:/usr/bin:/bin:$ep_brew2:$ep_home/.local/bin:$ep_brew1"
if [ "$got" = "$want" ]; then
    pass "ensure_path: appends existing standard bin dirs behind rk/shims and shll/bin without duplicates"
else
    fail "ensure_path standard dirs: got '$got' want '$want'"
fi

# 4c. ensure_path default (unset SHLL_EXTRA_PATH) appends $HOME/.local/bin and any existing
#     system/Homebrew bin dirs behind shll/bin.
got_def=$(HOME="$ep_home" XDG_DATA_HOME="" "$test_sh" -c '
    unset SHLL_EXTRA_PATH
    . "$0"
    PATH="/usr/bin:/bin"
    ensure_path "$HOME/.local/share/shll/bin"
    printf "%s\n" "$PATH"
' "$work/fns.sh")
def_ok=1
case ":${got_def}:" in
    ":${ep_home}/.local/share/shll/bin:"*":${ep_home}/.local/bin:"*) ;;
    *) def_ok=0 ;;
esac
for d in /opt/homebrew/bin /usr/local/bin /home/linuxbrew/.linuxbrew/bin; do
    if [ -d "$d" ]; then
        case ":${got_def}:" in
            *":${d}:"*) ;;
            *) def_ok=0 ;;
        esac
    fi
done
if [ "$def_ok" -eq 1 ]; then
    pass "ensure_path: default appends \$HOME/.local/bin and existing system/Homebrew dirs behind shll/bin"
else
    fail "ensure_path default: got '$got_def'"
fi

# 5. Real shell-init PATH block check under bash and zsh when available.
for shbin in bash zsh; do
    if ! command -v "$shbin" >/dev/null 2>&1; then
        echo "skip - $shbin not installed"
        continue
    fi
    got=$("$shbin" -c '
        HOME=/u; XDG_DATA_HOME=""; SHLL_HOME=""
        PATH="/u/.local/share/rk/shims:/usr/bin:/bin"
        _shll_bin="${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin"
        case ":${PATH}:" in *":${_shll_bin}:"*) ;; *) PATH="${_shll_bin}${PATH:+:${PATH}}" ;; esac
        _rk_shims="${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims"
        case ":${PATH}:" in ":${_rk_shims}:"*) ;; *":${_rk_shims}:"*) _p=":${PATH}:"; _pre="${_p%%:${_rk_shims}:*}"; _post="${_p#*:${_rk_shims}:}"; _pre="${_pre#:}"; _post="${_post%:}"; _rest="${_pre}${_pre:+${_post:+:}}${_post}"; PATH="${_rk_shims}${_rest:+:${_rest}}"; unset _p _pre _post _rest ;; esac
        printf "%s\n" "$PATH"
    ')
    if [ "$got" = "/u/.local/share/rk/shims:/u/.local/share/shll/bin:/usr/bin:/bin" ]; then
        pass "real $shbin: keeps rk/shims ahead of shll/bin"
    else
        fail "real $shbin: got '$got'"
    fi
done

if [ "$fails" -ne 0 ]; then
    exit 1
fi
