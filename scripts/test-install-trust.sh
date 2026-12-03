#!/bin/sh
# Exercise the bootstrap's shll install and upgrade with an isolated mock brew.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
test_sh=$(command -v "${TEST_SH:-sh}")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bin="$work/bin"
mkdir -p "$bin" "$work/home"

for program in uname cp grep; do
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
case "$1" in
    install|upgrade) printf 'HOMEBREW_NO_AUTO_UPDATE=%s ' "${HOMEBREW_NO_AUTO_UPDATE:-}" >>"$BOOTSTRAP_LOG" ;;
esac
printf 'brew %s\n' "$*" >>"$BOOTSTRAP_LOG"
case "$1" in
    list) [ "$BOOTSTRAP_MODE" = upgrade ] ;;
    tap)
        if [ "$#" -eq 1 ]; then
            printf '%s\n' 'sahil87/tap-extra'
            if [ "$BOOTSTRAP_TAP" = existing ]; then
                printf '%s\n' 'sahil87/tap'
            fi
        fi
        ;;
    deps)
        if [ "$BOOTSTRAP_DEPS" = mixed ]; then
            printf '%s\n' 'gcc' 'sahil87/tap/wt' 'other/tap/gig' 'sahil87/tap-extra/hop' 'sahil87/tap/gig'
        fi
        exit "$BOOTSTRAP_DEPS_EXIT"
        ;;
    install) cp "$BOOTSTRAP_BIN/shll.stub" "$BOOTSTRAP_BIN/shll" ;;
    trust)
        # A brew older than 6.0 has no `brew trust` (tap mode legacy).
        if [ "$2" = --help ] && [ "$BOOTSTRAP_TAP" = legacy ]; then
            exit 1
        fi
        ;;
    update|upgrade) exit 0 ;;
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
    tap=$2
    deps_exit=$3
    deps_kind=$4
    shift 4
    rm -f "$bin/shll"
    if [ "$mode" = upgrade ]; then
        cp "$bin/shll.stub" "$bin/shll"
    fi
    : >"$work/calls"

    status=0
    PATH="$bin" HOME="$work/home" BOOTSTRAP_LOG="$work/calls" BOOTSTRAP_BIN="$bin" \
        BOOTSTRAP_MODE="$mode" BOOTSTRAP_TAP="$tap" BOOTSTRAP_DEPS_EXIT="$deps_exit" \
        BOOTSTRAP_DEPS="$deps_kind" HOMEBREW_NO_AUTO_UPDATE="" \
        "$test_sh" "$here/install.sh" "$@" >"$work/out" 2>"$work/err" || status=$?

    formula=sahil87/tap/shll
    {
        if [ "$mode" = upgrade ]; then
            printf 'brew list --versions %s\n' "$formula"
        fi
        printf '%s\n' 'brew trust --help'
        pin=1
        if [ "$tap" = legacy ]; then
            pin=
        else
            printf '%s\n' 'brew tap'
        fi
        if [ "$tap" = legacy ]; then
            :
        elif [ "$tap" = existing ]; then
            printf '%s\n' 'brew update --quiet'
        else
            printf '%s\n' 'brew tap sahil87/tap'
        fi
        if [ "$tap" != legacy ]; then
            printf 'brew trust --formula %s\nbrew deps --direct %s\n' "$formula" "$formula"
        fi
        if [ "$deps_kind" = mixed ]; then
            printf '%s\n' 'brew trust --formula sahil87/tap/wt' 'brew trust --formula sahil87/tap/gig'
        fi
        if [ "$deps_exit" -eq 0 ]; then
            printf 'HOMEBREW_NO_AUTO_UPDATE=%s brew %s %s\n' "$pin" "$mode" "$formula"
            if [ "$deps_kind" = mixed ]; then
                printf '%s\n' 'shll install --no-agent-setup --no-shell-setup'
            else
                printf '%s\n' 'shll install'
            fi
            printf '%s\n' 'shll update'
        fi
    } >"$work/expected"

    if [ "$status" -ne "$deps_exit" ] || ! cmp -s "$work/expected" "$work/calls"; then
        printf 'FAIL - %s with %s tap and brew deps exit %s (installer exit %s)\n' "$mode" "$tap" "$deps_exit" "$status" >&2
        diff -u "$work/expected" "$work/calls" >&2 || true
        cat "$work/out" "$work/err" >&2
        return 1
    fi
    if [ "$deps_exit" -ne 0 ] && ! grep -Fq "could not read $formula dependencies" "$work/err"; then
        printf 'FAIL - %s omitted the dependency error\n' "$mode" >&2
        cat "$work/err" >&2
        return 1
    fi
    expected_notes=0
    if [ "$deps_kind" = mixed ]; then
        expected_notes=1
    fi
    ignored_note='note: tool names are ignored — the toolkit installs as a whole'
    notes=$(grep -Fxc "$ignored_note" "$work/err" || true)
    if [ "$notes" -ne "$expected_notes" ]; then
        printf 'FAIL - %s printed %s ignored-names notices (expected %s)\n' "$mode" "$notes" "$expected_notes" >&2
        cat "$work/err" >&2
        return 1
    fi
    printf 'ok - %s with %s tap and %s brew deps (exit %s)\n' "$mode" "$tap" "$deps_kind" "$deps_exit"
}

for deps_exit in 0 17; do
    check_bootstrap install fresh "$deps_exit" empty
    check_bootstrap upgrade existing "$deps_exit" empty
done
check_bootstrap install existing 0 mixed hop --no-agent-setup hexokit --no-shell-setup
check_bootstrap install legacy 0 empty
check_bootstrap upgrade legacy 0 empty
