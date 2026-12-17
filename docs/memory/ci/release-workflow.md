---
type: memory
description: "shll release and CI workflows. Covers v* tag selection, release artifacts, Homebrew tap updates, and local and CI coverage of the shll and telemetry Go modules."
---
# ci/release-workflow

The GitHub Actions release pipeline for shll. Source: `.github/workflows/release.yml`.

Per Constitution VI, releases are cut by tagging `v*`; the workflow cross-compiles, publishes a GitHub Release, and updates the Homebrew tap.

## Triggers

- `push: tags: v*` — the canonical release path (tag-driven). `version`/`tag` come from `${GITHUB_REF#refs/tags/}`.
- `workflow_dispatch` on `main` accepts a `patch`, `minor`, or `major` bump and runs `scripts/release.sh <bump>`. The job takes the first result of `git tag -l 'v*' --sort=-v:refname` as the shll tag. The sender's `src/telemetry/vX.Y.Z` tags use a separate namespace.

`concurrency: group: release, cancel-in-progress: false` serializes releases. Workflow-level `permissions: contents: write` covers the GitHub Release on `sahil87/shll`.

## Step order (the `release` job)

1. **Checkout** (`fetch-depth: 0`; dispatch checks out `main`).
2. **Create tag (manual dispatch)** — only on `workflow_dispatch`.
3. **setup-go** (from `src/go.mod`).
4. **Extract version from tag** (`steps.version`) — emits `tag` (e.g. `v0.5.0`) and `version` (`0.5.0`).
5. **Cross-compile** — `darwin/{arm64,amd64}` + `linux/{arm64,amd64}`, `CGO_ENABLED=0`, ldflags `-X main.version=<tag>`, tarred into `dist/`.
6. **Generate checksums** — `(cd dist && LC_ALL=C sha256sum shll-*.tar.gz > checksums.txt)`.
7. **Determine release notes base tag** + **Create GitHub Release** (`softprops/action-gh-release`, attaches `dist/*.tar.gz` and `dist/checksums.txt`).
8. **Update Homebrew tap** — clones `sahil87/homebrew-tap` with `HOMEBREW_TAP_TOKEN`, renders `Formula/shll.rb` from `.github/formula-template.rb`, commits and pushes directly (kept during the direct-install transition window so Homebrew users can upgrade to the migration-capable `shll` release).

All third-party actions are pinned to commit SHAs.

## Local and CI test coverage

`just test` delegates to `scripts/test.sh`, which runs `go test ./...` first in `src` and then in `src/telemetry`.

`.github/workflows/ci.yml` uses `src/go.mod` for the Go version and `src/go.sum` for the dependency cache. Its formatting check runs `gofmt -l .` from `src` and covers both modules. The `go vet ./...` and `go test ./...` steps run separately in `src` and `src/telemetry` because Go package patterns stop at nested module boundaries. `jobs.test` also sets up Node 22 and runs `node --test site/build.test.mjs` for the [`ci/pages-plumbing`](/ci/pages-plumbing.md) generator. The `ci-gate` job reports the test job's result for branch protection.

## hexokit.com help-tree integration

hexokit.com's integration is pull-based: its own scheduled job (`scheduled-help-refresh.yml`, on hexokit-site's side) `brew install`s shll, runs `shll help-dump`, and commits the captured JSON itself. The producer is the `help-dump` command (shipped with shll); the transport lives entirely in hexokit.com. This workflow publishes nothing to `sahil87/hexokit-site` and references no `SHLLAI_TOKEN`. (7huv)

The JSON contract `help-dump` produces is documented in [cli/help-dump-contract](/cli/help-dump-contract.md).

## Homebrew formula rollout

The release 1 template carries no toolkit `depends_on` entries. Release 1 supplies formula dependency trust in `shll update` and the bootstrap, plus whole-suite install and uninstall. Release 2 is the formula-bundle step defined by the [roster contract](/cli/commands.md#homebrew-suite-formula).

## Managed custom `tmux` releases

Static 4-platform custom `tmux` builds (`tmux-{version}-{os}-{arch}.tar.gz` + `checksums.txt`, exposing `#{hexokit_features}`) are built and released in `sahil87/tmux` rather than inside `sahil87/shll`. `shll` resolves and verifies them directly from `sahil87/tmux` GitHub Releases via [`internal/releases`](/internal/releases.md).

## Design Decisions

### Ship dependency trust before formula edges

**Decision**: Use two releases. Release 1 ships the trust support with the existing formula template. Release 2 adds the roster `depends_on` entries to the template and a test to guard against drift.
**Why**: The running binary performs the self-upgrade. Homebrew 7.0.19 container verification showed that Homebrew refuses to load an untrusted dependency during that upgrade. A binary with the trust step can prepare the incoming formula before upgrading. The [bootstrap](/ci/install-bootstrap.md) can recover installations that skip release 1.
**Rejected**: Shipping trust support and formula dependency edges together can strand existing users on a binary that cannot establish the required trust.
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

### No push transport — hexokit.com pulls
**Decision**: The release workflow carries no hexokit.com publish step; the `help-dump` producer stays in shll, and hexokit.com's scheduled puller owns the transport.
**Why**: A push transport runs on every release for no consumer (hexokit.com's puller runs `shll help-dump` itself — its change `oa63`), and fails loudly once the site-side auto-merge / `SHLLAI_TOKEN` prerequisites are revoked. Keeping the `help-dump` command intact preserves the producer while eliminating the dead cross-repo push.
**Rejected**: Removing the `help-dump` command along with the transport — hexokit.com's puller still consumes it.
*Introduced by*: `260603-7huv-teardown-shllai-push`

## Constitution conformance

- **VI (Thin Justfile, Fab-Kit Build Pattern)** — releases cut by tagging `v*`; cross-platform build + GitHub Release + Homebrew-tap update via the workflow.
- **I (Security First)** — the remaining git shell-out (the Homebrew-tap push) lives in YAML, not Go; shll's `internal/proc` rule governs Go subprocess code only and does not apply here.

## Cross-references

- The frozen `help/<tool>.json` contract and producer rules: [cli/help-dump-contract](/cli/help-dump-contract.md).
- Version ldflags injection (`main.version`): [cli/commands](/cli/commands.md).
