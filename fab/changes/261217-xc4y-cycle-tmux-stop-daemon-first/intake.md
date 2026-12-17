# Intake: Cycle Tmux Stop Daemon First

**Change**: 261217-xc4y-cycle-tmux-stop-daemon-first
**Created**: 2026-12-17

## Origin

> Execute step S1 (Reorder _cycle-tmux in src/cmd/shll/cycle_tmux.go to run hexokit daemon stop before tmux -L <s> kill-server, wait bounded for sockets to exit before restart, update cycle_tmux_test.go, cut shll patch release) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-tmux-kill-hang-and-test-pin.md. Read the whole plan first (Decisions and Rules bind you), then implement only the S1 Brief.

One-shot invocation from Wave 1 of the cross-repo plan `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-tmux-kill-hang-and-test-pin.md` (tracking HexoKit backlog `[6n6g]`: safe `tmux` server teardown). All design decisions for S1 are locked in that plan's Decisions table and Step S1 Brief.

## Why

Killing a `tmux` server while the HexoKit daemon's `tmux -CC` control client is still attached can hang server exit indefinitely (observed on Ubuntu 24.04 with daemon `v4.0.2`, client `tmux 3.8a-hk1`, and a stock `3.4` server): `tmux -L <server> kill-server` returns, yet the server stays alive holding its socket because the attached control client does not disconnect, causing every subsequent `tmux -L <server> new-session` to fail with `server exited unexpectedly` and blocking snapshot restore until `hexokit daemon stop` frees the socket.

In `shll`, `runCycleTmux` (`src/cmd/shll/cycle_tmux.go`) currently runs `tmux -L <s> kill-server` on every non-`rk-daemon` `< 3.8` tmux server **before** running `hexokit daemon stop` — the exact kill order that triggers this hang. Even once `hexokit`'s `tmuxctl` client gains immediate `%exit` handling (plan step H1), users upgrading via `shll update --allow-major` will still be running an older, unpatched daemon at the moment `_cycle-tmux` executes. In addition, `runCycleTmux` currently invokes `hexokit daemon start --if-not-running` immediately after `kill-server` without waiting for killed sockets to unlink, allowing a slow-exiting server to collide with fresh daemon startup.

Stopping the HexoKit daemon first is safe without losing recovery state because `snapshotHexokitBeforeCycle` has already saved the pre-cycle mux snapshot synchronously before `_cycle-tmux` is spawned, and `hexokit daemon stop` cleanly detaches all `tmuxctl` control clients and writes its shutdown cohort to disk before any server is killed.

## What Changes

### 1. Reorder `runCycleTmux` and add bounded socket-exit wait (`src/cmd/shll/cycle_tmux.go`)

Update `runCycleTmux` in `src/cmd/shll/cycle_tmux.go` so the post-delay teardown sequence runs in this exact order:

1. **Compute `pathEnv` once up front** (`pathEnv := prependPathEnv(home)`) so `daemon stop`, `rk-daemon` kill, `daemon start`, and `--post-swap` all share it.
2. **Stop the HexoKit daemon first:**
   If `(opts.restartDaemon || hasRkDaemon) && opts.hexokit != ""`:
   run `proc.RunCapturedEnv(stopCtx, pathEnv, opts.hexokit, "daemon", "stop")` bounded by `cycleTmuxOpTimeout` (`15s`).
3. **Kill all target `< 3.8` tmux servers:**
   - For each server `s` in `nonDaemon`: run `proc.RunCaptured(killCtx, tmuxKillBin, "-L", s, "kill-server")` bounded by `cycleTmuxOpTimeout`.
   - If `hasRkDaemon`: run `proc.RunCapturedEnv(killCtx, pathEnv, tmuxKillBin, "-L", rkDaemonServerName, "kill-server")` bounded by `cycleTmuxOpTimeout` (cleaning up any leftover `rk-daemon` server if `daemon stop` did not already terminate it).
4. **Wait (bounded) for killed sockets to exit:**
   Poll `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` until every killed server's socket file (`nonDaemon` plus `rk-daemon` when `hasRkDaemon`) disappears (`os.IsNotExist` from `os.Lstat`/`os.Stat`), bounded by named constants:
   - `cycleTmuxSocketWaitTimeout = 5 * time.Second`
   - `cycleTmuxSocketPollInterval = 100 * time.Millisecond`
   Implementation details:
   - Extract a small shared helper `tmuxSocketDir(env func(string) string) string` used by both `probeLiveOldTmuxServers` and the new socket-exit waiter so the `${TMUX_TMPDIR:-/tmp}/tmux-<uid>` resolution is not duplicated.
   - Add an optional `env func(string) string` field on `cycleTmuxOpts` (defaulting to `os.Getenv` when `nil`) so unit tests can inject a temporary `TMUX_TMPDIR` without mutating process environment variables.
   - Add `waitForSocketsExit(ctx context.Context, sockDir string, servers []string, timeout, interval time.Duration) error`:
     - If `len(servers) == 0`, return `nil` immediately without sleeping.
     - Check socket presence first; if all target socket files are already absent, return `nil` immediately with zero sleeps.
     - Otherwise, loop calling `sleepCtxFn(ctx, interval)` and tracking elapsed budget (`elapsed += interval`) until either all sockets disappear (return `nil`), `ctx` is cancelled (return `ctx.Err()`), or `elapsed >= timeout` (return `nil` — bounded timeout is non-fatal so daemon restart still proceeds). Tracking elapsed time via `interval` steps alongside `sleepCtxFn` keeps production waits real (`5s` wall time with `defaultCycleSleep`) while allowing unit tests with a mocked `sleepCtxFn` to exercise timeout and multi-poll behavior instantaneously and deterministically without wall-clock sleeps or busy-spinning.
   - If `waitForSocketsExit` returns a context error (`ctx.Err() != nil`), return that error from `runCycleTmux` without starting the daemon.
5. **Restart daemon and run `--post-swap` (unchanged):**
   If `opts.restartDaemon && opts.hexokit != ""`, run `hexokit daemon start --if-not-running` with `pathEnv`, and if `opts.runPostSwap` and `hexokit update --help` advertises `--post-swap`, run `hexokit update --post-swap` with `pathEnv`.

### 2. Update and expand unit tests (`src/cmd/shll/cycle_tmux_test.go`)

- Update `TestRunCycleTmux_OrderingAndPathEnv`:
  - Assert the exact command sequence:
    ```go
    wantOrder := []string{
        "hexokit daemon stop",
        "tmux -L alpha kill-server",
        "tmux -L beta kill-server",
        "tmux -L rk-daemon kill-server",
        "hexokit daemon start --if-not-running",
        "hexokit update --help",
        "hexokit update --post-swap",
    }
    ```
  - Assert `PATH=<home>/bin:...` is present on `daemon stop`, `daemon start`, and `update --post-swap`.
- Add unit tests covering the bounded socket-exit wait:
  - **Sockets disappear during polling:** create dummy socket files in a temp `TMUX_TMPDIR/tmux-<uid>`, remove them after N mocked `sleepCtxFn` calls, and assert `runCycleTmux` polls exactly N times and then proceeds to `hexokit daemon start --if-not-running` (and that `daemon start` runs *after* the sockets are removed).
  - **Timeout bound reached:** keep a stubborn socket file present on disk, assert `waitForSocketsExit` / `runCycleTmux` stops polling once `elapsed >= timeout` (does not loop indefinitely), and still proceeds to `hexokit daemon start --if-not-running`.
  - **No sockets on disk:** verify zero poll sleeps occur when sockets are already gone.
  - **Context cancellation during wait:** cancel `ctx` during polling and verify `runCycleTmux` returns `context.Canceled` without invoking `daemon start`.

### 3. Update canonical standard and embedded copy (`docs/site/standards/update.md`, `src/cmd/shll/standards/update.md`)

`docs/site/standards/update.md` (line 26) currently documents the old `_cycle-tmux` kill order ("kills non-`rk-daemon` `< 3.8` tmux servers before stopping `rk-daemon`"). Per Constitution § Toolkit Standards:

- Update `docs/site/standards/update.md` to state that `shll _cycle-tmux` stops the HexoKit daemon (`hexokit daemon stop`) before killing `< 3.8` tmux servers, waits bounded for killed sockets to exit, and then restarts `hexokit daemon start --if-not-running` on managed `tmux >= 3.8`.
- Run `./scripts/sync-standards.sh` (`just sync-standards`) to keep `src/cmd/shll/standards/update.md` byte-identical (enforced by `TestStandardsEmbedMatchesCanonical`).
- Because a standards document changes, produce PR evidence with `just demo standards --before` (per `fab/project/context.md` § PR evidence).

### 4. Verification and post-merge release note

- Run `just test` and `(cd src && go test -race ./...)` and verify all tests pass cleanly.
- Plan step S1 also notes cutting a `shll` patch release (`just release patch`) before Gate `G1`. That tag-and-push step runs on `main` after the PR merges (Constitution Principle VI) and is outside the feature branch diff.

## Affected Memory

- `cli/update`: (modify) Update `## Detached session cycle (shll _cycle-tmux)` to document stopping `hexokit daemon stop` before killing `< 3.8` tmux servers, waiting bounded for sockets to disappear, and then starting the daemon; add the design decision rationale.
- `cli/commands`: (modify) Update the `cycle_tmux.go` summary in the command file table to reflect stopping the daemon first and waiting for sockets to exit.
- `cli/standards-content`: (modify) Update the `--allow-major` session-cycle guard summary to match the updated `docs/site/standards/update.md`.

## Impact

- `src/cmd/shll/cycle_tmux.go` — `runCycleTmux`, `cycleTmuxOpts`, `tmuxSocketDir`, `waitForSocketsExit`, named wait/poll constants
- `src/cmd/shll/cycle_tmux_test.go` — ordering assertions and bounded socket-wait unit tests
- `docs/site/standards/update.md` & `src/cmd/shll/standards/update.md` — standards doc + synced embed copy
- No CLI flag changes, no public subcommand surface changes (`_cycle-tmux` remains hidden), no new dependencies, and no changes to `internal/proc`.

## Open Questions

None — all design decisions for S1 are locked in `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-tmux-kill-hang-and-test-pin.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Run `hexokit daemon stop` before killing non-daemon `< 3.8` tmux servers and `rk-daemon` in `runCycleTmux` | Explicitly locked in plan Decisions table and Step S1 Brief (`26-12-17-tmux-kill-hang-and-test-pin.md`) | S:95 R:90 A:95 D:95 |
| 2 | Certain | Keep the existing guard (`opts.restartDaemon` or `hasRkDaemon`, with non-empty `opts.hexokit`) for running `hexokit daemon stop` | Specified verbatim in Step S1 Brief item 1.1; preserves behavior when hexokit is absent | S:95 R:90 A:95 D:90 |
| 3 | Confident | Poll `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` every `100ms` up to `5s` for killed sockets to vanish, treating timeout expiry as non-fatal so daemon restart still proceeds | Plan S1 specifies "e.g. polling every 100 ms up to 5 s"; making timeout non-fatal avoids leaving the daemon stopped if a single socket fails to unlink | S:70 R:90 A:75 D:70 |
| 4 | Certain | Update `docs/site/standards/update.md` and sync `src/cmd/shll/standards/update.md` via `./scripts/sync-standards.sh` | Constitution § Toolkit Standards requires keeping standards in sync with behavior, and `TestStandardsEmbedMatchesCanonical` enforces byte-identical embed copy | S:85 R:90 A:95 D:90 |
| 5 | Certain | Treat cutting the `shll` patch release (`just release patch`) as a post-merge step on `main`, not part of the PR diff | Constitution Principle VI: releases are cut by tagging `v*` on a clean merged working tree so CI builds and publishes the release | S:85 R:95 A:95 D:90 |

5 assumptions (4 certain, 1 confident, 0 tentative, 0 unresolved).
