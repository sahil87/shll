# Plan: Fallback PATH Augmentation for Agent Setup and Skill Refresh

**Change**: 261217-4k7f-agent-setup-fallback-path
**Intake**: `intake.md`

## Requirements

### internal/proc: Environment-aware Run and RunForeground helpers

#### R1: Symmetric `RunEnv` and `RunForegroundEnv` wrappers
`src/internal/proc/proc.go` SHALL expose `RunEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error)` and `RunForegroundEnv(ctx context.Context, env []string, name string, args ...string) (int, error)` that populate `Request.Env` on `TransportCapture` and `TransportForeground` respectively. `Run` and `RunForeground` SHALL delegate to them with `nil` env, preserving existing behavior and Constitution I (`os/exec` isolated in `internal/proc`).

- **GIVEN** a caller invoking `proc.RunEnv(ctx, []string{"PATH=/a:/b"}, "hexokit", "agent", "--help")` or `proc.RunForegroundEnv(ctx, []string{"PATH=/a:/b"}, "hexokit", "agent", "setup", "--yes")`
- **WHEN** the request passes through `proc.Runner`
- **THEN** `Request.Env` carries `[]string{"PATH=/a:/b"}` with `TransportCapture` / `TransportForeground`, and `defaultRunner` appends `Request.Env` to `os.Environ()` on the child process
- **AND** `proc.Run` / `proc.RunForeground` pass `Request.Env == nil` unchanged.

### cli/setup: Fallback PATH augmentation for `shll setup agent` and `refreshPlacedAgentSkills`

#### R2: Deterministic, precedence-preserving fallback PATH builder
`src/cmd/shll/agent_setup.go` SHALL provide a pure `buildAgentSetupPath(env func(string) string) string` helper that augments `env("PATH")` with:
1. **Managed toolkit dirs ahead without reordering existing entries**: `${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims` and `releases.BinDir(managedHome)` (from `releases.ManagedHomeWithEnv(env)`), only when each exists as a directory on disk and is not already present in `PATH` (compared via `filepath.Clean`). When neither is present, prepend `[rk/shims, shll/bin]` ahead of existing entries; when only `rk/shims` is present at index `k`, insert `shll/bin` at `k+1`; when only `shll/bin` is present at index `k`, insert `rk/shims` at `k`; when both are already present, leave all existing entries untouched in their original order.
2. **Existing standard user/Homebrew fallback bin dirs appended at the end**: `$HOME/.local/bin` (when `$HOME` is non-empty), `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin` (in that exact order; system fallback dirs declared in a package-level var `agentFallbackSystemBinDirs` for deterministic test substitution). Only existing directories not already present in the resulting `PATH` (compared via `filepath.Clean`) SHALL be appended.

- **GIVEN** a minimal `PATH` such as `/usr/bin:/bin` where `shll/bin`, `$HOME/.local/bin`, and `/opt/homebrew/bin` exist on disk while `/home/linuxbrew/.linuxbrew/bin` does not
- **WHEN** `buildAgentSetupPath(env)` runs
- **THEN** the returned `PATH` places `shll/bin` (preceded by `rk/shims` if it exists) first, followed by `/usr/bin:/bin` in original order, followed by `$HOME/.local/bin` and `/opt/homebrew/bin`
- **AND** non-existent fallback directories are omitted.

- **GIVEN** a user `PATH` such as `/custom/a:/opt/homebrew/bin:/usr/local/bin/:/usr/bin` where `/opt/homebrew/bin` and `/usr/local/bin` already appear
- **WHEN** `buildAgentSetupPath(env)` runs
- **THEN** `/custom/a`, `/opt/homebrew/bin`, `/usr/local/bin/`, and `/usr/bin` keep their exact original relative order with no duplicates appended.

#### R3: Scoped PATH application and child-env forwarding in `runAgentSetup` and `refreshPlacedAgentSkills`
Before probing `proc.LookPath("claude")` (`resolveInstallTargets`) and before delegating to `hexokit agent --help`, `hexokit agent teardown`, `hexokit agent setup`, or `shll setup agent --yes` (`refreshPlacedAgentSkills`), `src/cmd/shll/agent_setup.go` SHALL:
1. Temporarily set the process `PATH` to `buildAgentSetupPath(env)` via a `defer`-restored helper (`applyAgentSetupPath`) so `proc.LookPath("claude")` and `exec.CommandContext` binary lookup resolve CLIs in the augmented `PATH` without leaking process environment mutations after the function returns.
2. Explicitly pass `[]string{"PATH=" + agentPath}` (when non-empty) via `proc.RunEnv` / `proc.RunForegroundEnv` to `hexokitSupportsAgentTeardown`, `delegateHexokitAgentTeardown`, `delegateHexokitAgentSetup`, and `refreshPlacedAgentSkills`.

- **GIVEN** `runAgentSetup` invoked under a minimal `PATH` (e.g. `/usr/bin:/bin`) where an executable `claude` exists only in `$HOME/.local/bin` or a system fallback dir
- **WHEN** `runAgentSetup` executes in install or `--print` mode
- **THEN** `proc.LookPath("claude")` succeeds so `~/.claude/skills/shll-toolkit/SKILL.md` is included in install targets
- **AND** in install mode, `hexokit agent --help`, `hexokit agent teardown`, and `hexokit agent setup` each receive `PATH=<augmented>` in `Request.Env`
- **AND** `os.Getenv("PATH")` is restored to its prior value before `runAgentSetup` returns.

- **GIVEN** a placed agent skill and `refreshPlacedAgentSkills` invoked under a minimal `PATH`
- **WHEN** `refreshPlacedAgentSkills` spawns `shll setup agent --yes`
- **THEN** the child `Request.Env` includes `PATH=<augmented>` with `rk/shims` + `shll/bin` ahead, existing `PATH` entries preserved, and existing fallback dirs appended
- **AND** `os.Getenv("PATH")` is restored before `refreshPlacedAgentSkills` returns.

#### R4: Unit test coverage for minimal-PATH discovery, precedence, and env forwarding
Unit tests in `src/cmd/shll/agent_setup_test.go` and `src/internal/proc/proc_test.go` SHALL verify:
1. `proc.RunEnv` and `proc.RunForegroundEnv` forward `Request.Env`.
2. `buildAgentSetupPath` handles minimal `PATH`, non-existent dirs, duplicate/trailing-slash entries without reordering, all four `rk/shims` + `shll/bin` presence combinations, and the default `agentFallbackSystemBinDirs` contents.
3. Real `proc.LookPath` under a minimal `PATH` discovers `claude` in `$HOME/.local/bin` and in a simulated system fallback dir, places both skills, forwards the augmented `PATH` to all `hexokit` calls, and restores process `PATH`.
4. `refreshPlacedAgentSkills` forwards the augmented `PATH` to the `shll setup agent --yes` subprocess without reordering existing `PATH` entries.

- **GIVEN** the test suite executed via `go test ./...` under `src/`
- **WHEN** unit tests run on any Linux or macOS host (regardless of which real Homebrew directories exist on the host)
- **THEN** every new and existing test passes deterministically with zero external-filesystem flakiness.

### Design Decisions

#### Scoped process PATH restore plus explicit `Request.Env` forwarding
**Decision**: Apply the augmented `PATH` via both a `defer`-restored `os.Setenv("PATH", ...)` (`applyAgentSetupPath`) and explicit `[]string{"PATH=" + agentPath}` via `proc.RunEnv` / `proc.RunForegroundEnv`.
**Why**: `proc.LookPath("claude")` and Go's `exec.CommandContext` binary lookup both consult the parent process's `os.Getenv("PATH")` (the latter before `cmd.Env` is applied), while explicit `Request.Env` ensures every delegated child inherits the augmented `PATH` and makes subprocess `PATH` directly assertable through `fakeRunner` without mutating global state permanently. Keeping `proc.LookPath` as the probe also preserves every existing `forceClaudeGate` test unchanged.
**Rejected**: Replacing `proc.LookPath` with a custom directory walk (would bypass `forceClaudeGate` in existing tests and duplicate `exec.LookPath` executable-bit rules); passing `Request.Env` alone without parent `PATH` application (would leave `proc.LookPath("claude")` and `exec.CommandContext("hexokit", ...)` blind to fallback dirs under minimal `PATH`).
*Introduced by*: 261217-4k7f-agent-setup-fallback-path

#### Package-level `agentFallbackSystemBinDirs` var for standard fallback prefixes
**Decision**: Declare `agentFallbackSystemBinDirs = []string{"/opt/homebrew/bin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin"}` as a package-level var alongside `$HOME/.local/bin`.
**Why**: `shll` is direct-installed under `~/.local/share/shll/bin`, so `os.Executable()` cannot derive where third-party agent CLIs (`claude`, etc.) live. A package-level var (mirroring `osGoos` in `shell_setup.go`) names the constants per `code-quality.md` and gives unit tests a clean `t.Cleanup`-restored seam so tests never depend on host `/opt/homebrew/bin` or `/home/linuxbrew/.linuxbrew/bin` state.
**Rejected**: Deriving prefixes from `os.Executable()` (returns `shll/bin`, never finds Homebrew-installed agent CLIs); unswappable constants (makes system-fallback unit tests host-dependent).
*Introduced by*: 261217-4k7f-agent-setup-fallback-path

## Tasks

### Phase 1: Subprocess Env Helpers

- [x] T001 Add `RunEnv` and `RunForegroundEnv` wrappers (with `Run` and `RunForeground` delegating with `nil` env) in `src/internal/proc/proc.go` and unit tests in `src/internal/proc/proc_test.go` <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Implement `agentFallbackSystemBinDirs`, `isExistingDir`, `agentRkShimsDir`, `buildAgentSetupPath`, `applyAgentSetupPath`, and `agentPathEnv` in `src/cmd/shll/agent_setup.go` <!-- R2 -->
- [x] T003 Wire scoped `PATH` application and explicit `PATH` `Request.Env` forwarding across `runAgentSetup`, `runAgentInstall`, `runAgentUninstall`, `hexokitSupportsAgentTeardown`, `delegateHexokitAgentTeardown`, `delegateHexokitAgentSetup`, and `refreshPlacedAgentSkills` in `src/cmd/shll/agent_setup.go` <!-- R3 -->

### Phase 3: Verification & Unit Tests

- [x] T004 Add unit tests in `src/cmd/shll/agent_setup_test.go` verifying `buildAgentSetupPath` ordering/dedup/non-reordering/default dirs, minimal-`PATH` `runAgentSetup` real `proc.LookPath` CLI discovery + `hexokit` delegation env + `PATH` restoration, and `refreshPlacedAgentSkills` env forwarding, then run `go test ./...` <!-- R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/proc/proc.go` exports `RunEnv` and `RunForegroundEnv` passing `env` through `Request.Env` on `TransportCapture` and `TransportForeground`, and `Run`/`RunForeground` delegate to them with `nil` env
- [x] A-002 R2: `buildAgentSetupPath` appends existing missing fallback dirs in exact order (`$HOME/.local/bin`, `/opt/homebrew/bin`, `/usr/local/bin`, `/home/linuxbrew/.linuxbrew/bin`) while omitting non-existent directories
- [x] A-003 R2: `buildAgentSetupPath` keeps existing `rk/shims` ahead of `shll/bin` and both ahead of user `PATH` entries when missing, without reordering any existing `PATH` entries
- [x] A-004 R3: `runAgentSetup` applies the augmented `PATH` before `resolveInstallTargets` (`proc.LookPath("claude")`) and passes `PATH=<augmented>` via `proc.RunEnv` / `proc.RunForegroundEnv` to `hexokit agent --help`, `hexokit agent teardown`, and `hexokit agent setup`, restoring process `PATH` before return
- [x] A-005 R3: `refreshPlacedAgentSkills` applies the augmented `PATH` and passes `PATH=<augmented>` via `proc.RunForegroundEnv` to the spawned `shll setup agent --yes` subprocess, restoring process `PATH` before return

### Behavioral Correctness

- [x] A-006 R2: Fallback dirs already present in `PATH` (including trailing-slash variants) are deduplicated via `filepath.Clean` and retain their original position without reordering existing user `PATH` entries
- [x] A-007 R3: Existing `forceClaudeGate`-based tests and `--print` / `--uninstall` / install behaviors continue to pass without regression, and `--print` under minimal `PATH` reflects the augmented `PATH` gate

### Scenario Coverage

- [x] A-008 R4: Unit tests verify real `proc.LookPath` discovers an executable `claude` in `$HOME/.local/bin` and in a simulated system fallback dir when `PATH` is minimal, placing `~/.claude/skills/shll-toolkit/SKILL.md` and forwarding augmented `PATH` to all `hexokit` calls
- [x] A-009 R4: Unit tests verify `refreshPlacedAgentSkills` under minimal `PATH` forwards augmented `PATH` with `rk/shims`/`shll/bin` ahead, existing entries preserved in order, and existing fallback dirs appended

### Edge Cases & Error Handling

- [x] A-010 R2: Empty `$HOME`, empty `PATH`, trailing-slash duplicates, and non-existent fallback/managed directories are handled cleanly without empty `PATH` segments or panics
- [x] A-011 R3: Process `PATH` is restored (including unsetting `PATH` when it was originally unset) even when `runAgentSetup` or `refreshPlacedAgentSkills` exits early or errors

### Code Quality

- [x] A-012 Pattern consistency & Constitution I: All subprocess calls route through `internal/proc` (zero `os/exec` imports outside `src/internal/proc`), fallback dir constants are named (no magic strings), and functions stay focused and idiomatic

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Append existing missing dirs from `[$HOME/.local/bin, /opt/homebrew/bin, /usr/local/bin, /home/linuxbrew/.linuxbrew/bin]` after user `PATH` | Explicitly specified in intake; only existing directories are added and duplicates (`filepath.Clean`) are skipped | S:95 R:95 A:95 D:95 |
| 2 | Certain | Keep `rk/shims` ahead of `shll/bin` and both ahead of user `PATH` when missing, without reordering existing entries | Matches intake ordering invariant and `shell_init.go`'s `rk/shims`-ahead-of-`shll/bin` invariant | S:90 R:90 A:95 D:90 |
| 3 | Confident | Use both scoped `os.Setenv("PATH", ...)` restore and explicit `proc.RunEnv` / `proc.RunForegroundEnv` `Request.Env` forwarding | Covers parent-side `proc.LookPath("claude")` and `exec.CommandContext` lookup while keeping `forceClaudeGate` tests intact and allowing direct `Request.Env` assertions in `fakeRunner` tests | S:80 R:85 A:90 D:80 |
| 4 | Confident | Apply augmented `PATH` in `--print` mode as well as install and `--uninstall` | Keeps `--print` target-path output consistent with what install will write under minimal `PATH` | S:75 R:95 A:90 D:85 |
| 5 | Confident | Expose `agentFallbackSystemBinDirs` as a package-level var for deterministic tests | Matches `osGoos` (`shell_setup.go`) and isolates tests from host filesystem state | S:80 R:95 A:95 D:90 |

5 assumptions (2 certain, 3 confident, 0 tentative).
