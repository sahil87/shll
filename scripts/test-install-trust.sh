#!/bin/sh
# Exercise the bootstrap's shll install and upgrade with an isolated mock brew.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
test_sh=$(command -v "${TEST_SH:-sh}")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bin="$work/bin"
mkdir -p "$bin" "$work/home"

for program in uname cp; do
    ln -s "$(command -v "$program")" "$bin/$program"
done
cat >"$bin/preflight-ok" <<'EOF'
#!/bin/sh
exit 0
EOF
for program in git curl tmux xcode-select; do
    ln -s "$bin/preflight-ok" "$bin/$program"
done

cat >"$bin/brew" <<'EOF'
#!/bin/sh
set -eu
printf 'brew %s\n' "$*" >>"$BOOTSTRAP_LOG"
case "$1" in
    list) [ "$BOOTSTRAP_MODE" = upgrade ] ;;
    deps) exit "$BOOTSTRAP_DEPS_EXIT" ;;
    install) cp "$BOOTSTRAP_BIN/shll.stub" "$BOOTSTRAP_BIN/shll" ;;
    tap|trust|update|upgrade) exit 0 ;;
    *) exit 2 ;;
esac
EOF
cat >"$bin/shll.stub" <<'EOF'
#!/bin/sh
set -eu
printf 'shll %s\n' "$*" >>"$BOOTSTRAP_LOG"
EOF
chmod +x "$bin/preflight-ok" "$bin/brew" "$bin/shll.stub"

check_bootstrap() {
    mode=$1
    deps_exit=$2
    rm -f "$bin/shll"
    if [ "$mode" = upgrade ]; then
        cp "$bin/shll.stub" "$bin/shll"
    fi
    : >"$work/calls"

    status=0
    PATH="$bin" HOME="$work/home" BOOTSTRAP_LOG="$work/calls" BOOTSTRAP_BIN="$bin" \
        BOOTSTRAP_MODE="$mode" BOOTSTRAP_DEPS_EXIT="$deps_exit" \
        "$test_sh" "$here/install.sh" >"$work/out" 2>"$work/err" || status=$?

    formula=sahil87/tap/shll
    {
        if [ "$mode" = upgrade ]; then
            printf 'brew list --versions %s\n' "$formula"
        fi
        printf '%s\n' 'brew trust --help' 'brew tap sahil87/tap'
        if [ "$mode" = upgrade ]; then
            printf '%s\n' 'brew update --quiet'
        fi
        printf 'brew trust --formula %s\nbrew deps --direct %s\n' "$formula" "$formula"
        if [ "$deps_exit" -eq 0 ]; then
            printf 'brew %s %s\nshll install\nshll update\n' "$mode" "$formula"
        fi
    } >"$work/expected"

    if [ "$status" -ne "$deps_exit" ] || ! cmp -s "$work/expected" "$work/calls"; then
        printf 'FAIL - %s with brew deps exit %s (installer exit %s)\n' "$mode" "$deps_exit" "$status" >&2
        diff -u "$work/expected" "$work/calls" >&2 || true
        cat "$work/out" "$work/err" >&2
        return 1
    fi
    if [ "$deps_exit" -ne 0 ] && ! grep -Fq "could not read $formula dependencies" "$work/err"; then
        printf 'FAIL - %s omitted the dependency error\n' "$mode" >&2
        cat "$work/err" >&2
        return 1
    fi
    printf 'ok - %s with brew deps exit %s\n' "$mode" "$deps_exit"
}

for mode in install upgrade; do
    check_bootstrap "$mode" 0
    check_bootstrap "$mode" 17
done
