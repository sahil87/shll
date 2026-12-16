# Plan: Static tmux >= 3.8 Build and Release Workflow (T1)

**Change**: 261216-6eh4-tmux-static-build-workflow
**Intake**: `intake.md`

## Requirements

### CI: Static tmux Build & Release Workflow

#### R1: Workflow Trigger, Inputs, Permissions, and Action Pinning
`.github/workflows/tmux-build.yml` SHALL be triggered by `workflow_dispatch` with a `tmux_version` string input defaulting to `3.8a`. It SHALL declare workflow-level `permissions: contents: read` (granting `contents: write` only on the `publish` job), serialize same-version runs via `concurrency`, and pin every third-party GitHub Action to a full 40-character commit SHA.

- **GIVEN** `.github/workflows/tmux-build.yml` is inspected or dispatched manually
- **WHEN** `workflow_dispatch` runs with default inputs
- **THEN** `tmux_version` resolves to `3.8a`, concurrency groups by version without canceling in-progress runs, and all `uses:` action references are pinned to full commit SHAs

#### R2: Linux Static Musl Build and Clean-Container Verification
`scripts/build-tmux-linux.sh` SHALL build a fully static Linux `tmux` binary inside an Alpine/musl environment for both `linux-amd64` (`ubuntu-latest`) and `linux-arm64` (`ubuntu-24.04-arm`), compiling pinned, SHA256-verified `libevent`, `ncurses` (with compiled-in terminfo fallbacks for `xterm`, `xterm-256color`, `screen`, `screen-256color`, `tmux`, `tmux-256color`, `vt100`, `vt220`, `dumb`), `utf8proc`, and `tmux` (`--enable-static --enable-utf8proc`). It SHALL verify that the resulting binary is statically linked (no dynamic interpreter / no `NEEDED` shared libraries), prints `tmux <version>` on `./tmux -V`, and packages `tmux-<version>-linux-<arch>.tar.gz` with `tmux` at the archive root. The workflow SHALL further smoke-test the extracted tarball inside a clean minimal Linux container (no system `tmux`, `TERMINFO=/nonexistent`) running `tmux -V` and `tmux new-session -d` / `list-sessions` / `kill-server`.

- **GIVEN** a clean minimal Linux container (`debian:bookworm-slim` or `alpine`) without `tmux`, `ncurses-term`, or `/usr/share/terminfo`
- **WHEN** `tmux-3.8a-linux-<arch>.tar.gz` is extracted and run with `TERMINFO=/nonexistent`
- **THEN** `./tmux -V` outputs `tmux 3.8a`, static linkage checks confirm zero dynamic library dependencies, and a detached session starts, lists, and exits cleanly

#### R3: macOS Self-Contained Build, Linkage Check, and Ad-Hoc Codesigning
`scripts/build-tmux-darwin.sh` SHALL build a self-contained macOS `tmux` binary natively on `darwin-arm64` (`macos-14`) and `darwin-amd64` (`macos-15-intel`), compiling pinned, SHA256-verified `libevent`, `ncurses` (with compiled-in terminfo fallbacks), and `utf8proc` as static `.a` archives in an isolated prefix and linking `tmux` directly against those `.a` archives. It SHALL verify via `otool -L` that `tmux` links exclusively against macOS system `/usr/lib/*` libraries (zero `/opt/homebrew`, `/usr/local`, or `@rpath` entries), ad-hoc sign with `codesign --force --sign -`, verify with `codesign --verify --strict`, run `./tmux -V` and a detached-session smoke test, and package `tmux-<version>-darwin-<arch>.tar.gz` with `tmux` at the archive root.

- **GIVEN** a macOS GitHub runner (`macos-14` or `macos-15-intel`) with Homebrew installed on disk
- **WHEN** `scripts/build-tmux-darwin.sh` builds and verifies `tmux`
- **THEN** `otool -L` lists only `/usr/lib/*` system libraries, `codesign --verify --strict` passes, `./tmux -V` prints `tmux <version>`, a detached tmux session succeeds, and `tmux-<version>-darwin-<arch>.tar.gz` contains `tmux` at the archive root

#### R4: Release Packaging, `checksums.txt`, and `make_latest: false` Isolation
The `publish` job in `.github/workflows/tmux-build.yml` SHALL run only when `github.ref == 'refs/heads/main'` after all 4 build jobs succeed. It SHALL download all 4 `tmux-<version>-<os>-<arch>.tar.gz` artifacts into `dist/`, assert all 4 files exist, generate `dist/checksums.txt` in GNU `sha256sum` format (`<sha256>  <filename>`), publish a GitHub Release tagged `tmux-v<version>` with `prerelease: false` and `make_latest: false` via `softprops/action-gh-release`, and run a post-publish check querying `repos/${GITHUB_REPOSITORY}/releases/latest` that fails if the latest tag starts with `tmux-`.

- **GIVEN** all 4 matrix targets succeed on a `workflow_dispatch` run on `main`
- **WHEN** the `publish` job executes
- **THEN** GitHub Release `tmux-v3.8a` is created/updated with all 4 tarballs and `checksums.txt`, `make_latest` is `false`, and `sahil87/shll/releases/latest` continues pointing to a `v*` `shll` release

- **GIVEN** `workflow_dispatch` is triggered on a non-`main` branch
- **WHEN** all 4 build and verification jobs finish
- **THEN** the `publish` job is skipped so no tag or GitHub Release is created

#### R5: Shared Dependency Verification and Build Script Validation
Shared upstream dependency versions, URLs, SHA256 hashes, and download/checksum helpers SHALL live in `scripts/tmux-deps.sh` (sourced by both Linux and macOS build scripts) so pinned metadata is never duplicated. Every downloaded tarball with a pinned hash (including `libevent`, `ncurses`, `utf8proc`, and `tmux` `3.8a`) SHALL fail closed on SHA256 mismatch. A committed validation script `scripts/test-tmux-build.sh` SHALL verify shell syntax, workflow YAML invariants (SHA-pinned actions, 4 targets, `make_latest: false`, `main`-only publish guard, post-publish latest check), and `scripts/tmux-deps.sh` checksum verification behavior (accept valid hash, reject mismatch).

- **GIVEN** a downloaded dependency archive whose SHA256 does not match the pinned hash in `scripts/tmux-deps.sh`
- **WHEN** the download-and-verify helper runs
- **THEN** the build aborts non-zero before extraction

### Non-Goals

- Modifying `shll` Go code to download or manage `tmux >= 3.8` — owned by plan step `S1`.
- Modifying `scripts/install.sh` or `.github/workflows/release.yml` — owned by plan step `S1`.
- Triggering the live `tmux-v3.8a` GitHub Release from a PR branch — post-merge operational step once merged to `main`.

### Design Decisions

#### Single-binary terminfo portability via ncurses `--with-fallbacks`
**Decision**: Compile `ncurses` with `--with-fallbacks=xterm,xterm-256color,screen,screen-256color,tmux,tmux-256color,vt100,vt220,dumb` alongside standard system terminfo search paths (`/etc/terminfo:/lib/terminfo:/usr/share/terminfo`), packaging only the single `tmux` binary in each tarball.
**Why**: Bare containers without `/usr/share/terminfo` work immediately with zero extra `TERMINFO` wrapper scripts or sidecar directories, while full hosts still resolve extended system terminfo entries. Matches `S1`'s `libexec/tmux/<ver>/tmux` layout cleanly.
**Rejected**: Bundling a sidecar `terminfo/` directory and wrapper script — adds packaging and `TERMINFO` environment plumbing when compiled-in ncurses fallbacks handle standard terminals natively.
*Introduced by*: 261216-6eh4-tmux-static-build-workflow

#### Shared `scripts/tmux-deps.sh` sourced by platform build scripts
**Decision**: Centralize pinned upstream dependency versions, URLs, SHA256 hashes, and download/checksum verification helpers in `scripts/tmux-deps.sh`, sourced by `scripts/build-tmux-linux.sh` and `scripts/build-tmux-darwin.sh`.
**Why**: Avoids duplicating dependency metadata and SHA256 verification logic across Linux and macOS scripts and keeps `.github/workflows/tmux-build.yml` thin and readable (Constitution VI).
**Rejected**: Inlining build logic directly into `.github/workflows/tmux-build.yml` — harder to lint, test locally in Docker, and maintain across four matrix jobs.
*Introduced by*: 261216-6eh4-tmux-static-build-workflow

## Tasks

### Phase 1: Setup & Shared Helpers

- [x] T001 Create `scripts/tmux-deps.sh` (pinned upstream versions, URLs, SHA256 hashes for `libevent` 2.1.12-stable, `ncurses` 6.5, `utf8proc` 2.10.0, and `tmux` 3.8a, plus fail-closed download/verify helpers) and `scripts/build-tmux-linux.sh` (Alpine/musl static build with compiled-in terminfo fallbacks, static linkage checks, `-V` check, and tarball packaging) <!-- R2, R5 -->

### Phase 2: Core Implementation

- [x] T002 [P] Create `scripts/build-tmux-darwin.sh` (isolated static `.a` builds of `libevent`, `ncurses`, `utf8proc`, static-archive `tmux` build, `otool -L` `/usr/lib/*`-only guard, ad-hoc `codesign --force --sign -` + verify, headless session smoke test, and tarball packaging) <!-- R3, R5 -->
- [x] T003 Create `.github/workflows/tmux-build.yml` with `workflow_dispatch` (`tmux_version`, default `3.8a`), SHA-pinned actions, 4-target native build matrix (`linux-amd64`, `linux-arm64`, `darwin-arm64`, `darwin-amd64`), clean-container Linux smoke test, and `main`-only `publish` job generating `checksums.txt`, publishing `tmux-v<version>` with `make_latest: false`, and verifying `releases/latest` isolation <!-- R1, R2, R3, R4 -->

### Phase 3: Validation & Verification

- [x] T004 Create `scripts/test-tmux-build.sh` validating shell syntax, workflow YAML invariants, and `scripts/tmux-deps.sh` SHA256 accept/reject behavior; run it alongside `just test`, and execute a real Docker Alpine build of `scripts/build-tmux-linux.sh` + clean `debian:bookworm-slim` container smoke test (`TERMINFO=/nonexistent`) <!-- R1, R2, R4, R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `.github/workflows/tmux-build.yml` triggers on `workflow_dispatch` with `tmux_version` defaulting to `3.8a`, uses `contents: read` at workflow level (`contents: write` only on `publish`), sets a versioned `concurrency` group, and pins every third-party action to a full 40-char commit SHA
- [x] A-002 R2: `scripts/build-tmux-linux.sh` compiles static `libevent`, `ncurses` (with terminfo fallbacks), `utf8proc`, and `tmux` (`--enable-static --enable-utf8proc`) under Alpine/musl, verifies static linkage and `./tmux -V`, and packages `tmux-<version>-linux-<arch>.tar.gz` with `tmux` at archive root
- [x] A-003 R3: `scripts/build-tmux-darwin.sh` compiles static `.a` archives of `libevent`, `ncurses`, and `utf8proc` in an isolated prefix, links `tmux` statically against them, verifies `otool -L` depends only on `/usr/lib/*`, ad-hoc codesigns and verifies, runs `./tmux -V` + detached-session smoke test, and packages `tmux-<version>-darwin-<arch>.tar.gz` with `tmux` at archive root
- [x] A-004 R4: The `publish` job in `.github/workflows/tmux-build.yml` is guarded to `refs/heads/main`, downloads all 4 platform tarballs into `dist/`, generates GNU-format `checksums.txt`, publishes GitHub Release `tmux-v<version>` with `prerelease: false` and `make_latest: false`, and verifies post-publish that `releases/latest` does not start with `tmux-`
- [x] A-005 R5: `scripts/tmux-deps.sh` centralizes pinned dependency versions, URLs, and SHA256 hashes, fails closed on checksum mismatch, and `scripts/test-tmux-build.sh` passes

### Scenario Coverage

- [x] A-006 R2: Real Docker Alpine build of `tmux-3.8a-linux-amd64.tar.gz` succeeds and clean `debian:bookworm-slim` container smoke test with `TERMINFO=/nonexistent` passes `tmux -V` (`tmux 3.8a`), `new-session -d`, `list-sessions`, and `kill-server`
- [x] A-007 R5: `scripts/test-tmux-build.sh` exercises both valid checksum acceptance and mismatched checksum rejection, plus `just test` passes with zero regressions

### Edge Cases & Error Handling

- [x] A-008 R1: Running `workflow_dispatch` on a non-`main` branch builds and verifies all 4 targets while skipping `publish`
- [x] A-009 R3: `scripts/build-tmux-darwin.sh` rejects any binary whose `otool -L` output references `/opt/homebrew`, `/usr/local`, `@rpath`, or any library outside `/usr/lib/`
- [x] A-010 R4: `publish` fails if fewer than 4 expected `tmux-<version>-<os>-<arch>.tar.gz` tarballs are present before publishing, or if `releases/latest` points to a `tmux-*` tag after publishing

### Code Quality

- [x] A-011 Pattern consistency: Workflow structure, SHA-pinning style, comments, and `scripts/` organization match existing `.github/workflows/*.yml` and `scripts/*.sh` conventions
- [x] A-012 No unnecessary duplication: Shared dependency metadata and download/SHA256 logic live in `scripts/tmux-deps.sh` rather than being duplicated between Linux and macOS build scripts
- [x] A-013 Named constants: Upstream versions, URLs, SHA256 checksums, and fallback terminal lists are defined as named variables at the top of `scripts/tmux-deps.sh` (no scattered magic literals)

### Security

- [x] A-014 R5: All pinned upstream tarballs verify SHA256 before extraction (fail closed on mismatch or missing hash tool), and all GitHub Actions are pinned to immutable commit SHAs

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- Post-merge operational step (outside PR tests): trigger `.github/workflows/tmux-build.yml` via `workflow_dispatch` on `main` (`tmux_version: 3.8a`) and verify the `tmux-v3.8a` release assets and `releases/latest` pointer.

## Deferred Findings

- should-fix — `scripts/test-tmux-build.sh:130-143` — `check_darwin_deps` duplicates the `otool -L` dependency filter from `scripts/build-tmux-darwin.sh:134-149` instead of calling a shared helper function in `scripts/tmux-deps.sh`; extract the filter so the test exercises the production code directly.
- should-fix — `scripts/build-tmux-darwin.sh:74-90` — `ncurses` 6.5's `ncurses/tinfo/MKfallback.sh` invokes `sed -e 's/\<short\>/NCURSES_INT2/g'`, which relies on GNU `\<...\>` word boundaries that macOS BSD `/usr/bin/sed` (under the isolated `PATH`) may not substitute, risking a `short *` vs `int *` (`TERMTYPE2`) compile error when `--with-fallbacks` runs on `macos-14` / `macos-15-intel`; verify via a feature-branch `workflow_dispatch` run before merging and patch `MKfallback.sh` (or adjust `ncurses` flags) if macOS fails.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Pin `actions/upload-artifact` to `cf430e030ddbb5b0abf93d22962f4752f3646cd9` (v7.0.2, matching `hexokit`) and `actions/download-artifact` to `9000827ccba6bdab643e8b6fd33ac0654aef8333` (v8.0.2) | Verified latest immutable release commit SHAs via GitHub API and aligned with sibling `hexokit` workflow conventions | S:85 R:95 A:95 D:90 |
| 2 | Certain | Pin `libevent` `2.1.12-stable`, `ncurses` `6.5`, `utf8proc` `2.10.0`, and default `tmux` `3.8a` with live-verified SHA256 hashes | Downloaded all 4 upstream tarballs and computed exact SHA256 digests prior to plan generation | S:90 R:95 A:95 D:95 |
| 3 | Confident | Allow `workflow_dispatch` with a newer unpinned `tmux_version` (e.g. `3.8b` or `3.9`) when explicitly requested, while enforcing the pinned SHA256 for `3.8a` (and any future pinned entries in `tmux_sha256_for_version`) | Preserves the `tmux_version` workflow input flexibility required by T1 while keeping default `3.8a` strictly SHA256-verified | S:70 R:90 A:85 D:80 |

3 assumptions (2 certain, 1 confident, 0 tentative).
