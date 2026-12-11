# Plan: Run hexokit agent teardown before setup

**Change**: 261211-m7y2-hexokit-agent-teardown-before-setup
**Intake**: `intake.md`

## Requirements

### CLI: Agent-setup hexokit delegation

#### R1: Teardown runs before setup on the install path
On the install (non-uninstall, non-print) path of the agent half (`runAgentInstall`), shll SHALL run `hexokit agent teardown` immediately before `hexokit agent setup`, both through `internal/proc` with explicit argument slices. Teardown SHALL receive `--yes` exactly when setup does (the caller's `yes`). Teardown SHALL run via `proc.RunForeground` so the user sees hexokit's own output.

- **GIVEN** a hexokit whose `agent --help` lists `teardown`
- **WHEN** `shll setup agent --yes` runs (or `shll install`'s auto-run, or `shll update`'s refresh subprocess)
- **THEN** the recorded calls are, in order, `hexokit agent --help`, `hexokit agent teardown --yes`, `hexokit agent setup --yes`

- **GIVEN** the same hexokit
- **WHEN** `shll setup agent` runs without `--yes`
- **THEN** shll runs `hexokit agent teardown` and then `hexokit agent setup`, neither with `--yes`

#### R2: Capability probe with silent skip
Before teardown, shll SHALL probe the parent listing `hexokit agent --help` (captured, bounded by a short timeout) and run teardown only when the output contains the literal `teardown` token. When the probe fails, hexokit is absent, or the token is missing, teardown SHALL be skipped with no output, and setup SHALL run exactly as before this change.

- **GIVEN** hexokit v3.34.0, whose `agent --help` lists only `hook` and `setup`
- **WHEN** the agent half runs
- **THEN** no teardown call is made, `hexokit agent setup` still runs, and stderr carries nothing new

- **GIVEN** hexokit is not on PATH
- **WHEN** the agent half runs
- **THEN** both the probe and setup skip silently (no stderr)

#### R3: Setup always runs; failure warnings
Setup SHALL run whatever the teardown outcome. A teardown error or non-zero exit SHALL print a `(continuing)` warning to stderr. When teardown exited 0 and setup then fails (error or non-zero exit), shll SHALL print a distinct warning saying the hooks were removed and are not installed, and naming the restore command (`shll setup agent`). No delegation failure SHALL fail skill placement or change any command's exit code.

- **GIVEN** teardown exits 1
- **WHEN** the agent half runs
- **THEN** stderr carries `hexokit agent teardown exited 1 (continuing)`, setup still runs, and the placement result is unchanged

- **GIVEN** teardown exits 0 and setup exits 1
- **WHEN** the agent half runs
- **THEN** stderr carries the hooks-removed warning naming `shll setup agent`

#### R4: Uninstall and print paths unchanged
`--uninstall` SHALL delegate only `hexokit agent setup --uninstall [--yes]`, with no probe and no teardown. `--print` SHALL make no subprocess calls.

- **GIVEN** a hexokit that advertises teardown
- **WHEN** `shll setup agent --uninstall --yes` runs
- **THEN** the only hexokit call is `hexokit agent setup --uninstall --yes`

### CLI: shll update end-of-run refresh wording

#### R5: Reworded header and preview from one purpose constant
The `shll update` refresh header and dry-run preview line SHALL describe the step as refreshing agent skills and re-wiring agent hooks, with the descriptive phrase drawn from one shared named constant. The preview SHALL keep rendering its argv from `refreshArgv()`.

- **GIVEN** a machine with placed agent skills
- **WHEN** `shll update --dry-run` runs
- **THEN** the preview prints `Then: shll setup agent --yes (refresh agent skills and re-wire agent hooks)`
- **AND** a live run prints the header `Running shll setup agent to refresh agent skills and re-wire agent hooks…` built from the same phrase source

### Docs: help, README, docs site

#### R6: Prose describes teardown-then-setup
`setupAgentLong`, the README (`shll setup agent` section and command table row), `docs/site/skill.md`, `docs/site/standards/install-composition.md` and the `agent_setup.go` doc comments SHALL describe the agent half as running `hexokit agent teardown` (when supported) and then `hexokit agent setup`.

- **GIVEN** a reader of `shll setup agent --help` or the README
- **WHEN** they read what the agent half delegates
- **THEN** it says teardown (when the installed hexokit supports it) runs before setup

### PR evidence

#### R7: Demo captures both probe branches
A `docs/demos/<name>.demo` SHALL capture, through fake executables, a run where hexokit advertises teardown (probe, teardown, setup calls visible) and a run where it does not (setup only), plus the reworded `shll update --dry-run` preview line.

- **GIVEN** `just demo <name>`
- **WHEN** the transcript is produced
- **THEN** it shows `fake hexokit: agent teardown --yes` before `fake hexokit: agent setup --yes` in the supported run, and no teardown in the plain run

### Non-Goals

- Hexokit-side migration (`xk agent setup` removing legacy entries itself) — rejected by the user.
- Detecting legacy hooks before tearing down — would require reading agent config or parsing `xk doctor` (Constitution III).
- Changing the `shll update` refresh's placement gate — users who wired hooks only via `xk agent setup`, or used `--no-agent-setup`, are not migrated by update; `xk doctor` points them at teardown.
- A gig-on-PATH guard before teardown.

### Design Decisions

#### Probe the teardown boundary, unlike the setup family
**Decision**: Probe `hexokit agent --help` for the literal `teardown` token before calling `hexokit agent teardown`; skip silently when absent.
**Why**: `teardown` is missing from the latest hexokit release at the time of the change (v3.34.1), so an unprobed call would print a `(continuing)` warning on every update, install and setup across most machines for a while. The parent listing is probed because `hexokit agent teardown --help` exits 0 on old hexokit (cobra falls back to the parent help).
**Rejected**: Calling teardown unprobed (warning noise on every run); probing the subcommand's own `--help` exit code (false positive on old hexokit).
*Introduced by*: 261211-m7y2-hexokit-agent-teardown-before-setup

#### Always tear down, then set up
**Decision**: Every install-path agent-setup run tears down hexokit's hooks and reinstalls them.
**Why**: Migrates machines off the legacy run-kit-marked hooks (hexokit PR #1321) without shll inspecting agent config; idempotent.
**Rejected**: Conditional teardown on detected legacy hooks (Constitution III); a hexokit-side migration (user decision).
*Introduced by*: 261211-m7y2-hexokit-agent-teardown-before-setup

## Tasks

### Phase 2: Core Implementation

- [x] T001 In `src/cmd/shll/agent_setup.go`, add named constants (`hexokitAgentTeardownArgs`, `hexokitAgentHelpArgs`, `hexokitAgentTeardownToken`, probe timeout, warning formats), a bounded `hexokitSupportsAgentTeardown` probe (literal substring), a `delegateHexokitAgentTeardown` returning whether teardown ran and exited 0, and thread that into `delegateHexokitAgentSetup` so a post-teardown setup failure prints the hooks-removed warning; call teardown from `runAgentInstall` only <!-- R1 R2 R3 R4 -->
- [x] T002 Reword the refresh header (`agent_setup.go`) and dry-run preview format (`src/cmd/shll/update.go`) from one shared purpose constant; update the `refreshPlacedAgentSkills` / `updateYesUsage` / file-header doc comments <!-- R5 R6 -->

### Phase 3: Integration & Edge Cases

- [x] T003 Add tests in `src/cmd/shll/agent_setup_test.go` (supported order with/without yes, unsupported probe, teardown failure, teardown-ok-setup-fail warning, uninstall, print, hexokit absent) and adjust `update_test.go`, `install_test.go`, `setup_test.go` expectations; run `go test ./...` <!-- R1 R2 R3 R4 R5 -->

### Phase 4: Polish

- [x] T004 Update `setupAgentLong` in `src/cmd/shll/setup.go`, `README.md` (§ `shll setup agent` and command table), `docs/site/skill.md`, `docs/site/standards/install-composition.md` after checking the governing standards in `docs/site/standards/` <!-- R6 -->
- [x] T005 Add `docs/demos/agent-teardown.demo` capturing both probe branches and the reworded update preview; run `just demo agent-teardown --before` <!-- R7 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `runAgentInstall` runs `hexokit agent teardown [--yes]` before `hexokit agent setup [--yes]` via `internal/proc`, with `--yes` forwarded exactly when setup gets it
- [x] A-002 R2: Teardown runs only when the bounded `hexokit agent --help` probe output contains `teardown`; otherwise it is skipped with no output
- [x] A-003 R3: Setup runs regardless of teardown outcome; teardown failures warn `(continuing)`; a setup failure after a successful teardown prints the hooks-removed warning naming `shll setup agent`
- [x] A-004 R4: The `--uninstall` and `--print` paths make no probe or teardown call
- [x] A-005 R5: Header and preview both derive their purpose phrase from one named constant; preview argv still comes from `refreshArgv()`
- [x] A-006 R6: Help text, README, `docs/site/skill.md` and `install-composition.md` describe teardown-then-setup
- [x] A-007 R7: `docs/demos/agent-teardown.demo` exists and its transcript shows both probe branches

### Scenario Coverage

- [x] A-008 R1: Tests assert the exact call order (probe, teardown, setup) with and without `--yes`
- [x] A-009 R2: A test with v3.34.0-style help asserts no teardown call and empty stderr; a hexokit-absent test asserts silence
- [x] A-010 R3: Tests cover teardown non-zero (setup still runs) and teardown-ok/setup-fail (hooks-removed warning)
- [x] A-011 R4: Tests assert uninstall makes only the `setup --uninstall` call and print makes no calls

### Edge Cases & Error Handling

- [x] A-012 R3: No delegation failure changes the exit code of `shll setup agent`, `shll install` or `shll update`
- [x] A-013 R2: The probe is bounded by a timeout so a hung `hexokit agent --help` cannot hang the run

### Code Quality

- [x] A-014 Pattern consistency: The probe mirrors `toolSupportsSkipFlag`; delegation mirrors `delegateHexokitAgentSetup`
- [x] A-015 No unnecessary duplication: Existing helpers (`proc.Run`, `proc.RunForeground`, `yesFlag`, `hexokitToolName`) are reused
- [x] A-016 Subprocesses through `internal/proc`: No direct `os/exec` in command code
- [x] A-017 Named constants: New argv slices, tokens, timeouts and warning strings are named constants
- [x] A-018 No regex on tool output: The probe uses a literal substring check
- [x] A-019 Composition: shll shells out to hexokit's CLI and inspects no agent config files

### Security

- [x] A-020 R1: New subprocesses use explicit argument slices with a context; the probe carries a timeout (Constitution I)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Probe timeout reuses the 2s capability-probe convention as its own named constant | Matches `versionTimeout`/`skillProbeTimeout`; intake assumption 14 | S:50 R:90 A:80 D:70 |
| 2 | Confident | Hooks-removed warning names `shll setup agent` as the restore command | The shll-side retry re-runs placement and the delegation; intake decision 3 | S:65 R:90 A:75 D:60 |
| 3 | Confident | Demo named `agent-teardown`, writing its own teardown-advertising fake hexokit into `$HOME/bin` | Default rig fake cannot advertise teardown; intake assumption 17 | S:50 R:90 A:60 D:50 |
| 4 | Confident | `docs/site/standards/skill.md` historical prose ("delegates … to `hexokit agent setup`") left as is | It records the setup design, which still holds; teardown is a manager detail | S:45 R:90 A:65 D:55 |

4 assumptions (0 certain, 4 confident, 0 tentative).
