# Plan: Install prose — one command installs everything

**Change**: 261202-6xhb-install-prose-one-command
**Intake**: `intake.md`

## Requirements

### Install prose: the bare one-liner

#### R1: Bootstrap header describes one-command install
The `scripts/install.sh` header comment SHALL describe the bare one-liner as converging the whole toolkit and SHALL NOT describe a hexokit.com product-first default. It MUST keep the subset example (`sh -s -- hop wt`) and SHOULD show `sh -s -- hexokit` as the minimal install. Only the header comment (the first block before the long rationale comment) changes; no code line in the script changes.

- **GIVEN** a reader opens `scripts/install.sh`
- **WHEN** they read the header
- **THEN** it says no-args converges the whole toolkit, with `hexokit` and `hop wt` subset examples
- **AND** `git diff` shows no change outside the header comment

#### R2: README teaches one install command
`README.md` § Install SHALL show the one-liner (installs the whole toolkit and wires shell + agent harnesses) followed only by `exec $SHELL`; the second-step `shll install` line MUST be removed. It SHALL mention `sh -s -- hexokit` once as the minimal option and keep the `hop wt` subset example.

- **GIVEN** a new user reads README § Install
- **WHEN** they follow the code block
- **THEN** one command installs everything; no "the rest of the toolkit" step appears

#### R3: Site install guide drops product-first and the second step
`docs/site/install.md` § Bootstrap via Homebrew SHALL NOT describe a product-first copy on hexokit.com or a `shll install # the rest of the toolkit` step; it SHALL say no-args installs the whole toolkit and name `sh -s -- hexokit` as the minimal option. The manual-brew tap-trust troubleshooting block ("bootstrap, then let `shll install` handle the rest") MUST remain.

- **GIVEN** the install guide
- **WHEN** a reader follows the one-liner section
- **THEN** it is a single command; the manual-bootstrap troubleshooting section is unchanged

#### R4: Workflows fresh-machine block is one command
`docs/site/workflows.md`'s fresh-machine block SHALL contain the one-liner and `exec $SHELL` only (no `shll install`, no `shll setup shell`); the numbered list that follows SHALL read as what the one-liner runs, not as steps the user types.

- **GIVEN** the workflows page
- **WHEN** a reader looks at "fresh machine to fully wired toolkit"
- **THEN** they see one install command and a reload

#### R5: No straggling two-step teaching in shll's surface
`src/cmd/shll/install.go` help text, the skill bundle, and the standards SHALL NOT teach "bootstrap, then `shll install`" for the one-liner. (Verified at intake: none do; standards need no change.) Mirrored trees (`docs/site/standards` ↔ `src/cmd/shll/standards`, `docs/site/skill.md` ↔ `src/cmd/shll/skill/skill.md`) MUST remain identical.

- **GIVEN** the repo after the change
- **WHEN** grepping non-memory docs and Go for "product-first", and for "the rest of the toolkit" used as an install instruction (a second-step `shll install` line or a "then install the rest" sentence)
- **THEN** no match remains
- **AND** unrelated uses of the phrase (e.g. `docs/site/standards/skill.md:45`, "how the tool plays with the rest of the toolkit" — a composition description) are out of scope and stay untouched, keeping the standards mirrors unchanged

### Non-Goals

- `scripts/install.sh` logic (preflight, sudo, tmux hint) — plan step X2
- hexokit-site composition (S1), hexokit docs (H1), roster `ShellInit` (X3)
- Memory files — updated at hydrate per the intake's Affected Memory

## Tasks

### Phase 2: Core Implementation

- [x] T001 [P] Rewrite the header comment (lines 1–8) of `scripts/install.sh` per R1 <!-- R1 -->
- [x] T002 [P] Update `README.md` § Install code block and subset paragraph per R2 <!-- R2 -->
- [x] T003 [P] Update `docs/site/install.md` § Bootstrap via Homebrew paragraph and code blocks per R3 <!-- R3 -->
- [x] T004 [P] Update `docs/site/workflows.md` fresh-machine block and its lead-in per R4 <!-- R4 -->

### Phase 3: Integration & Edge Cases

- [x] T005 Grep non-memory docs + Go for straggling two-step wording; verify mirrored trees identical; run `sh -n scripts/install.sh` <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `scripts/install.sh` header says no-args converges the whole toolkit, shows `hexokit` and `hop wt` examples, no product-first text
- [x] A-002 R2: README § Install has one install command + `exec $SHELL`; `sh -s -- hexokit` mentioned once as minimal
- [x] A-003 R3: `docs/site/install.md` bootstrap section has no product-first text and no second-step `shll install` line
- [x] A-004 R4: `docs/site/workflows.md` fresh-machine block is the one-liner + `exec $SHELL`

### Removal Verification

- [x] A-005 R5: No "product-first" text and no "the rest of the toolkit" install instruction (second-step `shll install`) in README, `docs/site/`, `scripts/`, `src/`; the unrelated composition phrase at `docs/site/standards/skill.md:45` (and its mirror) is intentionally untouched <!-- rework: narrowed — literal-phrase grep over-matched a non-install standards sentence -->
- [x] A-011 R5: `docs/site/standards/` and `src/cmd/shll/standards/` have no diff against `origin/main`

### Edge Cases & Error Handling

- [x] A-006 R1: `git diff scripts/install.sh` touches only header comment lines; `sh -n scripts/install.sh` passes
- [x] A-007 R3: Manual-brew troubleshooting block ("bootstrap, then let `shll install` handle the rest") still present
- [x] A-008 R5: `docs/site/standards` ≡ `src/cmd/shll/standards` and `docs/site/skill.md` ≡ `src/cmd/shll/skill/skill.md`

### Code Quality

- [x] A-009 Pattern consistency: prose matches surrounding doc tone and code-block comment alignment
- [x] A-010 No unnecessary duplication: install detail stays in the install guide; README keeps its pointer shape (Policy B carve-out)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Memory edits happen at hydrate, not as apply tasks | fab-continue Hydrate Behavior owns `docs/memory/` writes | S:85 R:90 A:90 D:85 |
| 2 | Confident | workflows.md numbered steps stay; only the lead-in is reframed | They document what the script runs internally; still accurate | S:65 R:90 A:80 D:70 |

2 assumptions (1 certain, 1 confident, 0 tentative).
