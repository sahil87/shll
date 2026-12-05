# Plan: PR-Evidence Toolkit Standard

**Change**: 261205-4y1h-pr-evidence-standard
**Intake**: `intake.md`

## Requirements

### Standards: The pr-evidence document

#### R1: New standard page `docs/site/standards/pr-evidence.md`
The repo SHALL gain a tenth canonical standard page, `docs/site/standards/pr-evidence.md`, in the house register (single `#` H1 `Standard: pr-evidence`; producer-facing intro stating what it governs, why it exists, scope `repo`, the repos it binds, and its relationship to the principles; MUST/SHOULD obligation sections; closing `## Verifying conformance` checklist). It SHALL carry the shared contract:

1. **When evidence is required** — any change to observable behavior; CLI output changes in every repo need a transcript, including UI-first repos; no observable effect → `No evidence: <reason>` plus the validation performed (the single escape label).
2. **Before and After** — labeled **Before** / **After**; Before = merge-base build, After = PR build; same commands/scenario under comparable conditions; bug fix → reproduction vs fix; feature → prior behavior or absence vs new behavior.
3. **Medium selection** — prefer the most searchable medium that shows the behavior: text output (stdout, stderr, exit codes, help) → text transcript in a fenced block with each command, stdout, stderr and exit code; static visual change → screenshot; behavior over time / interaction → short recording. The page MUST NOT name specific recording or capture tools.
4. **Isolated rig** — evidence produced on a throwaway rig isolated from the author's live config, state, daemons and sessions; no credentials in evidence.
5. **`just demo` interface** — `just demo <name> [--before [<ref>]]`: committed demo inputs, generated output in a gitignored `.demo/`, prints a ready-to-paste PR-body Markdown block and (only when binary media were produced) a single `gh pr edit --attach …` line; bare `--before` = merge base with the change's base branch; implementation per-repo.
6. **Attachments, not commits** — binary media uploaded via `gh pr create/edit --attach`, never committed; demo inputs committed.
7. **Incomplete evidence** — an incomplete Before/After run is explained, naming the missing evidence; only evidence actually produced is reported.
8. **Repo-specific detail** — each repo's own constitution/context names its tools, surfaces and extra requirements; repo rules may tighten, never loosen.

- **GIVEN** an author in any toolkit repo preparing a PR that changes a command's stderr, **WHEN** they run `shll standards pr-evidence`, **THEN** the page tells them a labeled Before/After text transcript (merge-base vs PR build, each command with stdout, stderr and exit code) is required, produced on an isolated rig via `just demo`, with no tool named.
- **GIVEN** a docs-only PR, **WHEN** the author consults the page, **THEN** it directs them to write `No evidence: <reason>` and describe the validation performed.

#### R2: Adoption and conformance status are stated
The page SHALL state that the evidence obligations bind every toolkit repo's PRs from publication while the `just demo` recipe is adopted per repo (evidence produced by hand under the same rules until then, with the PR body saying so), and SHALL record each repo's verified status (gig, hexokit, and the repos without a recipe).

- **GIVEN** a repo with no `just demo` recipe yet, **WHEN** its author opens a PR that changes output, **THEN** the page tells them to produce Before/After evidence by hand under the same rules and note the missing recipe.

### Standards: Index integration

#### R3: `principles.md` references the ninth companion
`docs/site/standards/principles.md` SHALL list `pr-evidence` in its three companion-set locations: (a) the intro enumeration ("Eight" → "Nine", with a new clause for review-process standards); (b) a new row in "The contracts" table (Implements: no single principle — review-process contract | scope `repo` | one-line summary); (c) the closing "Consuming these standards" list ("eight" → "nine"). The ten principle sections are untouched.

- **GIVEN** the rendered principles page, **WHEN** a reader scans the enumeration, the contracts table and the consuming paragraph, **THEN** all three consistently list nine companions including `pr-evidence`, and the same-directory link resolves.

### Standards: Roster and embed registration

#### R4: `shll standards` serves `pr-evidence`
`scripts/sync-standards.sh` SHALL append `pr-evidence` to `STANDARDS`; `src/cmd/shll/standards.go` SHALL append a tenth (last) `standardsRoster` entry (`Name: "pr-evidence"`, one-line `Description`, `Scope: "repo"`, `SourcePath: "docs/site/standards/pr-evidence.md"`, `EmbedName: "pr-evidence.md"`); the sync SHALL be run so `src/cmd/shll/standards/pr-evidence.md` and the refreshed `principles.md` copy are in the tree. All roster-driven tests pass with no test-code changes.

- **GIVEN** a build from HEAD, **WHEN** `shll standards` runs bare, **THEN** ten rows print with `pr-evidence` last at scope `repo`; **AND WHEN** `shll standards pr-evidence` runs, **THEN** stdout is byte-identical to `docs/site/standards/pr-evidence.md`.

### Conformance: shll's own posture

#### R5: shll's `just demo` gap is tracked
`fab/backlog.md` SHALL gain an open item `[dm4q]` for adding a `just demo` transcript recipe to shll per the pr-evidence standard, so the gap is tracked per this repo's deferral convention.

- **GIVEN** the backlog, **WHEN** a maintainer looks for shll's pr-evidence gap, **THEN** `[dm4q]` describes the missing recipe and its required interface.

### Non-Goals

- Editing gig/hexokit/fab-kit repos — their constitutions keep repo-specific detail; slimming and label migration are their follow-ups
- Implementing `just demo` anywhere — shll's is deferred to `[dm4q]`
- An automated conformance probe — no standard has one; `shll audit` is a deferred future design
- README.md reference-list changes — w6ay/km8t precedent

### Design Decisions

#### Medium-neutral standard
**Decision**: The standard states a medium-selection rule (text → transcript, static visual → screenshot, over time → recording) and names no capture tool; each repo names its tools.
**Why**: Tools differ per surface (terminal vs browser vs desktop shell) and change faster than the contract; the shared obligation is the evidence, not the tool.
**Rejected**: Naming each repo's current tools in the standard (would bind every repo to tools that fit only one surface, and churn the standard on every tool swap).
*Introduced by*: 261205-4y1h-pr-evidence-standard

#### Implements no single principle
**Decision**: The contracts-table Implements cell records that pr-evidence is a review-process contract implementing none of the ten principles directly.
**Why**: Every other contract makes a runtime principle concrete; pr-evidence governs how changes to any principle's surface are shown in review. Forcing a mapping (e.g. №2/№3/№4) would misstate it.
**Rejected**: Mapping to №2/№3/№4 (overclaims); minting an eleventh principle (the ten are stable runtime contracts).
*Introduced by*: 261205-4y1h-pr-evidence-standard

#### Phased `just demo` adoption
**Decision**: Evidence obligations bind immediately; the `just demo` recipe is adopted per repo, with hand-produced evidence under the same rules in the meantime.
**Why**: Six of eight repos have no recipe; the `skill` standard set the phased-adoption precedent; the interface stays in the contract so tooling can rely on it once a repo adopts.
**Rejected**: Requiring the recipe immediately (declares most of the toolkit non-conformant on publication with nothing changed in practice); making the recipe optional (cross-repo tooling could never rely on it).
*Introduced by*: 261205-4y1h-pr-evidence-standard

## Tasks

### Phase 1: Core Implementation

- [x] T001 Author `docs/site/standards/pr-evidence.md` — house register, the eight contract areas of R1, adoption + conformance status of R2, `## Verifying conformance`; no capture-tool names; same-directory sibling links only <!-- R1 -->
- [x] T002 [P] Update `docs/site/standards/principles.md` — intro enumeration (eight→nine, review-process clause), contracts-table row, consuming-list addition <!-- R3 -->
- [x] T003 [P] Register the standard: append `pr-evidence` to `scripts/sync-standards.sh` `STANDARDS`; append the tenth `standardsRoster` entry in `src/cmd/shll/standards.go`; run `just sync-standards` <!-- R4 -->
- [x] T004 [P] Add backlog item `[dm4q]` to `fab/backlog.md` for shll's `just demo` transcript recipe <!-- R5 -->

### Phase 2: Verification

- [x] T005 Run `just test`; build HEAD and confirm `shll standards` lists ten rows with `pr-evidence` last and `shll standards pr-evidence` is byte-identical to the canonical file <!-- R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `docs/site/standards/pr-evidence.md` exists in the house register (H1 `Standard: pr-evidence`, intro with scope `repo` and the bound repos, obligation sections, `## Verifying conformance`) <!-- verified: H1, intro (scope repo, eight bound repos, principles relationship), obligation sections, `## Verifying conformance` at pr-evidence.md:1-128 -->
- [x] A-002 R2: The page has an Adoption statement (evidence rules bind now; `just demo` per-repo, hand-made evidence meanwhile) and a dated conformance status for gig, hexokit and the repos without a recipe <!-- verified (re-review): `## Adoption` (pr-evidence.md:101-103, now states a not-yet-adopted repo is not in violation) and `## Conformance (verified 2026-12-05)` covering gig, hexokit, and shll/hop/wt/tu/idea/fab-kit (:105-109) -->
- [x] A-003 R3: `principles.md` lists nine companions consistently in the intro enumeration, the contracts table and the consuming paragraph <!-- verified (re-review): principles.md:9 "Nine" + review clause, contracts intro :26 (pr-evidence exception incl. enforcement), row :38, consuming list :126 "nine" incl. pr-evidence -->
- [x] A-004 R4: `standardsRoster` and the sync array carry `pr-evidence` (scope `repo`, correct source path/embed name); the embed copy exists <!-- verified: standards.go roster entry (scope repo, SourcePath/EmbedName correct), sync-standards.sh STANDARDS appended, src/cmd/shll/standards/pr-evidence.md present and identical -->
- [x] A-005 R5: `fab/backlog.md` carries an open `[dm4q]` item for shll's `just demo` recipe <!-- verified: fab/backlog.md open `[dm4q]` item with interface and isolation details -->

### Behavioral Correctness

- [x] A-006 R1: The page carries every shared-contract clause — Before/After from merge base vs PR build with same commands, repro/absence rule, isolated rig with no credentials, `just demo <name> [--before [<ref>]]` with `.demo/`, paste block and single attach line, attachments not commits with committed inputs, `No evidence: <reason>` + validation, incomplete-run explanation and report-only-produced <!-- verified: Before/After + same scenario (:21-25), repro/absence (:23-24), rig + no secrets (:53-54), `just demo` interface with `.demo/`, paste block, single attach line (:60-76), attachments/committed inputs (:80-82), `No evidence:` + validation (:15-17), incomplete/report-only-produced (:86-87) — re-review line refs -->
- [x] A-007 R1: The page makes CLI transcripts mandatory in every repo, including UI-first repos, and uses `No evidence:` as the only escape label <!-- verified (re-review): pr-evidence.md:14 (every repo, incl. UI-first) and :15-17 (single escape label, two cases, incomplete runs routed to § Incomplete evidence); `No recording:` appears only as hexokit's pending migration note -->
- [x] A-008 R4: `shll standards` lists ten entries with `pr-evidence` last; `shll standards pr-evidence` output byte-matches the canonical file <!-- verified: built HEAD into scratch — `shll standards` prints ten rows with pr-evidence last at scope repo; `shll standards pr-evidence | cmp` byte-identical; `--json` has 10 objects -->

### Scenario Coverage

- [x] A-009 R4: `just test` passes — including `TestStandardsEmbedMatchesCanonical` and `TestStandardsRosterIntegrity` — with no test-code changes <!-- verified: `just test` passes; `go test -count=1 -run TestStandards ./cmd/shll/` passes all 8 incl. EmbedMatchesCanonical and RosterIntegrity; standards_test.go untouched -->

### Edge Cases & Error Handling

- [x] A-010 R1: The page names no capture/recording tool (no VHS, Playwright, ffmpeg, asciinema, etc.) — media are described by kind only <!-- verified: grep for VHS/Playwright/ffmpeg/asciinema/ttyd/Xvfb/Electron/.tape finds none; media described by kind only -->
- [x] A-011 R1: Intra-family links resolve inside `docs/site/standards/` with no `..` escape; links leaving the published set are absolute URLs <!-- verified: only links are `principles.md` (same-directory) and absolute https://hexokit.com/toolkit/; no `..` -->

### Code Quality

- [x] A-012 Pattern consistency: the page follows the register of the existing standards; the roster entry mirrors existing field shapes; the sync array edit matches its neighbors <!-- verified: register matches siblings (HexoKit intro link, bold MUST bullets, Failure mode paragraphs, dated Conformance, closing checklist); roster/sync edits mirror neighbors -->
- [x] A-013 No unnecessary duplication: the page states each obligation once; no magic strings added to `standards.go` beyond the roster row <!-- verified: each obligation stated once (the closing checklist restates by design, as in siblings); only the roster row added to standards.go -->
- [x] A-014 Sub-tool integration and subprocess rules untouched: no new `os/exec` or subprocess call (the change adds a data row only) <!-- verified: Go diff is a single data row; no os/exec or subprocess changes -->

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Roster position: appended last (tenth) | Roster order == output order; every prior addition appended | S:60 R:90 A:85 D:80 |
| 2 | Certain | Description line: "Before/After PR evidence for observable changes: isolated rig, medium rule, `just demo <name> [--before]`, `No evidence:` escape" | Mirrors the glossary-line style of existing entries; hardcoded-not-parsed rule | S:70 R:95 A:90 D:85 |
| 3 | Confident | `just demo` report: stdout carries the file list + paste block + attach line, diagnostics on stderr; a pass that could not run is reported, never silently omitted | Both repos' recipes behave this way; principle №2's stream split; the incomplete-evidence rule applied to the recipe | S:55 R:85 A:75 D:70 |
| 4 | Confident | A missing installable tool is not an acceptable limitation | gig's constitution states it; consistent with "report only produced evidence" | S:55 R:85 A:70 D:70 |

4 assumptions (1 certain, 3 confident, 0 tentative).
