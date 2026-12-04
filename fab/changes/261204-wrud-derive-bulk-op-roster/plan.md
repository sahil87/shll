# Plan: Derive the Bulk-Op Repo Roster

**Change**: 261204-wrud-derive-bulk-op-roster
**Intake**: `intake.md`

## Requirements

### Operator: Roster derivation

#### R1: `bulk-shll-op.md` owns a derived roster
`.claude/commands/bulk-shll-op.md` SHALL contain a `## Roster` section that derives the target repos from the installed shll binary — `shll list --json`, deduplicated by the `repo` field, with the repo name taken as the URL's last path segment. The section MUST NOT present a literal list of repo names as authoritative (an example output marked as an example is permitted), and MUST state that the roster reflects the installed shll binary (run `shll update` first if a tool was recently added or renamed).

- **GIVEN** the installed shll lists `hexokit` and `rk-desktop`, both with repo `https://github.com/sahil87/hexokit`
- **WHEN** the agent derives the roster
- **THEN** `hexokit` appears once, and `gig` appears because shll's roster includes it

#### R2: Roots resolved via `hop ls --json` URL match
The `## Roster` section SHALL resolve each repo's main-worktree root by matching the repo's `<owner>/<repo>` slug against the `url` of each `hop ls --json` entry (SSH and HTTPS forms, `.git` suffix stripped), anchored so a slug never matches a longer repo name, and taking that entry's `path`. It MUST direct agents away from `hop <repo> where`, explaining that it is ambiguous for `shll` vs `shll.ai`.

- **GIVEN** `hop ls --json` contains both `shll` (`git@github.com:sahil87/shll.git`) and `shll.ai` (`git@github.com:sahil87/shll.ai.git`)
- **WHEN** the agent resolves the `shll` repo root
- **THEN** it gets the `shll` entry's path only

#### R3: Failure and subset rules
The `## Roster` section SHALL keep the never-guess rule: a repo with no matching `hop ls --json` entry → ask the user for the location or skip it. If `shll list --json` fails, the agent MUST ask the user for the repo list and MUST NOT fall back to a hard-coded list. An explicit subset of repo names MAY be passed; each name is checked against the derived roster and an unknown name is reported rather than run.

- **GIVEN** the user passes the subset `run-kit, wt`
- **WHEN** the agent validates it
- **THEN** `run-kit` is reported as not in the roster and only `wt` runs

#### R4: Presets point to the owner
`.claude/commands/bulk-shll-fab-upgrade.md` and `.claude/commands/bulk-shll-release.md` SHALL reference `bulk-shll-op` § Roster for both the roster and root resolution, and SHALL contain no literal roster list, no `hop <repo> where`, and no literal roster count. In `bulk-shll-release.md`, a roster repo lacking a `release` justfile recipe records an **error** for that repo.

- **GIVEN** a future roster repo with no `release` recipe
- **WHEN** `/bulk-shll-release` reaches it
- **THEN** it records an error for that repo and moves on

#### R5: Memory matches
`docs/memory/operator/bulk-op-commands.md` SHALL describe the derived roster and `hop ls --json` resolution instead of the hard-coded 7-repo list and `hop <repo> where`, drop literal roster counts, and record a Design Decision for the derivation. (Written at hydrate.)

- **GIVEN** the memory file after hydrate
- **WHEN** a reader looks up how the bulk commands pick repos
- **THEN** it names `shll list --json` + `hop ls --json`, not a literal list

### Non-Goals

- The "7 tools" wording in `docs/memory/cli/help-dump-contract.md` / `cli/standards-content.md` — a different concern (help-dump producer set).
- A helper script under `scripts/` — the derivation stays as inline `jq` snippets in the command doc.

### Design Decisions

#### Roster derived from `shll list --json`, resolved via `hop ls --json`
**Decision**: The bulk commands derive their repo roster from `shll list --json` (dedup by `repo`) and resolve each root by URL-matching `hop ls --json`; `bulk-shll-op.md` § Roster owns the recipe and both presets point to it.
**Why**: shll's binary is the roster contract (Constitution § Tool Roster Source of Truth), so a roster change in Go source flows to the bulk commands with no doc edits; `hop <repo> where` substring-matches and is ambiguous for `shll`/`shll.ai` in a non-interactive agent.
**Rejected**: Re-listing the names in one shared section — fixes today's staleness but rots on the next roster change. `shll skill` as the source — plain text, no repo field, installed tools only.
*Introduced by*: 261204-wrud-derive-bulk-op-roster

## Tasks

### Phase 2: Core Implementation

- [x] T001 Add `## Roster` section to `.claude/commands/bulk-shll-op.md` (derivation, staleness note, `hop ls --json` resolution with anchored URL match, failure + subset rules); rewrite `## Inputs` item 1 and per-repo loop step 1 to point at it <!-- R1 -->
- [x] T002 [P] Update `.claude/commands/bulk-shll-fab-upgrade.md`: drop the literal roster, point roster + root resolution (recipe step 1 and the tail's main-worktree reference) at `bulk-shll-op` § Roster <!-- R4 -->
- [x] T003 [P] Update `.claude/commands/bulk-shll-release.md`: drop the literal roster and all "7" counts, point root resolution at `bulk-shll-op` § Roster, add the missing-`release`-recipe → error rule <!-- R4 -->
- [x] T004 Verify the documented `jq` snippets against live `shll list --json` / `hop ls --json` (shll vs shll.ai anchoring) and grep the three command docs for leftover `run-kit`, `hop <repo> where`, and literal counts <!-- R2 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `bulk-shll-op.md` has a `## Roster` section deriving repos from `shll list --json` deduped by `repo`, with the staleness note
- [x] A-002 R2: root resolution uses an anchored `hop ls --json` URL match and warns against `hop <repo> where` (shll/shll.ai ambiguity)
- [x] A-003 R3: unmatched repo → ask-or-skip; `shll list --json` failure → ask for list, no hard-coded fallback; subset names validated against the roster
- [x] A-004 R4: both presets reference `bulk-shll-op` § Roster and contain no literal roster list, `hop <repo> where`, or roster count; release records an error for a repo without a `release` recipe
- [x] A-005 **N/A**: memory file is written at hydrate, not apply — verify then. R5: memory file describes the derived roster and resolution, with the new Design Decision (verified after hydrate)

### Scenario Coverage

- [x] A-006 R2: the documented `hop ls --json` snippet returns only `/home/sahil/code/sahil87/shll` for slug `sahil87/shll` when `shll.ai` is also registered
- [x] A-007 R1: the documented `shll list --json` snippet yields 8 unique repos including `gig` and `hexokit`, with `hexokit` once

### Edge Cases & Error Handling

- [x] A-008 R3: a stale subset name (e.g. `run-kit`) is reported, not run or stalled on

### Code Quality

- [x] A-009 Pattern consistency: new prose matches the command docs' existing tone, heading style, and owner-or-pointer framing
- [x] A-010 No unnecessary duplication: the roster recipe appears only in `bulk-shll-op.md`; presets point to it
- [x] A-011 No magic roster entries: no literal roster names or counts remain in the three command docs (the Roster example output aside)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `.claude/commands/bulk-shll-op.md:58` (per-repo loop step 1, "on failure, ask the user for the location or skip the repo") — restates § Roster failure rule 1 (line 50); "per § Roster" alone would suffice

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Anchor the URL match literally: strip `.git`, then `endswith("/" + $slug) or endswith(":" + $slug)` | Bare `endswith("sahil87/shll")` would also match a hypothetical `othersahil87/shll`; a separator-anchored literal match is exact and, unlike a `test()` regex, does not treat `.` in a slug as a wildcard (review nice-to-have) | S:80 R:90 A:85 D:80 |
| 2 | Confident | Show an illustrative example output in § Roster, explicitly labeled as an example (not authoritative) | Helps the reader sanity-check output without becoming the source of truth | S:70 R:90 A:75 D:70 |
| 3 | Confident | Memory edit (R5) happens at hydrate, not as an apply task | Hydrate owns `docs/memory/`; apply touches only the command docs | S:75 R:90 A:80 D:75 |

3 assumptions (1 certain, 2 confident, 0 tentative).
