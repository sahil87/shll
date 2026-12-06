#!/usr/bin/env bash
# Generate terminal evidence from a demo in docs/demos/ on a throwaway rig.
set -euo pipefail

CDPATH= cd "$(dirname "${BASH_SOURCE[0]}")/.."
readonly REPO_ROOT="$PWD"
readonly DEMO_DIR="docs/demos"
readonly OUTPUT_DIR=".demo"
readonly SYSTEM_PATH="/usr/bin:/bin"
readonly DEMO_TERM="xterm-256color"
readonly DEMO_LANG="C.UTF-8"
readonly COMMAND_LIMIT="10s"
FAKE_TOOLS=(brew hexokit rk run-kit rk-desktop fab-kit fab gig wt idea tu hop)
readonly FAKE_TOOLS

usage_error() {
  printf '%s\n' "$1" 'Usage: just demo <name> [--before [<ref>]]' >&2
  exit 2
}

list_demos() {
  local file name
  printf 'Available demos:\n' >&2
  for file in "$DEMO_DIR"/*.demo; do
    [[ -f "$file" ]] || continue
    name="${file##*/}"
    printf '  %s\n' "${name%.demo}" >&2
  done
}

select_demo() {
  [[ $# -gt 0 && "$1" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] ||
    usage_error "Expected one demo name."
  demo_name="$1"
  shift
  if [[ $# -gt 0 ]]; then
    [[ "$1" == --before && $# -le 2 ]] || usage_error "Expected --before [<ref>]."
    [[ "${2:-}" != -* ]] || usage_error "The --before ref must not start with '-'."
  fi

  demo_commands="$DEMO_DIR/$demo_name.demo"
  if [[ ! -f "$demo_commands" ]]; then
    list_demos
    usage_error "Unknown demo: $demo_name"
  fi
}

resolve_before() {
  local branch
  if [[ $# -gt 0 ]]; then
    git rev-parse --verify --end-of-options "${1}^{commit}" 2>/dev/null
    return
  fi
  if command -v fab >/dev/null && branch="$(fab resolve --base-branch 2>/dev/null)" &&
    [[ -n "$branch" && "$branch" != -* ]] && git merge-base HEAD "$branch" 2>/dev/null; then
    return
  fi
  git merge-base HEAD refs/remotes/origin/main 2>/dev/null ||
    git merge-base HEAD refs/heads/main 2>/dev/null
}

build_shll() (
  local source="$1" binary="$2" version
  cd "$source" || return 1
  version="$(git describe --tags --match 'v*' --always 2>/dev/null || printf 'dev')"
  cd src || return 1
  # Keep Go telemetry in scratch while reusing the caller's build and module caches.
  TEST_TELEMETRY_DIR="$scratch/go-telemetry" go build -ldflags "-X main.version=${version}" -o "$binary" ./cmd/shll
)

prepare_rig() {
  local rig="$1" tool
  mkdir -p "$rig/home" "$rig/bin" "$rig/work" || return 1
  for tool in "${FAKE_TOOLS[@]}"; do
    cat > "$rig/bin/$tool" <<'FAKE' || return 1
#!/bin/sh
printf 'fake %s: %s\n' "${0##*/}" "$*"
exit 0
FAKE
    chmod +x "$rig/bin/$tool" || return 1
  done
}

run_command() (
  local rig="$1" command="$2"
  local runner=(env)
  if command -v timeout >/dev/null; then
    runner=(timeout "$COMMAND_LIMIT" env)
  elif command -v gtimeout >/dev/null; then
    runner=(gtimeout "$COMMAND_LIMIT" env)
  fi
  cd "$rig/work" || return 1
  "${runner[@]}" -i HOME="$rig/home" PATH="$rig/bin:$SYSTEM_PATH" \
    TERM="$DEMO_TERM" LANG="$DEMO_LANG" NO_COLOR=1 bash -c "$command" </dev/null
)

print_stream() {
  local file="$1" last_byte
  if [[ -s "$file" ]]; then
    cat "$file" || return 1
    last_byte="$(tail -c 1 "$file")" || return 1
    if [[ -n "$last_byte" ]]; then
      printf '\n'
    fi
  fi
}

transcript() {
  local rig="$1" command exit_code
  local ignored_line='^[[:space:]]*(#|$)'
  while IFS= read -r command || [[ -n "$command" ]]; do
    [[ "$command" =~ $ignored_line ]] && continue
    exit_code=0
    run_command "$rig" "$command" > "$rig/stdout" 2> "$rig/stderr" || exit_code=$?
    printf '$ %s\n' "$command" || return 1
    print_stream "$rig/stdout" || return 1
    if [[ -s "$rig/stderr" ]]; then
      printf '[stderr]\n' || return 1
      print_stream "$rig/stderr" || return 1
    fi
    printf '[exit %d]\n' "$exit_code" || return 1
  done < "$demo_commands"
}

write_transcript() {
  local rig="$1" output="$2"
  # Publish only after capturing the entire transcript.
  transcript "$rig" > "$rig/transcript" &&
    [[ ! -d "$output" ]] &&
    mv -f -- "$rig/transcript" "$output"
}

print_file() {
  local file="$1" size
  size="$(wc -c < "$file" | tr -d '[:space:]')"
  printf './%s (%s bytes)\n' "$file" "$size"
}

print_section() {
  local label="$1" file="$2"
  printf '\n### %s\n\n```console\n' "$label"
  cat "$file"
  printf '```\n'
}

print_report() {
  if [[ -n "$before_md" ]]; then
    print_file "$before_md"
  fi
  print_file "$after_md"

  if [[ -n "$before_md" ]]; then
    print_section "Before ($before_sha)" "$before_md"
  elif [[ -n "$before_problem" ]]; then
    printf '\nBefore was not produced: %s.\n' "$before_problem"
  else
    printf '\nBefore was not produced. Use --before to compare with the base.\n'
  fi
  print_section 'After (working tree)' "$after_md"
}

cleanup() {
  if [[ -n "$before_tree" && -e "$before_tree/.git" ]]; then
    if ! git worktree remove --force -- "$before_tree" >&2; then
      printf 'Could not remove the temporary Git worktree at %s.\n' "$before_tree" >&2
    fi
  fi
  rm -rf -- "$scratch"
}

prepare_before() {
  local commit="$1" rig="$2" output="$OUTPUT_DIR/$demo_name-before.md"
  before_tree="$scratch/base"
  # A demo checkout should not trigger the caller's post-checkout hook.
  if ! git -c core.hooksPath=/dev/null worktree add --detach "$before_tree" -- "$commit" >&2; then
    before_problem='the temporary worktree could not be created'
  elif ! prepare_rig "$rig"; then
    before_problem='the rig could not be prepared'
  elif ! build_shll "$before_tree" "$rig/bin/shll" >&2; then
    before_problem='the base build failed'
  elif ! write_transcript "$rig" "$output"; then
    before_problem='the base transcript could not be written'
  else
    before_md="$output"
  fi
}

main() {
  local demo_name demo_commands commit='' before_sha='' before_problem=''
  local before_md='' after_md scratch_parent
  before_tree=''
  select_demo "$@"
  shift
  if [[ $# -gt 0 ]]; then
    shift
    if ! commit="$(resolve_before "$@")"; then
      printf 'Could not resolve the Before commit. Check the base branch or pass a valid --before ref.\n' >&2
      return 1
    fi
    before_sha="$(git rev-parse --short "$commit")"
  fi

  scratch_parent="$(CDPATH= cd -- "${TMPDIR:-/tmp}" && pwd -P)"
  scratch="$(mktemp -d "$scratch_parent/shll-demo.XXXXXXXX")"
  trap cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  trap 'exit 129' HUP

  mkdir -p "$OUTPUT_DIR"
  if [[ -n "$commit" ]]; then
    prepare_before "$commit" "$scratch/before"
  fi

  local after_rig="$scratch/after"
  printf 'Building shll from the working tree\n' >&2
  if ! prepare_rig "$after_rig" || ! build_shll "$REPO_ROOT" "$after_rig/bin/shll" >&2; then
    printf 'Could not build the working tree.\n' >&2
    return 1
  fi
  after_md="$OUTPUT_DIR/$demo_name-after.md"
  if ! write_transcript "$after_rig" "$after_md"; then
    printf 'Could not write the working tree transcript.\n' >&2
    return 1
  fi
  print_report
}

main "$@"
