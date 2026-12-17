---
type: memory
description: "`shll uninstall` — Brew-free removal of direct-installed tools (`libexec/` + `bin/` + managed `tmux` + `shll`), combined with legacy `sahil87/tap/*` Homebrew formula cleanup when `brew` is present, confirmation/dry-run, and cleanup guidance."
---
# cli/uninstall

`shll uninstall` removes the HexoKit toolkit as a whole, including direct-installed roster tools, managed `tmux` (when installed under `<shll-home>`), `shll` itself, and any remaining legacy `sahil87/tap/*` Homebrew formulas when `brew` is present. Accepts `--yes` (`-y`) and `--dry-run`.

Source: `src/cmd/shll/uninstall.go`, removal helpers in `src/internal/releases/layout.go`, and legacy Homebrew inventory helpers in `src/cmd/shll/brew.go`.

## Inventory and removal order

- Positional arguments fail before any probe with `shll uninstall: tool names are no longer accepted — the toolkit is removed as a whole; run 'shll uninstall'` (`errSilent`, exit 1).
- Resolves `<shll-home>` via `releases.ManagedHome()`. Collects direct targets (`collectDirectUninstallTargets`) in reverse `Roster` order, followed by managed `tmux`, followed by `shll` itself (checking both `libexec/<tool>` and `<home>/bin/shll`).
- Queries `installedTapFormulae(ctx, suiteFormulae())`, which runs a single quiet `checkLegacyBrewTap(ctx)` (`brew tap` via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1`) before any per-formula probe: absent `brew` (`proc.ErrNotFound`) or an untapped `sahil87/tap` returns an empty inventory with zero `brew list` calls; when `sahil87/tap` is tapped, collects remaining `sahil87/tap/*` formulas in reverse roster order with `shllFormula` last. Unreadable Homebrew inventory (`brew tap` or `brew list` failure) aborts before any removal (`errSilent`, exit 1). (371o)
- `rk-desktop` is skipped with separate guidance (`Quit the desktop app first. On Linux, run 'rk desktop uninstall' before removing the suite. On macOS, move HexoKit.app to the Trash.`).
- When zero direct or Homebrew targets exist, prints `Nothing to uninstall.` and exits 0.

## Preview, confirmation, execution & verification

- `--dry-run` prints the removal preview (`remove <libexec>/<tool>` rows for direct targets and `brew uninstall <formulas...>` when Homebrew targets exist) and exits 0 without prompting or deleting.
- Live runs print `The following will be uninstalled:`, optional pre-removal hints (`hexokit daemon stop`, `shll setup shell --uninstall`), and `Proceed? [y/N] ` unless `--yes` is set (non-TTY stdin without `--yes` refuses with exit 1; declined answers print `Aborted — nothing was uninstalled.` and exit 0).
- Direct targets are removed via `releases.RemoveManagedTool` (removing only `bin/` symlinks targeting `libexec/<tool>/`, then `libexec/<tool>/`, plus any regular-file bootstrap `bin/shll`), followed by `releases.RemoveEmptyManagedDirs`.
- Legacy Homebrew targets (when present) run in one `brew uninstall <formulas...>` call (with `HOMEBREW_NO_AUTO_UPDATE=1`) and are verified afterward via `installedTapFormulae` (reporting retained kegs or failures to stderr). (371o)
- On success, prints `printSummaryTail` and, when `shll` was removed, prints the reinstall command (`curl -fsSL https://shll.ai/install | sh`) and manual rc-block removal instructions.

## Cross-references

- Layout removal helpers: [`internal/releases`](/internal/releases.md).
- Roster order and `suiteFormulae`: [`cli/commands`](/cli/commands.md).
- Reinstall bootstrap: [`ci/install-bootstrap`](/ci/install-bootstrap.md).
