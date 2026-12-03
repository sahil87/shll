# Workflows

Task-oriented walkthroughs for `shll`, the meta-CLI for the [HexoKit toolkit](https://hexokit.com/toolkit/). Each section starts from a goal and shows which `shll` command gets you there and what it actually does under the hood. For install paths and shell wiring, see [Install & shell wiring](install.md).

## Clean-machine bootstrap

From a fresh machine to a fully wired toolkit:

```sh
curl -fsSL https://hexokit.com/install | sh                              # bootstrap shll, then install + wire the whole toolkit
exec $SHELL                                                              # reload so the shell integration takes effect
```

The one-liner runs steps 1–5 for the whole toolkit. Reload the shell afterward. On Ubuntu or Debian images without curl, first run `sudo apt-get install -y curl`.

1. **Preflight.** The script probes git (on macOS via `xcode-select -p` — the `/usr/bin/git` CLT shim false-positives), curl, and on macOS tmux, reporting every problem at once with its fix command. Missing curl (or git on a Linux machine without Homebrew) is fatal; missing tmux on macOS only warns, with its install hint. On Linux without Homebrew it also checks Homebrew's prerequisites — on Debian/Ubuntu it installs the missing ones itself when sudo is passwordless, else prints one `sudo apt-get install -y …` line — and stops before Homebrew unless sudo is passwordless or `/home/linuxbrew/.linuxbrew` already exists and is yours, printing both ways out ([details](install.md#bootstrap-via-homebrew)).
2. **Homebrew bootstrap (only when brew is absent).** The official installer runs headlessly with `NONINTERACTIVE=1` — on macOS this installs the Command Line Tools via `softwareupdate`; on Linux the preflight has already guaranteed git. The script then uses the absolute brew path, evals `brew shellenv` in-process, and writes the shellenv line into your shell's startup file (`.zshenv` on Linux zsh, `.zprofile` on macOS zsh, `.bashrc`/`.bash_profile` for bash), above any shll or rk tmux-guard block, so brew and shll resolve in future shells without displacing rk's tmux shim. An existing Homebrew (≥ 6.0.4; on 6.0.0–6.0.3, `brew update` first) is used as-is and no bootstrap runs.
3. **Install or upgrade shll.** The script refreshes an existing tap before reading formula dependencies, or clones the tap on first use. It records trust for shll and its direct dependencies from the same tap, then installs or upgrades shll with auto-update disabled for that brew command.
4. **`shll install`** walks the roster (`hexokit`, `rk-desktop`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`) and, for each brew-managed tool you don't already have, runs `brew trust --formula sahil87/tap/<formula>` then `brew install` — so it owns trust for the seven brew tools. rk-desktop is not a brew formula: it delegates to `rk desktop install` (and skips with a note when `rk` is absent or the platform is unsupported — never a failure). Idempotent — re-running installs only what's still missing. Pass `--no-trust` to skip the trust step if you manage trust yourself; see the [tap-trust troubleshooting](install.md#tap-trust-troubleshooting). (Formula names are always tap-qualified `sahil87/tap/<formula>` — homebrew/core carries an **unrelated** `run-kit`, so a bare `brew install run-kit` installs the wrong software.)
5. **Machine wiring.** `shll install` ends by running the equivalent of `shll setup shell` — a single sentinel-wrapped eval block in your rc file, pure rc-wiring (trust is `shll install`'s job, not the shell half's; there is no `--trust-tap` flag) — and `shll setup agent --yes`. Both are best-effort and re-runnable later via [`shll setup`](install.md).
6. **`exec $SHELL`** reloads the shell so the eval line takes effect; `hop`, `wt`, and the rest are now live.

## Day-to-day: `shll update`

```sh
shll update
```

`shll update` installs missing roster tools and upgrades the ones already present. It checks the roster first, then runs these steps:

1. **Refresh Homebrew metadata.** shll runs `brew update --quiet` once and passes `--skip-brew-update` to delegated updates that advertise it. Older tools may still refresh Homebrew themselves.
2. **Upgrade brew-managed shll.** shll records trust for its formula and any untrusted tap dependencies before running `brew upgrade sahil87/tap/shll`.
3. **Install missing tools.** shll rechecks what was missing at the start, in case the self-upgrade installed a dependency. It records per-formula trust where supported and runs `brew install` for formulas still absent. It then delegates missing rk-desktop to `rk desktop install`, with a skip note when the platform is unsupported or its prerequisite is unavailable.
4. **Delegate upgrades for tools present at the start.** shll invokes each tool's own `update` so post-upgrade steps such as HexoKit's daemon restart still run. An installed rk-desktop uses `rk desktop update`. A Homebrew tool with no `update` subcommand uses `brew upgrade`.

A failed tool step contributes to exit 1 and the remaining steps still run. Progress streams to the terminal. After 30 seconds of silence, shll prints a still-waiting line to stderr and backs off between repeats.

Each action gets a `[N/M]` progress header. The summary reports how many succeeded or failed and how long the run took. The **What changed** digest lists new installations with known versions and release notes for version upgrades.

Preview with read-only probes:

```sh
shll update --dry-run
```

The preview lists the shll self step when applicable, then installs, then delegated updates. It includes all tools that are currently missing, including any that the self-upgrade may supply. An unsupported rk-desktop gets the same skip note in preview and live runs.

Scope the run with `shll update hop wt` to install or upgrade those tools, or use `shll update shll` for just the Homebrew-managed self-upgrade.

## Composing shell-init

```sh
eval "$(shll shell-init zsh)"
```

`shll shell-init <shell>` concatenates the `shell-init` output of every installed shll tool, in roster order, into a single blob — replacing what would otherwise be one eval line per tool. (You normally don't run this by hand; [`shll setup shell`](install.md#shll-setup-shell--wire-the-rc-file-recommended) writes the eval line for you.)

The composition is **eval-safe by construction**, which matters because the output is fed straight to `eval`:

- A tool that isn't installed (binary not on `PATH`) is **silently omitted** — no error, no partial output.
- A tool whose `shell-init` errors has its output **dropped**; the error note goes to stderr only, never into the eval'd stdout.
- `shll` injects only `#`-prefixed comment separators (`# ── <tool> ──`) between blocks — shell no-ops, never executable code or color escapes.

So `eval "$(shll shell-init zsh)"` is safe even when `shll` exits non-zero or a sub-tool is broken: at worst you get a shell with one fewer integration loaded, never a parse error. The order is deterministic (roster order), so a composed blob reads the same way every time.

## Version dump for bug reports

```sh
$ shll version
shll        v0.0.5
hexokit     v1.5.3
rk-desktop  not installed
fab-kit     v1.9.4
gig         v0.2.0
wt          v0.0.5
idea        v0.0.2
tu          v0.4.13
hop         v0.1.5
```

One column-aligned row for `shll` itself plus each roster tool — plain text, no colors, designed to paste cleanly into a Slack thread or GitHub issue. An uninstalled tool renders as `not installed`. Each tool's version probe has a 2-second timeout (`<tool> --version`; rk-desktop probes `rk desktop status` instead), so one hung tool can't block the dump (a timeout also shows as `not installed`); worst case the whole table finishes in well under 15 seconds even if every tool hangs.

## The composition model

`shll` has no state, no database, and no special knowledge of the tools it wraps. Every subcommand is a thin coordinator over the per-tool CLIs and `brew`:

| `shll` command | What it actually runs |
|----------------|------------------------|
| `shll install` | `brew trust --formula sahil87/tap/<formula>` then `brew install sahil87/tap/<formula>` per missing brew-managed tool (`--no-trust` skips the trust step); `rk desktop install` for rk-desktop |
| `shll update` | `brew update --quiet` once, brew-managed self-upgrade, shared install steps for missing tools, then delegated `update` for tools present at the start |
| `shll shell-init zsh` | concatenates the stdout of each installed tool's `<tool> shell-init zsh` |
| `shll version` | invokes `<tool> --version` per tool (`rk desktop status` for rk-desktop), formats as a table |

This is Constitution Principle IV — **Composition, Not Replacement**: `hop update`, `wt shell-init`, etc. continue to work standalone. `shll`'s only job is to fan out, collect output, and degrade gracefully when a tool is missing.

## See also

- [Install & shell wiring](install.md) — every install path and the full `shll setup shell` rc-wiring contract.
- [hexokit.com/shll/commands](https://hexokit.com/shll/commands/) — the always-current command reference.
