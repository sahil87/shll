# Plan: shll update installs missing roster tools

**Change**: 261203-455i-update-installs-missing-tools
**Intake**: `intake.md`

## Requirements

### CLI: Shared installation

#### R1: Share roster classification and install operations
Both commands MUST use the same Homebrew presence and delegated state classification, per-formula trust and install sequence, and delegated pre-install recheck. Install steps MUST use the existing prompt-free streamed transport, caller-specific diagnostics, and brew-before-delegated order. The standalone install command MUST preserve its existing output, setup, flags, and exit behavior.

- **GIVEN** a missing Homebrew formula and a delegated tool whose prerequisite is unavailable
- **WHEN** either command classifies and installs the roster
- **THEN** it installs the formula after attempting trust when enabled and emits the existing delegated skip note.

### CLI: Update execution

#### R2: Install missing targets before upgrading present targets
Update MUST snapshot the selected roster with concurrent read-only probes. After its one metadata refresh and selected Homebrew shll self-upgrade, it MUST check initially missing targets again, install the ones still missing in install order, and update only targets present in the first snapshot. A target that appeared after the self step MUST keep its progress slot and receive a note instead of an install or update. Refresh failure remains fatal before tool work. Self-upgrade and per-tool failures MUST be aggregated while the remaining steps continue. Trust failures warn without failing the install step.

- **GIVEN** shll is brew-managed, gig is missing, and wt is present
- **WHEN** refreshing and upgrading shll pulls in gig
- **THEN** update reports gig in its install slot and delegates wt's update after the install phase.
- **GIVEN** a missing formula and another actionable target
- **WHEN** the missing formula's install fails
- **THEN** subsequent actions run and the final status is exit 1.

#### R3: Apply the same selection rules to scoped runs
A named missing roster tool MUST be installable. Unknown names MUST fail before any subprocess, and legacy aliases MUST still resolve with a notice. A named shll on a non-Homebrew build MUST report `shll update: shll: not installed` and exit 1 before any writes. Delegated platform refusals and unavailable prerequisites MUST print the shared skip notes and succeed. An entirely skipped subset MUST finish after its notes without refreshing Homebrew.

- **GIVEN** gig is absent and rk-desktop reports a platform refusal
- **WHEN** each is selected in its own update run
- **THEN** the gig run installs it and the rk-desktop run prints a note and exits 0 without any writes.

#### R4: Include installation in progress and success reporting
The total MUST count selected actionable self-upgrade, install, and update slots up front. Install slots MUST use the same headers, streamed heartbeat and OSC progress as update slots. The existing tail wording and placement-gated agent refresh MUST remain in use. A delegated prerequisite lost during the run MUST retain its progress slot and count as a non-failing skip. A successful fresh install with a readable version MUST appear as `{tool} installed {version}` in the digest without release notes, including installs pulled in during the self-upgrade.

- **GIVEN** a successful install of gig 0.2.0 and a successful delegated wt update
- **WHEN** both complete
- **THEN** the tail counts both and the digest includes the gig install line without requesting its release notes.

#### R5: Preview the same action plan without writes
Dry-run MUST show selected self trust and upgrade rows, install rows, then update rows, using the live argv builders. A mixed preview MUST name both install and update counts, and an update-only preview MUST retain its existing header. It MUST print delegated skip notes and MUST run zero metadata refreshes, trust writes, installs, or upgrades.

- **GIVEN** a missing gig and a present wt with support for `--skip-brew-update`
- **WHEN** `shll update --dry-run wt gig` is requested
- **THEN** the preview lists gig's install before wt's update and performs no writes.

### Governance and documentation

#### R6: Publish the revised update contract
Help, Constitution V, project context, README, site workflows, installation guide, and the embedded shll skill MUST describe the revised update behavior. The CLI MUST keep its current flags and advertise `--skip-brew-update` in update help. Governing toolkit standards MUST be checked, the skill copy regenerated, and the stale human-curated output spec flagged for its owner.

- **GIVEN** a user consults update help or the published setup and workflow docs
- **WHEN** they look for how to repair missing roster tools
- **THEN** those surfaces describe the new update flow and the delegated platform and prerequisite checks.

#### R7: Verify the implementation and embed
Apply MUST run the full Go module test suite, the command package with the race detector, and the skill sync and drift verification.

- **GIVEN** all implementation and documentation work is complete
- **WHEN** the module and race-enabled command suites run
- **THEN** they pass, including the original install tests and the embedded skill freshness tests.

### Deprecated Requirements

- Whole-roster update previously skipped absent roster tools and could print `No shll tools installed.`; an empty Homebrew roster now triggers installation.
- Explicitly naming an absent roster tool previously failed; only an unavailable named shll self-target retains this error.

## Tasks

### Phase 2: Core Implementation

- [x] T001 Extract shared roster classification and install operations in `src/cmd/shll/install.go` and `src/cmd/shll/brew.go`; run the existing `src/cmd/shll/install_test.go` tests unmodified. <!-- R1 -->
- [x] T002 Implement the selected-roster snapshot and self → install → update sequence in `src/cmd/shll/update.go`, with sequence, no-double-install, and failure tests in `src/cmd/shll/update_test.go`. <!-- R2 -->
- [x] T003 Cover subset selection, aliases, the non-Homebrew self error, and delegated install and skip states in `src/cmd/shll/update.go` and `src/cmd/shll/update_test.go`. <!-- R3 -->

### Phase 3: Integration & Edge Cases

- [x] T004 Wire stable progress, outcome counts, and fresh-install digest entries in `src/cmd/shll/update.go`; verify output and transport wiring in `src/cmd/shll/update_test.go`. <!-- R4 -->
- [x] T005 Render dry-run install rows and mixed counts in `src/cmd/shll/update.go` and `src/cmd/shll/ui.go`; verify previews and absence of writes in `src/cmd/shll/update_test.go`. <!-- R5 -->

### Phase 4: Polish

- [x] T006 Update `src/cmd/shll/update.go` help and its `src/cmd/shll/tools_test.go` roster assertion, `fab/project/constitution.md`, `fab/project/context.md`, `README.md`, `docs/site/workflows.md`, `docs/site/install.md`, and `docs/site/skill.md`. Record the standards check and flag `docs/specs/per-tool-output-separation.md` in the apply report. <!-- R6 -->
- [x] T007 Run `scripts/sync-standards.sh`, verify `src/cmd/shll/skill/skill.md`, and run the full module tests under `src/` and the race suite for `src/cmd/shll`. <!-- R7 -->

## Acceptance

### Functional Completeness

- [ ] A-001 R1: The same classification, install argv, trust handling, and delegated recheck are used by install and update, with the original install goldens still passing.
- [ ] A-002 R2: The selected shll self step runs before repairs, which run before updates of pre-existing tools.
- [ ] A-003 R3: Target resolution, aliases, named installs, and the delegated skip path match the specified selection rules.
- [ ] A-004 R4: Install and update actions share progress, summary accounting, and transport behavior, with digest entries for fresh installs.
- [ ] A-005 R5: Dry-run output reflects the planned phases and counts.
- [ ] A-006 R6: Help and published docs consistently describe installs during update, and the skill bundle matches its canonical source.
- [ ] A-007 R7: The complete module tests and race-enabled command tests pass.

### Behavioral Correctness

- [ ] A-008 R2: A tool pulled in with shll keeps its slot without a duplicate install or upgrade.
- [ ] A-009 R4: A successful fresh install makes no release-notes request for the installed tool.
- [ ] A-010 R5: A missing tool appears in the preview even if the self-upgrade might pull it in.

### Removal Verification

- [ ] A-011 R2: Update no longer reports an empty Homebrew roster as nothing to do.
- [ ] A-012 R3: An absent named roster tool no longer causes the old missing-target error.

### Scenario Coverage

- [ ] A-013 R2: Tests cover a self-upgrade supplying a dependency, repair after a failed or unselected self-upgrade, and continuation after an install failure.
- [ ] A-014 R3: Tests cover the absent, present, refused, and unavailable rk-desktop probe outcomes.
- [ ] A-015 R5: Tests exercise mixed and update-only previews and verify zero writes.

### Edge Cases & Error Handling

- [ ] A-016 R1: Trust failures warn without affecting the install result, and delegated prerequisites are rechecked before installation.
- [ ] A-017 R3: An entirely skipped subset exits successfully without Homebrew refresh, and an explicitly selected unavailable shll exits 1 before writes.
- [ ] A-018 R4: An unreadable installed version omits only the digest line.

### Code Quality

- [ ] A-019 Pattern consistency: Names, command construction, and error handling follow the surrounding Go code.
- [ ] A-020 No unnecessary duplication: Shared install operations and existing tool CLI entry points are reused.
- [ ] A-021 Functions remain focused, subprocess diagnostics use the existing helpers, and version parsing stays with its shared probe.
- [ ] A-022 Command names and timing use existing constants, and platform checks remain delegated to the roster probe.

### Security

- [ ] A-023 R1: Install writes use explicit argv through `internal/proc`, run with null stdin, and use the existing context without a brew deadline.
- [ ] A-024 R5: Preview makes no trust or other write calls.

## Notes

The update and install-composition standards retain their producer rules. The shared install operations use streamed, null-stdin children, keep the caller context without adding a brew deadline, and follow the existing platform and prerequisite probes. The preview uses the same command arguments as the live path, as required by the CLI principles. Help still renders from Cobra, the README and site keep their published structure, and the canonical skill is synced to its embedded copy.

`docs/specs/per-tool-output-separation.md` still cites the old update empty-roster golden. Its owner should revise that example to reflect the install phase.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Keep exit 1 with `shll update: shll: not installed` when a dev build is explicitly selected. | The intake provides this provisional default and the command has no self-install path. | S:65 R:90 A:80 D:75 |
| 2 | Confident | Amend Constitution V with the intake's wording and bump to 1.3.0 dated 2026-12-03. | Follows the precedent for the previous change to the same principle. | S:70 R:90 A:80 D:70 |
| 3 | Confident | Record formula trust for missing Homebrew tools whenever supported, with no new flag. | Mirrors the shared install operation and update's self-upgrade trust posture. | S:50 R:85 A:75 D:70 |
| 4 | Confident | A run with only skipped delegated targets prints notes and returns before metadata refresh. | Their skip state is non-failing and they have no planned write. | S:65 R:85 A:75 D:65 |
| 5 | Confident | Keep the initial action count and assign a success slot to a dependency supplied by the self-upgrade. | Keeps the displayed denominator stable and accounts for the resulting installation. | S:55 R:90 A:70 D:60 |
| 6 | Confident | Render install argv between the self and roster-update rows, with separate counts when installs are planned. | The intake specifies the preview shape and the dry-run standard requires common builders. | S:50 R:90 A:70 D:55 |
| 7 | Confident | Print a versioned digest entry without release notes for successful fresh installs. | A fresh install has no prior version from which to compute a release range. | S:50 R:90 A:55 D:50 |
| 8 | Confident | A named rk-desktop with an unsupported platform or missing prerequisite exits 0 after its note. | Applies the shared, approved delegated skip behavior to named targets. | S:55 R:80 A:65 D:55 |
| 9 | Confident | Keep placement-gated skill refresh as update's only setup action. | Shell and agent setup are owned by standalone install. | S:35 R:85 A:65 D:60 |

| 10 | Confident | Count a delegated skip discovered during a planned install as a non-failing completed slot. | The initial progress denominator stays fixed, and the unchanged summary wording only distinguishes success and failure. | S:55 R:90 A:75 D:60 |

10 assumptions (0 certain, 10 confident, 0 tentative).
