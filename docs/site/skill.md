# shll skill

The agent skill bundle for **shll** — the meta-CLI that installs, updates, wires, and inspects the [HexoKit toolkit](https://hexokit.com/toolkit/) (`hexokit`, `rk-desktop`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`). shll is stateless and composes each tool's own CLI; it never replaces them.

## When to use shll

Reach for shll when the task spans the *whole toolkit* rather than one tool:

- Get a machine from bare to a fully installed, shell-wired toolkit.
- Upgrade everything, or check what an upgrade would bring.
- Ask "is the toolkit healthy?" or "which versions am I running?"
- Discover the toolkit: list the tools, read a tool's own skill bundle, or wire agent harnesses with toolkit context.

For a single tool's own operations (`wt` worktrees, `hop` jumping, `fab` workflows), drive that tool directly and load `shll skill <tool>` first.

## Capabilities map

One line each, keyed to the subcommand:

- `shll install` — install or repair the whole roster. Trust and install missing brew formulas, delegate the desktop app to `rk desktop install`, and run shell and agent setup. `--dry-run` previews and `--no-trust` skips trust.
- `shll update [tool...]` — refresh Homebrew metadata, self-upgrade brew-managed shll, install missing tools, and delegate updates for tools already present. Reruns `shll setup agent --yes` when a placement exists, so an update never prompts. `--dry-run` previews.
- `shll check-updates` — read-only "is anything outdated?" check: installed vs latest for shll + every tool. `--source released` (default, hexokit.com versions manifest with notify policy) or `--source github` (release tags); `--json` for the machine contract. Never updates.
- `shll uninstall` — remove the Homebrew-managed suite, including brew-managed shll, in one command. Requires confirmation or `--yes`. `--dry-run` previews. Quit the desktop app before removing it. On Linux, run `rk desktop uninstall` before removing the suite. On macOS, move `HexoKit.app` to the Trash.
- `shll changelog [tool[@old..new]...]` — GitHub release notes; no range = installed→latest ("what would an update bring?").
- `shll shell-init <shell>` — emit one eval-safe shell-init blob composing every installed tool's shell-init. Stdout is meant to be `eval`'d.
- `shll setup` — wire this machine: both halves (shell integration, then agent harnesses), idempotent. `--yes` forwards to the hexokit delegation.
- `shll setup shell [shell]` — append the `eval "$(shll shell-init …)"` line to your rc file (idempotent, sentinel-wrapped). `--print` / `--uninstall`.
- `shll setup agent` — place the `shll-toolkit` Agent Skill at the global skill paths (`~/.agents/skills/` for Codex/Cursor/OpenCode — always; `~/.claude/skills/` for Claude Code — only when the `claude` CLI is on PATH), then delegate HexoKit's dashboard hooks: `hexokit agent teardown` (when the installed hexokit has it), then `hexokit agent setup`. Idempotent (overwrite). `--print` / `--uninstall`.
- `shll skill [tool] [topic]` — bare: one-line glossary of installed tools. `shll skill <tool>`: that tool's full agent skill bundle (this page is `shll skill shll`). `shll skill <tool> <topic>`: one of that tool's topic pages, delegated to `<tool> skill <topic>` byte-for-byte. `shll skill <tool> topics`: list that tool's topic names, one per line (empty if it ships none).
- `shll version` — one paste-friendly version row per tool (for bug reports).
- `shll list` — the roster with install status, descriptions, repo links (`--json`).
- `shll doctor` — read-only health check: installed, runnable, trusted, shell-wired (`--json`; any FAIL → exit 1).
- `shll standards [name]` — read the toolkit's binding producer-facing CLI standards (`--json` list; `<name>` prints the doc).
- `shll telemetry status|enable|disable|flush` — anonymous usage telemetry for every tool on this machine. `status` (`--json`) prints whether it is on, the install ID and the exact body sent for each installed tool; it sends nothing. `flush` sends the uses the tools recorded today; the tools start it themselves in the background (`flush --detach`), so you rarely run it. `DO_NOT_TRACK=1` also turns recording and sending off.

## Composition patterns

- shll shells out to each tool's own CLI — it has no per-tool logic of its own. `shll update` calls `<tool> update`; `shll shell-init` concatenates `<tool> shell-init`; `shll skill <tool>` passes through `<tool> skill` byte-for-byte.
- shll shells out to `brew` for install/upgrade/trust, and to the public GitHub API (unauthenticated) for changelog notes.
- `shll setup agent` delegates HexoKit's hook wiring to `hexokit agent teardown` (when supported) and then `hexokit agent setup`; the per-tool CLIs keep working standalone.
- Update rechecks for missing tools after the self-upgrade and installs any still absent. rk-desktop uses the same platform and prerequisite checks as `shll install`.

## Output & exit-code contracts

- stdout is data, stderr is diagnostics. `--json` is available on `list`, `doctor`, `check-updates`, and the bare `standards` list.
- Exit codes follow the toolkit convention: `0` success, `1` operational failure, `2` usage error. Tool names passed to `install` or `uninstall` exit `1` with the whole-suite command to run.
- `shll shell-init` output is always eval-safe — safe to pipe straight into a live shell — regardless of which tools are installed.
- `shll doctor` is worst-check-wins: any FAIL → exit 1, so it is scriptable in CI.
- Fetch-degrading commands (`shll changelog`) still exit 0 when a release feed is unavailable.

## Gotchas

- **Two-step skill discovery.** `shll skill` alone is a *glossary* (one line per tool), not a dump of every bundle — call `shll skill <tool>` for the tool you actually need. Loading all bundles at once wastes context. A large-scope tool's core bundle lists topic pages; enumerate them with `shll skill <tool> topics` (one name per line, empty when the tool ships none) and reach one with `shll skill <tool> <topic>` (e.g. `shll skill rk display`), which fails with the tool's own unknown-topic error (its exit code and stderr propagated) when the topic is wrong.
- **`shll skill <tool>` needs the tool installed and recent.** A missing tool or a version that predates its `skill` subcommand prints a one-line notice to stderr and exits 1. Run `shll update <tool>` to install or upgrade it.
- **Homebrew ≥ 6.0.4 with tap trust.** The bootstrap records trust for shll and its tap dependencies. `shll install` trusts each missing formula before installing it.
- **shll is stateless.** Every invocation re-derives facts (installed versions, latest releases) live — there is no cache to clear or config to seed.
