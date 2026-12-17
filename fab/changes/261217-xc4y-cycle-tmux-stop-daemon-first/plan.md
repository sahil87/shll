# Plan: Cycle Tmux Stop Daemon First

**Change**: 261217-xc4y-cycle-tmux-stop-daemon-first
**Intake**: `intake.md`

## Requirements

### Non-Goals

- Cutting the `shll` patch release tag (`just release patch`) — runs on `main` after PR merge per Constitution Principle VI, not inside the feature branch diff.
- Modifying `hexokit`'s `tmuxctl` `%exit` handling, `mux snapshot restore`, or `xk doctor` — covered by sibling plan step H1 in `hexokit`.
- Changing public CLI flags or surfacing `_cycle-tmux` in help / `help-dump` — `_cycle-tmux` remains hidden.

### Design Decisions

#### Stop HexoKit daemon before killing user tmux servers in `_cycle-tmux`
**Decision**: In `runCycleTmux`, invoke `hexokit daemon stop` before any `tmux -L <s> kill-server` call, then poll `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` every `100ms` up to `5s` for killed sockets to vanish before running `hexokit daemon start --if-not-running`.
**Why**: Killing a `< 3.8` tmux server while an unpatched HexoKit daemon's `-CC` control client is attached can hang server exit indefinitely and leave the socket wedged; `snapshotHexokitBeforeCycle` has already persisted recovery state synchronously before `_cycle-tmux` is spawned, and `daemon stop` cleanly detaches control clients and records its shutdown cohort. Waiting bounded for sockets to unlink prevents slow-exiting servers from colliding with fresh daemon startup without ever deadlocking daemon restart if a socket lingers.
**Rejected**: Killing non-daemon servers before stopping the daemon (reproduces the cross-version `-CC` hang on hosts upgrading older daemons); unbounded waiting for socket unlink (could leave the daemon stopped forever if a single socket fails to unlink).
*Introduced by*: 261217-xc4y-cycle-tmux-stop-daemon-first

### CLI: Detached Session Cycle (`_cycle-tmux`)

#### R1: Daemon Stop Precedes Server Kills
When `(opts.restartDaemon || hasRkDaemon) && opts.hexokit != ""`, `runCycleTmux` SHALL invoke `hexokit daemon stop` with `prependPathEnv(home)` and timeout `cycleTmuxOpTimeout` **before** invoking `tmux -L <s> kill-server` on any non-`rk-daemon` server or `rk-daemon`.

- **GIVEN** `runCycleTmux` is called with `servers: ["alpha", "rk-daemon", "beta"]`, `restartDaemon: true`, and a non-empty `hexokit` binary path
- **WHEN** `runCycleTmux` executes
- **THEN** `hexokit daemon stop` executes before `tmux -L alpha kill-server`, `tmux -L beta kill-server`, and `tmux -L rk-daemon kill-server`
- **AND** `daemon stop`, `daemon start --if-not-running`, and `update --post-swap` all receive `PATH=<home>/bin:<existing PATH>`

- **GIVEN** `runCycleTmux` is called with `restartDaemon: false`, `hasRkDaemon: false`, or empty `opts.hexokit`
- **WHEN** `runCycleTmux` executes
- **THEN** `hexokit daemon stop` is skipped and every non-empty server in `opts.servers` is still killed via `tmux -L <s> kill-server`

#### R2: Bounded Wait for Killed Sockets to Exit
After issuing `kill-server` for all target servers (`nonDaemon` and, when present, `rk-daemon`), `runCycleTmux` SHALL poll `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` via a shared `tmuxSocketDir(env)` helper at `cycleTmuxSocketPollInterval` (`100ms`) up to `cycleTmuxSocketWaitTimeout` (`5s`) until every killed server's socket file is absent, before starting `hexokit daemon start --if-not-running`. Timeout expiry SHALL be non-fatal so daemon restart still proceeds; context cancellation SHALL return `ctx.Err()` immediately without starting the daemon.

- **GIVEN** killed server socket files exist under `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` and unlink after 2 poll intervals
- **WHEN** `runCycleTmux` runs
- **THEN** `waitForSocketsExit` polls via `sleepCtxFn` until the sockets disappear and returns `nil` early before the full `5s` timeout
- **AND** `hexokit daemon start --if-not-running` runs only after those sockets are gone

- **GIVEN** a killed server socket file remains on disk beyond `cycleTmuxSocketWaitTimeout` (`5s`)
- **WHEN** `runCycleTmux` runs
- **THEN** `waitForSocketsExit` stops polling once the timeout budget is reached and returns `nil`
- **AND** `runCycleTmux` proceeds to `hexokit daemon start --if-not-running`

- **GIVEN** no target socket files exist on disk when polling begins
- **WHEN** `waitForSocketsExit` runs
- **THEN** it returns `nil` immediately with zero calls to `sleepCtxFn`

- **GIVEN** `ctx` is cancelled while `waitForSocketsExit` is polling
- **WHEN** `sleepCtxFn` returns `ctx.Err()`
- **THEN** `runCycleTmux` returns `ctx.Err()` immediately and does not invoke `hexokit daemon start`

#### R3: Unit Test Coverage for Ordering and Socket Wait
`src/cmd/shll/cycle_tmux_test.go` SHALL verify the daemon-stop-first command ordering, `PATH` environment propagation on `daemon stop`/`daemon start`/`--post-swap`, and all four socket-exit wait paths (disappears mid-poll, timeout bound reached, absent immediately, context cancellation) without wall-clock sleeps or process-env mutation.

- **GIVEN** unit tests in `src/cmd/shll/cycle_tmux_test.go` using `fakeRunner`, `sleepCtxFn`, and a temp `TMUX_TMPDIR` via `opts.env`
- **WHEN** `go test -race ./...` runs under `src/`
- **THEN** all ordering and socket-wait tests pass deterministically with zero races

### Standards: Update Contract Alignment

#### R4: Canonical Standard and Embedded Copy Stay Synchronized
`docs/site/standards/update.md` SHALL document that `shll _cycle-tmux` stops the HexoKit daemon before killing `< 3.8` tmux servers, waits bounded for killed sockets to exit, and restarts `hexokit daemon start --if-not-running` on managed `tmux >= 3.8`, and `src/cmd/shll/standards/update.md` SHALL be synced byte-identically via `./scripts/sync-standards.sh`.

- **GIVEN** `docs/site/standards/update.md` is updated with the new `_cycle-tmux` sequence
- **WHEN** `./scripts/sync-standards.sh` is executed and `TestStandardsEmbedMatchesCanonical` runs
- **THEN** `src/cmd/shll/standards/update.md` matches `docs/site/standards/update.md` byte-for-byte and the drift-guard test passes

## Tasks

### Phase 1: Core Implementation

- [x] T001 Reorder `runCycleTmux` in `src/cmd/shll/cycle_tmux.go` to run `hexokit daemon stop` before killing `nonDaemon` and `rk-daemon` tmux servers, extract shared `tmuxSocketDir(env)` helper reused by `probeLiveOldTmuxServers`, add optional `env` field on `cycleTmuxOpts`, and implement bounded `waitForSocketsExit` with named constants `cycleTmuxSocketWaitTimeout` (`5s`) and `cycleTmuxSocketPollInterval` (`100ms`) <!-- R1, R2 -->

### Phase 2: Tests & Standards Alignment

- [x] T002 [P] Update `TestRunCycleTmux_OrderingAndPathEnv` and add deterministic unit tests for socket-exit polling (mid-poll removal, timeout expiry, already absent, context cancellation) in `src/cmd/shll/cycle_tmux_test.go` <!-- R1, R2, R3 -->
- [x] T003 [P] Update `docs/site/standards/update.md` line 26 to describe stopping `hexokit daemon stop` before killing `< 3.8` tmux servers and waiting bounded for sockets to exit, then run `./scripts/sync-standards.sh` to update `src/cmd/shll/standards/update.md` <!-- R4 -->

### Phase 3: Verification

- [x] T004 Run `just test` and `(cd src && go test -race ./...)` to verify all packages, standards drift guards, and race checks pass cleanly <!-- R1, R2, R3, R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `runCycleTmux` in `src/cmd/shll/cycle_tmux.go` runs `hexokit daemon stop` with `prependPathEnv(home)` before every `tmux -L <s> kill-server` call (both `nonDaemon` and `rk-daemon`) when `(opts.restartDaemon || hasRkDaemon) && opts.hexokit != ""`
- [x] A-002 R2: `runCycleTmux` polls `${TMUX_TMPDIR:-/tmp}/tmux-<uid>/` for all killed server sockets via `waitForSocketsExit` (bounded by `cycleTmuxSocketPollInterval = 100ms` and `cycleTmuxSocketWaitTimeout = 5s`) before calling `hexokit daemon start --if-not-running`
- [x] A-003 R4: `docs/site/standards/update.md` reflects the stop-daemon-first and bounded socket-wait `_cycle-tmux` behavior, and `src/cmd/shll/standards/update.md` matches it byte-for-byte

### Behavioral Correctness

- [x] A-004 R1: `TestRunCycleTmux_OrderingAndPathEnv` asserts `hexokit daemon stop` precedes `tmux -L alpha kill-server`, `tmux -L beta kill-server`, and `tmux -L rk-daemon kill-server`, followed by `hexokit daemon start --if-not-running`, `hexokit update --help`, and `hexokit update --post-swap` with `PATH=<home>/bin:...` on `daemon stop`, `daemon start`, and `update --post-swap`

### Scenario Coverage

- [x] A-005 R3: Unit tests in `src/cmd/shll/cycle_tmux_test.go` cover sockets disappearing after N polls (daemon start runs only after removal) and immediate return with zero sleeps when sockets are already absent
- [x] A-006 R3: `just test` and `(cd src && go test -race ./...)` (including `TestStandardsEmbedMatchesCanonical` and `TestCycleTmuxCmd_HiddenFromHelpAndHelpDump`) pass with zero failures

### Edge Cases & Error Handling

- [x] A-007 R2: When a socket file remains on disk past `cycleTmuxSocketWaitTimeout`, `waitForSocketsExit` exits cleanly without hanging and `runCycleTmux` still executes `hexokit daemon start --if-not-running`
- [x] A-008 R2: When `ctx` is cancelled while waiting for sockets to exit, `runCycleTmux` returns `ctx.Err()` promptly and does not invoke `hexokit daemon start`
- [x] A-009 R1: When `opts.hexokit == ""` or neither `opts.restartDaemon` nor `hasRkDaemon` is set, `daemon stop` is not invoked and `kill-server` still runs for target servers

### Code Quality

- [x] A-010 Pattern consistency: All subprocess invocations route through `internal/proc` with `context.WithTimeout` (Constitution Principle I); timeout and poll interval use named constants (no magic numbers); `runCycleTmux` and `waitForSocketsExit` remain focused and readable
- [x] A-011 No unnecessary duplication: `${TMUX_TMPDIR:-/tmp}/tmux-<uid>` socket-directory resolution is shared between `probeLiveOldTmuxServers` and `runCycleTmux` via `tmuxSocketDir(env)`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change reorders existing teardown steps and adds bounded socket-exit polling without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Run `hexokit daemon stop` before killing non-daemon `< 3.8` tmux servers and `rk-daemon` in `runCycleTmux` | Locked in plan Decisions table and Step S1 Brief (`26-12-17-tmux-kill-hang-and-test-pin.md`) | S:95 R:90 A:95 D:95 |
| 2 | Confident | Track socket-wait elapsed time by summing `interval` per `sleepCtxFn` call (`elapsed += interval`) alongside `ctx.Err()` | Ensures real `5s` bounded wait in production via `defaultCycleSleep` while allowing instant, deterministic mocked-sleep unit tests without busy-spinning | S:80 R:95 A:90 D:85 |
| 3 | Confident | Treat socket-wait timeout as non-fatal and proceed to `hexokit daemon start --if-not-running` | Avoids leaving the user without a running daemon if a single unrelated/stuck socket fails to unlink within 5s | S:70 R:90 A:75 D:70 |
| 4 | Certain | Add optional `env func(string) string` on `cycleTmuxOpts` (defaulting to `os.Getenv`) rather than calling `t.Setenv` or mutating process env | Mirrors `probeLiveOldTmuxServers(ctx, env)` in the same file and keeps unit tests race-clean | S:85 R:95 A:95 D:90 |

4 assumptions (2 certain, 2 confident, 0 tentative).
