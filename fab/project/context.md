# Project Context

## Overview

`shll` is a meta-CLI for the HexoKit toolkit. It composes operations across the tool roster so users have one entry point for managing the suite.

The name predates the HexoKit rebrand: it came from the toolkit's original landing domain, shll.ai, which is now a permanent redirect host for [hexokit.com](https://hexokit.com). The site's repo is `sahil87/hexokit-site` (`/home/sahil/code/sahil87/hexokit-site`); `sahil87/shll.ai` holds only the redirect stub.

## Tech stack

- **Language**: Go (≥1.22), single-binary CLI
- **CLI framework**: [cobra](https://github.com/spf13/cobra) (subcommand routing, completion generation)
- **Process execution**: `os/exec` wrapped in `internal/proc` (per Constitution Principle I)
- **Build**: `justfile` → `scripts/` (per Constitution Principle VI), mirrors hop's layout
- **Distribution**: Homebrew tap at [`sahil87/homebrew-tap`](https://github.com/sahil87/homebrew-tap), formula `shll`
- **CI**: GitHub Actions cross-compile + release on `v*` tags, auto-PRs the formula bump to the tap

## Repo shape

Mirrors `hop`:

```
shll/
├── src/
│   ├── go.mod
│   ├── cmd/shll/         # cobra entry + subcommand files (main.go, update.go, shell_init.go, version.go)
│   └── internal/
│       └── proc/         # subprocess wrapper (Run, RunForeground, ErrNotFound)
├── scripts/              # build.sh, install-local.sh (dev build+copy), release.sh; install.sh = curl|sh bootstrap served at hexokit.com/install (shll.ai/install is a byte copy)
├── justfile              # one-line recipes delegating to scripts/
├── README.md
├── LICENSE
├── fab/                  # fab-kit project state
└── docs/                 # memory + specs
```

## Subcommands (current scope)

| Command | Purpose |
|---------|---------|
| `shll install` | Install or repair the whole suite by installing missing roster tools, then run shell and agent setup |
| `shll uninstall` | Remove the installed Homebrew-managed roster and brew-managed shll in one brew call |
| `shll update` | Refresh brew metadata once, record missing trust for shll and its formula's tap dependencies before self-upgrading, then delegate to installed tools' `update` commands. Tool names can scope an update |
| `shll shell-init <shell>` | Concatenate the shell-init output of all shll tools that expose one (today: `hexokit shell-init`, `wt shell-init`, `tu shell-init`, `hop shell-init`) |
| `shll version` | Print versions of `shll` itself and every installed shll tool |

## Tool roster (hardcoded, see Constitution III)

| Tool | Brew formula | Has `update`? | Has `shell-init`/`shell-setup`? |
|------|--------------|---------------|---------------------------------|
| `hexokit` (`rk`) | `sahil87/tap/hexokit` | yes | yes (`shell-init`) |
| `rk-desktop` | — | `rk desktop update` | no |
| `fab-kit` | `sahil87/tap/fab-kit` | yes | no |
| `gig` | `sahil87/tap/gig` | yes | no |
| `wt` | `sahil87/tap/wt` | yes | yes (`shell-init`) |
| `idea` | `sahil87/tap/idea` | yes | no |
| `tu` | `sahil87/tap/tu` | yes | yes (`shell-init`) |
| `hop` | `sahil87/tap/hop` | yes | yes (`shell-init`) |

The shll formula is the suite bundle in the second release of the dependency rollout. A tool formula must never depend on `sahil87/tap/shll`: HexoKit calls shll at runtime, and shll's suite dependency on HexoKit would make that formula edge cyclic. `rk-desktop` is managed through `rk desktop install` and `rk desktop update`.

Every brew-managed tool exposes an `update` subcommand. `shll update` upgrades each installed tool by **delegating to that tool's own `update`** (appending `--skip-brew-update` when the tool advertises it) rather than calling `brew upgrade <formula>` directly — this preserves each tool's post-upgrade side effects, e.g. rk's daemon restart (Constitution Principle IV). A tool with no `update` subcommand would fall back to `brew upgrade`. Per-tool `update` commands continue to work standalone (Constitution Principle IV) — `shll update` does not deprecate them.

## External commands shll invokes

- `brew update --quiet` (once per `shll update`)
- `brew info --json=v2 sahil87/tap/shll` (reads tap dependencies after the metadata refresh)
- `brew trust --help`, `brew trust --json=v1`, and `brew trust --formula <formula>` (capability, current trust state, and per-formula trust)
- `brew upgrade sahil87/tap/<formula>` (shll self-upgrade, and the fallback for a tool with no `update` subcommand)
- `brew install sahil87/tap/<formula>` (each missing brew-managed roster tool)
- `brew uninstall <formula…>` (the installed suite in one call)
- `brew list --formula --versions sahil87/tap/<formula>` (or `command -v <tool>` for presence check)
- `<tool> update --help` (capability probe — checks for the `--skip-brew-update` substring)
- `<tool> update [--skip-brew-update]` (delegated per-tool upgrade in `shll update`)
- `<tool> shell-init <shell>` (for shell-init composition)
- `<tool> --version` (for version reporting)

All routed through `internal/proc`.

## Conventions inherited from hop

- Subprocess wrapper in `internal/proc` with `Run`, `RunForeground`, `ErrNotFound`
- Cobra root in `cmd/shll/root.go`; one file per subcommand
- `version` variable injected via `-ldflags` at build time
- `errSilent` sentinel for cases where cobra should not double-print an error message
- Test files alongside source (`update_test.go`, `shell_init_test.go`)
