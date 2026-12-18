---
type: memory
description: "`scripts/install.sh` and `scripts/link.sh` — Brew-free, sudo-free POSIX `sh` bootstraps served at `https://shll.ai/install` and `https://shll.ai/link`: preflight, SHA256 verification against `checksums.txt`, atomic layout install into `SHLL_HOME`, `rk/shims`- and standard-bin-preserving `PATH` setup, `exec shll update --setup`, and `main \"$@\"` guard."
---
# ci/install-bootstrap

**Domain**: ci

The copy-paste install and host-link one-liners. Sources: `scripts/install.sh` and `scripts/link.sh`.

```sh
curl -fsSL https://shll.ai/install | sh
curl -fsSL https://shll.ai/link | sh -s -- <peer-url-or-fqdn> [flags...]
```

## Overview

`scripts/install.sh` is a POSIX `sh` bootstrap with zero Homebrew, `sudo`, `git`, `build-essential`, or CLT prerequisites. It verifies `curl`, `tar`, and a SHA256 tool (`sha256sum` or `shasum`), downloads `shll-{os}-{arch}.tar.gz` and `checksums.txt` from `shllai/shll-cli` GitHub Releases (`SHLL_RELEASE_BASE_URL` override for tests), verifies the archive SHA256 fail closed, installs `shll` atomically into `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}`, ensures `shll/bin` is on `PATH` (preserving `rk/shims` ahead when present and appending existing standard user/Homebrew bin directories behind it), and converges the whole suite in one `exec "$shll_home/bin/shll" update --setup "$@"` pass. (6sn4)

`scripts/link.sh` is the canonical POSIX `sh` host-link bootstrapper served at `https://shll.ai/link`. If `xk` is on `PATH` (including `$HOME/.local/share/shll/bin`, `$HOME/.local/bin`, and `HEXOKIT_EXTRA_PATH` defaulting to `/opt/homebrew/bin:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin`), it hands off directly to `exec xk hosts link "$@"`. Otherwise it downloads and SHA256-verifies `hexokit-{os}-{arch}.tar.gz` from `shllai/hexokit` GitHub Releases into a temporary directory and runs `exec "${BOOTSTRAP_TMP}/hexokit" hosts link --bootstrap "$@"`. (6sn4)

## Behavior contract

Both `scripts/install.sh` and `scripts/link.sh` wrap all executable logic in `main() { ... }` and invoke `main "$@"` as the last non-empty line so a truncated pipe download defines functions without executing anything (`site/build.mjs` validates both scripts fail-closed before emitting `dist/install` and `dist/link`).

1. **Preflight & platform detection (`preflight`, `detect_platform`)**: checks `curl`, `tar`, and `sha256sum`/`shasum`; maps `Darwin`/`Linux` → `darwin`/`linux` and `x86_64|amd64`/`arm64|aarch64` → `amd64`/`arm64`, failing cleanly on missing tools or unsupported platforms.
2. **Download & fail-closed SHA256 verification**: downloads `shll-${os}-${arch}.tar.gz` and `checksums.txt` into a temp directory (`trap 'rm -rf "$tmpdir"' EXIT`), looks up the expected 64-hex digest via portable `awk` (`length($1) == 64 && $1 ~ /^[0-9a-fA-F]+$/` — works identically in `mawk`, `gawk`, and BSD `awk`), computes actual SHA256 via `sha256sum` or `shasum -a 256`, and exits 1 on missing entry or mismatch before extracting.
3. **Atomic install into `<shll-home>`**: extracts `shll` (`chmod 755`), queries its version via anchored `sed` (`^[^0-9]*` so multi-digit majors such as `v10.2.3` extract intact as `10.2.3`), moves the binary into `<shll-home>/libexec/shll/<ver>/shll`, and replaces `current -> <ver>` and `bin/shll -> ../libexec/shll/current/shll` without dereferencing an existing directory symlink (`mv -fT` atomic rename on GNU/BusyBox, falling back to `ln -sfn` on BSD/macOS; falls back to `<shll-home>/bin/shll` if version parsing is empty).
4. **Fresh zsh `.zshrc` & `PATH` ordering (`ensure_path`)**: creates an empty `${ZDOTDIR:-$HOME}/.zshrc` if absent when `$SHELL` is `zsh` so `shll setup shell` can wire it; updates `PATH` in the current process keeping `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` ahead of `<shll-home>/bin` and appending existing standard user/Homebrew bin directories (`$HOME/.local/bin` and existing entries from `${SHLL_EXTRA_PATH-/opt/homebrew/bin:/usr/local/bin:/home/linuxbrew/.linuxbrew/bin}`) at the tail when absent so `shll update --setup` discovers already-installed agent CLIs from minimal-`PATH` shells.
5. **Flag forwarding & single-pass hand-off**: keeps dash-prefixed flags in order, prints `note: tool names are ignored — the toolkit installs as a whole` once to stderr if positional tool names were supplied, cleans up `$tmpdir`, and runs `exec "$shll_home/bin/shll" update --setup "$@"`.
6. **Host-link bootstrap (`scripts/link.sh`)**: requires at least one argument (exits `2` with `usage: curl -fsSL https://shll.ai/link | sh -s -- <peer-url> [flags...]`), augments `PATH` with user/Homebrew bin dirs, hands off to `exec xk hosts link "$@"` when `xk` is available, or downloads and SHA256-verifies `hexokit-{os}-{arch}.tar.gz` into `BOOTSTRAP_TMP` (with `EXIT`/`INT`/`TERM` cleanup traps) and execs `hexokit hosts link --bootstrap "$@"`.

## Test gate & CI

Gated by `.github/workflows/installer.yml` (runs on changes to `scripts/install.sh`, `scripts/link.sh`, `scripts/test-install-*.sh`, or the workflow):

- **`unit-tests` (`ubuntu-latest`, `macos-latest`)**:
  - `shellcheck -s sh -S warning scripts/install.sh scripts/link.sh scripts/test-install-rc.sh scripts/test-install-trust.sh` (Ubuntu)
  - `sh scripts/test-install-rc.sh` and `TEST_SH=dash sh scripts/test-install-rc.sh` — preflight, OS/arch mapping, unsupported arch rejection, `ensure_path` (`rk/shims` precedence, idempotency, existing standard user/Homebrew bin directory appending, default `SHLL_EXTRA_PATH` check) + real `bash`/`zsh` `rk/shims` ordering, `main "$@"` anchor.
  - `sh scripts/test-install-trust.sh` (and `dash`) — mock release archive SHA256 pass, fail-closed mismatch, missing checksum entry, atomic `SHLL_HOME` symlink layout, multi-digit `v10.2.3` version extraction, fresh `.zshrc` creation, flag forwarding to `shll update --setup`, ignored-tool-names notice.
- **`build-release-fixtures` (`ubuntu-latest`)**: cross-compiles the PR's `shll` binary (stamped `v99.0.0`) into `shll-{os}-{arch}.tar.gz` + `checksums.txt` and uploads them as an artifact so E2E jobs test the PR's own `shll` binary and `checksums.txt` via `SHLL_RELEASE_BASE_URL=file://...`.
- **`bootstrap-e2e` (`ubuntu-latest`, `macos-latest`)**: runs `scripts/install.sh --no-agent-setup` against the PR release fixtures without Homebrew and verifies a new interactive `zsh` resolves `/shll/bin/shll`, `/shll/bin/rk`, and `/shll/bin/tmux`, `tmux -V` reports `tmux 3.8a-hk*`, and `shll doctor` reports `shll-managed` and `hexokit_features: option-notify,no-target,no-pty`.
- **`debian12` (`container: debian:12`)**: non-root user with only `curl`, `tar`, `ca-certificates`, and `zsh` (no `sudo`, no Homebrew, no `tmux`) runs `sh /tmp/install.sh --no-agent-setup` against the PR release fixtures and verifies `shll`, `rk`, managed `/shll/bin/tmux`, `tmux 3.8a-hk*` (not apt `3.3a`), `shll version`, and `shll doctor` reporting `shll-managed` and `hexokit_features: option-notify,no-target,no-pty`.

## Design Decisions

### Single-pass `shll update --setup` hand-off without Homebrew

**Decision**: `scripts/install.sh` installs `shll` directly from GitHub Releases (SHA256-verified against `checksums.txt`) and finishes with `exec "$shll_home/bin/shll" update --setup "$@"`.
**Why**: Eliminates `sudo`, Linuxbrew/CLT bootstraps, and two-command redundant probing while keeping `main "$@"` intact for `site/build.mjs` and `hexokit-website`'s deploy guards.
**Rejected**: Bootstrapping Homebrew + sequential `shll install` and `shll update` (multi-minute fresh-host stalls and `sudo` failures on headless Linux).
*Introduced by*: 261216-tc6j-direct-github-release-installer

## Cross-references

- Single-pass target command: [`cli/update`](/cli/update.md).
- Release `checksums.txt` generation: [`ci/release-workflow`](/ci/release-workflow.md).
- `https://shll.ai` static site publishing & local script validation: [`ci/pages-plumbing`](/ci/pages-plumbing.md).
