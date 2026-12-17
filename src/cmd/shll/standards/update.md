# Standard: update

How every CLI in the [HexoKit toolkit](https://hexokit.com/toolkit/) upgrades itself in place. [shll](https://hexokit.com/shll/) owns direct binary downloads from GitHub Releases, SHA256 verification, atomic symlink swaps into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/`, and optional post-swap hooks (`hexokit update --post-swap`). Each sub-tool's standalone `<tool> update` delegates **up** to `shll update <tool>` when `shll` is present, so standalone upgrades share one download/verification/cleanup engine without duplicating it across tools.

This page is the **producer-facing standard**: what your tool's `update` and GitHub Releases must provide. The consumer side — `shll update`'s parallel probe/download pool, managed `tmux >= 3.8`, legacy Homebrew cleanup, and post-upgrade release digest — is shll's job.

Scope is the **seven direct CLI roster tools** — `hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop` (plus `rk-desktop`, delegated through `rk desktop update`, and `shll` itself).

This standard implements principle №7 of the [toolkit CLI principles](principles.md) (compose, don't reinvent — `<tool> update` delegates up to `shll update <tool>`), principle №6 (stateless, atomic swap — a failed download or checksum mismatch leaves the previous version intact), and principle №1 tightened to prompt-free execution.

## Invocation contract

`<tool> update` is uniform across the roster:

- **MUST expose an `update` subcommand** that continues to work standalone.
- **Delegate up to `shll update <tool>`** when `shll` is on `PATH` and the binary is shll-managed (under `shll/libexec` or `shll/bin`) or Homebrew-installed (so `shll` migrates it to direct installs). Stream stdio cleanly and return `shll`'s exit code.
- **Fallback for standalone Homebrew-only hosts:** when `shll` is **not** on `PATH` and `os.Executable()` symlink resolution shows `/Cellar/`, fall back to `brew upgrade sahil87/tap/<formula>` and run any tool-owned post-upgrade steps.
- **Degrade cleanly off-managed installs:** for a dev build or hand-placed binary outside `shll/` and `/Cellar/`, print a clear message (e.g. `"not installed via shll or Homebrew — upgrade it however you installed it"`) and exit `0`.

## Post-swap hooks (`PostUpdate`) & `--allow-major` session-cycle guard

Tools that own post-swap side effects (daemon restarts, companion legs) MUST expose a non-interactive post-swap hook rather than expecting `shll` to reimplement their internal lifecycle:

- **Example (`hexokit`):** `hexokit update --post-swap` runs post-swap side effects (launcher symlink check, daemon restart if running, desktop/code-server legs) without re-downloading the CLI binary.
- **Backward-compatible fallback:** `shll update` probes `<tool> update --help` for `--post-swap`; older `hexokit` binaries fall back to `hexokit daemon restart --if-running`.
- **Major-version & live `< 3.8` `tmux` session-cycling guard (`--allow-major`):** when `shll update` would upgrade `hexokit` across a major version boundary (`major(latest) > major(installed)`) or install managed `tmux >= 3.8` while live `< 3.8` tmux servers are running, `shll update` refuses prompt-free on stderr unless `--allow-major` is passed (never prompting interactively on stdin). With `--allow-major`, `shll` runs a best-effort pre-cycle mux snapshot, atomically swaps binaries, and spawns a detached (`Setsid: true`) helper (`shll _cycle-tmux`) that stops the HexoKit daemon (`hexokit daemon stop`) before killing `< 3.8` tmux servers, waits bounded for killed sockets to exit, and then restarts `hexokit daemon start --if-not-running` on managed `tmux >= 3.8`.

## Prompt-free, unconditionally

Whether invoked directly (`<tool> update`) or via `shll`'s post-swap hook (`hexokit update --post-swap`), upgrades run unattended and may be invoked from automated scripts or agent panes where stdin is a TTY or `/dev/null`:

- **MUST run to completion without any interactive prompt, in every environment — including when stdin is a TTY.** No confirmation question, no pager, no "press enter to continue".
- **The obligation covers wrapped subprocesses too.** Delegate with non-interactive flags/stdin as appropriate.
- **There is nothing to confirm.** Invoking `update` *is* the consent. A tool that wants a preview can offer `--dry-run`, never a prompt.

## Compatibility flag `--skip-brew-update`

Older `shll` releases pass `--skip-brew-update` when invoking `<tool> update`.

- **Keep `--skip-brew-update` accepted as a no-op** (and present in `<tool> update --help`) during the transition window so older `shll` binaries never fail with an unknown-flag error.
- When running the `/Cellar/` Homebrew fallback (when `shll` is absent), honor `--skip-brew-update` by skipping internal `brew update --quiet`.

## Exit codes

- **MUST exit `0` on success**, including **already-up-to-date** ("nothing to upgrade" is not a failure).
- **MUST exit non-zero only on genuine failure** — a failed delegation, broken fallback upgrade, or failed post-upgrade step.

## Brew-handling safety (fallback path)

When running the `/Cellar/` Homebrew fallback:

- **MUST NOT send `SIGKILL` to `brew` mid-transaction** (`unlink`/`link` interruption corrupts the keg).
- **MUST NOT impose a short hard timeout on `brew upgrade`**. Any bound SHOULD be generous and terminate gracefully via `SIGTERM` + grace.

## Release artifacts & `checksums.txt`

Direct installation verifies every download fail-closed before extracting or swapping:

- **Consistent naming & `v{semver}` tags.** Releases MUST be tagged `v{semver}` (e.g. `v1.4.2`) and publish `.tar.gz` archives for `darwin/amd64`, `darwin/arm64`, `linux/amd64`, and `linux/arm64` matching the tool's declared tarball pattern in `shll`'s roster.
- **MUST upload `checksums.txt`.** Each GitHub Release MUST include a `checksums.txt` asset generated with `LC_ALL=C sha256sum *.tar.gz > checksums.txt` alongside the platform tarballs. `shll` checks the GitHub Release API asset `digest` field first and falls back to `checksums.txt` (or `SHA256SUMS`) whenever API metadata is unavailable or rate-limited (`versions.json` fallback). Missing digests fail closed.

## Verifying conformance

Before shipping a change that touches `update` or release packaging:

- `<tool> update` delegates up to `shll update <tool>` when `shll` is on `PATH` and the install is shll- or brew-managed, falls back to Homebrew only under `/Cellar/` when `shll` is absent, and degrades clearly for dev builds.
- `<tool> update` exits `0` on success (including already up to date) and runs prompt-free in all environments.
- `<tool> update --help` retains `--skip-brew-update` as an accepted flag.
- Any post-swap side effects live behind a dedicated hook (`--post-swap`) rather than duplicating download logic.
- `.github/workflows/release.yml` tags `v{semver}`, builds all 4 `{os}-{arch}.tar.gz` tarballs, and uploads `checksums.txt`.
