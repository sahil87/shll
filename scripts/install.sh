#!/bin/sh
# HexoKit toolkit bootstrap — served at https://shll.ai/install.
# Downloads and SHA256-verifies shll from GitHub Releases, then runs
# `shll update --setup` in a single pass.
#
#   curl -fsSL https://shll.ai/install | sh
#
# Wrapped in functions and invoked via `main "$@"` on the last line so a
# truncated download defines nothing runnable.
set -eu

detect_platform() {
    case "$(uname -s)" in
        Darwin) os=darwin ;;
        Linux)  os=linux ;;
        *) printf 'Unsupported OS: %s\n' "$(uname -s)" >&2; exit 1 ;;
    esac
    case "$(uname -m)" in
        x86_64|amd64)  arch=amd64 ;;
        arm64|aarch64) arch=arm64 ;;
        *) printf 'Unsupported architecture: %s\n' "$(uname -m)" >&2; exit 1 ;;
    esac
}

preflight() {
    missing=""
    for tool in curl tar; do
        command -v "$tool" >/dev/null 2>&1 || missing="${missing:+$missing }$tool"
    done
    if ! command -v sha256sum >/dev/null 2>&1 && ! command -v shasum >/dev/null 2>&1; then
        missing="${missing:+$missing }sha256sum/shasum"
    fi
    if [ -n "$missing" ]; then
        printf 'Missing required tool(s): %s\n' "$missing" >&2
        exit 1
    fi
    detect_platform
}

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    else
        shasum -a 256 "$1" | awk '{print $1}'
    fi
}

lookup_checksum() {
    awk -v target="$2" '
        length($1) == 64 && $1 ~ /^[0-9a-fA-F]+$/ && NF >= 2 {
            name = $2
            sub(/^\*/, "", name)
            sub(/^\.\//, "", name)
            if (name == target) { print tolower($1); exit }
        }
    ' "$1"
}

atomic_symlink() {
    target=$1
    link_path=$2
    tmp_link="${link_path}.tmp.$$"
    rm -f "$tmp_link"
    ln -s "$target" "$tmp_link"
    if ! mv -fT "$tmp_link" "$link_path" 2>/dev/null; then
        rm -f "$tmp_link"
        ln -sfn "$target" "$link_path"
    fi
}

ensure_path() {
    bin_dir=$1
    case ":${PATH}:" in
        *":${bin_dir}:"*) ;;
        *) PATH="${bin_dir}${PATH:+:${PATH}}" ;;
    esac
    rk_shims="${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims"
    case ":${PATH}:" in
        ":${rk_shims}:"*) ;;
        *":${rk_shims}:"*)
            _p=":${PATH}:"
            _pre="${_p%%:${rk_shims}:*}"
            _post="${_p#*:${rk_shims}:}"
            _pre="${_pre#:}"
            _post="${_post%:}"
            _rest="${_pre}${_pre:+${_post:+:}}${_post}"
            PATH="${rk_shims}${_rest:+:${_rest}}"
            ;;
    esac
    _extra="${SHLL_EXTRA_PATH-/opt/homebrew/bin:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin}"
    if [ -n "${HOME-}" ]; then
        _extra="${HOME}/.local/bin${_extra:+:${_extra}}"
    fi
    while [ -n "$_extra" ]; do
        case "$_extra" in
            *:*) _dir=${_extra%%:*}; _extra=${_extra#*:} ;;
            *)   _dir=$_extra; _extra="" ;;
        esac
        [ -n "$_dir" ] && [ -d "$_dir" ] || continue
        case ":${PATH}:" in
            *":${_dir}:"*) ;;
            *) PATH="${PATH:+${PATH}:}${_dir}" ;;
        esac
    done
    unset _extra _dir
    export PATH
}

main() {
    preflight
    base_url=${SHLL_RELEASE_BASE_URL:-https://github.com/shllai/shll-cli/releases/latest/download}
    shll_home=${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}
    asset="shll-${os}-${arch}.tar.gz"

    tmpdir=$(mktemp -d)
    trap 'rm -rf "$tmpdir"' EXIT

    printf 'Downloading %s...\n' "$asset"
    curl -fsSL "$base_url/$asset" -o "$tmpdir/$asset"
    curl -fsSL "$base_url/checksums.txt" -o "$tmpdir/checksums.txt"

    want_sha=$(lookup_checksum "$tmpdir/checksums.txt" "$asset")
    if [ -z "$want_sha" ]; then
        printf 'Missing SHA256 entry for %s in checksums.txt\n' "$asset" >&2
        exit 1
    fi
    got_sha=$(sha256_file "$tmpdir/$asset" | tr '[:upper:]' '[:lower:]')
    if [ "$got_sha" != "$want_sha" ]; then
        printf 'SHA256 mismatch for %s (got %s, want %s)\n' "$asset" "$got_sha" "$want_sha" >&2
        exit 1
    fi

    mkdir -p "$tmpdir/extract" "$shll_home/bin"
    tar -xzf "$tmpdir/$asset" -C "$tmpdir/extract"
    chmod 755 "$tmpdir/extract/shll"

    ver=$("$tmpdir/extract/shll" --version 2>/dev/null | sed -n 's/^[^0-9]*\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*[^[:space:]]*\).*/\1/p' | head -n 1 || true)
    if [ -n "$ver" ]; then
        mkdir -p "$shll_home/libexec/shll/$ver"
        mv -f "$tmpdir/extract/shll" "$shll_home/libexec/shll/$ver/shll"
        atomic_symlink "$ver" "$shll_home/libexec/shll/current"
        atomic_symlink "../libexec/shll/current/shll" "$shll_home/bin/shll"
    else
        mv -f "$tmpdir/extract/shll" "$shll_home/bin/shll"
    fi

    if [ "$(basename "${SHELL:-}")" = zsh ] && [ ! -e "${ZDOTDIR:-$HOME}/.zshrc" ]; then
        (: >>"${ZDOTDIR:-$HOME}/.zshrc") 2>/dev/null || true
    fi

    ensure_path "$shll_home/bin"

    ignored=0
    n=$#
    while [ "$n" -gt 0 ]; do
        arg=$1
        shift
        case "$arg" in
            -*) set -- "$@" "$arg" ;;
            *) ignored=1 ;;
        esac
        n=$((n - 1))
    done
    if [ "$ignored" -eq 1 ]; then
        printf 'note: tool names are ignored — the toolkit installs as a whole\n' >&2
    fi

    rm -rf "$tmpdir"
    trap - EXIT
    exec "$shll_home/bin/shll" update --setup "$@"
}

main "$@"
