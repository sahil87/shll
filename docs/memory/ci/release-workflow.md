---
type: memory
description: "shll release and CI workflows. Covers v* tag selection, cross-platform GitHub Release artifacts, checksums, and local and CI coverage of the shll, telemetry, and Pages generator test suites."
---
# ci/release-workflow

The GitHub Actions release pipeline for shll. Source: `.github/workflows/release.yml`.

Releases are cut by tagging `v*`; the workflow cross-compiles all four platform tarballs, generates `checksums.txt`, and publishes a GitHub Release. `sahil87/homebrew-tap` is frozen at `shll 0.3.12` + `hexokit 3.44.0` as the migration bridge for legacy Homebrew users and receives no automated pushes from this workflow. (qtdv)

## Triggers

- `push: tags: v*` — the canonical release path (tag-driven). `version`/`tag` come from `${GITHUB_REF#refs/tags/}`.
- `workflow_dispatch` on `main` accepts a `patch`, `minor`, or `major` bump and runs `scripts/release.sh <bump>`. The job takes the first result of `git tag -l 'v*' --sort=-v:refname` as the shll tag. The sender's `src/telemetry/vX.Y.Z` tags use a separate namespace.

`concurrency: group: release, cancel-in-progress: false` serializes releases. Workflow-level `permissions: contents: write` covers the GitHub Release on `shllai/shll-cli`.

## Step order (the `release` job)

1. **Checkout** (`fetch-depth: 0`; dispatch checks out `main`).
2. **Create tag (manual dispatch)** — only on `workflow_dispatch`.
3. **setup-go** (from `src/go.mod`).
4. **Extract version from tag** (`steps.version`) — emits `tag` (e.g. `v0.5.0`) and `version` (`0.5.0`).
5. **Cross-compile** — `darwin/{arm64,amd64}` + `linux/{arm64,amd64}`, `CGO_ENABLED=0`, ldflags `-X main.version=<tag>`, tarred into `dist/`.
6. **Generate checksums** — `(cd dist && LC_ALL=C sha256sum shll-*.tar.gz > checksums.txt)`.
7. **Determine release notes base tag** + **Create GitHub Release** (`softprops/action-gh-release`, attaches `dist/*.tar.gz` and `dist/checksums.txt`).

All third-party actions are pinned to commit SHAs.

## Local and CI test coverage

`just test` delegates to `scripts/test.sh`, which runs `go test ./...` first in `src` and then in `src/telemetry`.

`.github/workflows/ci.yml` uses `src/go.mod` for the Go version and `src/go.sum` for the dependency cache. Its formatting check runs `gofmt -l .` from `src` and covers both modules. The `go vet ./...` and `go test ./...` steps run separately in `src` and `src/telemetry` because Go package patterns stop at nested module boundaries. `jobs.test` also sets up Node 22 and runs `node --test site/build.test.mjs` for the [`ci/pages-plumbing`](/ci/pages-plumbing.md) generator. The `ci-gate` job reports the test job's result for branch protection.

## hexokit.com help-tree integration

hexokit.com's integration is pull-based: its own scheduled job (`scheduled-help-refresh.yml`, on hexokit-website's side) `brew install`s shll, runs `shll help-dump`, and commits the captured JSON itself. The producer is the `help-dump` command (shipped with shll); the transport lives entirely in hexokit.com. This workflow publishes nothing to `shllai/hexokit-website` and references no `SHLLAI_TOKEN`. (7huv)

The JSON contract `help-dump` produces is documented in [cli/help-dump-contract](/cli/help-dump-contract.md).

## Managed custom `tmux` releases

Static 4-platform custom `tmux` builds (`tmux-{version}-{os}-{arch}.tar.gz` + `checksums.txt`, exposing `#{hexokit_features}`) are built and released in `shllai/tmux` rather than inside `shllai/shll-cli`. `shll` resolves and verifies them directly from `shllai/tmux` GitHub Releases via [`internal/releases`](/internal/releases.md).

## Design Decisions

### Retire Homebrew tap CI while keeping `sahil87/homebrew-tap` frozen

**Decision**: Publish cross-platform tarballs and `checksums.txt` solely to GitHub Releases in `.github/workflows/release.yml`, with no `Update Homebrew tap` step, no `.github/formula-template.rb`, and no `HOMEBREW_TAP_TOKEN` secret.
**Why**: `shll` installs and upgrades directly from GitHub Releases (`curl -fsSL https://shll.ai/install | sh`), and `sahil87/homebrew-tap` is frozen at `shll 0.3.12` + `hexokit 3.44.0` as the permanent migration bridge for legacy Homebrew users. Dropping the tap push removes secret-management overhead and prevents future releases from overwriting the frozen bridge formula.
**Rejected**: Gating the Homebrew tap push behind a workflow flag (retains dead formula-template maintenance and cross-repo token risk for zero value).
*Introduced by*: `261217-qtdv-shll-ai-primary-drop-tap-ci`

### No push transport — hexokit.com pulls
**Decision**: The release workflow carries no hexokit.com publish step; the `help-dump` producer stays in shll, and hexokit.com's scheduled puller owns the transport.
**Why**: A push transport runs on every release for no consumer (hexokit.com's puller runs `shll help-dump` itself — its change `oa63`), and fails loudly once the site-side auto-merge / `SHLLAI_TOKEN` prerequisites are revoked. Keeping the `help-dump` command intact preserves the producer while eliminating the dead cross-repo push.
**Rejected**: Removing the `help-dump` command along with the transport — hexokit.com's puller still consumes it.
*Introduced by*: `260603-7huv-teardown-shllai-push`

## Constitution conformance

- **VI (Thin Justfile, Fab-Kit Build Pattern)** — releases cut by tagging `v*`; cross-platform build + checksums + GitHub Release via the workflow (`sahil87/homebrew-tap` is frozen at `shll 0.3.12`, superseding the legacy tap-update clause).

## Cross-references

- The frozen `help/<tool>.json` contract and producer rules: [cli/help-dump-contract](/cli/help-dump-contract.md).
- Version ldflags injection (`main.version`): [cli/commands](/cli/commands.md).
