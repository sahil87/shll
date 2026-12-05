# Plan: Fab-Upgrade Extra Repos

**Change**: 261205-s9vc-fab-upgrade-extra-repos
**Intake**: `intake.md`

## Requirements

### Operator: bulk-shll-fab-upgrade targets

#### R1: Explicit extra-repo list in bulk-shll-fab-upgrade
`.claude/commands/bulk-shll-fab-upgrade.md` SHALL carry a `## Extra repos` section, placed after the intro and before `## Per-repo recipe`, that explains what the extras are (fab-managed toolkit repos that are not shll-managed tools, so `shll list --json` cannot derive them; adding one is a doc edit here) and lists them as `<owner>/<repo>` slug bullets with a one-line note each. The initial list MUST be exactly `sahil87/hexokit-site`.

- **GIVEN** an operator reading `bulk-shll-fab-upgrade.md`
- **WHEN** they look for which repos the run targets beyond the derived roster
- **THEN** a `## Extra repos` section lists `sahil87/hexokit-site` with a note that it is the hexokit.com docs site (fab repo, not a shll tool)

#### R2: Run targets are the derived roster plus extras
The run's targets SHALL be the derived roster (per `bulk-shll-op` § Roster step 1) plus the listed extras, deduplicated by slug. Every target, extras included, MUST resolve to its main-worktree root with the same `hop ls --json` recipe and failure rules from `bulk-shll-op` § Roster steps 2–3. If `shll list --json` fails and the user supplies the repo list, the extras are still added. The intro paragraph, the frontmatter `description`, and the per-repo recipe's opening ("For each roster repo") MUST reflect that the targets include the extras.

- **GIVEN** the derived roster `fab-kit, gig, hexokit, hop, idea, shll, tu, wt`
- **WHEN** `/bulk-shll-fab-upgrade` forms its targets
- **THEN** the targets are those 8 repos plus `hexokit-site`, each resolved via `hop ls --json`
- **AND** if a listed extra later becomes a tool, it appears once

#### R3: Recipe and tail apply unchanged to extras
The per-repo recipe (fresh worktree, `fab upgrade-repo`, branching on "/fab-setup migrations"), the PR-skip rule, and the after-run tail (merge, `git pull` in the main worktree, `fab sync`) SHALL apply unchanged to extra repos. The `<wt>-<repo>` window name uses the slug's last segment (e.g. `<wt>-hexokit-site`).

- **GIVEN** hexokit-site as a target
- **WHEN** the run reaches it
- **THEN** it gets its own `<wt>-hexokit-site` window and the same recipe and tail as every roster repo

#### R4: Sibling commands unchanged
`.claude/commands/bulk-shll-op.md` and `.claude/commands/bulk-shll-release.md` MUST NOT change: they neither carry nor reference the extras list.

- **GIVEN** the change is applied
- **WHEN** `git diff main -- .claude/commands/bulk-shll-op.md .claude/commands/bulk-shll-release.md` runs
- **THEN** it is empty

### Non-Goals

- Softening `bulk-shll-op` § Roster step 3 (absent subset names are dropped) — recorded as an open follow-up in the intake
- Any Go code, spec, or CLI surface change

### Design Decisions

#### Explicit extra-repo list for `bulk-shll-fab-upgrade` only
**Decision**: `bulk-shll-fab-upgrade.md` carries a short explicit list of extra fab-managed repos that are not shll tools (initially `sahil87/hexokit-site`); the run targets the derived roster plus these extras, deduplicated by slug and resolved with `bulk-shll-op` § Roster's `hop ls --json` recipe and failure rules. `bulk-shll-op` and `bulk-shll-release` do not read the list.
**Why**: The derived roster is tools-only by contract — `shll list --json` returns what shll manages — so a fab repo that is not a tool (the hexokit.com docs site) can never be derived, yet it must move with every fab-kit upgrade. A fab upgrade is the only bulk op that applies to such repos as a matter of course (hexokit-site has no `release` recipe; it deploys via CI), so the list lives with that one command; adding a repo is a one-line doc edit.
**Rejected**: Deriving eligibility by probing for `fab/project/config.yaml` — sweeps in every fab repo hop knows, not the toolkit. Having shll expose site/infra repos via a new field or command — widens shll beyond its tools-only roster contract (Constitution VII, § Tool Roster Source of Truth). Putting the list in `bulk-shll-op` § Roster for all three commands — release does not apply (no `release` recipe) and the generic primitive stays tools-only; the user names extras explicitly when wanted.
*Introduced by*: 261205-s9vc-fab-upgrade-extra-repos

## Tasks

### Phase 2: Core Implementation

- [x] T001 Add the `## Extra repos` section (what the extras are, the `sahil87/hexokit-site` bullet) to `.claude/commands/bulk-shll-fab-upgrade.md` <!-- R1 -->
- [x] T002 In `.claude/commands/bulk-shll-fab-upgrade.md`, document target formation (derived roster ∪ extras, dedupe by slug, same `hop ls --json` resolution and failure rules, extras still added when the user supplies the list) and update the intro, frontmatter `description`, and the "For each roster repo" opening <!-- R2 -->
- [x] T003 In `.claude/commands/bulk-shll-fab-upgrade.md`, state that the per-repo recipe, PR-skip rule, and after-run tail apply unchanged to extras, with `<wt>-<repo>` using the slug's last segment <!-- R3 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `bulk-shll-fab-upgrade.md` has a `## Extra repos` section between the intro and `## Per-repo recipe`, listing exactly `sahil87/hexokit-site` with a one-line note and explaining why extras exist
- [x] A-002 R2: The doc states targets = derived roster ∪ extras, deduplicated by slug, resolved with `bulk-shll-op` § Roster's recipe and failure rules; the intro, frontmatter description, and per-repo recipe opening all reflect the extras
- [x] A-003 R3: The doc states the recipe, PR-skip rule, and merge/pull/`fab sync` tail apply unchanged to extras, and the window-name segment is the slug's last segment
- [x] A-004 R4: `bulk-shll-op.md` and `bulk-shll-release.md` are byte-identical to `main`

### Edge Cases & Error Handling

- [x] A-005 R2: The doc covers the `shll list --json` failure path (extras still added to a user-supplied list) and dedupe if an extra becomes a tool

### Code Quality

- [x] A-006 Pattern consistency: The new section matches the doc's existing heading, bullet, and cross-reference style (`bulk-shll-op` § Roster pointers rather than restated recipes)
- [x] A-007 No unnecessary duplication: The `hop ls --json` recipe and failure rules are pointed to, not copied
- [x] A-008 No magic strings: The only hard-coded repo is the one in the explicit, labeled extras list

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Memory edits (`operator/bulk-op-commands`) happen at hydrate, not as apply tasks | Pipeline convention: hydrate owns memory writes; the Design Decision above is lifted verbatim | S:90 R:90 A:95 D:90 |
| 2 | Confident | No Phase 1/3/4 tasks — three focused edits to one doc cover the change | Doc-only chore; the intake scopes edits to one command file plus memory | S:80 R:90 A:85 D:80 |

2 assumptions (1 certain, 1 confident, 0 tentative).
