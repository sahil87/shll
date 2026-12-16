---
type: memory
description: "`scripts/install.sh` — Brew-free, sudo-free POSIX `sh` bootstrap served at hexokit.com/install: `curl` + `tar` preflight, SHA256 verification against `checksums.txt`, atomic layout install into `SHLL_HOME`, `rk/shims`-preserving `PATH` setup, single-pass `exec shll update --setup`, and `main \"$@\"` guard."
---
# ci/install-bootstrap

**Domain**: ci

The copy-paste install one-liner. Source: `scripts/install.sh`.

```sh
curl -fsSL https://hexokit.com/install | sh
```

## Overview

`scripts/install.sh` is a POSIX `sh` bootstrap with zero Homebrew, `sudo`, `git`, `build-essential`, or CLT prerequisites. It verifies `curl`, `tar`, and a SHA256 tool (`sha256sum` or `shasum`), downloads `shll-{os}-{arch}.tar.gz` and `checksums.txt` from GitHub Releases (`SHLL_RELEASE_BASE_URL` override for tests), verifies the archive SHA256 fail closed, installs `shll` atomically into `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}`, ensures `shll/bin` is on `PATH` (preserving `rk/shims` ahead when present), and converges the whole suite in one `exec "$shll_home/bin/shll" update --setup "$@"` pass.

## Behavior contract

Wrapped in `main() { ... }` and invoked via verbatim `main "$@"` as the last non-empty line so a truncated pipe download defines functions without executing anything (`hexokit-site`'s `scripts/check-install.mjs` guards this anchor).

1. **Preflight & platform detection (`preflight`, `detect_platform`)**: checks `curl`, `tar`, and `sha256sum`/`shasum`; maps `Darwin`/`Linux` → `darwin`/`linux` and `x86_64|amd64`/`arm64|aarch64` → `amd64`/`arm64`, failing cleanly on missing tools or unsupported platforms.
2. **Download & fail-closed SHA256 verification**: downloads `shll-${os}-${arch}.tar.gz` and `checksums.txt` into a temp directory (`trap 'rm -rf "$tmpdir"' EXIT`), looks up the expected 64-hex digest via portable `awk` (`length($1) == 64 && $1 ~ /^[0-9a-fA-F]+$/` — works identically in `mawk`, `gawk`, and BSD `awk`), computes actual SHA256 via `sha256sum` or `shasum -a 256`, and exits 1 on missing entry or mismatch before extracting.
3. **Atomic install into `<shll-home>`**: extracts `shll` (`chmod 755`), queries its version via anchored `sed` (`^[^0-9]*` so multi-digit majors such as `v10.2.3` extract intact as `10.2.3`), moves the binary into `<shll-home>/libexec/shll/<ver>/shll`, atomically links `current -> <ver>` and `bin/shll -> ../libexec/shll/current/shll` via temp symlink + `mv -f` (falling back to `<shll-home>/bin/shll` if version parsing is empty).
4. **Fresh zsh `.zshrc` & `PATH` ordering (`ensure_path`)**: creates an empty `${ZDOTDIR:-$HOME}/.zshrc` if absent when `$SHELL` is `zsh` so `shll setup shell` can wire it; updates `PATH` in the current process keeping `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` ahead of `<shll-home>/bin`.
5. **Flag forwarding & single-pass hand-off**: keeps dash-prefixed flags in order, prints `note: tool names are ignored — the toolkit installs as a whole` once to stderr if positional tool names were supplied, cleans up `$tmpdir`, and runs `exec "$shll_home/bin/shll" update --setup "$@"`.

## Test gate & CI

Gated by `.github/workflows/installer.yml` (runs on changes to `scripts/install.sh`, `scripts/test-install-*.sh`, or the workflow):

- **`unit-tests` (`ubuntu-latest`, `macos-latest`)**:
  - `shellcheck -s sh -S warning scripts/install.sh scripts/test-install-rc.sh scripts/test-install-trust.sh` (Ubuntu)
  - `sh scripts/test-install-rc.sh` and `TEST_SH=dash sh scripts/test-install-rc.sh` — preflight, OS/arch mapping, unsupported arch rejection, `ensure_path` + real `bash`/`zsh` `rk/shims` ordering, `main "$@"` anchor.
  - `sh scripts/test-install-trust.sh` (and `dash`) — mock release archive SHA256 pass, fail-closed mismatch, missing checksum entry, atomic `SHLL_HOME` symlink layout, multi-digit `v10.2.3` version extraction, fresh `.zshrc` creation, flag forwarding to `shll update --setup`, ignored-tool-names notice.
- **`build-release-fixtures` (`ubuntu-latest`)**: cross-compiles the PR's `shll` binary (stamped `v99.0.0`) into `shll-{os}-{arch}.tar.gz` + `checksums.txt` and uploads them as an artifact so E2E jobs test the PR's own `shll` binary and `checksums.txt` via `SHLL_RELEASE_BASE_URL=file://...`.
- **`bootstrap-e2e` (`ubuntu-latest`, `macos-latest`)**: runs `scripts/install.sh --no-agent-setup` against the PR release fixtures without Homebrew and verifies a new interactive `zsh` resolves `/shll/bin/shll`, `/shll/bin/rk`, and `/shll/bin/tmux`, `tmux -V` reports `tmux 3.8a-hk*`, and `shll doctor` reports `shll-managed` and `hexokit_features: option-notify,no-target,no-pty`.
- **`debian12` (`container: debian:12`)**: non-root user with only `curl`, `tar`, `ca-certificates`, and `zsh` (no `sudo`, no Homebrew, no `tmux`) runs `sh /tmp/install.sh --no-agent-setup` against the PR release fixtures and verifies `shll`, `rk`, managed `/shll/bin/tmux`, `tmux 3.8a-hk*` (not apt `3.3a`), `shll version`, and `shll doctor` reporting `shll-managed` and `hexokit_features: option-notify,no-target,no-pty`.

## Design Decisions

### Single-pass `shll update --setup` hand-off without Homebrew

**Decision**: `scripts/install.sh` installs `shll` directly from GitHub Releases (SHA256-verified against `checksums.txt`) and finishes with `exec "$shll_home/bin/shll" update --setup "$@"`.
**Why**: Eliminates `sudo`, Linuxbrew/CLT bootstraps, and two-command redundant probing while keeping `main "$@"` intact for `hexokit-site`'s deploy guard (`scripts/check-install.mjs`).
**Rejected**: Bootstrapping Homebrew + sequential `shll install` and `shll update` (multi-minute fresh-host stalls and `sudo` failures on headless Linux).
*Introduced by*: 261216-tc6j-direct-github-release-installer

## Cross-references

- Single-pass target command: [`cli/update`](/cli/update.md).
- Release `checksums.txt` generation: [`ci/release-workflow`](/ci/release-workflow.md).
- `hexokit.com` raw-fetch contract: fetches `https://raw.githubusercontent.com/sahil87/shll/main/scripts/install.sh`, strips `main "$@"`, and checks the tail anchor via `check-install.mjs`.
