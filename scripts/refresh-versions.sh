#!/usr/bin/env bash
set -euo pipefail

# scripts/refresh-versions.sh — Trigger the shll.ai Pages workflow to refresh
# https://shll.ai/versions.json immediately instead of waiting for the 12h cron.
#
# Usage: refresh-versions.sh [--no-wait]

REPO="shllai/shll-cli"
WORKFLOW="pages.yml"
REF="main"
URL="https://shll.ai/versions.json"

usage() {
  echo "Usage: refresh-versions.sh [--no-wait]"
  echo ""
  echo "  --no-wait  Dispatch the Pages workflow and exit without waiting"
}

wait_for_run=1
for arg in "$@"; do
  case "$arg" in
    --no-wait)
      wait_for_run=0
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: Unknown argument '$arg'." >&2
      echo "" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if ! command -v gh >/dev/null 2>&1; then
  echo "ERROR: gh CLI is required (https://cli.github.com)." >&2
  exit 1
fi

prev_id="$(gh run list --repo "$REPO" --workflow "$WORKFLOW" --event workflow_dispatch --limit 1 --json databaseId --jq '.[0].databaseId // ""')"

echo "Dispatching $WORKFLOW on $REPO ($REF)..."
gh workflow run "$WORKFLOW" --repo "$REPO" --ref "$REF"

if [ "$wait_for_run" -eq 0 ]; then
  echo "Dispatched. Watch with: gh run list --repo $REPO --workflow $WORKFLOW"
  exit 0
fi

run_id=""
for _ in $(seq 1 15); do
  cand="$(gh run list --repo "$REPO" --workflow "$WORKFLOW" --event workflow_dispatch --limit 1 --json databaseId --jq '.[0].databaseId // ""')"
  if [ -n "$cand" ] && [ "$cand" != "$prev_id" ]; then
    run_id="$cand"
    break
  fi
  sleep 1
done

if [ -z "$run_id" ]; then
  echo "Dispatched, but could not locate the new run ID yet." >&2
  echo "Check status with: gh run list --repo $REPO --workflow $WORKFLOW" >&2
  exit 1
fi

echo "Watching run $run_id..."
gh run watch "$run_id" --repo "$REPO" --exit-status

echo ""
echo "Live manifest ($URL):"
curl -fsSL "$URL"
echo ""
