# List available recipes (default when running bare `just`).
default:
    @just --list

# Copy the canonical docs/site standards into src/ for //go:embed (drift-guarded by a test).
sync-standards:
    ./scripts/sync-standards.sh

# Build the shll binary into ./bin/shll, stamped with `git describe` as the version.
build:
    ./scripts/build.sh

# Build and install to ~/.local/bin/shll (ensure that dir is on your $PATH).
install:
    ./scripts/install-local.sh

# Run the Go test suites: shll under src/, and the telemetry sender module under src/telemetry/.
test:
    ./scripts/test.sh

# Generate PR evidence from a committed demo on an isolated rig.
demo *args:
    ./scripts/demo.sh {{args}}

# Cut a release: compute next semver tag from `git describe`, push the tag.
# CI (.github/workflows/release.yml) takes over from there to cross-compile,
# create the GitHub Release, and update the Homebrew tap. Working tree must be clean.
# Bump tag from `git describe` and push — CI builds the release. (patch|minor|major, default: patch)
release bump="patch":
    ./scripts/release.sh {{bump}}

# Rebuild https://shll.ai/versions.json immediately via GitHub Pages (--no-wait to fire and forget).
refresh-versions *args:
    ./scripts/refresh-versions.sh {{args}}
