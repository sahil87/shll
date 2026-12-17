#!/bin/sh
# HexoKit host-link bootstrap — served at https://shll.ai/link
#
# Usage:
#   curl -fsSL https://shll.ai/link | sh -s -- <peer-url-or-fqdn> [flags...]
#
# If `xk` is already installed on PATH (including standard user and Homebrew
# bin directories), hands off immediately to `xk hosts link "$@"`. Otherwise
# fetches the SHA256-verified static `hexokit` binary from GitHub Releases into
# a temporary directory and execs `hexokit hosts link --bootstrap "$@"` (which
# enrolls Tailscale in parallel with full toolkit installation).
#
# All executable work runs inside main() so a truncated download never runs
# partial commands.
set -eu

RELEASE_BASE="https://github.com/sahil87/hexokit/releases/latest/download"
BOOTSTRAP_TMP=""

cleanup_tmp() {
    if [ -n "${BOOTSTRAP_TMP-}" ] && [ -d "$BOOTSTRAP_TMP" ]; then
        rm -rf "$BOOTSTRAP_TMP"
    fi
}

detect_os() {
    raw_os=$(uname -s)
    case "$raw_os" in
        Darwin) printf '%s' "darwin" ;;
        Linux)  printf '%s' "linux" ;;
        *)
            echo "hexokit-link: unsupported OS: $raw_os" >&2
            return 1
            ;;
    esac
}

detect_arch() {
    raw_arch=$(uname -m)
    case "$raw_arch" in
        x86_64|amd64)  printf '%s' "amd64" ;;
        arm64|aarch64) printf '%s' "arm64" ;;
        *)
            echo "hexokit-link: unsupported architecture: $raw_arch" >&2
            return 1
            ;;
    esac
}

sha256_file() {
    if command -v sha256sum >/dev/null 2>&1; then
        hash_out=$(sha256sum "$1")
    elif command -v shasum >/dev/null 2>&1; then
        hash_out=$(shasum -a 256 "$1")
    else
        echo "hexokit-link: neither sha256sum nor shasum found; cannot verify download" >&2
        return 1
    fi
    # shellcheck disable=SC2086
    set -- $hash_out
    printf '%s' "${1-}"
}

lookup_checksum() {
    checksums_path="$1"
    asset_name="$2"
    found=""
    cr=$(printf '\r')
    while IFS=' 	' read -r sum file _rest || [ -n "${sum-}" ]; do
        file="${file-}"
        file="${file#\*}"
        file="${file%"$cr"}"
        if [ "$file" = "$asset_name" ]; then
            found="$sum"
            break
        fi
    done < "$checksums_path"
    printf '%s' "$found"
}

verify_checksum() {
    archive_path="$1"
    checksums_path="$2"
    asset_name="$3"

    expected=$(lookup_checksum "$checksums_path" "$asset_name")
    if [ -z "$expected" ]; then
        echo "hexokit-link: checksum entry for $asset_name not found in checksums.txt" >&2
        return 1
    fi

    actual=$(sha256_file "$archive_path")
    if [ -z "$actual" ]; then
        echo "hexokit-link: failed to compute SHA256 for $asset_name" >&2
        return 1
    fi

    if [ "$actual" != "$expected" ]; then
        echo "hexokit-link: SHA256 checksum mismatch for $asset_name (expected $expected, got $actual)" >&2
        return 1
    fi
}

main() {
    if [ "$#" -eq 0 ]; then
        echo "usage: curl -fsSL https://shll.ai/link | sh -s -- <peer-url> [flags...]" >&2
        exit 2
    fi

    if [ -n "${HOME-}" ]; then
        PATH="$HOME/.local/share/shll/bin:$HOME/.local/bin:$PATH"
    fi
    extra_path="${HEXOKIT_EXTRA_PATH-/opt/homebrew/bin:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin}"
    if [ -n "$extra_path" ]; then
        PATH="$PATH:$extra_path"
    fi
    export PATH

    if command -v xk >/dev/null 2>&1; then
        exec xk hosts link "$@"
    fi

    os=$(detect_os)
    arch=$(detect_arch)
    asset="hexokit-${os}-${arch}.tar.gz"

    BOOTSTRAP_TMP=$(mktemp -d)
    trap cleanup_tmp EXIT
    trap 'cleanup_tmp; trap - INT; kill -INT $$' INT
    trap 'cleanup_tmp; trap - TERM; kill -TERM $$' TERM

    curl -fsSL "${RELEASE_BASE}/${asset}" -o "${BOOTSTRAP_TMP}/${asset}"
    curl -fsSL "${RELEASE_BASE}/checksums.txt" -o "${BOOTSTRAP_TMP}/checksums.txt"

    verify_checksum "${BOOTSTRAP_TMP}/${asset}" "${BOOTSTRAP_TMP}/checksums.txt" "$asset"

    tar -xzf "${BOOTSTRAP_TMP}/${asset}" -C "$BOOTSTRAP_TMP" hexokit
    if [ ! -f "${BOOTSTRAP_TMP}/hexokit" ]; then
        echo "hexokit-link: extracted archive did not contain 'hexokit' binary" >&2
        exit 1
    fi
    chmod +x "${BOOTSTRAP_TMP}/hexokit"

    HEXOKIT_BOOTSTRAP_TMP="$BOOTSTRAP_TMP"
    export HEXOKIT_BOOTSTRAP_TMP
    exec "${BOOTSTRAP_TMP}/hexokit" hosts link --bootstrap "$@"
}

main "$@"
