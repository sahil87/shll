#!/bin/sh
# scripts/test-tmux-build.sh — Validate tmux build scripts, SHA256 helpers,
# and .github/workflows/tmux-build.yml invariants without requiring network.
set -eu

here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
repo=$(CDPATH='' cd -- "$here/.." && pwd)
workflow="$repo/.github/workflows/tmux-build.yml"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

# ── 1. Shell syntax checks ───────────────────────────────────────────

for script in \
  "$here/tmux-deps.sh" \
  "$here/build-tmux-linux.sh" \
  "$here/build-tmux-darwin.sh" \
  "$here/test-tmux-build.sh"; do
  sh -n "$script" || fail "sh -n failed on $script"
done

# ── 2. Argument validation on platform build scripts ─────────────────

for script in "$here/build-tmux-linux.sh" "$here/build-tmux-darwin.sh"; do
  set +e
  sh "$script" >/dev/null 2>&1
  rc=$?
  set -e
  [ "$rc" -eq 2 ] || fail "$script with 0 args exited $rc (want 2)"

  set +e
  sh "$script" 3.8a s390x "$work/out" >/dev/null 2>&1
  rc=$?
  set -e
  [ "$rc" -eq 2 ] || fail "$script with unsupported arch exited $rc (want 2)"
done

# ── 3. Shared dependency metadata & SHA256 helpers ───────────────────

# shellcheck source=scripts/tmux-deps.sh
. "$here/tmux-deps.sh"

for var in LIBEVENT_SHA256 NCURSES_SHA256 UTF8PROC_SHA256 TMUX_3_8A_SHA256; do
  val=$(eval "printf '%s' \"\$$var\"")
  printf '%s' "$val" | grep -Eq '^[0-9a-f]{64}$' || fail "$var is not a 64-char hex SHA256: '$val'"
done

[ "$(tmux_sha256_for_version 3.8a)" = "$TMUX_3_8A_SHA256" ] || fail "tmux_sha256_for_version 3.8a mismatch"
[ -z "$(tmux_sha256_for_version 3.99)" ] || fail "tmux_sha256_for_version 3.99 should be empty"
[ "$(tmux_source_url 3.8a)" = "https://github.com/tmux/tmux/releases/download/3.8a/tmux-3.8a.tar.gz" ] ||
  fail "unexpected tmux_source_url"

sample="$work/sample.bin"
printf 'hello tmux static build\n' >"$sample"
good_sha=$(compute_sha256 "$sample")
verify_sha256 "$sample" "$good_sha" >/dev/null || fail "verify_sha256 rejected matching digest"

bad_sha="0000000000000000000000000000000000000000000000000000000000000000"
if verify_sha256 "$sample" "$bad_sha" >/dev/null 2>&1; then
  fail "verify_sha256 accepted mismatched digest"
fi

if verify_sha256 "$sample" "" >/dev/null 2>&1; then
  fail "verify_sha256 accepted empty digest"
fi

# verify_tmux_version helper
cat >"$work/fake-tmux" <<'EOF'
#!/bin/sh
if [ "${1:-}" = "-V" ]; then
  printf 'tmux 3.8a\n'
  exit 0
fi
exit 1
EOF
chmod +x "$work/fake-tmux"
verify_tmux_version "$work/fake-tmux" "3.8a" >/dev/null || fail "verify_tmux_version rejected matching version"
if verify_tmux_version "$work/fake-tmux" "3.7a" >/dev/null 2>&1; then
  fail "verify_tmux_version accepted mismatched version"
fi

# ── 4. Workflow invariants (.github/workflows/tmux-build.yml) ────────

[ -f "$workflow" ] || fail "missing $workflow"

# Optional strict YAML parse if PyYAML is present
if command -v python3 >/dev/null 2>&1 && python3 -c "import yaml" >/dev/null 2>&1; then
  python3 -c '
import sys, yaml
with open(sys.argv[1]) as f:
    doc = yaml.safe_load(f)
assert isinstance(doc, dict), "workflow root must be mapping"
on_block = doc.get(True) or doc.get("on")
assert "workflow_dispatch" in on_block, "missing workflow_dispatch trigger"
assert on_block["workflow_dispatch"]["inputs"]["tmux_version"]["default"] == "3.8a"
assert doc["permissions"] == {"contents": "read"}
jobs = doc["jobs"]
assert set(jobs.keys()) == {"build-linux", "build-darwin", "publish"}
assert jobs["publish"]["if"] == "github.ref == '\''refs/heads/main'\''"
assert jobs["publish"]["permissions"] == {"contents": "write"}
' "$workflow" || fail "YAML structural check failed on $workflow"
fi

# Every uses: action must be pinned to a 40-char lowercase hex commit SHA
unpinned=$(grep -E '^[[:space:]]*(-[[:space:]]*)?uses:' "$workflow" | grep -Ev '@[0-9a-f]{40}([[:space:]]|$)' || true)
[ -z "$unpinned" ] || fail "unpinned action(s) in $workflow: $unpinned"

# Required workflow properties
for pattern in \
  'workflow_dispatch:' \
  "default: '3.8a'" \
  'contents: read' \
  'contents: write' \
  'ubuntu-latest' \
  'ubuntu-24.04-arm' \
  'macos-latest' \
  'macos-15-intel' \
  "if: github.ref == 'refs/heads/main'" \
  'tag_name: tmux-v\$\{\{ env.TMUX_VERSION \}\}' \
  'prerelease: false' \
  'make_latest: false' \
  'dist/checksums.txt' \
  'releases/latest'; do
  grep -Eq "$pattern" "$workflow" || fail "missing expected pattern '$pattern' in $workflow"
done

# ── 5. download_verified fallback on SHA256 mismatch ─────────────────

bad_src="$work/bad.bin"
printf 'rate limit html page\n' >"$bad_src"
dl_out="$work/dl.bin"
download_verified "file://$bad_src" "$dl_out" "$good_sha" "file://$sample" >/dev/null 2>&1 ||
  fail "download_verified did not fall back on primary SHA256 mismatch"
if download_verified "file://$bad_src" "$dl_out" "$good_sha" "file://$bad_src" >/dev/null 2>&1; then
  fail "download_verified accepted when both primary and fallback mismatched SHA256"
fi

# ── 6. Darwin otool -L dependency filter logic (shared helper) ───────

ok_otool="tmux:
	/usr/lib/libSystem.B.dylib (compatibility version 1.0.0)
	/usr/lib/libresolv.9.dylib (compatibility version 1.0.0)"
[ -z "$(check_darwin_otool_deps "$ok_otool")" ] || fail "darwin otool filter rejected valid /usr/lib deps"

for bad_line in \
  "	/opt/homebrew/opt/libevent/lib/libevent_core-2.1.7.dylib (compatibility version 8.0.0)" \
  "	/usr/local/lib/libutf8proc.3.dylib (compatibility version 3.0.0)" \
  "	@rpath/libevent.dylib (compatibility version 1.0.0)" \
  "	/usr/lib/libncurses.5.4.dylib (compatibility version 5.4.0)"; do
  bad_otool="tmux:
	/usr/lib/libSystem.B.dylib (compatibility version 1.0.0)
${bad_line}"
  [ -n "$(check_darwin_otool_deps "$bad_otool")" ] || fail "darwin otool filter allowed disallowed dep: $bad_line"
done

echo "PASS: all tmux build script and workflow invariant checks succeeded"
