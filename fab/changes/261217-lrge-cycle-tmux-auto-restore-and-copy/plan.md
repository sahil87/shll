# Plan: Auto-Restore Cycled Sessions in `_cycle-tmux` and Tighten `--allow-major` Copy

**Change**: 261217-lrge-cycle-tmux-auto-restore-and-copy
**Intake**: `intake.md`

## Requirements

### Detached Session Cycle (`shll _cycle-tmux`)

#### R1: Auto-restore cycled non-daemon tmux servers
After `hexokit daemon start --if-not-running` completes (and after optional `hexokit update --post-swap` when `opts.runPostSwap` is true), `runCycleTmux` SHALL invoke `opts.hexokit mux snapshot restore <server> --resume` for each server in `nonDaemon` (in order, excluding `rk-daemon`) using `proc.RunCapturedEnv` with `pathEnv` (`<shll-home>/bin` prepended to `PATH`) and a named per-server timeout constant `cycleTmuxRestoreTimeout = 45 * time.Second`. Restore SHALL run only inside the `opts.restartDaemon && opts.hexokit != ""` branch so non-restart invocations keep existing behavior.

- **GIVEN** `runCycleTmux` is invoked with `servers: ["alpha", "rk-daemon", "beta"]`, `restartDaemon: true`, `runPostSwap: true`, and a non-empty `hexokit` binary path
- **WHEN** `runCycleTmux` executes
- **THEN** subprocess commands execute in the exact order: `hexokit daemon stop` → `tmux -L alpha kill-server` → `tmux -L beta kill-server` → `tmux -L rk-daemon kill-server` → socket exit wait → `hexokit daemon start --if-not-running` → `hexokit update --help` → `hexokit update --post-swap` → `hexokit mux snapshot restore alpha --resume` → `hexokit mux snapshot restore beta --resume`
- **AND** `rk-daemon` is never passed to `mux snapshot restore`
- **AND** every `mux snapshot restore` invocation receives `PATH=<shll-home>/bin:...` in its environment

- **GIVEN** `runCycleTmux` is invoked with `restartDaemon: false` or `hexokit: ""`
- **WHEN** `runCycleTmux` executes
- **THEN** no `mux snapshot restore` subprocess is invoked

#### R2: Non-fatal per-server restore error handling
Per-server restore errors (non-zero exit code or subprocess error/timeout) in `runCycleTmux` MUST be treated as non-fatal: `runCycleTmux` SHALL continue restoring all remaining servers in `nonDaemon` and return `nil`, leaving the pre-cycle snapshot intact in HexoKit's Recovery UI as fallback.

- **GIVEN** `runCycleTmux` has `nonDaemon` servers `["alpha", "beta"]` and `mux snapshot restore alpha --resume` exits non-zero or returns an error
- **WHEN** `runCycleTmux` executes the restore phase
- **THEN** `hexokit mux snapshot restore beta --resume` is still invoked with `pathEnv`
- **AND** `runCycleTmux` returns `nil`

### `--allow-major` Refusal and Progress Copy

#### R3: Accurate major-refusal and background-cycle copy
In `src/cmd/shll/cycle_tmux.go`:
- `majorRefusalHexokitFmt` SHALL state that HexoKit `v%s` requires `tmux >= 3.8`, will cycle all running tmux sessions, and directs the user to run `'shll update --allow-major'` when ready while noting that live sessions are snapshotted and restored automatically with a brief disconnect; it MUST NOT promise a HexoKit UI major-update confirmation prompt.
- `majorRefusalTmuxFmt` SHALL keep naming `--allow-major` and the `%s` server list while aligning its guidance tail with `majorRefusalHexokitFmt` (live sessions are snapshotted and restored automatically; expect a brief disconnect).
- `detachedCycleNoteFmt` SHALL read `"note: cycling & restoring < 3.8 tmux servers (%s) in background..."`.

- **GIVEN** `shll update` refuses a HexoKit major crossing without `--allow-major`
- **WHEN** `majorRefusalHexokitFmt` is formatted to stderr
- **THEN** the message contains `--allow-major`, `"cycle all running tmux sessions"`, and `"snapshotted and restored automatically"`
- **AND** it does NOT contain `"major-update prompt in HexoKit"`

- **GIVEN** `shll update --allow-major` spawns detached `_cycle-tmux` for live `< 3.8` servers
- **WHEN** `detachedCycleNoteFmt` is formatted to stdout
- **THEN** stdout contains `"note: cycling & restoring < 3.8 tmux servers (<servers>) in background..."`

### Scope and Subprocess Compliance

#### R4: Disjoint Wave 1 file ownership and `internal/proc` compliance
Go source changes SHALL be confined to `src/cmd/shll/cycle_tmux.go` and `src/cmd/shll/cycle_tmux_test.go`, leaving `update.go`, `update_test.go`, `check_updates.go`, `shell_setup.go`, and `shell_init.go` untouched. All new subprocess invocations MUST route through `internal/proc` with bounded contexts and explicit argument slices (Constitution Principle I) and all existing tests across `src/...` MUST pass under `go test -race ./...`.

- **GIVEN** the completed Wave 1 S3 diff
- **WHEN** `go test -race ./...` runs in `src/`
- **THEN** all tests in `cycle_tmux_test.go`, `update_test.go`, and the rest of the module pass with zero race warnings
- **AND** no Go file outside `src/cmd/shll/cycle_tmux.go` and `src/cmd/shll/cycle_tmux_test.go` is modified

### Non-Goals

- Changing `shll update` self-re-exec or `refreshPlacedAgentSkills` gating — owned by parallel Wave 1 step `S1` (`src/cmd/shll/update.go`).
- Changing `shll check-updates` or shell rc PATH wiring — owned by parallel Wave 1 step `S2` (`src/cmd/shll/check_updates.go`, `shell_setup.go`, `shell_init.go`).
- Adding a `--help` probe before `mux snapshot restore` — `runCycleTmux` invokes `mux snapshot restore <s> --resume` directly as a best-effort step.

### Design Decisions

#### Auto-restore cycled non-daemon servers at the end of `_cycle-tmux`

**Decision**: After `hexokit daemon start --if-not-running` (and optional `hexokit update --post-swap`) completes in `runCycleTmux`, invoke `hexokit mux snapshot restore <server> --resume` via `proc.RunCapturedEnv` with `pathEnv` (`<shll-home>/bin` prepended) and a 45 s per-server timeout (`cycleTmuxRestoreTimeout`) for every cycled non-daemon server, treating per-server failures as non-fatal.
**Why**: Previously `_cycle-tmux` saved a pre-cycle snapshot and restarted the daemon without restoring killed user workspace servers, stranding users in an empty sidebar until they manually clicked Restore in HexoKit's Recovery UI. Running restore inside the already-detached helper with `pathEnv` guarantees each workspace recreates on managed `tmux 3.8a-hk*` automatically while keeping Recovery snapshots intact on any per-server failure.
**Rejected**: Leaving restore to HexoKit's `daemon.autorestore` setting (disabled by default on most hosts and only runs on fresh boot) or aborting remaining server restores on the first error (one failing workspace would prevent healthy workspaces from returning).
*Introduced by*: 261217-lrge-cycle-tmux-auto-restore-and-copy

## Tasks

### Phase 1: Core Implementation

- [x] T001 Add `cycleTmuxRestoreTimeout = 45 * time.Second` and helper `restoreCycledServers` in `src/cmd/shll/cycle_tmux.go`, invoked at the end of `runCycleTmux` inside `if opts.restartDaemon && opts.hexokit != ""` after `daemon start --if-not-running` and optional `update --post-swap` <!-- R1, R2, R4 -->
- [x] T002 Update `majorRefusalHexokitFmt`, `majorRefusalTmuxFmt`, and `detachedCycleNoteFmt` constants in `src/cmd/shll/cycle_tmux.go` <!-- R3, R4 -->

### Phase 2: Verification & Edge Cases

- [x] T003 Update `TestRunCycleTmux_OrderingAndPathEnv` and add non-fatal restore-continuation and copy-invariant tests in `src/cmd/shll/cycle_tmux_test.go`, then verify `go test -race ./...` passes across `src/` <!-- R1, R2, R3, R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `runCycleTmux` invokes `hexokit mux snapshot restore <s> --resume` with `pathEnv` and `cycleTmuxRestoreTimeout` (45 s) for each server in `nonDaemon` after `daemon start --if-not-running` and optional `update --post-swap`, never passing `rk-daemon`
- [x] A-002 R2: Per-server restore failures (non-zero exit or error) are non-fatal; `runCycleTmux` continues restoring subsequent `nonDaemon` servers and returns `nil`
- [x] A-003 R3: `majorRefusalHexokitFmt`, `majorRefusalTmuxFmt`, and `detachedCycleNoteFmt` match the updated copy requirements (no HexoKit UI major-update prompt claim; automatic snapshot/restore and brief disconnect noted; detached note says cycling & restoring)

### Behavioral Correctness

- [x] A-004 R1: When `restartDaemon` is `false` or `hexokit` is empty, `runCycleTmux` does not invoke `mux snapshot restore`
- [x] A-005 R3: Existing `update_test.go` refusal tests continue passing without modifying `src/cmd/shll/update_test.go`

### Scenario Coverage

- [x] A-006 R1: `TestRunCycleTmux_OrderingAndPathEnv` asserts the full subprocess order through `mux snapshot restore alpha --resume` and `mux snapshot restore beta --resume`, excludes `rk-daemon`, and verifies `PATH=<shll-home>/bin` prefix on restore invocations
- [x] A-007 R2: A dedicated test in `src/cmd/shll/cycle_tmux_test.go` exercises a failing restore on the first server and verifies the second server still restores with `pathEnv`
- [x] A-008 R3: A unit test in `src/cmd/shll/cycle_tmux_test.go` asserts the refusal and detached-cycle copy invariants

### Edge Cases & Error Handling

- [x] A-009 R2: When `nonDaemon` is empty (e.g. only `rk-daemon` was cycled), the restore loop is a clean no-op

### Code Quality

- [x] A-010 Pattern consistency: New helper and tests follow surrounding `cycle_tmux.go` / `cycle_tmux_test.go` naming, style, and `fakeRunner` patterns
- [x] A-011 No unnecessary duplication: Existing `proc.RunCapturedEnv` and `prependPathEnv` helpers are reused
- [x] A-012 Named constants: The 45 s restore timeout is declared as a named constant (`cycleTmuxRestoreTimeout`), with no magic numbers
- [x] A-013 Function size: Restore loop is extracted into a focused helper (`restoreCycledServers`) so `runCycleTmux` does not grow into a god function
- [x] A-014 Sub-tool CLI delegation: Restore delegates to `hexokit mux snapshot restore` rather than reimplementing snapshot logic

### Security

- [x] A-015 R4: All subprocess invocations route through `internal/proc` (`proc.RunCapturedEnv`) with bounded `context.WithTimeout` and explicit argument slices (Constitution Principle I); no direct `os/exec` calls or shell strings

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extract the restore loop into `restoreCycledServers(ctx, pathEnv, hexokitBin, servers)` with named constant `cycleTmuxRestoreTimeout = 45 * time.Second` | Aligns with `fab/project/code-quality.md` anti-patterns (no magic numbers, avoid god functions) | S:90 R:95 A:95 D:95 |
| 2 | Confident | Skip restore when `ctx.Err() != nil` inside `restoreCycledServers` before invoking further servers | Prevents redundant canceled subprocess spawns if context is canceled mid-restore while keeping per-server errors non-fatal | S:65 R:95 A:85 D:80 |

2 assumptions (1 certain, 1 confident, 0 tentative).
