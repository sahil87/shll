# Intake: Static tmux >= 3.8 Build and Release Workflow (T1)

**Change**: 261216-6eh4-tmux-static-build-workflow
**Created**: 2026-12-16

## Origin

> Execute step T1 (Add CI workflow building & publishing static/self-contained tmux >= 3.8 tarballs + checksums.txt as tmux-v3.8a GitHub Release with make_latest: false) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-fast-host-link-and-direct-install.md. Read the whole plan first (Decisions and Rules bind you), then implement only the T1 Brief.

Initiated as Wave 1 step **T1** of the cross-repo plan `26-12-16-fast-host-link-and-direct-install.md` (written 2026-12-16 in `hexokit`). All architectural decisions in the plan's *Decisions Already Taken* table bind this change and are not reopened here.

## Why

1. **Inconsistent `tmux` versions across hosts.** HexoKit is raising its hard `tmux` floor from `3.4` to `3.8` (`H4`) to eliminate minor-version drift and workarounds across `3.4`–`3.7`. Stock Linux distributions (e.g., Debian 12 ships `3.3a`, Ubuntu 24.04 ships `3.4`) and fresh macOS machines do not ship `tmux >= 3.8`.
2. **Direct Brew-free installs require prebuilt `tmux >= 3.8`.** Under Option 2 (`S1`), `shll install` and `shll update` replace Homebrew with direct SHA256-verified GitHub Release binary downloads into `~/.local/share/shll/bin` (zero `sudo`, zero Homebrew, zero `apt`). When the host lacks `tmux >= 3.8` on `PATH`, `shll` must be able to download and verify a self-contained prebuilt `tmux >= 3.8` binary for `linux/{amd64,arm64}` and `darwin/{amd64,arm64}`.
3. **Host-side release isolation.** Hosting the prebuilt `tmux` tarballs on `sahil87/shll` as a `tmux-v{version}` GitHub Release keeps the artifact lifecycle under our control and avoids external third-party binary trust — provided the release uses `make_latest: false` and a `tmux-v*` tag prefix so it never hijacks `sahil87/shll/releases/latest` or interferes with `shll`'s `v*` release pipeline.

## What Changes

This change implements **only T1** (CI workflow, build/verification scripts, and workflow validation). It does **not** modify `shll` Go code, `scripts/install.sh`, or `.github/workflows/release.yml` (those belong to `S1`).

### 1. New GitHub Actions Workflow (`.github/workflows/tmux-build.yml`)

- **Trigger**: `workflow_dispatch` with input:
  - `tmux_version` (`type: string`, default `'3.8a'`, description: `Upstream tmux release version to build (e.g. 3.8a)`)
- **Permissions**: workflow-level `contents: read`; `publish` job sets `contents: write`.
- **Concurrency**: `group: tmux-build-${{ inputs.tmux_version || '3.8a' }}`, `cancel-in-progress: false`.
- **Third-party action pinning**: all third-party actions pinned to full commit SHAs (matching `ci.yml`, `installer.yml`, and `release.yml`), including:
  - `actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4`
  - `softprops/action-gh-release@153bb8e04406b158c6c84fc1615b65b24149a1fe # v2` (verified to support `make_latest: false`)
  - SHA-pinned `actions/upload-artifact` and `actions/download-artifact` (v4)

### 2. Native 4-Target Build Matrix

No cross-CGO; each platform builds natively and uploads its packaged tarball as a workflow artifact:

| Target | Runner | Build Environment | Linking / Verification Contract |
|--------|--------|-------------------|---------------------------------|
| `linux-amd64` | `ubuntu-latest` | Alpine/musl container (e.g. `alpine:3.21`) | Compiles `libevent`, `ncurses` (with `--with-fallbacks`), `utf8proc`, and `tmux` (`--enable-static`). Verifies static linkage (`file` reports statically linked, `readelf -d` has no `NEEDED` / `ldd` reports not dynamic), `./tmux -V` outputs `tmux <version>`, and clean-container smoke test succeeds. |
| `linux-arm64` | `ubuntu-24.04-arm` | Alpine/musl container (e.g. `alpine:3.21`) | Identical build, static verification, and clean-container smoke test as `linux-amd64`. |
| `darwin-arm64` | `macos-14` | Native macOS arm64 | Compiles `libevent`, `ncurses`, `utf8proc` as `.a` static archives and links `tmux` statically against them (no Homebrew or `/usr/local` dylibs). Verifies `otool -L` depends only on macOS system `/usr/lib/*` libraries (e.g. `/usr/lib/libSystem.B.dylib`, `/usr/lib/libresolv.9.dylib` — zero `/opt/homebrew`, zero `/usr/local`, zero `@rpath`). Ad-hoc signs with `codesign --force --sign -` + `codesign --verify --strict`. Verifies `./tmux -V` and live session smoke test. |
| `darwin-amd64` | `macos-15-intel` | Native macOS x86_64 | Identical static `.a` linkage, `otool -L` verification, ad-hoc codesign, `./tmux -V`, and live session smoke test as `darwin-arm64`. |

### 3. Build & Verification Scripts (`scripts/`)

Keep build logic in shell scripts under `scripts/` (mirroring Constitution VI and enabling `shellcheck` + local testing):

- **`scripts/build-tmux-linux.sh`**:
  - Downloads and builds pinned, SHA256-verified upstream source tarballs for `libevent` (e.g. `2.1.12-stable`), `ncurses` (e.g. `6.5`), and `utf8proc` (e.g. `2.10.0`), plus `tmux-${TMUX_VERSION}.tar.gz` from `https://github.com/tmux/tmux/releases/download/${TMUX_VERSION}/tmux-${TMUX_VERSION}.tar.gz` (SHA256-checked for the pinned default `3.8a`).
  - Configures `ncurses` with `--with-fallbacks=xterm,xterm-256color,screen,screen-256color,tmux,tmux-256color,vt100,vt220,dumb` and standard terminfo search dirs (`/etc/terminfo:/lib/terminfo:/usr/share/terminfo`) so the binary works out of the box on bare containers lacking `/usr/share/terminfo` while still honoring host terminfo when available.
  - Configures `tmux` with `--enable-static --enable-utf8proc`, builds, strips, verifies static linkage (`file`, `readelf`/`ldd`), checks `./tmux -V`, and packages `tmux-${TMUX_VERSION}-linux-${ARCH}.tar.gz` containing `tmux` at the archive root.
- **`scripts/build-tmux-darwin.sh`**:
  - Downloads and builds the same pinned, SHA256-verified `libevent`, `ncurses`, and `utf8proc` static `.a` archives into an isolated build prefix (avoiding any Homebrew headers/libraries on the runner's `PATH` or `PKG_CONFIG_PATH`), then builds `tmux` linking only those `.a` archives plus system libs (`libSystem` / `libresolv`).
  - Verifies `otool -L` contains only `/usr/lib/*` entries (failing if any `/opt/homebrew`, `/usr/local`, or `@rpath` entry appears).
  - Ad-hoc signs with `codesign --force --sign -` and verifies with `codesign --verify --strict`.
  - Runs `./tmux -V` and a headless session smoke test (`tmux -L smoke new-session -d -s test && tmux -L smoke list-sessions && tmux -L smoke kill-server`), then packages `tmux-${TMUX_VERSION}-darwin-${ARCH}.tar.gz` containing `tmux` at the archive root.
- **Linux clean-container smoke test (in workflow)**:
  - Extracts the built `tmux-${TMUX_VERSION}-linux-${ARCH}.tar.gz` into a clean minimal container (`debian:bookworm-slim` and/or `alpine:3.21` with no system `tmux` or `ncurses-term`, testing with `TERM=xterm-256color` and `TERMINFO=/nonexistent`), verifies `tmux -V` equals `tmux ${TMUX_VERSION}`, and runs `tmux -L smoke new-session -d -s test && tmux -L smoke list-sessions && tmux -L smoke kill-server`.

### 4. Artifact Packaging, `checksums.txt`, and Release Publishing (`publish` job)

- Guarded with `if: github.ref == 'refs/heads/main'` so test dispatches on feature branches build and smoke-test all 4 platforms without publishing, while dispatches on `main` cut the release.
- Downloads all 4 platform tarballs into `dist/`:
  - `tmux-${TMUX_VERSION}-linux-amd64.tar.gz`
  - `tmux-${TMUX_VERSION}-linux-arm64.tar.gz`
  - `tmux-${TMUX_VERSION}-darwin-amd64.tar.gz`
  - `tmux-${TMUX_VERSION}-darwin-arm64.tar.gz`
- Generates `dist/checksums.txt` via `(cd dist && sha256sum tmux-*.tar.gz > checksums.txt)` and verifies it lists all 4 tarballs.
- Publishes via `softprops/action-gh-release@153bb8e04406b158c6c84fc1615b65b24149a1fe`:
  - `tag_name: tmux-v${TMUX_VERSION}` (e.g. `tmux-v3.8a`)
  - `name: tmux ${TMUX_VERSION}`
  - `prerelease: false`
  - **`make_latest: false`** (mandatory — prevents hijacking `sahil87/shll/releases/latest`)
  - `files: |` `dist/tmux-*.tar.gz` and `dist/checksums.txt`
- **Post-publish invariant check**: runs `gh api "repos/${GITHUB_REPOSITORY}/releases/latest" --jq '.tag_name'` and fails the job if the latest release tag starts with `tmux-` (confirming `sahil87/shll/releases/latest` still points to a `v*` `shll` release).

### 5. Tag Namespace Safety (Verified)

Existing tag queries in `shll` already scope strictly to `v*`:
- `.github/workflows/release.yml`: triggers on `tags: ["v*"]` and reads `git tag -l 'v*' --sort=-v:refname`
- `scripts/release.sh`: reads `git tag -l 'v*' --sort=-v:refname`
- `scripts/build.sh` and `scripts/demo.sh`: use `git describe --tags --match 'v*'`

Thus `tmux-v3.8a` will not trigger `release.yml`, will not affect `just release`, and will not affect `git describe` version stamping.

### 6. Operational Follow-Up (Post-Merge)

After merging this PR to `main`, trigger `.github/workflows/tmux-build.yml` via `workflow_dispatch` (`tmux_version: 3.8a`) and verify:
- All 4 tarballs + `checksums.txt` are attached to release `tmux-v3.8a`.
- `https://github.com/sahil87/shll/releases/latest` still points to `shll`'s latest `v*` release.

## Affected Memory

- `ci/release-workflow`: (modify) Document `.github/workflows/tmux-build.yml`, its `tmux-v*` tag namespace isolation from `v*`, the `make_latest: false` invariant, and the 4-target static tarball + `checksums.txt` contract consumed by `shll`.

## Impact

- **New files**:
  - `.github/workflows/tmux-build.yml`
  - `scripts/build-tmux-linux.sh`
  - `scripts/build-tmux-darwin.sh`
- **Existing files**:
  - No changes to `src/`, `scripts/install.sh`, `.github/workflows/release.yml`, or `justfile` (optionally add `shellcheck` coverage for the new build scripts in CI or validate them directly).
- **Downstream consumers**:
  - `S1` (`shll` Option 2 direct installer/updater) fetches `tmux-3.8a-{os}-{arch}.tar.gz` and `checksums.txt` from `sahil87/shll` release `tmux-v3.8a`.
- **PR evidence**: Per `fab/project/context.md`, this change has no observable `shll` CLI stdout/stderr change — PR evidence uses `No evidence: <reason>` citing `shellcheck`, YAML/script validation, and any local Linux static-build/container smoke test performed.

## Open Questions

None — all decisions are bound by `26-12-16-fast-host-link-and-direct-install.md` and verified against upstream `tmux/tmux` (`3.8a` release confirmed live) and `shll`'s existing CI workflows.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Publish under tag `tmux-v{version}` (default `tmux-v3.8a`) with `prerelease: false` and `make_latest: false` | Explicitly required by plan T1; verified `softprops/action-gh-release@153bb8e0...` supports `make_latest: false` and `shll`'s `v*` tag globs exclude `tmux-v*` | S:95 R:95 A:95 D:95 |
| 2 | Certain | Package 4 tarballs named `tmux-{version}-{os}-{arch}.tar.gz` containing `tmux` at archive root plus GNU-format `checksums.txt` | Exact artifact contract specified by plan T1 and consumed by plan S1 (`libexec/tmux/3.8a/` + `bin/tmux`) | S:95 R:95 A:95 D:95 |
| 3 | Certain | Pin all third-party GitHub Actions in `tmux-build.yml` to full commit SHAs | Established repo convention documented in `docs/memory/ci/release-workflow.md` and followed across all existing workflows | S:90 R:95 A:95 D:90 |
| 4 | Confident | Use `macos-15-intel` as the native `darwin-amd64` runner | Plan lists `macos-13 / intel, or macos-15-intel / universal`; GitHub retired `macos-13` in late 2025, making `macos-15-intel` the current native Intel runner (1-line matrix change if runner labels evolve) | S:75 R:90 A:75 D:75 |
| 5 | Confident | Embed terminfo fallbacks via `ncurses` `--with-fallbacks` so the tarball contains a single self-contained `tmux` binary | Plan notes "plus minimal terminfo dir if needed for bare containers"; compiled-in fallbacks (`xterm`, `xterm-256color`, `screen-256color`, `tmux-256color`, `vt100`, `dumb`) satisfy bare-container smoke tests without requiring extra directories or `TERMINFO` env vars | S:75 R:85 A:80 D:75 |
| 6 | Confident | Extract Linux and macOS build logic into `scripts/build-tmux-linux.sh` and `scripts/build-tmux-darwin.sh` | Follows Constitution VI spirit (keep logic in `scripts/`), enables `shellcheck` linting and local Linux container testing | S:65 R:85 A:80 D:75 |
| 7 | Confident | Guard the `publish` job with `if: github.ref == 'refs/heads/main'` while allowing the build+verify matrix on any ref | Mirrors `release.yml`'s `main`-only dispatch publish guard while letting PR branches run full build+smoke tests via `workflow_dispatch` | S:60 R:90 A:80 D:75 |
| 8 | Confident | Compile pinned, SHA256-verified source tarballs for `libevent`, `ncurses`, and `utf8proc` on both Linux/musl and macOS | Guarantees clean static `.a` linkage with zero Homebrew/distro dylib leakage and reproducible builds across runners | S:65 R:90 A:80 D:75 |

8 assumptions (3 certain, 5 confident, 0 tentative, 0 unresolved).
