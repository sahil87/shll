#!/usr/bin/env bash
# Run both Go test suites. src/telemetry is a module of its own (the other
# tools import it), so `go test ./...` under src/ does not reach it.
set -euo pipefail

cd "$(dirname "$0")/../src"
go test ./...
cd telemetry
go test ./...
