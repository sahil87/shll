# Plan: Self-Update Re-Exec & Scoped Agent Setup

**Change**: 261217-yh04-update-self-reexec-scoped-agent-setup
**Intake**: `intake.md`

## Requirements

### Non-Goals

- Modifying `src/cmd/shll/check_updates.go`, `src/cmd/shll/shell_setup.go`, `src/cmd/shll/shell_init.go` (owned by parallel Wave 1 change `S2`) or `src/cmd/shll/cycle_tmux.go` (owned by parallel Wave 1 change `S3`).
- Adding any new top-level CLI subcommand or flag (Constitution VII).

### Design Decisions

#### Platform-isolated `proc.ExecSelf` for in-place self-re-exec
**Decision**: Isolate `syscall.Exec` behind `proc.ExecSelf(argv0 string, argv []string, envv []string) error` in `src/internal/proc/exec_unix.go` (`//go:build unix`) and `src/internal/proc/exec_other.go` (`//go:build !unix`, returning `proc.ErrExecUnsupported`), wired via a package-level `reexecSelfFn` test seam in `src/cmd/shll/update.go`.
**Why**: Satisfies Constitution Principle I (all process execution through `internal/proc`) and Cross-Platform Behavior (mirrors `detach_unix.go`/`detach_other.go`) while allowing unit tests to verify exact `argv0`, `argv`, and `envv` without replacing the test process.
**Rejected**: Calling `syscall.Exec` directly from `src/cmd/shll/update.go` (leaks platform-specific `syscall` details into command code and breaks non-Unix compilation).
*Introduced by*: 261217-yh04-update-self-reexec-scoped-agent-setup

#### Swap `shll (self)` first and re-exec before `--allow-major` evaluation
**Decision**: When `shll (self)` is in `swaps`, `SHLL_REEXEC != "1"`, and `!opts.dryRun`, download/verify/swap only `shll (self)` first and hand off via `proc.ExecSelf` before evaluating the `--allow-major` refusal guard or swapping any other tool.
**Why**: Eliminates the 2–3× `shll update` convergence loop so newly shipped updater logic (managed `tmux`, `_cycle-tmux`, updated refusal copy and flags) runs on the very first invocation. Running before `--allow-major` ensures a self-update is never blocked and the new binary evaluates `--allow-major` with its latest messaging.
**Rejected**: Swapping `shll` alongside all other tools in a single `InstallAll` batch (old in-memory binary skips newly introduced steps) or gating self-update behind `--allow-major` (leaves users on stale refusal copy/flags).
*Introduced by*: 261217-yh04-update-self-reexec-scoped-agent-setup

#### Scope `refreshPlacedAgentSkills` to agent-relevant swaps and carry `SHLL_REEXEC=1` across handoff
**Decision**: On non-`--setup` `shll update` runs, invoke `refreshPlacedAgentSkills` only when `{shll, hexokit, gig, fab-kit}` actually swapped (including `SHLL_REEXEC=1` pass 2 after a pass-1 self-swap) or `migratedFromBrew` is true, and mirror the same predicate in `--dry-run` preview.
**Why**: Prevents tearing down and re-installing all 6 agent harnesses' hooks on `tmux`-only, `wt`/`tu`/`hop`-only, or no-op updates while guaranteeing that a `shll`-only self-update still refreshes newly shipped embedded skill content on pass 2.
**Rejected**: Running `refreshPlacedAgentSkills` unconditionally on every `shll update` (excessive hook churn) or omitting the `reexeced` carry-over (would skip skill refresh when `shll` itself was the only tool updated).
*Introduced by*: 261217-yh04-update-self-reexec-scoped-agent-setup

### internal/proc: In-Place Process Replacement

#### R1: Platform-Isolated `proc.ExecSelf`
`src/internal/proc` SHALL export `ErrExecUnsupported` and `ExecSelf(argv0 string, argv []string, envv []string) error`. On `unix` builds (`//go:build unix`), `ExecSelf` SHALL invoke `syscall.Exec(argv0, argv, envv)`. On `!unix` builds (`//go:build !unix`), `ExecSelf` SHALL return `ErrExecUnsupported`.

- **GIVEN** a Unix build target (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`)
- **WHEN** `proc.ExecSelf(argv0, argv, envv)` is compiled and called
- **THEN** it delegates directly to `syscall.Exec(argv0, argv, envv)` without importing `os/exec` or `syscall` in `src/cmd/shll/`

- **GIVEN** a non-Unix build target (`!unix`)
- **WHEN** `proc.ExecSelf` is called
- **THEN** it returns an error matching `errors.Is(err, proc.ErrExecUnsupported)`

### cli/update: Self-Update Re-Exec Handoff

#### R2: Swap `shll (self)` First & Hand Off via `SHLL_REEXEC=1`
When `shll (self)` is present in `swaps`, `env("SHLL_REEXEC") != "1"`, and `!opts.dryRun`, `runUpdateWithOptions` SHALL download, SHA256-verify, and atomically swap **only** `shll (self)` first (leaving all other targets untouched), print a one-line handoff message to `stdout` (`Updated shll <before> -> <after> — re-running with the new shll to finish updating...`, or `Installed shll <after> — re-running with the new shll to finish updating...` when `beforeVer == ""`), and invoke `reexecSelfFn` with `filepath.Join(releases.BinDir(home), shllSelf.Name)`, original `os.Args` (via `osArgsFn()`), and `osEnvironFn()` with any existing `SHLL_REEXEC=` entry replaced by `SHLL_REEXEC=1`.

- **GIVEN** `shll` (`0.3.11 -> 0.3.16`), `wt`, and `tmux` all need swapping, `SHLL_REEXEC` is unset, and `dryRun` is false
- **WHEN** `runUpdateWithOptions` executes
- **THEN** only `shll (self)` is downloaded and swapped on disk (`wt` and `tmux` remain untouched)
- **AND** stdout contains `Updated shll 0.3.11 -> 0.3.16 — re-running with the new shll to finish updating...`
- **AND** `reexecSelfFn` is called with `<home>/bin/shll`, the original argv slice, and an env slice containing exactly one `SHLL_REEXEC=1` entry

- **GIVEN** `shll` needs swapping and `dryRun` is true
- **WHEN** `runUpdateWithOptions` executes
- **THEN** `shll` is NOT downloaded or swapped and `reexecSelfFn` is NOT called

- **GIVEN** `shll` needs swapping and `releases.InstallAll` fails for `shll (self)`
- **WHEN** `runUpdateWithOptions` executes
- **THEN** stderr receives `shll update: shll (self): <err>`, `reexecSelfFn` is NOT called, and `runUpdateWithOptions` returns `errSilent`

- **GIVEN** `reexecSelfFn` returns `proc.ErrExecUnsupported`
- **WHEN** `runUpdateWithOptions` handles the fallback
- **THEN** stdout contains `Action required: shll updated itself — re-run 'shll update' to complete the remaining updates.` and `runUpdateWithOptions` returns `nil`

- **GIVEN** `reexecSelfFn` returns an unexpected non-`ErrExecUnsupported` error
- **WHEN** `runUpdateWithOptions` handles the error
- **THEN** stderr logs the exec error, stdout contains the `Action required:` re-run notice, and `runUpdateWithOptions` returns `errSilent`

#### R3: Pre-`--allow-major` Ordering, Infinite-Loop Guard & Pass-2 Continuity
The self-swap + re-exec handoff SHALL execute before the `majorGuardTriggered && !opts.allowMajor` refusal check. When `env("SHLL_REEXEC") == "1"`, `runUpdateWithOptions` SHALL NOT re-exec again (even if `shll` appears in `swaps`), and SHALL carry `reexeced == true` into pass 2's agent-skill refresh and `ensureUpdateShellWiring` first-direct-install check (`selfFirstDirect || reexeced`).

- **GIVEN** `shll` is outdated, `hexokit` crosses a major boundary, `allowMajor` is false, and `SHLL_REEXEC` is unset
- **WHEN** `runUpdateWithOptions` executes
- **THEN** `shll (self)` swaps first and calls `reexecSelfFn` with the original args instead of refusing in the old binary

- **GIVEN** `SHLL_REEXEC=1` is set and `shll` appears in `swaps`
- **WHEN** `runUpdateWithOptions` executes
- **THEN** `reexecSelfFn` is NOT called and the normal update loop completes all swaps

- **GIVEN** `SHLL_REEXEC=1` is set and `total == 0 && len(legacyCleanups) == 0` (e.g. pass 2 after a `shll`-only update) with previously placed agent skills
- **WHEN** `runUpdateWithOptions` executes without `--setup`
- **THEN** `refreshPlacedAgentSkills` runs so the new `shll` refreshes placed skills

### cli/update: Conditional Agent Skill Refresh

#### R4: Scope `refreshPlacedAgentSkills` to Agent-Relevant Changes
In non-`--setup` runs, `runUpdateWithOptions` SHALL invoke `refreshPlacedAgentSkills` ONLY when at least one agent-relevant tool (`shll`, `hexokit`, `gig`, `fab-kit`) swapped successfully (including `reexeced == true` from pass 1) OR `migratedFromBrew == true`. When `--setup` is explicitly passed, `runPostInstallSetup` SHALL ALWAYS run. In `--dry-run` (`previewDirectUpdate`, non-`--setup`), the `Then: shll setup agent --yes (...)` line SHALL be printed ONLY when skills were previously placed AND (`len(legacyCleanups) > 0` OR any entry in `swaps` is an agent-relevant tool).

- **GIVEN** previously placed agent skills exist and `shll update` swaps only `tmux` (or only `wt`/`tu`/`hop`, or swaps nothing with `SHLL_REEXEC` unset)
- **WHEN** `runUpdateWithOptions` executes without `--setup`
- **THEN** `refreshPlacedAgentSkills` is NOT invoked (no `shll setup agent --yes` subprocess)

- **GIVEN** previously placed agent skills exist and `shll update` swaps `hexokit`, `gig`, or `fab-kit` (or `migratedFromBrew` is true)
- **WHEN** `runUpdateWithOptions` executes without `--setup`
- **THEN** `refreshPlacedAgentSkills` IS invoked (`shll setup agent --yes`)

- **GIVEN** `opts.setup` is true and only `tmux` swaps (or `total == 0`)
- **WHEN** `runUpdateWithOptions` executes
- **THEN** `runPostInstallSetup` runs unconditionally

- **GIVEN** previously placed agent skills exist and `opts.dryRun` is true without `--setup`
- **WHEN** `previewDirectUpdate` previews a `wt`-only or `tmux`-only swap versus a `hexokit`/`gig`/`fab-kit`/`shll` swap
- **THEN** the `Then: shll setup agent --yes` preview line is omitted for `wt`/`tmux`-only and included for agent-relevant swaps or legacy Brew cleanups

## Tasks

### Phase 1: Setup

- [x] T001 Add platform-isolated `proc.ExecSelf` and `proc.ErrExecUnsupported` in `src/internal/proc/exec.go`, `src/internal/proc/exec_unix.go`, and `src/internal/proc/exec_other.go` with unit tests in `src/internal/proc/proc_test.go` <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Implement `shll (self)` swap-first + `reexecSelfFn` handoff (`SHLL_REEXEC=1`, `withEnvVar` deduplication, pre-`--allow-major` ordering, `ErrExecUnsupported` / exec-error handling, and pass-2 `reexeced` continuity) in `src/cmd/shll/update.go` <!-- R2 --> <!-- R3 -->
- [x] T003 Implement `isAgentRelevantTool` (`shll`, `hexokit`, `gig`, `fab-kit`) and gate `refreshPlacedAgentSkills` + `--dry-run` preview in `src/cmd/shll/update.go` <!-- R4 -->

### Phase 3: Integration & Edge Cases

- [x] T004 Update affected existing tests and add comprehensive unit tests for self-reexec handoff, pre-`--allow-major` ordering, `SHLL_REEXEC=1` guard, fallback/error handling, `--dry-run`, and conditional `refreshPlacedAgentSkills` in `src/cmd/shll/update_test.go` <!-- R2 --> <!-- R3 --> <!-- R4 -->

### Phase 4: Verification

- [x] T005 Run `go test -race ./...` in `src/`, cross-compile all 4 supported `GOOS`/`GOARCH` targets (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`), and confirm no S2/S3 files were modified <!-- R1 --> <!-- R2 --> <!-- R3 --> <!-- R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/proc` exports `ErrExecUnsupported` and `ExecSelf` with `//go:build unix` (`syscall.Exec`) and `//go:build !unix` (`ErrExecUnsupported`), and `src/cmd/shll/` has zero direct `syscall` or `os/exec` imports
- [x] A-002 R2: When `shll (self)` is in `swaps`, `SHLL_REEXEC != "1"`, and `!dryRun`, `shll update` swaps only `shll (self)`, prints the handoff line, and invokes `reexecSelfFn` with `<home>/bin/shll`, original argv, and deduplicated `SHLL_REEXEC=1`
- [x] A-003 R3: Self-swap + re-exec executes before the `--allow-major` refusal guard, never re-execs when `SHLL_REEXEC=1` is already set, and carries `reexeced` into pass-2 agent-refresh and shell-wiring checks
- [x] A-004 R4: Non-`--setup` `refreshPlacedAgentSkills` and `--dry-run` preview run only when `{shll, hexokit, gig, fab-kit}` swapped (or `reexeced` or `migratedFromBrew`), while `--setup` runs unconditionally

### Behavioral Correctness

- [x] A-005 R2: Remaining tools (`wt`, `tmux`, etc.) are NOT downloaded or swapped by the old process prior to `reexecSelfFn` handoff
- [x] A-006 R4: Non-agent updates (`tmux`-only, `wt`/`tu`/`hop`-only) and no-op updates (`total == 0`, `!reexeced`) skip `refreshPlacedAgentSkills` even when skills were previously placed

### Scenario Coverage

- [x] A-007 R2: Unit tests verify `reexecSelfFn` receives `<home>/bin/shll`, original args (including `--allow-major` and scoped tool names), and `SHLL_REEXEC=1` with prior `SHLL_REEXEC=0` deduplicated
- [x] A-008 R3: Unit tests verify pre-`--allow-major` self-reexec handoff, `SHLL_REEXEC=1` no-reexec completion, and pass-2 `total == 0` skill refresh after self-update
- [x] A-009 R4: Unit tests verify `refreshPlacedAgentSkills` skip on `tmux`-only / `wt`-only / no-op, run on `hexokit`/`gig`/`fab-kit`/`reexeced`/`migratedFromBrew`/`--setup`, and matching `--dry-run` preview

### Edge Cases & Error Handling

- [x] A-010 R2: `proc.ErrExecUnsupported` prints `Action required: shll updated itself — re-run 'shll update' to complete the remaining updates.` and returns `nil`; unexpected exec error logs stderr + prints fallback notice and returns `errSilent`
- [x] A-011 R2: Failed `shll (self)` download/verification returns `errSilent` without calling `reexecSelfFn`; `--dry-run` neither swaps `shll` nor calls `reexecSelfFn`; `beforeVer == ""` prints `Installed shll <after> — ...` without double spaces

### Code Quality

- [x] A-012 Pattern consistency: New code follows existing `shll` naming, named constants (no magic strings), focused helpers, and package-level test seam patterns
- [x] A-013 No unnecessary duplication: Existing `releases.InstallAll`, `releases.BinDir`, and `internal/proc` patterns are reused cleanly
- [x] A-014 Cross-platform & disjointness: `go test -race ./...` passes, all 4 `darwin`/`linux` × `amd64`/`arm64` targets build cleanly, and no S2/S3 files (`check_updates.go`, `shell_setup.go`, `shell_init.go`, `cycle_tmux.go`) are modified

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Place `ErrExecUnsupported` in `src/internal/proc/exec.go` alongside `exec_unix.go` and `exec_other.go` | Keeps `proc.go` untouched and mirrors `detach_unix.go`/`detach_other.go` cleanly | S:85 R:95 A:95 D:90 |
| 2 | Certain | Use `osArgsFn` and `osEnvironFn` package-level seams alongside `reexecSelfFn` in `src/cmd/shll/update.go` | Allows parallel-safe, deterministic unit tests for exact `argv` and `SHLL_REEXEC=1` deduplication without mutating process-global `os.Args` or `os.Setenv` | S:80 R:95 A:95 D:90 |
| 3 | Confident | Update existing `TestUpdate_DirectAllAndSubset` / `TestUpdate_ShellWiringDuringUpdate` tests that swap `shll` to pass `SHLL_REEXEC=1` in their test env | Preserves full coverage of the post-swap update loop while dedicated S1 tests cover the `SHLL_REEXEC` unset handoff path | S:75 R:90 A:85 D:85 |

3 assumptions (2 certain, 1 confident, 0 tentative).
