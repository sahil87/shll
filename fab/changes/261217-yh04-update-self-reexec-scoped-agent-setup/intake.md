# Intake: Self-Update Re-Exec & Scoped Agent Setup

**Change**: 261217-yh04-update-self-reexec-scoped-agent-setup
**Created**: 2026-12-17

## Origin

> Execute step S1 (Self-update re-exec with SHLL_REEXEC=1 and conditional refreshPlacedAgentSkills) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-seamless-v4-upgrade-experience.md. Read the whole plan first (Decisions and Rules bind you), then implement only the S1 Brief.

Initiated via `/fab-new` from Step **S1** of the cross-repo plan `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-seamless-v4-upgrade-experience.md` (Wave 1, running in parallel with `T1`, `S2`, `S3`, `H1`, `H2`). All architectural decisions in the plan's *Decisions Already Taken* table and *Operator Execution Rules* are locked and binding.

## Why

Walking a live `v3.43.4` host (`dev-ws-sahil-03`) through the upgrade to `v4.0.5` exposed two concrete failures in `shll update`:

1. **Multi-run `shll update` trap (2–3 invocations required, with zero hint to re-run):**
   When `shll update` upgrades `shll (self)` (e.g., `0.3.11 -> 0.3.16`), it swaps `shll` alongside all other targets in one `releases.InstallAll` batch and continues executing the rest of the command in the **old** in-memory `shll` binary. Any updater behavior shipped in the newer `shll` (such as managed `tmux 3.8a-hk3` provisioning added in `0.3.12`, updated `--allow-major` refusal copy, new roster entries, or improved `_cycle-tmux` logic) is silently skipped on the first run while `shll` still prints `Done — 9 of 9 tools succeeded`. Users have to guess to run `shll update` 2–3 times until the host converges.
2. **Unnecessary agent hook teardown/reinstall churn:**
   At the end of every non-`--setup` `shll update` run (including `total == 0` no-op runs and `tmux`-only or `wt`/`tu`/`hop`-only updates), `shll` unconditionally runs `refreshPlacedAgentSkills` (`shll setup agent --yes`), which delegates to `hexokit agent teardown` + `hexokit agent setup` and churns all 6 agent harnesses' hooks even when nothing agent-related changed.

Swapping `shll (self)` first and replacing the running process via `syscall.Exec` (guarded by `SHLL_REEXEC=1`) makes `shll update` converge in a single invocation, and gating `refreshPlacedAgentSkills` on agent-relevant tool swaps eliminates needless hook churn.

## What Changes

### Disjoint Wave 1 File Ownership (Constraint)

This change executes in parallel with `S2` (owns `src/cmd/shll/check_updates.go`, `src/cmd/shll/shell_setup.go`, `src/cmd/shll/shell_init.go`) and `S3` (owns `src/cmd/shll/cycle_tmux.go`). **S1 MUST NOT modify any of those files.** S1's file scope is:

- `src/internal/proc/exec.go` (or `ErrExecUnsupported` sentinel in `src/internal/proc/proc.go`)
- `src/internal/proc/exec_unix.go` (`//go:build unix`)
- `src/internal/proc/exec_other.go` (`//go:build !unix`)
- `src/internal/proc/proc_test.go` (optional small unit test for env/exec seam if added)
- `src/cmd/shll/update.go`
- `src/cmd/shll/update_test.go`

### 1. Platform-Isolated `proc.ExecSelf` Abstraction (`src/internal/proc/`)

Per Constitution Principle I (all process execution routes through `internal/proc`) and Cross-Platform Behavior (platform-specific code isolated behind a small abstraction, mirroring `detach_unix.go` / `detach_other.go`):

- **`src/internal/proc/exec_unix.go`** (`//go:build unix`):
  ```go
  package proc

  import "syscall"

  // ExecSelf replaces the current process image with argv0 using argv and envv.
  // On success it never returns. Used by `shll update` to hand off to a newly
  // swapped `shll` binary (SHLL_REEXEC=1) so newly shipped updater logic runs
  // within the same invocation.
  func ExecSelf(argv0 string, argv []string, envv []string) error {
      return syscall.Exec(argv0, argv, envv)
  }
  ```
- **`src/internal/proc/exec_other.go`** (`//go:build !unix`):
  ```go
  package proc

  // ExecSelf is unsupported on non-Unix platforms; callers fall back to an
  // explicit re-run instruction.
  func ExecSelf(argv0 string, argv []string, envv []string) error {
      return ErrExecUnsupported
  }
  ```
- Export `var ErrExecUnsupported = errors.New("in-place exec unsupported on this platform")` in `src/internal/proc/proc.go` (or `src/internal/proc/exec.go`).

### 2. Self-Update First + `syscall.Exec` Handoff (`src/cmd/shll/update.go`)

Add named constants and package-level test seams (mirroring `startDetachedFn` / `osExecutableFn`):

```go
const (
    shllReexecEnv               = "SHLL_REEXEC"
    shllReexecVal               = "1"
    updateSelfReexecFmt         = "Updated shll %s -> %s — re-running with the new shll to finish updating..."
    updateSelfReexecInstallFmt  = "Installed shll %s — re-running with the new shll to finish updating..."
    updateSelfReexecFallbackMsg = "Action required: shll updated itself — re-run 'shll update' to complete the remaining updates."
)

var (
    reexecSelfFn = proc.ExecSelf
    osArgsFn     = func() []string { return os.Args }
    osEnvironFn  = os.Environ
)
```

Exact behavior in `runUpdateWithOptions`:

1. Read `reexeced := env(shllReexecEnv) == shllReexecVal`.
2. Resolve `directCandidates` and build `swaps` as today.
3. **Self-swap & handoff gate — runs BEFORE the `--allow-major` refusal check, BEFORE pre-cycle snapshotting, and BEFORE any other tool download/swap:**
   - Trigger when: `!opts.dryRun && !reexeced` AND `swaps` contains an entry `selfSwap` with `sw.isSelf == true`.
   - Download, SHA256-verify, and atomically swap **only `selfSwap`** via `releases.InstallAll(ctx, home, []releases.InstallRequest{{Spec: selfSwap.spec, Resolved: selfSwap.resolved}}, nil)` — leaving every other target untouched.
   - If the self-swap fails (`res.Err != nil`):
     - Print `shll update: shll (self): <err>` to `stderr` and return `errSilent`. Do **not** call `reexecSelfFn`.
   - On self-swap success:
     - Print the one-line handoff message to `stdout`:
       - When `selfSwap.beforeVer != ""`: `Updated shll <beforeVer> -> <res.Version> — re-running with the new shll to finish updating...`
       - When `selfSwap.beforeVer == ""`: `Installed shll <res.Version> — re-running with the new shll to finish updating...`
     - Resolve `newBin := filepath.Join(releases.BinDir(home), shllSelf.Name)`.
     - Build `envv` from `osEnvironFn()`, replacing/removing any existing `SHLL_REEXEC=` entry and appending `SHLL_REEXEC=1` (no duplicate env keys).
     - Invoke `err := reexecSelfFn(newBin, osArgsFn(), envv)`.
     - Handle return value:
       - `err == nil`: return `nil` (in production Unix `syscall.Exec` never returns; in tests a stub returning `nil` exits immediately without touching remaining targets).
       - `errors.Is(err, proc.ErrExecUnsupported)`: print `updateSelfReexecFallbackMsg` (`Action required: shll updated itself — re-run 'shll update' to complete the remaining updates.`) to `stdout` and return `nil` (exit 0).
       - Any other `err != nil`: print `shll update: re-exec <newBin>: <err>` to `stderr`, print `updateSelfReexecFallbackMsg` to `stdout`, and return `errSilent`.
4. **`--allow-major` interaction:**
   - Because self-swap + handoff executes before the `majorGuardTriggered && !opts.allowMajor` refusal check:
     - A `shll update shll` (self-only) upgrade is never blocked by unrelated `--allow-major` conditions.
     - A `shll update` (without `--allow-major`) when both `shll` and a major `hexokit` / `< 3.8` tmux update are pending updates `shll` first and hands off with original `os.Args`, so the **new** `shll` evaluates `--allow-major` and prints the newest refusal copy and flags on the very first run.
     - A `shll update --allow-major` preserves `--allow-major` in `os.Args` across `syscall.Exec`, so the new `shll` runs snapshotting, swaps, and `_cycle-tmux` in one invocation.
5. **Infinite re-exec guard:**
   - When `reexeced == true` (`env("SHLL_REEXEC") == "1"`), skip the self-swap-first handoff branch entirely and execute the normal update loop (max 1 re-exec, even if versions appear mismatched).
6. **Post-reexec continuity on pass 2 (`reexeced == true`):**
   - Pass 2 sees `shll` already direct-installed at the latest version (`hasDirect == true`, `needsSwap == false`), so pass 2's own `swaps` will not contain `shll (self)`.
   - Preserve the fact that `shll` just swapped in pass 1:
     - Seed `agentToolSwapped := reexeced` so `refreshPlacedAgentSkills` runs on pass 2 with the **new** `shll` binary's embedded skill content (including when `shll` was the only tool that updated and pass 2 hits the `total == 0 && len(legacyCleanups) == 0` early return).
     - Pass `selfFirstDirect || reexeced` to `ensureUpdateShellWiring` (and the `--setup` reload-hint check) so first-time direct install wiring and reload hints are not lost across the re-exec boundary when `<home>/bin` is not yet on `PATH` (for already-wired users with `<home>/bin` on `PATH`, both `shouldWire` and `!onPath` remain `false` — zero spurious edits or notices).

### 3. Conditional `refreshPlacedAgentSkills` (`src/cmd/shll/update.go`)

Define the agent-relevant tool predicate using named constants:

```go
const (
    gigToolName    = "gig"
    fabKitToolName = "fab-kit"
)

// isAgentRelevantTool reports whether swapping name can affect placed agent
// skills or HexoKit/gig agent hooks and therefore warrants running
// refreshPlacedAgentSkills on a non-`--setup` `shll update`.
func isAgentRelevantTool(name string) bool {
    switch name {
    case shllSelf.Name, hexokitToolName, gigToolName, fabKitToolName:
        return true
    default:
        return false
    }
}
```

Gating rules in `runUpdateWithOptions` and `previewDirectUpdate`:

- Track `agentToolSwapped := reexeced`.
- During the `releases.InstallAll` results loop, for each successful swap (`res.Err == nil`), if `isAgentRelevantTool(sw.tool.Name)` then `agentToolSwapped = true`.
- In **non-`--setup`** runs:
  - Main path: call `refreshPlacedAgentSkills(ctx, env, stdout, stderr)` ONLY when `agentToolSwapped || migratedFromBrew`.
  - Early-return path (`total == 0 && len(legacyCleanups) == 0`): call `refreshPlacedAgentSkills(ctx, env, stdout, stderr)` ONLY when `reexeced` (i.e. `shll` itself just updated in pass 1 and there are no remaining swaps in pass 2). When nothing changed (`!reexeced`), skip `refreshPlacedAgentSkills`.
- In **`--setup`** runs: `runPostInstallSetup` ALWAYS runs (unchanged).
- In **`--dry-run`** (`previewDirectUpdate`, non-`--setup`): print `Then: shll setup agent --yes (...)` ONLY when `agentSkillPlacementState(env)` is placed AND (`len(legacyCleanups) > 0` OR any entry in `swaps` satisfies `isAgentRelevantTool(sw.tool.Name)`), keeping preview output aligned with live execution.

### 4. Tests (`src/cmd/shll/update_test.go`)

- Update existing tests in `src/cmd/shll/update_test.go` that exercise `runUpdate` with `shll` in `swaps` (`TestUpdate_DirectAllAndSubset`, `TestUpdate_ShellWiringDuringUpdate`, etc.) so they either set `SHLL_REEXEC=1` (when testing the post-swap body) or stub `reexecSelfFn`, preventing Go tests from attempting real `syscall.Exec` on fake text binaries.
- Update the existing subtest in `TestUpdate_SetupAndAgentRefresh` (`manual update refreshes stale placed agent skills even when tools already up-to-date`) to assert the new scoped contract.
- Add dedicated unit tests covering:
  1. **Self-update re-exec handoff**: `shll` + `wt` + `tmux` all outdated with `SHLL_REEXEC` unset → swaps only `shll (self)` (verifies `wt` and `tmux` are NOT installed/swapped), prints `Updated shll <before> -> <after> — re-running with the new shll to finish updating...`, invokes `reexecSelfFn` with `<home>/bin/shll`, original `os.Args` (e.g. `[]string{"shll", "update", "--allow-major"}` and scoped tool args), and `envv` containing `SHLL_REEXEC=1` (deduplicating any prior `SHLL_REEXEC=0`).
  2. **Re-exec before `--allow-major` refusal**: `shll` outdated + `hexokit` major crossing with `allowMajor: false` and `SHLL_REEXEC` unset → swaps `shll` and calls `reexecSelfFn` instead of refusing in the old binary; subsequent run with `SHLL_REEXEC=1` and `allowMajor: false` refuses with `--allow-major`.
  3. **Infinite re-exec guard**: `SHLL_REEXEC=1` set with `shll` in `swaps` → `reexecSelfFn` is NOT called; normal update swaps all targets and completes.
  4. **Non-Unix fallback**: `reexecSelfFn` returns `proc.ErrExecUnsupported` → prints `Action required: shll updated itself — re-run 'shll update' to complete the remaining updates.` to stdout and returns `nil`.
  5. **`--dry-run` skips self-swap & re-exec**: `shll` outdated + `dryRun: true` + `SHLL_REEXEC` unset → `reexecSelfFn` NOT called, zero disk writes.
  6. **Failed self-swap does not re-exec**: `shll` checksum/download failure → `reexecSelfFn` NOT called, returns `errSilent`.
  7. **Conditional `refreshPlacedAgentSkills`**:
     - Skipped on `tmux`-only swap, `wt`/`tu`/`hop`-only swap, and no-op (`total == 0`, `!reexeced`, `!migratedFromBrew`) even when skills were previously placed.
     - Runs when `hexokit`, `gig`, or `fab-kit` swaps, when `reexeced == true` (including `total == 0` pass 2 after `shll`-only update), or when `migratedFromBrew == true`.
     - Always runs full setup when `--setup` is passed (even on `tmux`-only / no-op).
     - `--dry-run` preview matches live gating (`wt`-only / `tmux`-only omits `shll setup agent --yes`; `hexokit`/`gig`/`fab-kit`/`shll` or legacy cleanup includes it).

## Affected Memory

- `cli/update`: (modify) Document the `shll (self)` swap-first + `syscall.Exec` handoff (`SHLL_REEXEC=1` max-1 guard, pre-`--allow-major` ordering, non-Unix fallback notice) and the scoped `refreshPlacedAgentSkills` gate (`shll`, `hexokit`, `gig`, `fab-kit`, `migratedFromBrew`, or `--setup`).
- `internal/proc`: (modify) Document `ExecSelf` (`exec_unix.go` / `exec_other.go`) and `ErrExecUnsupported`.

## Impact

- **Code**: `src/internal/proc/` (`proc.go` or `exec.go`, `exec_unix.go`, `exec_other.go`), `src/cmd/shll/update.go`, `src/cmd/shll/update_test.go`.
- **CLI contract**: `shll update` converges in a single invocation when `shll` itself is outdated; non-agent updates (`tmux`, `wt`, `idea`, `tu`, `hop`) and no-op updates no longer trigger redundant `shll setup agent --yes` hook teardowns/reinstalls. No new CLI flags or subcommands (Constitution VII respected); fully prompt-free (conforming to `docs/site/standards/update.md`).
- **Parallel safety**: Strictly disjoint from Wave 1 changes `S2` (`check_updates.go`, `shell_setup.go`, `shell_init.go`) and `S3` (`cycle_tmux.go`).
- **Verification**: `go test -race ./...` under `src/`, cross-compile check for `darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64` (`just build` / `GOOS=... go build`).

## Open Questions

None — all design decisions are locked by the plan doc (`/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-seamless-v4-upgrade-experience.md`) and `shll` Constitution.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Swap `shll (self)` first and `syscall.Exec` `<home>/bin/shll` with original `os.Args` and `SHLL_REEXEC=1` (max 1 re-exec; non-Unix prints explicit re-run notice and exits 0) | Locked in plan Decisions table & S1 Brief | S:95 R:85 A:95 D:95 |
| 2 | Certain | Isolate `syscall.Exec` in `src/internal/proc/exec_unix.go` + `exec_other.go` with `ErrExecUnsupported`, wired via `reexecSelfFn` seam in `update.go` | Mandated by Constitution Principle I (`internal/proc`) and Cross-Platform Behavior (mirrors `detach_unix.go`/`detach_other.go`), with zero file overlap against S2/S3 | S:85 R:90 A:95 D:90 |
| 3 | Certain | Run self-swap + re-exec before the `--allow-major` refusal check | Explicitly specified in S1 Brief so `shll`-only updates are not blocked and the new `shll` evaluates `--allow-major` with the latest refusal copy and flags on run 1 | S:95 R:85 A:90 D:95 |
| 4 | Certain | Gate non-`--setup` `refreshPlacedAgentSkills` (and `--dry-run` preview line) on swapping `{shll, hexokit, gig, fab-kit}`, `reexeced`, or `migratedFromBrew`; always run on `--setup` | Locked in plan Decisions table & S1 Brief; `--dry-run` mirrors live gate per `agent_setup.go` no-drift invariant; `reexeced` ensures a `shll`-only update still refreshes newly updated embedded skills on pass 2 | S:90 R:90 A:95 D:90 |
| 5 | Confident | Carry `reexeced` into `ensureUpdateShellWiring`'s first-direct-install check (`selfFirstDirect` or `reexeced`) | Pass 2 sees `hasDirect == true` after pass 1 swapped `shll`; carrying `reexeced` preserves first-install shell wiring & reload hints for unwired hosts while being a no-op when already wired and on `PATH` | S:70 R:85 A:80 D:75 |
| 6 | Confident | Print `Installed shll <after> — re-running with the new shll to finish updating...` when `beforeVer == ""` (first direct install) and `Updated shll <before> -> <after> — ...` otherwise | Avoids malformed double-space `Updated shll  -> <after>` when no prior `shll` version was detected | S:60 R:90 A:80 D:75 |
| 7 | Confident | On unexpected `reexecSelfFn` error (not `ErrExecUnsupported`), log the exec error to `stderr`, print the `Action required:` re-run notice to `stdout`, and return `errSilent` | Surfaces both root cause and exact user recovery command while failing closed with non-zero exit | S:60 R:90 A:80 D:70 |

7 assumptions (4 certain, 3 confident, 0 tentative, 0 unresolved).
