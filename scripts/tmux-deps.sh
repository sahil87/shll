#!/usr/bin/env sh
# scripts/tmux-deps.sh — Pinned upstream dependencies and SHA256 verification
# helpers sourced by scripts/build-tmux-linux.sh and scripts/build-tmux-darwin.sh.
# shellcheck disable=SC2034

LIBEVENT_VERSION="2.1.12-stable"
LIBEVENT_URL="https://github.com/libevent/libevent/releases/download/release-${LIBEVENT_VERSION}/libevent-${LIBEVENT_VERSION}.tar.gz"
LIBEVENT_SHA256="92e6de1be9ec176428fd2367677e61ceffc2ee1cb119035037a27d346b0403bb"

NCURSES_VERSION="6.5"
NCURSES_URL="https://ftpmirror.gnu.org/gnu/ncurses/ncurses-${NCURSES_VERSION}.tar.gz"
NCURSES_FALLBACK_URL="https://ftp.gnu.org/gnu/ncurses/ncurses-${NCURSES_VERSION}.tar.gz"
NCURSES_SHA256="136d91bc269a9a5785e5f9e980bc76ab57428f604ce3e5a5a90cebc767971cc6"
NCURSES_FALLBACKS="xterm,xterm-256color,screen,screen-256color,tmux,tmux-256color,vt100,vt220,dumb"
NCURSES_TERMINFO_DIRS="/etc/terminfo:/lib/terminfo:/usr/share/terminfo"

UTF8PROC_VERSION="2.10.0"
UTF8PROC_URL="https://github.com/JuliaStrings/utf8proc/archive/refs/tags/v${UTF8PROC_VERSION}.tar.gz"
UTF8PROC_SHA256="6f4f1b639daa6dca9f80bc5db1233e9cbaa31a67790887106160b33ef743f136"

TMUX_DEFAULT_VERSION="3.8a"
TMUX_3_8A_SHA256="fabf29af2d69e2760f3d07aed912f281907290a25ec4459e31e4b8cff154d0c9"

tmux_source_url() {
  printf 'https://github.com/tmux/tmux/releases/download/%s/tmux-%s.tar.gz\n' "$1" "$1"
}

tmux_sha256_for_version() {
  case "$1" in
    3.8a) printf '%s\n' "$TMUX_3_8A_SHA256" ;;
    *) printf '' ;;
  esac
}

compute_sha256() {
  _file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$_file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$_file" | awk '{print $1}'
  else
    echo "ERROR: neither sha256sum nor shasum found on PATH" >&2
    return 1
  fi
}

verify_sha256() {
  _file="$1"
  _expected="$2"
  if [ -z "$_expected" ]; then
    echo "ERROR: verify_sha256 called with empty expected digest for $_file" >&2
    return 1
  fi
  _actual=$(compute_sha256 "$_file") || return 1
  if [ "$_actual" != "$_expected" ]; then
    echo "ERROR: SHA256 mismatch for $_file" >&2
    echo "  expected: $_expected" >&2
    echo "  actual:   $_actual" >&2
    return 1
  fi
  echo "Verified SHA256 for $_file ($_actual)"
}

_fetch_and_verify() {
  _url="$1"
  _dest="$2"
  _expected_sha="$3"

  echo "Downloading $_url -> $_dest"
  if ! curl -fsSL --retry 3 --retry-delay 2 --connect-timeout 30 "$_url" -o "$_dest"; then
    return 1
  fi

  if [ -n "$_expected_sha" ]; then
    verify_sha256 "$_dest" "$_expected_sha"
  else
    _actual=$(compute_sha256 "$_dest") || return 1
    echo "Notice: unpinned version downloaded (SHA256: $_actual)"
  fi
}

download_verified() {
  _url="$1"
  _dest="$2"
  _expected_sha="$3"
  _fallback_url="${4:-}"

  if _fetch_and_verify "$_url" "$_dest" "$_expected_sha"; then
    return 0
  fi

  if [ -n "$_fallback_url" ]; then
    echo "Primary download/verification failed; trying fallback $_fallback_url" >&2
    rm -f "$_dest"
    if _fetch_and_verify "$_fallback_url" "$_dest" "$_expected_sha"; then
      return 0
    fi
  fi

  echo "ERROR: download and verification failed for $_url" >&2
  return 1
}

check_darwin_otool_deps() {
  printf '%s\n' "$1" | tail -n +2 | awk '{print $1}' | while IFS= read -r _dep; do
    [ -n "$_dep" ] || continue
    case "$_dep" in
      /usr/lib/libncurses*)
        printf '%s (system ncurses should be statically linked)\n' "$_dep"
        ;;
      /usr/lib/*)
        ;;
      *)
        printf '%s\n' "$_dep"
        ;;
    esac
  done
}

verify_tmux_version() {
  _bin="$1"
  _expected_ver="$2"
  _got=$("$_bin" -V)
  _want="tmux ${_expected_ver}"
  if [ "$_got" != "$_want" ]; then
    echo "ERROR: unexpected tmux -V output: got '$_got', want '$_want'" >&2
    return 1
  fi
  echo "Verified version: $_got"
}

smoke_test_tmux() {
  _bin="$1"
  _tmpdir=$(mktemp -d)
  _sock="shll-smoke-$$"
  _rc=0

  if ! TMUX_TMPDIR="$_tmpdir" TERM="xterm-256color" "$_bin" -L "$_sock" -f /dev/null new-session -d -s smoke "sleep 30"; then
    echo "ERROR: tmux new-session failed" >&2
    _rc=1
  elif ! TMUX_TMPDIR="$_tmpdir" "$_bin" -L "$_sock" list-sessions | grep -q '^smoke:'; then
    echo "ERROR: tmux list-sessions did not show smoke session" >&2
    _rc=1
  fi

  TMUX_TMPDIR="$_tmpdir" "$_bin" -L "$_sock" kill-server >/dev/null 2>&1 || true
  rm -rf "$_tmpdir"

  if [ "$_rc" -ne 0 ]; then
    return "$_rc"
  fi
  echo "Smoke test passed: detached session created, listed, and terminated"
}
