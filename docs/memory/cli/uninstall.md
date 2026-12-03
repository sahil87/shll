---
type: memory
description: "`shll uninstall` — whole-suite removal in one Homebrew call, with name-based tri-state inventory, confirmation and dry-run, target-only verification, retained-keg diagnostics, and desktop, daemon, and shell cleanup guidance."
---
# cli/uninstall

`shll uninstall` removes the installed Homebrew-managed toolkit, including shll itself when installed through Homebrew. The command accepts `--yes` (`-y`) and `--dry-run`. Source: `src/cmd/shll/uninstall.go`, with inventory helpers in `src/cmd/shll/brew.go`.

## Inventory and removal order

Any positional argument, including a tool name or alias, prints `shll uninstall: tool names are no longer accepted — the toolkit is removed as a whole; run 'shll uninstall'` to stderr and exits 1 before any Homebrew call. Missing Homebrew also exits 1 with an install hint.

`installedTapFormulae(ctx, suiteFormulae())` reads the inventory. `suiteFormulae()` returns `sahil87/tap/shll` followed by the brew-managed entries in [Roster](/cli/commands.md#hardcoded-tool-roster). Each `brew list --formula --versions <formula>` call captures both streams and uses the exit status as a tri-state result:

- Exit 0 means installed, including untrusted kegs. `parseBrewVersion` selects the newest keg for the removal plan. An unknown version displays as `?`.
- Exit 1 means absent, including a probe for an untapped tap.
- A transport error or any other exit code stops removal with an inventory diagnostic and exit 1. The diagnostic includes Homebrew's captured stderr when available.

The plan lists installed roster formulas in reverse roster order and puts shll last when its formula is present. `brewUninstallArgv` builds one `brew uninstall <formula…>` command with fully qualified names for both the preview and the live run. Homebrew determines the actual dependency order. Missing roster entries are shown as `not installed`. An empty plan prints `Nothing to uninstall.` and exits 0.

## Preview, confirmation, and cleanup

`--dry-run` prints the formula count and one `toolkit` row containing the exact batch command, then exits 0. The live removal plan lists each target's name, formula, and version and prints the applicable cleanup commands before `Proceed? [y/N]`:

- If HexoKit is in the plan, `hexokit daemon stop` can stop its daemon before removal.
- If shll or a tool with shell-init is in the plan, `shll setup shell --uninstall` can remove shell integration before removal.

Cleanup commands are print-only. Desktop is managed separately and is skipped with guidance. Quit the app first. On Linux, run `rk desktop uninstall` while `rk` is available. On macOS, move `HexoKit.app` to the Trash.

`--yes` bypasses confirmation. Otherwise a non-interactive stdin is refused with exit 1. On a TTY, `confirmProceed` accepts `y` or `yes` case-insensitively after trimming whitespace. A declined or empty answer prints `Aborted — nothing was uninstalled.` and exits 0. The batch runs through the shared null-stdin [streamed child helper](/cli/update.md#null-stdin-streamed-children).

## Verification and exit status

After the batch returns a child exit code, `installedTapFormulae` re-probes only the formulas passed to `brew uninstall`. A transport error running the batch or an unreadable verification probe produces a diagnostic and exit 1.

- After a successful Homebrew exit, a target with a remaining keg prints `<name>: an older version is still installed — run 'brew uninstall --force <formula>'` to stderr. The summary counts only verified removals, and a retained keg makes the command exit 1.
- After a nonzero Homebrew exit, each target still present prints `<name>: still installed after brew uninstall failed` to stderr. The command exits 1.
- After a successful batch with every target verified absent, the command exits 0.

If verification finds the shll target absent, the farewell points to `curl -fsSL https://hexokit.com/install | sh` to reinstall. It also describes manual shell cleanup by deleting the current or legacy sentinel-wrapped block from the startup file. If shll remains installed or removal cannot be verified, the farewell is suppressed.

## Design Decisions

### Remove the suite in one Homebrew call

**Decision**: Pass all installed suite formulas to one `brew uninstall`, with shll last in argv.
**Why**: Homebrew resolves the removal order when all dependents are included in the call. A single-formula uninstall can be refused while shll depends on that formula.
**Rejected**: A per-tool loop with `--ignore-dependencies`, which can leave a broken dependency graph.
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

### Detect installed kegs by formula name

**Decision**: Use the per-formula presence probe for planning and verification. Tap ownership, foreign-tap namesakes, damaged receipts, and orphaned kegs from a removed tap are outside this contract.
**Why**: The probe sees untrusted kegs on Homebrew 6.0.4 and 7.0.19. Homebrew 6.0.4 can omit those kegs from inventory reads that include tap ownership. Homebrew itself can refuse removal of a foreign-tap namesake.
**Rejected**: Use `brew list --full-name` or `brew info --json=v2 --installed` to infer ownership and presence from a single inventory read.
*Introduced by*: 261202-sk03-shll-formula-suite-dependencies

## Tests

`src/cmd/shll/uninstall_test.go` covers the single streamed batch, dev builds, argument rejection before brew, the confirmation gate, cleanup hint placement, dry-run, untrusted and retained kegs, inventory and verification errors, and still-installed reporting after a failed batch. `TestUninstall_VerificationProbesOnlyRemovedTargets` pins the verification scope.
