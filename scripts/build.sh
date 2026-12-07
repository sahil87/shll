#!/usr/bin/env bash
set -euo pipefail

# --match: the sender module's own tags (src/telemetry/v*) are not shll releases.
# --dirty: a build with uncommitted changes on a release tag is not that release,
# so it must not carry the release's version (the telemetry sender would count it).
VERSION="$(git describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)"

# Refresh the embedded standards copies from their canonical docs/site sources
# before building (Constitution VI: thin justfile, logic in scripts/). The copies
# are committed, so this only re-syncs any drift; the drift-guard test enforces it.
./scripts/sync-standards.sh

mkdir -p bin
cd src
go build -ldflags "-X main.version=${VERSION}" -o ../bin/shll ./cmd/shll
echo "built: bin/shll (version: ${VERSION})"
