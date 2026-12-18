# Project Context

## Overview

`shll` is a meta-CLI for the HexoKit toolkit. It composes operations across the tool roster so users have one entry point for managing the suite.

The name predates the HexoKit rebrand: it came from the toolkit's original landing domain, shll.ai, which is published directly from `shllai/shll-cli` (owning canonical `/install`, `/link`, `/versions.json`, and permanent redirect stubs to [hexokit.com](https://hexokit.com)). The docs site's repo is `shllai/hexokit-website` (`/home/sahil/code/shllai/hexokit-website`).

## Tech stack

- **Language**: Go (≥1.22), single-binary CLI
- **CLI framework**: [cobra](https://github.com/spf13/cobra) (subcommand routing, completion generation)
- **Process execution**: `os/exec` wrapped in `internal/proc` (per Constitution Principle I)
- **Build**: `justfile` → `scripts/` (per Constitution Principle VI), mirrors hop's layout
- **PR evidence** uses `just demo <name> [--before [<ref>]]`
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
├── scripts/              # build.sh, install-local.sh (dev build+copy), release.sh, demo.sh (PR evidence)
│                         # install.sh is the canonical curl|sh bootstrap at https://shll.ai/install
├── justfile              # one-line recipes delegating to scripts/
├── README.md
├── LICENSE
├── fab/                  # fab-kit project state
└── docs/                 # memory + specs
    └── demos/            # committed command lists for just demo
```

## PR evidence

Run `just demo <name> [--before [<ref>]]` with `go`, `git`, and `just` installed. Each `docs/demos/<name>.demo` file contains one shell command per line and supports blank lines and `#` comments. The recipe builds shll from the working tree with `go build` and stamps the version from `git describe`. With `--before`, it also builds the merge base with the change's base branch in a temporary detached worktree. Pass `--before <ref>` to use that commit for Before.

Each pass runs the same commands under `env -i` with a temporary `HOME`, `PATH=<rig>/bin:/usr/bin:/bin`, `NO_COLOR=1`, and stdin from `/dev/null`. Fake `brew` and roster-tool executables only print `fake <tool>: <args>`, so shll's calls to those tools leave the real installation alone.

The recipe writes `.demo/<name>-after.md` and, when produced, `.demo/<name>-before.md` in the gitignored `.demo/` directory. It lists the files and prints a paste-ready `### Before (<sha>)` and `### After (working tree)` Markdown block. Evidence consists of text transcripts and requires no recordings or attachment command.

| The diff… | Evidence |
|---|---|
| Changes CLI stdout, stderr, exit codes, or help | Add or reuse a command list and run `just demo <name> --before`. |
| Changes a standards document or the `shll standards` list | Run `just demo standards --before`. |
| Changes how `update`, `install`, `uninstall`, `doctor`, or `setup` calls `brew` or a roster tool | Run a demo to capture the `fake brew: …` and `fake <tool>: …` calls. For behavior that depends on real Homebrew state, use `No evidence: <reason>`, name the surface, and list the tests that verified it. |
| Changes the `scripts/install.sh` bootstrap | Use `No evidence: <reason>` because the bootstrap installs Homebrew and the suite. Cite the `scripts/test-install-*.sh` tests and any other validation performed. |
| Has no observable effect | Use `No evidence: <reason>` and describe the validation performed. |

## Subcommands (current scope)

| Command | Purpose |
|---------|---------|
| `shll install` | Install or repair the whole suite by installing missing roster tools, then run shell and agent setup |
| `shll uninstall` | Remove the installed Homebrew-managed roster and brew-managed shll in one brew call |
| `shll update` | Refresh brew metadata once, self-upgrade brew-managed shll after recording trust, install missing roster tools, and delegate upgrades for previously installed tools. Tool names can scope the run |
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

`shll update` snapshots selected tools before the run and rechecks missing tools after the shll self-upgrade. It shares roster classification, formula trust, and install operations with `shll install`. Brew-managed tools are installed first. A missing rk-desktop can be installed through `rk desktop install` when its platform and prerequisite checks pass.

Every brew-managed roster tool exposes an `update` subcommand. For each tool that was present at the start, shll **delegates to the tool's own `update`** and appends `--skip-brew-update` when the tool advertises it. This preserves the tool's post-upgrade steps, such as HexoKit's daemon restart. A brew-managed tool with no `update` subcommand falls back to `brew upgrade`. Per-tool update commands also work standalone.

## External commands shll invokes

- `brew update --quiet` (once per `shll update`)
- `brew info --json=v2 sahil87/tap/shll` (reads tap dependencies after the metadata refresh)
- `brew trust --help`, `brew trust --json=v1`, and `brew trust --formula <formula>` (capability, current trust state, and per-formula trust during update or install)
- `brew upgrade sahil87/tap/<formula>` (shll self-upgrade, and the fallback for a tool with no `update` subcommand)
- `brew install sahil87/tap/<formula>` (each missing brew-managed roster tool during update or install)
- `rk desktop status`, `rk desktop install`, and `rk desktop update` (delegated probe, install, and upgrade)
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
