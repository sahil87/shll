# Plan: Register gig as a toolkit tool

**Change**: 261202-bs53-register-gig-toolkit-tool
**Intake**: `intake.md`

## Requirements

### CLI: Roster registration

#### R1: gig is a brew-managed Roster entry
`Roster` in `src/cmd/shll/tools.go` SHALL contain a `gig` entry with `Formula: "sahil87/tap/gig"`, `Update: {"gig", "update"}`, `Repo: "gig"`, a non-empty one-line `Description`, a non-empty `SkillHint`, and no `ShellInit`, `Skill`, `Install`, `Probe`, `LegacyNames` or `ProactiveHint`. It SHALL sit immediately after `fab-kit`, giving the order `hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop`.

- **GIVEN** the shll binary built from this change
- **WHEN** any roster-driven surface iterates `Roster`
- **THEN** gig appears in fourth position, brew-managed, with the fields above

#### R2: Every roster surface covers gig
Because the surfaces iterate `Roster`, `shll install gig` SHALL trust then install `sahil87/tap/gig`; `shll update` SHALL delegate to `gig update` (with `--skip-brew-update` when advertised) for an installed gig; `shll skill gig` SHALL pass `gig skill` through byte-identically; `shll uninstall`, `list`, `doctor`, `version` and `check-updates` SHALL show gig in roster position; `shll shell-init` SHALL emit nothing for gig.

- **GIVEN** a fake runner where gig is installed
- **WHEN** `shll install gig` runs with gig missing
- **THEN** `brew trust --formula sahil87/tap/gig` precedes `brew install sahil87/tap/gig`
- **WHEN** `shll skill gig` runs
- **THEN** stdout is `gig skill`'s output byte-identically
- **WHEN** `shll install`/`update` are given `gig` as a target
- **THEN** it resolves (no unknown-target error) and the valid-targets list includes `gig` after `fab-kit`

#### R3: The generated agent skill description stays within 1024 bytes
Adding gig's `SkillHint (gig)` clause to `agentSkillDescription()` MUST NOT push the description over `agentSkillDescriptionMaxLen` (1024). The description's closing two-step pointer SHALL be compressed to `Run \`shll skill\` to list the tools; read \`shll skill <tool>\` before using one.` so the gig clause fits with headroom. The pointer still begins `Run \`shll skill\`` (the ordering anchor) and still teaches the two-step.

- **GIVEN** the 8-tool roster
- **WHEN** `agentSkillDescription()` is built
- **THEN** its length is ≤ 1024, it contains `agent CLI roles and presets (gig)`, it is one line with no `: `, and the hexokit ProactiveHint still falls between the last clause and the pointer

#### R4: Roster-enumerating help text includes gig
Every Long help text that enumerates the roster or the valid targets SHALL include gig after fab-kit: `shll install --help` (the roster walk and the valid-targets list), `shll update --help` (valid targets), and `shll uninstall --help` (the brew-managed roster list and the valid targets). Help-dump output is derived from the live command tree, so it follows automatically.
<!-- rework: cycle 1 — review found the install/update/uninstall valid-target lists omitted gig; R4 originally covered only uninstall's roster list -->

- **GIVEN** the built binary
- **WHEN** `shll install --help`, `shll update --help` or `shll uninstall --help` runs
- **THEN** every roster and valid-target list names gig between fab-kit and wt

#### R5: Docs enumerate gig with the roster
README.md, `docs/site/skill.md` (synced byte-identically to `src/cmd/shll/skill/skill.md`), `docs/site/install.md`, `docs/site/workflows.md` and `fab/project/context.md` SHALL list gig wherever they enumerate the roster, and brew-managed counts SHALL read seven. `docs/site/standards/*` are not edited.

- **GIVEN** the docs after this change
- **WHEN** grepping for `fab-kit`, `wt`, `idea` roster lists
- **THEN** every roster enumeration includes `gig` after `fab-kit`, and `TestSkillEmbedMatchesCanonical` passes

### Process: Tests first

#### R6: Failing tests land in a separate, earlier `test:` commit
All tests covering R1–R4 SHALL be written and committed before the implementation, in a commit whose message starts `test:`, and SHALL fail against the pre-change code (plan rule 5).

- **GIVEN** the branch history
- **WHEN** review inspects commits
- **THEN** a `test:` commit containing only test changes precedes the implementation commit, and `go test ./...` failed at that commit

### Non-Goals

- hexokit.com `versions.json` gig key — the hexokit-site repo's change
- gig's own `skill topics` reserved-topic gap — the gig repo's change
- The bulk-op repo roster in `.claude/commands/bulk-shll-*.md`
- Editing `docs/site/standards/*`

### Design Decisions

#### Compress shll's closing pointer instead of hexokit's proactive hint
**Decision**: Make room for the gig clause under the 1024-byte agentskills.io cap by shortening shll's own closing two-step sentence (121 → 79 bytes).
**Why**: The description was at 1017/1024 bytes; any new roster clause overflows. The closing sentence is shll-owned and generic, while hexokit's ProactiveHint carries load-bearing trigger fragments pinned by tests.
**Rejected**: Trimming hexokit's ProactiveHint (pinned, load-bearing routing vocabulary); a terse gig hint like "agent roles" (weaker trigger vocabulary and still overflows).
*Introduced by*: 261202-bs53-register-gig-toolkit-tool

## Tasks

### Phase 1: Tests first

- [x] T001 Update and add failing tests in `src/cmd/shll/`: `tools_test.go` (`TestRosterOrder` 8 names, `TestShllSelf_NotInRoster` count 8 / 7 brew-managed, new `TestRosterGigEntry`, a resolveTargets case for `gig`); `agent_setup_test.go` (gig clause present + new pointer text); `skill_test.go` (`shll skill gig` passthrough invokes `gig skill`); `install_test.go`, `update_test.go`, `uninstall_test.go`, `check_updates_test.go` expectations updated for the 8-tool roster (incl. `shll install gig` trust-before-install and the uninstall Long text). Run `go test ./...`, confirm failures, commit alone as `test: …` <!-- R1 R2 R3 R4 R6 -->

### Phase 2: Core Implementation

- [x] T002 Add the gig entry to `Roster` in `src/cmd/shll/tools.go` after fab-kit; compress the closing pointer in `agentSkillDescription()` in `src/cmd/shll/agent_setup.go` <!-- R1 R2 R3 -->
- [x] T003 Update the roster list in `src/cmd/shll/uninstall.go` Long text <!-- R4 -->

### Phase 3: Docs

- [x] T004 Update roster enumerations in `README.md`, `docs/site/skill.md`, `docs/site/install.md`, `docs/site/workflows.md`, `fab/project/context.md`; run `just sync-standards` <!-- R5 -->
- [x] T005 Run `just test` (all packages) and `go vet ./...`; confirm green <!-- R1 R2 R3 R4 R5 -->

### Phase 5: Rework (cycle 1)

- [x] T006 Failing tests first, in a separate `test:` commit: assert the install/update/uninstall Long texts' roster and valid-target lists include gig after fab-kit (`src/cmd/shll/install_test.go`, `update_test.go`, `uninstall_test.go`); drop the duplicated cap assertion from `TestAgentSetup_DescriptionCarriesGigWithinCap` <!-- R4 R6 -->
- [x] T007 Add gig to the roster and valid-target lists in `src/cmd/shll/install.go`, `update.go`, `uninstall.go` Long texts; make the stale `6 managed tools` comment in `src/cmd/shll/list.go` count-free <!-- R4 -->
- [x] T008 Docs: `docs/site/install.md:49` "other six roster tools" → seven; add a gig row to the `shll version` example in `docs/site/workflows.md`; make README's "six managed tools" count-free <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `Roster` contains the gig entry with the specified fields in fourth position
- [x] A-002 R2: install/update/skill/uninstall/list/doctor/version/check-updates cover gig via Roster; shell-init emits nothing for it
- [x] A-003 R3: `agentSkillDescription()` ≤ 1024 bytes and contains the gig clause
- [ ] A-004 R4: `install`, `update` and `uninstall` Long texts list gig in every roster and valid-target list — not met: the roster list at `src/cmd/shll/uninstall.go:94` has gig, but the same Long text's valid-targets list at `uninstall.go:102` still omits it
- [ ] A-005 R5: Docs list gig in every roster enumeration; skill embed in sync — not met: `docs/site/install.md:49` still says "the other six roster tools" and the full-roster `shll version` example at `docs/site/workflows.md:68-77` has no gig row (skill embed is in sync)

### Scenario Coverage

- [x] A-006 R2: A test asserts `shll install gig` trusts `sahil87/tap/gig` before installing it
- [x] A-007 R2: A test asserts `shll skill gig` runs `gig skill` and passes output through
- [x] A-008 R3: A test asserts the description cap and the gig clause with the 8-tool roster

### Edge Cases & Error Handling

- [x] A-009 R2: gig not installed → whole-roster `update` skips it silently; `shell-init` stays eval-safe

### Process

- [x] A-010 R6: A `test:`-prefixed commit with test-only changes precedes the implementation commit, and fails on its own

### Code Quality

- [x] A-011 Pattern consistency: the gig entry matches the shape of the `idea` entry; tests follow the existing per-tool test patterns
- [x] A-012 No unnecessary duplication: no new helpers; gig rides existing roster seams
- [x] A-013 No magic strings: formula built from `formulaPrefix`
- [x] A-014 Sub-tool integration via the sub-tool's CLI only (`gig update`, `gig skill`, `gig --version`)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Compress shll's closing pointer to fit gig under the 1024-byte cap | Measured 1017 bytes pre-change; pointer is shll-owned and generic; hexokit hint fragments are test-pinned | S:60 R:85 A:75 D:60 |
| 2 | Certain | Light lane (5 tasks) | Hardcoded ≤5 threshold | S:95 R:90 A:95 D:95 |
| 3 | Confident | Add `cli/setup` to the memory files hydrate updates (it quotes the description template) | `docs/memory/cli/setup.md:310` reproduces the closing pointer verbatim | S:70 R:90 A:85 D:80 |

3 assumptions (1 certain, 2 confident, 0 tentative).
