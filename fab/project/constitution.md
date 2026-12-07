# shll Constitution

## Core Principles

### I. Security First
All process execution MUST use `exec.CommandContext` with explicit argument slices — never shell strings or `exec.Command` without a context/timeout. Subprocess invocation SHALL route through an `internal/proc` package (mirroring hop) rather than calling `os/exec` directly from command code. Shell injection is a show-stopper. This is non-negotiable.

### II. No Database, No State
shll is stateless. Every invocation re-derives information at request time — installed versions from `brew list`, latest versions from `brew info`, shell-init output from each sub-tool's own `shell-init`/`shell-setup` command. shll SHALL NOT cache, persist, or otherwise carry state between invocations.

One carve-out: anonymous usage telemetry. The shared sender (`src/telemetry`, a Go module of its own that every toolkit tool imports) keeps the machine's install ID and opt-out in `$HOME/.config/shll/telemetry.json`, and the uses the tools record and its send markers under `$XDG_STATE_HOME/shll/telemetry/`. No shll command reads these files to decide what it does; only `shll telemetry` shows, changes and uploads them. The carve-out covers telemetry alone and SHALL NOT be widened to cache anything a command can re-derive.

The sender starts `shll telemetry flush` in the background after a tool records a use, by way of `shll telemetry flush --detach`, which restarts shll detached through `proc.StartDetached`. That upload is the one process this repo starts without a deadline of the caller's (Principle I): it is started detached from an explicit argument slice, with no shell and no output, and it bounds itself.

### III. Wrap, Don't Reinvent
- For Homebrew operations, shell out to `brew` — do not parse formula files or query the Homebrew API directly.
- For shell-init composition, invoke each sub-tool's existing `shell-init` / `shell-setup` subcommand and concatenate the output. shll SHALL NOT duplicate or rewrite per-tool shell logic.
- For version reporting, invoke `<tool> --version` (or equivalent) per sub-tool. shll SHALL NOT hardcode versions or read binaries directly.

### IV. Composition, Not Replacement
shll exists alongside per-tool CLIs, not as a replacement. Per-tool commands (`hop update`, `wt shell-setup`, etc.) MUST continue to work standalone. shll's job is to compose them — calling them as subprocesses, not absorbing their logic.

### V. Graceful Degradation
The toolkit is installed and removed as a whole. `shll install` installs every missing roster tool, subject to platform and prerequisite checks, and repairs an incomplete suite. `shll uninstall` removes the Homebrew-managed suite, including shll itself when Homebrew manages it.

`shll update` MUST install a missing roster tool, subject to the same platform and prerequisite checks as `shll install`, instead of skipping it. `shll shell-init` omits init for missing tools and MUST always produce eval-safe output regardless of which sub-tools are present. `shll version` reports `not installed` for missing tools.

### VI. Thin Justfile, Fab-Kit Build Pattern
The build system MUST mirror fab-kit's structure: `justfile` recipes are one-liners that delegate to `scripts/`. Logic, loops, and conditionals belong in shell scripts — the justfile is an index, not an implementation. Releases SHALL be cut by tagging `v*`, with a GitHub Actions workflow that builds cross-platform binaries, publishes a GitHub Release, and updates `homebrew-tap`. Local development uses `just build` and `just install` to populate a local cache.

### VII. Minimal Surface Area
shll is a meta-tool, not a toolkit unto itself. New top-level subcommands require explicit justification in the change's intake — "could this be a flag on an existing subcommand, or does this belong in a per-tool CLI instead?" must be answered before adding one. The current scope is `update`, `shell-init`, `version` — additions raise the bar.

## Additional Constraints

### Test Integrity
Tests MUST conform to the implementation spec — never the other way around. When tests fail, the fix SHALL either (a) update the tests to match the spec, or (b) update the implementation to match the spec. Modifying implementation code solely to accommodate test fixtures or test infrastructure is prohibited. Specs are the source of truth; tests verify conformance to specs.

### Cross-Platform Behavior
Platform-specific code MUST be isolated behind a small abstraction. The binary SHALL build and run on darwin-arm64, darwin-amd64, linux-arm64, and linux-amd64. Windows is not supported.

### Tool Roster Source of Truth
The list of sub-tools shll knows about is hardcoded in shll's source. Adding a new tool to the HexoKit toolkit requires a shll release. shll SHALL NOT discover tools dynamically from `brew tap` or any other runtime source — the explicit, versioned list is the contract.

### Toolkit Standards

This repo publishes and MUST itself conform to the HexoKit toolkit's binding, producer-facing standards — CLI design principles plus mechanical contracts (machine-readable help output, README/docs-site structure, and others over time), canonically authored in this repo's own `docs/site/standards/` tree and rendered on https://hexokit.com. Before changing the CLI surface, help output, `README.md`, or `docs/site/`, the change MUST be checked against the standards governing that surface by reading the relevant file(s) directly under `docs/site/standards/`. Standards added or revised there bind this repo without further amendment to this constitution.

## Governance

**Version**: 1.5.1 | **Ratified**: 2026-05-09 | **Last Amended**: 2026-12-07
