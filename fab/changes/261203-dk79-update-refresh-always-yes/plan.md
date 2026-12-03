# Plan: shll update's agent-skill refresh is always prompt-free

**Change**: 261203-dk79-update-refresh-always-yes
**Intake**: `intake.md`

## Requirements

### cli/setup: The update self-refresh argv

#### R1: `refreshArgv` always carries `--yes`
`refreshArgv` SHALL take no parameters and SHALL always return `[shll, setup, agent, --yes]`, built from the existing `shllTargetToken`, `setupSub`, `setupAgentLeaf`, and `yesFlag` constants (no new magic strings). It MUST remain the single source of truth shared by the live refresh subprocess and the `shll update --dry-run` preview line.

- **GIVEN** any `shll update` run
- **WHEN** the refresh argv is composed
- **THEN** it is exactly `shll setup agent --yes`
- **AND** no caller can obtain a `--yes`-less refresh argv

### cli/update: End-of-run agent-skill refresh

#### R2: The live refresh never depends on the `--yes` flag
When a prior `shll setup agent` placement exists, `shll update` SHALL end its write phase by running `shll setup agent --yes` as a subprocess, whether or not `--yes`/`-y` was passed to `shll update`. The `yes` parameter SHALL be removed from `runUpdate` and `refreshPlacedAgentSkills` (an accepted-and-ignored parameter reads as live plumbing).

- **GIVEN** a placement exists and hexokit has new wiring to write
- **WHEN** the user runs `shll update` with no flags
- **THEN** the refresh subprocess argv is `shll setup agent --yes`
- **AND** the run reaches the summary tail without any confirmation prompt

#### R3: `--yes` / `-y` on `shll update` is an accepted, visible no-op
`shll update` MUST keep registering `--yes` with shorthand `-y`. The flag MUST parse without error and MUST NOT change any behavior. It SHALL stay visible in `shll update --help` (not hidden, not deprecated) with usage text stating it is accepted for compatibility and has no effect. The `Long` help SHALL describe the refresh as always forwarding `--yes`, and MUST still contain the literal `--skip-brew-update`.

- **GIVEN** HexoKit's dashboard runs `shll update --yes`
- **WHEN** the command executes
- **THEN** it is accepted with no unknown-flag error and no deprecation output
- **AND** the refresh argv is identical to the flag-less run

#### R4: The dry-run preview is unconditional under the placement gate
Under `--dry-run`, when a placement exists, the preview SHALL print `Then: shll setup agent --yes (refresh placed agent skills)` regardless of the `--yes` flag, and SHALL spawn nothing. With no placement the line MUST be omitted.

- **GIVEN** a placement exists
- **WHEN** the user runs `shll update --dry-run`
- **THEN** stdout contains `Then: shll setup agent --yes (refresh placed agent skills)`
- **AND** no refresh subprocess is spawned

#### R5: Everything else about the refresh and the run is unchanged
The placement gate, subprocess (not in-process) execution, ordering after the roster loop, `proc.RunForeground` transport, and best-effort semantics (shll off PATH → silent skip; other failure → `(continuing)` warning; never changes the exit code) MUST be preserved. Per-tool delegated argvs (`<tool> update [--skip-brew-update]`) and the shll self-upgrade MUST NOT carry `--yes`. Standalone `shll setup agent`, bare `shll setup`, the hidden `shll agent-setup`, and `shll install` MUST be untouched.

- **GIVEN** a placement exists and roster tools are installed
- **WHEN** `shll update` runs
- **THEN** `--yes` appears only in the refresh argv, never in a `<tool> update` or `brew upgrade` argv
- **AND** **GIVEN** no placement exists **THEN** no refresh subprocess is spawned and no header prints

### docs: User-facing documentation

#### R6: User docs state the refresh is prompt-free
`README.md` (§ `shll update`, and the `shll update` sentence in § `shll setup agent`) and `docs/site/skill.md` (the `shll update` line) SHALL state that the end-of-run refresh runs with `--yes` and never prompts. The embedded copy `src/cmd/shll/skill/skill.md` MUST match `docs/site/skill.md` (synced via `scripts/sync-standards.sh`).

- **GIVEN** `docs/site/skill.md` was edited
- **WHEN** `TestSkillEmbedMatchesCanonical` runs
- **THEN** it passes

### Non-Goals

- Making `shll update --dry-run` delegate to `hexokit agent setup --dry-run` for a real preview of hook writes.
- Any hexokit/run-kit repo change (e.g. the dashboard dropping its now-redundant `--yes`).
- Changing standalone `shll setup agent`'s prompt behavior.
- Reordering the refresh relative to the summary tail, or moving it to the null-stdin transport.
- Editing `docs/site/standards/update.md` — it is producer-facing for roster tools and stays accurate.

### Design Decisions

#### Update's agent-skill refresh always forwards `--yes`
**Decision**: `shll update`'s end-of-run refresh always runs `shll setup agent --yes`; `shll update --yes`/`-y` stays registered as a visible, documented no-op.
**Why**: An intermittent default-N prompt at the end of a long update is missed, hangs a walked-away run before the summary tail and digest, and leaves the machine half-wired on a reflexive Enter. It also contradicts the toolkit's own update standard ("Prompt-free, unconditionally" — invoking `update` is the consent). The consent it protected is thin: the refresh is placement-gated (the user already opted in), `shll install` already forwards `--yes`, and hexokit's merge is idempotent and non-clobbering. The flag stays accepted because HexoKit's dashboard passes it.
**Rejected**: Keeping the consent gate on attended runs (the 3ovi position — superseded); replacing the prompt with a "run `shll setup agent`" notice (missed just like a prompt, leaves machines half-wired); flipping hexokit's prompt default (other repo, does not fix the walked-away hang); TTY detection or a timed prompt (a pane-TTY-but-unattended session is undetectable); hiding or deprecating the flag (cobra's deprecation line would print on every dashboard run; a flag a first-party caller passes should be documented).
*Introduced by*: 261203-dk79-update-refresh-always-yes

## Tasks

### Phase 2: Core Implementation

- [x] T001 In `src/cmd/shll/agent_setup.go`, make `refreshArgv()` parameterless and always return `[shll setup agent --yes]`; drop the `yes` parameter from `refreshPlacedAgentSkills`; rewrite the stale doc comments on both. Update `TestRefreshArgv_NewSpelling` in `src/cmd/shll/setup_test.go` to assert the single argv. <!-- R1 -->
- [x] T002 In `src/cmd/shll/update.go`, drop `yes` from `runUpdate`'s signature and from the `RunE` call (flag stays registered, value unread); call `refreshArgv()` / `refreshPlacedAgentSkills` without it in the dry-run preview and the live path; reword `updateYesUsage` and the `Long` refresh paragraph (keeping the `--skip-brew-update` literal); fix the stale comments on `updatePreviewSkillRefreshFmt`, `updateYesUsage`, and `runUpdate`. <!-- R2 R3 R4 -->
- [x] T003 In `src/cmd/shll/update_test.go`, drop the removed argument at every `runUpdate(` call site, move every assertion and fixture keyed on the two-token `setup agent` refresh argv to `setup agent --yes` (including the `len(Args) == 2` fixtures in `TestUpdate_RefreshFailureWarnsAndContinues` and `TestUpdate_RefreshSubprocessKeepsForegroundTransport`), and rework the `--yes` tests: default-path refresh carries `--yes`, the flag is accepted through cobra and changes nothing, `--dry-run --yes` equals `--dry-run`, and `--yes` never leaks into a non-refresh argv even with a placement. <!-- R2 R3 R4 R5 -->

### Phase 4: Polish

- [x] T004 Update `README.md` (§ `shll update` and the `shll update` sentence under § `shll setup agent`) and the `shll update` line in `docs/site/skill.md` to state the refresh runs with `--yes` and never prompts; run `scripts/sync-standards.sh` so `src/cmd/shll/skill/skill.md` matches. <!-- R6 -->
- [x] T005 Run `gofmt`, `go vet`, `go build`, and the full `go test ./...` suite from `src/`; confirm `shll update --help` renders the new text and `--yes`/`-y` parse. <!-- R1 R2 R3 R4 R5 R6 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `refreshArgv` is parameterless and returns exactly `[shll, setup, agent, --yes]` from existing constants.
- [x] A-002 R2: With a placement and no flag, the refresh subprocess argv is `shll setup agent --yes`; `runUpdate` and `refreshPlacedAgentSkills` no longer take a `yes` parameter.
- [x] A-003 R3: `shll update` registers `--yes` with shorthand `-y`, visible in help, with usage text saying it is accepted for compatibility and has no effect.
- [x] A-004 R4: `shll update --dry-run` with a placement prints `Then: shll setup agent --yes (refresh placed agent skills)` and spawns nothing.
- [x] A-005 R6: `README.md` and `docs/site/skill.md` state the refresh runs with `--yes` and never prompts; the embedded skill copy matches the canonical file.

### Behavioral Correctness

- [x] A-006 R2: A flag-less `shll update` no longer runs the two-token `shll setup agent` refresh — no code path composes a `--yes`-less refresh argv.
- [x] A-007 R3: `shll update --yes` and `shll update -y` execute without an unknown-flag error or deprecation output and produce the same refresh argv as the flag-less run.
- [x] A-008 R3: The `Long` help describes the refresh as always forwarding `--yes` and still contains the literal `--skip-brew-update`.

### Scenario Coverage

- [x] A-009 R2: A test drives a flag-less run with a placement and asserts the `shll setup agent --yes` subprocess.
- [x] A-010 R4: Tests cover the dry-run preview with a placement (line present, nothing spawned), without a placement (line absent), and `--dry-run --yes` matching `--dry-run`.
- [x] A-011 R3: A test executes `shll update --yes` / `-y` through cobra.

### Edge Cases & Error Handling

- [x] A-012 R5: With no placement, no refresh subprocess is spawned and the negative assertion targets the new three-token argv (not vacuous).
- [x] A-013 R5: A failing refresh subprocess still warns `(continuing)` and leaves the exit code unchanged; shll off PATH still skips silently; the refresh still uses `proc.RunForeground`.
- [x] A-014 R5: `--yes` appears in no `<tool> update` or `brew upgrade` argv, proven with a placement present.
- [x] A-015 R5: Standalone `shll setup agent`, bare `shll setup`, hidden `shll agent-setup`, and `shll install` code paths and their tests are unmodified and pass.

### Code Quality

- [x] A-016 Pattern consistency: New code follows naming and structural patterns of surrounding code
- [x] A-017 No unnecessary duplication: Existing utilities reused where applicable.
- [x] A-018 No magic strings: the refresh argv and help text use the existing named constants; no new literals for tool or flag names
- [x] A-019 Subprocess routing: the refresh still goes through `internal/proc`, never raw `os/exec`
- [x] A-020 Readability: no dead parameters or stale comments remain describing `--yes` threading through `shll update`.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/cmd/shll/update_test.go:2090` — `TestUpdate_DryRunYesMatchesDryRun` at line 2496 now exercises the same placed, flag-less dry-run through Cobra and checks both the preview line and the absence of a refresh subprocess. It covers both assertions in `TestUpdate_DryRunPreviewsSkillRefresh`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | `TestUpdate_YesThreadsIntoRefresh` and `TestUpdate_DryRunPreviewsYesRefresh` are replaced by cobra-driven "flag changes nothing" tests rather than kept under their old names | The intake allows either folding or re-purposing; with `yes` gone from the `runUpdate` seam the only way to exercise the flag is through the cobra command | S:60 R:90 A:80 D:65 |
| 2 | Confident | The cobra-driven flag tests swap the package's proc runner fake and placement env the same way existing cobra-level tests in the package do, rather than adding a new seam | code-quality.md: follow existing patterns; no production seam is added for tests (Constitution § Test Integrity) | S:50 R:90 A:75 D:70 |

2 assumptions (0 certain, 2 confident, 0 tentative).
