#!/bin/sh
# Exercises scripts/install.sh end-to-end against a mock file:// / stubbed curl
# release server: SHA256 pass, fail-closed mismatch, missing checksum entry,
# atomic layout swap into SHLL_HOME, fresh-zsh .zshrc creation, flag forwarding,
# and ignored-tool-names notice.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
test_sh=$(command -v "${TEST_SH:-sh}")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

fails=0
pass() { echo "ok   - $1"; }
fail() { echo "FAIL - $1" >&2; fails=$((fails + 1)); }

os=$(uname -s)
case "$os" in
    Darwin) os_norm=darwin ;;
    Linux)  os_norm=linux ;;
    *) echo "unsupported OS $os" >&2; exit 1 ;;
esac
arch=$(uname -m)
case "$arch" in
    x86_64|amd64)  arch_norm=amd64 ;;
    arm64|aarch64) arch_norm=arm64 ;;
    *) echo "unsupported arch $arch" >&2; exit 1 ;;
esac

asset="shll-${os_norm}-${arch_norm}.tar.gz"
repo="$work/releases"
mkdir -p "$repo" "$work/src"

cat >"$work/src/shll" <<'EOF'
#!/bin/sh
if [ "${1:-}" = "--version" ]; then
    printf 'shll v0.10.0\n'
    exit 0
fi
printf 'shll %s\n' "$*" >>"$INSTALL_CALL_LOG"
EOF
chmod 755 "$work/src/shll"
tar -czf "$repo/$asset" -C "$work/src" shll

if command -v sha256sum >/dev/null 2>&1; then
    digest=$(sha256sum "$repo/$asset" | awk '{print $1}')
else
    digest=$(shasum -a 256 "$repo/$asset" | awk '{print $1}')
fi
printf '%s  %s\n' "$digest" "$asset" >"$repo/checksums.txt"

# Stub curl to serve from $repo without hitting the network.
stub_bin="$work/bin"
mkdir -p "$stub_bin"
for cmd in sh cp gzip uname tar awk tr sed basename mkdir mv ln rm chmod mktemp head cat; do
    if command -v "$cmd" >/dev/null 2>&1; then
        ln -s "$(command -v "$cmd")" "$stub_bin/$cmd"
    fi
done
if command -v sha256sum >/dev/null 2>&1; then
    ln -s "$(command -v sha256sum)" "$stub_bin/sha256sum"
elif command -v shasum >/dev/null 2>&1; then
    ln -s "$(command -v shasum)" "$stub_bin/shasum"
fi
cat >"$stub_bin/curl" <<'EOF'
#!/bin/sh
set -eu
url=""
out=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        -o) out=$2; shift 2 ;;
        -*) shift ;;
        *)  url=$1; shift ;;
    esac
done
file="${url##*/}"
cp "$MOCK_RELEASE_DIR/$file" "$out"
EOF
chmod +x "$stub_bin/curl"

# 1. Happy path: SHA256 verified, atomic layout installed, fresh .zshrc created,
#    flags forwarded, tool names ignored with single notice, execs `shll update --setup`.
home1="$work/home1"
shll_home1="$work/shll1"
mkdir -p "$home1"
: >"$work/calls1"
status=0
PATH="$stub_bin" HOME="$home1" SHELL=/bin/zsh SHLL_HOME="$shll_home1" \
    SHLL_RELEASE_BASE_URL="https://example.invalid/releases/latest/download" \
    MOCK_RELEASE_DIR="$repo" INSTALL_CALL_LOG="$work/calls1" \
    "$test_sh" "$here/install.sh" hop --no-agent-setup hexokit --no-shell-setup >"$work/out1" 2>"$work/err1" || status=$?

if [ "$status" -eq 0 ] &&
    [ "$(cat "$work/calls1")" = "shll update --setup --no-agent-setup --no-shell-setup" ] &&
    [ "$(readlink "$shll_home1/libexec/shll/current")" = "0.10.0" ] &&
    [ "$(readlink "$shll_home1/bin/shll")" = "../libexec/shll/current/shll" ] &&
    [ -f "$home1/.zshrc" ] &&
    [ "$(grep -Fxc 'note: tool names are ignored — the toolkit installs as a whole' "$work/err1")" -eq 1 ]; then
    pass "happy path: verified, atomic layout, fresh .zshrc, flags forwarded to update --setup"
else
    fail "happy path (status=$status)"; cat "$work/calls1" "$work/err1" >&2
fi

# 2. Checksum mismatch fails closed and leaves SHLL_HOME untouched.
home2="$work/home2"
shll_home2="$work/shll2"
mkdir -p "$home2"
printf '0000000000000000000000000000000000000000000000000000000000000000  %s\n' "$asset" >"$repo/checksums.txt"
status=0
PATH="$stub_bin" HOME="$home2" SHELL=/bin/bash SHLL_HOME="$shll_home2" \
    SHLL_RELEASE_BASE_URL="https://example.invalid/releases/latest/download" \
    MOCK_RELEASE_DIR="$repo" INSTALL_CALL_LOG="$work/calls2" \
    "$test_sh" "$here/install.sh" >"$work/out2" 2>"$work/err2" || status=$?
if [ "$status" -ne 0 ] && grep -q 'SHA256 mismatch' "$work/err2" && [ ! -e "$shll_home2/bin/shll" ]; then
    pass "checksum mismatch: fails closed without installing"
else
    fail "checksum mismatch (status=$status)"; cat "$work/err2" >&2
fi

# 3. Missing checksum entry fails closed.
home3="$work/home3"
shll_home3="$work/shll3"
mkdir -p "$home3"
printf '%s  other-file.tar.gz\n' "$digest" >"$repo/checksums.txt"
status=0
PATH="$stub_bin" HOME="$home3" SHELL=/bin/bash SHLL_HOME="$shll_home3" \
    SHLL_RELEASE_BASE_URL="https://example.invalid/releases/latest/download" \
    MOCK_RELEASE_DIR="$repo" INSTALL_CALL_LOG="$work/calls3" \
    "$test_sh" "$here/install.sh" >"$work/out3" 2>"$work/err3" || status=$?
if [ "$status" -ne 0 ] && grep -q 'Missing SHA256 entry' "$work/err3" && [ ! -e "$shll_home3/bin/shll" ]; then
    pass "missing checksum entry: fails closed"
else
    fail "missing checksum entry (status=$status)"; cat "$work/err3" >&2
fi

# 4. Multi-digit major version (v10.2.3) is extracted intact without stripping leading digits.
cat >"$work/src/shll" <<'EOF'
#!/bin/sh
if [ "${1:-}" = "--version" ]; then
    printf 'shll v10.2.3\n'
    exit 0
fi
printf 'shll-10.2.3 %s\n' "$*" >>"$INSTALL_CALL_LOG"
EOF
chmod 755 "$work/src/shll"
tar -czf "$repo/$asset" -C "$work/src" shll
if command -v sha256sum >/dev/null 2>&1; then
    digest10=$(sha256sum "$repo/$asset" | awk '{print $1}')
else
    digest10=$(shasum -a 256 "$repo/$asset" | awk '{print $1}')
fi
printf '%s  %s\n' "$digest10" "$asset" >"$repo/checksums.txt"
home4="$work/home4"
shll_home4="$work/shll4"
mkdir -p "$home4"
: >"$work/calls4"
status=0
PATH="$stub_bin" HOME="$home4" SHELL=/bin/bash SHLL_HOME="$shll_home4" \
    SHLL_RELEASE_BASE_URL="https://example.invalid/releases/latest/download" \
    MOCK_RELEASE_DIR="$repo" INSTALL_CALL_LOG="$work/calls4" \
    "$test_sh" "$here/install.sh" >"$work/out4" 2>"$work/err4" || status=$?
if [ "$status" -eq 0 ] &&
    [ "$(readlink "$shll_home4/libexec/shll/current")" = "10.2.3" ] &&
    [ -x "$shll_home4/libexec/shll/10.2.3/shll" ]; then
    pass "multi-digit major version: extracts 10.2.3 intact"
else
    fail "multi-digit major version (status=$status, link=$(readlink "$shll_home4/libexec/shll/current" 2>/dev/null || true))"
    cat "$work/err4" >&2
fi

# 5. Re-bootstrapping over an existing direct install replaces the directory
#    symlink `libexec/shll/current` (never moves tmp link into the old version dir).
: >"$work/calls5"
status=0
PATH="$stub_bin" HOME="$home1" SHELL=/bin/zsh SHLL_HOME="$shll_home1" \
    SHLL_RELEASE_BASE_URL="https://example.invalid/releases/latest/download" \
    MOCK_RELEASE_DIR="$repo" INSTALL_CALL_LOG="$work/calls5" \
    "$test_sh" "$here/install.sh" --no-agent-setup >"$work/out5" 2>"$work/err5" || status=$?
leaked5=$(find "$shll_home1/libexec/shll/0.10.0" -name 'current.tmp.*' 2>/dev/null || true)
if [ "$status" -eq 0 ] &&
    [ "$(readlink "$shll_home1/libexec/shll/current")" = "10.2.3" ] &&
    [ "$(readlink "$shll_home1/bin/shll")" = "../libexec/shll/current/shll" ] &&
    [ "$(cat "$work/calls5")" = "shll-10.2.3 update --setup --no-agent-setup" ] &&
    [ -z "$leaked5" ]; then
    pass "re-bootstrap upgrade: replaces current directory symlink and runs new binary"
else
    fail "re-bootstrap upgrade (status=$status, link=$(readlink "$shll_home1/libexec/shll/current" 2>/dev/null || true), leaked=$leaked5)"
    cat "$work/calls5" "$work/err5" >&2
fi

# 6. BSD/macOS fallback: when `mv` rejects `-T`, `atomic_symlink` falls back to
#    `ln -sfn` without leaving temp symlinks behind.
bsd_bin="$work/bsd_bin"
mkdir -p "$bsd_bin"
for f in "$stub_bin"/*; do
    base=$(basename "$f")
    if [ "$base" != "mv" ]; then
        ln -s "$f" "$bsd_bin/$base"
    fi
done
real_mv=$(command -v mv)
cat >"$bsd_bin/mv" <<EOF
#!/bin/sh
for arg in "\$@"; do
    case "\$arg" in
        -*T*) echo "mv: illegal option -- T" >&2; exit 64 ;;
    esac
done
exec "$real_mv" "\$@"
EOF
chmod +x "$bsd_bin/mv"

home6="$work/home6"
shll_home6="$work/shll6"
mkdir -p "$home6" "$shll_home6/libexec/shll/0.10.0" "$shll_home6/bin"
printf '#!/bin/sh\nprintf "old-0.10.0\\n" >>"$INSTALL_CALL_LOG"\n' >"$shll_home6/libexec/shll/0.10.0/shll"
chmod 755 "$shll_home6/libexec/shll/0.10.0/shll"
ln -s "0.10.0" "$shll_home6/libexec/shll/current"
ln -s "../libexec/shll/current/shll" "$shll_home6/bin/shll"
: >"$work/calls6"
status=0
PATH="$bsd_bin" HOME="$home6" SHELL=/bin/bash SHLL_HOME="$shll_home6" \
    SHLL_RELEASE_BASE_URL="https://example.invalid/releases/latest/download" \
    MOCK_RELEASE_DIR="$repo" INSTALL_CALL_LOG="$work/calls6" \
    "$test_sh" "$here/install.sh" >"$work/out6" 2>"$work/err6" || status=$?
leaked6=$(find "$shll_home6/libexec/shll" -name '*.tmp.*' 2>/dev/null || true)
if [ "$status" -eq 0 ] &&
    [ "$(readlink "$shll_home6/libexec/shll/current")" = "10.2.3" ] &&
    [ "$(readlink "$shll_home6/bin/shll")" = "../libexec/shll/current/shll" ] &&
    [ "$(cat "$work/calls6")" = "shll-10.2.3 update --setup" ] &&
    [ -z "$leaked6" ]; then
    pass "re-bootstrap upgrade (BSD mv fallback): replaces current symlink via ln -sfn"
else
    fail "re-bootstrap upgrade BSD fallback (status=$status, link=$(readlink "$shll_home6/libexec/shll/current" 2>/dev/null || true), leaked=$leaked6)"
    cat "$work/calls6" "$work/err6" >&2
fi

if [ "$fails" -ne 0 ]; then
    exit 1
fi
