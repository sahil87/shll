#!/usr/bin/env sh
# scripts/build-tmux-linux.sh — Build a fully static Linux tmux binary inside
# an Alpine/musl environment and package tmux-<version>-linux-<arch>.tar.gz.
#
# Usage: scripts/build-tmux-linux.sh <tmux_version> <arch: amd64|arm64> <out_dir>

set -eu

if [ "$#" -ne 3 ]; then
  echo "Usage: $0 <tmux_version> <amd64|arm64> <out_dir>" >&2
  exit 2
fi

TMUX_VERSION="$1"
ARCH="$2"
OUT_DIR="$3"

case "$ARCH" in
  amd64|arm64) ;;
  *)
    echo "ERROR: unsupported Linux arch '$ARCH' (expected amd64 or arm64)" >&2
    exit 2
    ;;
esac

SCRIPT_DIR=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
# shellcheck source=scripts/tmux-deps.sh
. "${SCRIPT_DIR}/tmux-deps.sh"

# Install Alpine build dependencies when running in an Alpine container.
if command -v apk >/dev/null 2>&1; then
  apk add --no-cache \
    bison \
    binutils \
    build-base \
    curl \
    file \
    gzip \
    linux-headers \
    ncurses \
    pkgconf \
    tar
fi

mkdir -p "$OUT_DIR"
OUT_DIR=$(CDPATH='' cd -- "$OUT_DIR" && pwd)

WORK_DIR=$(mktemp -d)
trap 'rm -rf "$WORK_DIR"' EXIT

PREFIX="${WORK_DIR}/prefix"
SRC_DIR="${WORK_DIR}/src"
mkdir -p "$PREFIX/include" "$PREFIX/lib/pkgconfig" "$SRC_DIR"

JOBS=$(nproc 2>/dev/null || echo 2)

# 1. libevent (static only, no openssl/samples/regress)
download_verified "$LIBEVENT_URL" "${SRC_DIR}/libevent.tar.gz" "$LIBEVENT_SHA256"
tar -xzf "${SRC_DIR}/libevent.tar.gz" -C "$SRC_DIR"
(
  cd "${SRC_DIR}/libevent-${LIBEVENT_VERSION}"
  ./configure \
    --prefix="$PREFIX" \
    --disable-shared \
    --enable-static \
    --disable-openssl \
    --disable-samples \
    --disable-libevent-regress \
    CFLAGS="-O2"
  make -j"$JOBS"
  make install
)

# 2. ncurses (static widec with compiled-in terminfo fallbacks for bare containers)
download_verified "$NCURSES_URL" "${SRC_DIR}/ncurses.tar.gz" "$NCURSES_SHA256" "$NCURSES_FALLBACK_URL"
tar -xzf "${SRC_DIR}/ncurses.tar.gz" -C "$SRC_DIR"
(
  cd "${SRC_DIR}/ncurses-${NCURSES_VERSION}"
  ./configure \
    --prefix="$PREFIX" \
    --without-shared \
    --with-normal \
    --without-debug \
    --without-ada \
    --without-manpages \
    --without-progs \
    --without-tests \
    --enable-widec \
    --enable-pc-files \
    --with-pkg-config-libdir="${PREFIX}/lib/pkgconfig" \
    --with-fallbacks="$NCURSES_FALLBACKS" \
    --with-terminfo-dirs="$NCURSES_TERMINFO_DIRS" \
    --with-default-terminfo-dir=/usr/share/terminfo \
    CFLAGS="-O2"
  make -j"$JOBS"
  make install
)

# 3. utf8proc (static archive)
download_verified "$UTF8PROC_URL" "${SRC_DIR}/utf8proc.tar.gz" "$UTF8PROC_SHA256"
tar -xzf "${SRC_DIR}/utf8proc.tar.gz" -C "$SRC_DIR"
(
  cd "${SRC_DIR}/utf8proc-${UTF8PROC_VERSION}"
  make -j"$JOBS" CFLAGS="-O2 -DUTF8PROC_STATIC" libutf8proc.a
  cp utf8proc.h "${PREFIX}/include/"
  cp libutf8proc.a "${PREFIX}/lib/"
)

# 4. tmux (fully static musl binary)
TMUX_URL=$(tmux_source_url "$TMUX_VERSION")
TMUX_SHA=$(tmux_sha256_for_version "$TMUX_VERSION")
download_verified "$TMUX_URL" "${SRC_DIR}/tmux.tar.gz" "$TMUX_SHA"
tar -xzf "${SRC_DIR}/tmux.tar.gz" -C "$SRC_DIR"
(
  cd "${SRC_DIR}/tmux-${TMUX_VERSION}"
  PKG_CONFIG_LIBDIR="${PREFIX}/lib/pkgconfig" \
  CFLAGS="-O2 -DUTF8PROC_STATIC -I${PREFIX}/include -I${PREFIX}/include/ncursesw" \
  LDFLAGS="-L${PREFIX}/lib -static" \
  LIBEVENT_CORE_CFLAGS="-I${PREFIX}/include" \
  LIBEVENT_CORE_LIBS="${PREFIX}/lib/libevent_core.a" \
  LIBTINFOW_CFLAGS="-I${PREFIX}/include/ncursesw -I${PREFIX}/include" \
  LIBTINFOW_LIBS="${PREFIX}/lib/libncursesw.a" \
  LIBNCURSESW_CFLAGS="-I${PREFIX}/include/ncursesw -I${PREFIX}/include" \
  LIBNCURSESW_LIBS="${PREFIX}/lib/libncursesw.a" \
  LIBUTF8PROC_CFLAGS="-DUTF8PROC_STATIC -I${PREFIX}/include" \
  LIBUTF8PROC_LIBS="${PREFIX}/lib/libutf8proc.a" \
    ./configure \
      --prefix="$PREFIX" \
      --enable-static \
      --enable-utf8proc
  make -j"$JOBS"
)

TMUX_BIN="${SRC_DIR}/tmux-${TMUX_VERSION}/tmux"
strip "$TMUX_BIN"

# Verify static linkage
FILE_OUT=$(file "$TMUX_BIN")
echo "file: $FILE_OUT"
case "$FILE_OUT" in
  *"statically linked"*|*"static-pie linked"*) ;;
  *)
    echo "ERROR: tmux binary is not statically linked: $FILE_OUT" >&2
    exit 1
    ;;
esac

if readelf -d "$TMUX_BIN" 2>&1 | grep -q '(NEEDED)'; then
  echo "ERROR: tmux binary has dynamic NEEDED entries:" >&2
  readelf -d "$TMUX_BIN" >&2
  exit 1
fi

if readelf -l "$TMUX_BIN" 2>&1 | grep -q 'INTERP'; then
  echo "ERROR: tmux binary has a dynamic interpreter (PT_INTERP):" >&2
  readelf -l "$TMUX_BIN" >&2
  exit 1
fi

LDD_OUT=$(ldd "$TMUX_BIN" 2>&1 || true)
echo "ldd: $LDD_OUT"
if printf '%s\n' "$LDD_OUT" | grep -q ' => /'; then
  echo "ERROR: ldd reported dynamic shared library dependencies:" >&2
  printf '%s\n' "$LDD_OUT" >&2
  exit 1
fi

# Verify version & smoke test
verify_tmux_version "$TMUX_BIN" "$TMUX_VERSION"
TERMINFO=/nonexistent smoke_test_tmux "$TMUX_BIN"

# Package tarball with tmux at archive root
STAGE_DIR="${WORK_DIR}/stage"
mkdir -p "$STAGE_DIR"
cp "$TMUX_BIN" "${STAGE_DIR}/tmux"
chmod 0755 "${STAGE_DIR}/tmux"

TARBALL="${OUT_DIR}/tmux-${TMUX_VERSION}-linux-${ARCH}.tar.gz"
tar -czf "$TARBALL" -C "$STAGE_DIR" tmux
echo "Packaged: $TARBALL ($(compute_sha256 "$TARBALL"))"
