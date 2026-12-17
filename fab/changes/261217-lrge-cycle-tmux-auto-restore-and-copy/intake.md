# Intake: Auto-Restore Cycled Sessions in `_cycle-tmux` and Tighten `--allow-major` Copy

**Change**: 261217-lrge-cycle-tmux-auto-restore-and-copy
**Created**: 2026-12-17

## Origin

> Execute step S3 (Restore cycled non-daemon servers via hexokit mux snapshot restore <server> --resume at the end of runCycleTmux and tighten --allow-major refusal copy) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-seamless-v4-upgrade-experience.md. Read the whole plan first (Decisions and Rules bind you), then implement only the S3 Brief.

Initiated as Wave 1 step **S3** of the cross-repo plan `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-seamless-v4-upgrade-experience.md` (derived from a live `v3.43.4` → `v4.0.5` upgrade walkthrough on `dev-ws-sahil-03`). All design decisions and disjoint file-ownership rules are locked in that plan and run in parallel with `S1` (`src/cmd/shll/update.go`) and `S2` (`src/cmd/shll/check_updates.go`, `shell_setup.go`, `shell_init.go`).

## Why

1. **Cycled `< 3.8` workspaces vanish into Recovery instead of returning cleanly.** Today `shll _cycle-tmux` (`runCycleTmux` in `src/cmd/shll/cycle_tmux.go`) saves a pre-cycle snapshot (synchronously in `shll update`), stops the HexoKit daemon, kills every live `< 3.8` tmux server, waits for sockets to unlink, and restarts `hexokit daemon start --if-not-running` (+ optional `hexokit update --post-swap`) — but never restores the cycled non-daemon workspace servers. Unless `daemon.autorestore` happened to be enabled on a fresh boot, users return to an empty sidebar with only Recovery offers and must manually click Restore for every workspace.
2. **Inaccurate `--allow-major` refusal and background-cycle progress copy.**
   - `majorRefusalHexokitFmt` currently tells users `(or confirm the major-update prompt in HexoKit)`, promising a UI major-update dialog that does not exist on older pre-`3.44` daemons, and omits that live sessions are snapshotted and restored automatically.
   - `detachedCycleNoteFmt` currently prints `note: cycling < 3.8 tmux servers (%s) in background...`, omitting that the helper also restores the cycled servers.
3. **Why restore directly in `runCycleTmux`.** `runCycleTmux` already runs detached (`SysProcAttr{Setsid: true}`), already knows the exact list of cycled `nonDaemon` servers, and already has `pathEnv` with `<shll-home>/bin` prepended so newly started tmux servers run on managed `tmux 3.8a-hk*`. Restoring each cycled non-daemon server via `hexokit mux snapshot restore <server> --resume` immediately after daemon restart + `--post-swap` closes the gap with zero extra processes or state, while keeping HexoKit's Recovery UI as an intact fallback if any individual server restore fails.

## What Changes

All Go source changes are scoped strictly to `src/cmd/shll/cycle_tmux.go` and `src/cmd/shll/cycle_tmux_test.go` per the plan's Wave 1 disjoint file-ownership rule (do NOT modify `src/cmd/shll/update.go`, `src/cmd/shll/update_test.go`, `src/cmd/shll/check_updates.go`, `src/cmd/shll/shell_setup.go`, or `src/cmd/shll/shell_init.go`).

### 1. Auto-restore cycled non-daemon servers in `runCycleTmux` (`src/cmd/shll/cycle_tmux.go`)

- Add a named timeout constant for per-server restore:
  ```go
  cycleTmuxRestoreTimeout = 45 * time.Second
  ```
- In `runCycleTmux(ctx, opts)`, inside the existing `if opts.restartDaemon && opts.hexokit != ""` block, immediately after `hexokit daemon start --if-not-running` completes and after the optional `if opts.runPostSwap` block (`hexokit update --help` + `hexokit update --post-swap`):
  - Iterate over each server `s` in `nonDaemon` (never `rk-daemon`, which is already managed by `daemon start --if-not-running`).
  - For each `s`, invoke `opts.hexokit` via `internal/proc`:
    ```go
    for _, s := range nonDaemon {
        restoreCtx, restoreCancel := context.WithTimeout(ctx, cycleTmuxRestoreTimeout)
        _, _, _, _ = proc.RunCapturedEnv(restoreCtx, pathEnv, opts.hexokit, "mux", "snapshot", "restore", s, "--resume")
        restoreCancel()
    }
    ```
  - Pass `pathEnv` (`prependPathEnv(home)`, which prepends `<shll-home>/bin` to `PATH`) so `hexokit mux snapshot restore` creates each restored tmux server on the newly installed managed `tmux 3.8a-hk*` binary.
  - Treat per-server restore errors / non-zero exit codes as non-fatal: continue restoring all remaining servers in `nonDaemon`; the pre-cycle snapshot remains available in HexoKit's Recovery UI as fallback.
  - Do not insert a `--help` probe before `mux snapshot restore`; the exact command sequence is:
    1. `hexokit daemon stop`
    2. `tmux -L <s> kill-server` (for each `s` in `nonDaemon`)
    3. `tmux -L rk-daemon kill-server` (when `rk-daemon` is in `opts.servers`)
    4. `waitForSocketsExit`
    5. `hexokit daemon start --if-not-running`
    6. `hexokit update --help` → `hexokit update --post-swap` (when `opts.runPostSwap`)
    7. `hexokit mux snapshot restore <s> --resume` (for each `s` in `nonDaemon`, in order; never `rk-daemon`)

### 2. Tighten `--allow-major` refusal & progress copy (`src/cmd/shll/cycle_tmux.go`)

Update the message constants in `src/cmd/shll/cycle_tmux.go`:

- `majorRefusalHexokitFmt`:
  ```go
  majorRefusalHexokitFmt = "shll update: HexoKit v%s is a major release requiring tmux >= 3.8 and will cycle all running tmux sessions on this computer. Run 'shll update --allow-major' when ready (live sessions are snapshotted and restored automatically; expect a brief disconnect)."
  ```
  - Drops `(or confirm the major-update prompt in HexoKit)`.
  - Clearly notes live sessions are snapshotted and restored automatically with a brief disconnect.
  - Preserves `"--allow-major"` and `"cycle all running tmux sessions"` so existing tests in `src/cmd/shll/update_test.go` continue passing unmodified.
- `majorRefusalTmuxFmt`:
  ```go
  majorRefusalTmuxFmt = "shll update: installing managed tmux >= 3.8 will cycle running < 3.8 tmux sessions (%s) on this computer. Run 'shll update --allow-major' when ready (live sessions are snapshotted and restored automatically; expect a brief disconnect)."
  ```
  - Aligns refusal guidance with `majorRefusalHexokitFmt` while preserving `"--allow-major"` and the `%s` server list.
- `detachedCycleNoteFmt`:
  ```go
  detachedCycleNoteFmt = "note: cycling & restoring < 3.8 tmux servers (%s) in background..."
  ```
  - Matches the S3 specification verbatim.

### 3. Unit tests (`src/cmd/shll/cycle_tmux_test.go`)

- Update `TestRunCycleTmux_OrderingAndPathEnv`:
  - Assert the full exact command order including `hexokit mux snapshot restore alpha --resume` and `hexokit mux snapshot restore beta --resume` after `hexokit update --post-swap`, and confirm `rk-daemon` is never passed to `mux snapshot restore`.
  - Assert every `mux snapshot restore` call receives `pathEnv` with `PATH=<shll-home>/bin` prefix.
- Add a dedicated test (e.g. `TestRunCycleTmux_RestoreFailureContinuesRemainingServers`):
  - Configure `fakeRunner` to fail (`ExitCode: 1` and/or `Err`) on `mux snapshot restore alpha --resume` and verify `mux snapshot restore beta --resume` still runs with `pathEnv` and `runCycleTmux` returns `nil`.
- Add a test verifying `majorRefusalHexokitFmt`, `majorRefusalTmuxFmt`, and `detachedCycleNoteFmt` copy invariants (e.g., `majorRefusalHexokitFmt` does not promise the HexoKit UI major-update prompt, mentions automatic snapshot/restore, and `detachedCycleNoteFmt` mentions cycling & restoring).
- Verify existing `TestRunCycleTmux_SkipsDaemonStopWhenNotApplicable`, socket-wait tests, `TestCycleTmuxCmd_HiddenFromHelpAndHelpDump`, and all tests in `src/cmd/shll/` pass under `go test -race ./...`.

## Affected Memory

- `cli/update`: (modify) Update `## Detached session cycle (shll _cycle-tmux)` step list, `--allow-major` refusal/progress copy notes, and Design Decisions to document automatic best-effort `hexokit mux snapshot restore <server> --resume` for each cycled non-daemon server after daemon start and `--post-swap`.
- `cli/commands`: (modify) Update the `cycle_tmux.go` row in `## File layout (src/cmd/shll/)` to note that `_cycle-tmux` also restores cycled non-daemon servers via `hexokit mux snapshot restore <server> --resume`.

## Impact

- **Code**: `src/cmd/shll/cycle_tmux.go` and `src/cmd/shll/cycle_tmux_test.go` only (strictly disjoint from Wave 1 siblings `S1` and `S2`).
- **Subprocess contract**: Uses `proc.RunCapturedEnv` with bounded `context.WithTimeout(ctx, cycleTmuxRestoreTimeout)` and explicit arg slice (`"mux", "snapshot", "restore", s, "--resume"`), conforming to Constitution Principle I (Security First) and Principle IV (Composition, Not Replacement).
- **CLI surface**: No new commands or flags; `_cycle-tmux` remains `Hidden: true` and excluded from `--help` and `shll help-dump`.
- **PR Evidence**: `_cycle-tmux` is a hidden internal detached helper and the `--allow-major` refusal depends on live `< 3.8` tmux sockets / real major-crossing releases outside `just demo`'s fake-tool rig, so PR evidence uses `No evidence` naming the affected surfaces (`shll _cycle-tmux` restore sequence, `shll update` major-refusal/cycle-note copy) and citing unit tests in `cycle_tmux_test.go` and `update_test.go`.

## Open Questions

None — all design decisions and exact requirements are locked in `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-seamless-v4-upgrade-experience.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Restore each server in `nonDaemon` (never `rk-daemon`) via `hexokit mux snapshot restore <s> --resume` after `daemon start --if-not-running` and optional `update --post-swap` with `pathEnv` | Locked by plan Decisions table and S3 Brief (`26-12-17-seamless-v4-upgrade-experience.md`) | S:95 R:90 A:95 D:95 |
| 2 | Certain | Bound each server restore to `45 * time.Second` (`cycleTmuxRestoreTimeout`) and treat per-server failures as non-fatal so subsequent servers still restore | Explicitly specified in S3 Brief (`bounded per-server timeout (e.g. 45 s)`, non-fatal with Recovery UI fallback) | S:90 R:95 A:95 D:95 |
| 3 | Confident | Run the restore loop inside `if opts.restartDaemon && opts.hexokit != ""` directly without a `--help` pre-probe and without short-circuiting on `daemon start` exit code | Matches existing best-effort pattern in `runCycleTmux`, keeps `TestRunCycleTmux_SkipsDaemonStopWhenNotApplicable` intact, and matches S3 Brief's exact command ordering | S:65 R:90 A:80 D:75 |
| 4 | Certain | Confine Go edits strictly to `src/cmd/shll/cycle_tmux.go` and `src/cmd/shll/cycle_tmux_test.go`, keeping `update_test.go` substring assertions satisfied | Bound by plan Operator Execution Rule #2 (disjoint Wave 1 file ownership across S1, S2, S3) | S:95 R:95 A:95 D:95 |
| 5 | Confident | Align `majorRefusalTmuxFmt` tail wording with `majorRefusalHexokitFmt` (`live sessions are snapshotted and restored automatically; expect a brief disconnect`) while leaving `majorDryRunNote` unchanged | Keeps both refusal messages consistent and accurate while preserving `update_test.go` assertions and minimizing diff outside S3 Brief | S:65 R:90 A:80 D:65 |

5 assumptions (3 certain, 2 confident, 0 tentative, 0 unresolved).
