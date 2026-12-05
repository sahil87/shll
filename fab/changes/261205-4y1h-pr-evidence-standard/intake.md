# Intake: PR-Evidence Toolkit Standard

**Change**: 261205-4y1h-pr-evidence-standard
**Created**: 2026-12-05

## Origin

Delegated one-shot task (an orchestrating agent acting for the user), run through `/fab-new` → `/fab-fff`. The task brief, condensed:

> Two toolkit repos independently wrote nearly identical "PR Evidence" rules in their constitutions. Lift the shared contract into a shll standard `pr-evidence` (which every toolkit repo's constitution already binds via its "Toolkit Standards" article — "Standards added or revised there bind this repo without further amendment"), leaving only repo-specific medium/surface details in each repo. Follow shll's own conventions for adding a standard. Scope kind is `repo`. Do not modify the gig, hexokit or fab-kit repos.

Sources read in full (read-only):

- **gig** — `fab/project/constitution.md` § PR Evidence; `fab/project/context.md` (`just demo` usage + "The diff… → Evidence" table); `docs/memory/cli/pr-evidence.md`; `scripts/demo.sh`. CLI tool: text transcripts by default, VHS recordings for interactive surfaces (role menu, Tab completion, `gig start` handover).
- **hexokit** — `fab/project/constitution.md` § PR Evidence; `fab/project/context.md` (`just demo` recording lanes). Web UI + Electron shell: Playwright screenshots/video, desktop + mobile viewports, a Linux/Xvfb shell lane, a `No recording:` macOS-only escape.

Decisions already made by the requester (binding — encode verbatim):

1. **Medium-neutral.** The standard MUST NOT name specific recording tools (no VHS, Playwright, ffmpeg, etc.). It states a medium-selection rule instead: prefer the most searchable medium that shows the behavior — text output (stdout, stderr, exit codes, help) → a text transcript in a fenced block with each command, stdout, stderr and exit code; static visual change → screenshot; behavior over time / interaction → short recording. Each repo's own constitution/context names its tools, surfaces and extra requirements (e.g. hexokit's viewports, Electron lane, macOS escape).
2. **Single escape-hatch label:** `No evidence: <reason>`. (hexokit currently uses `No recording:` and migrates later — not this change's job.)
3. **CLI output changes in any toolkit repo need a transcript** — including repos whose main surface is a UI (hexokit ships the `rk` CLI). Explicit in the standard.
4. **The `just demo` interface is part of the contract** (so tooling such as fab's `/git-pr` can rely on it across repos), but its implementation is per-repo.

## Why

1. **The pain point.** gig (constitution § PR Evidence, lines ~44–56) and hexokit (§ PR Evidence, lines ~61–72) each wrote the same rules independently: labeled Before/After evidence from the merge base vs the PR build, bug-fix reproduction vs fix, a throwaway rig isolated from live config, binary media as GitHub attachments never committed, a `just demo <name> [--before [<ref>]]` recipe printing a paste-ready PR block plus a `gh pr edit --attach` line, an escape label for changes with no observable effect, and an explain-the-gap rule for incomplete runs. Two copies already disagree on details (escape label `No evidence:` vs `No recording:`; hexokit exempts "internal backend/CLI behavior" from evidence even though it ships the `rk` CLI). Six other toolkit repos (shll, hop, wt, tu, idea, fab-kit) have no rule at all.
2. **The consequence of not fixing it.** Each repo re-derives the contract and drifts further; cross-repo tooling (fab's `/git-pr`, which could invoke `just demo` and paste its block) cannot rely on one recipe interface; reviewers see inconsistent evidence shapes across the toolkit.
3. **Why this approach.** The toolkit's binding-standards mechanism already exists and already binds every repo: each constitution's Toolkit Standards article says standards added under shll's `docs/site/standards/` bind the repo without amendment. A new `repo`-scope standard page, registered in the `standardsRoster` and sync/embed pipeline (the exact playbook of `260823-km8t-config-home-standard` and `260720-w6ay-install-composition-standard`), makes the shared contract canonical, readable offline via `shll standards pr-evidence`, and rendered at `hexokit.com/shll/standards/pr-evidence` — while each repo keeps only its medium/tool/surface specifics.

## What Changes

### 1. New standard document: `docs/site/standards/pr-evidence.md`

House register (single `#` H1 `Standard: pr-evidence`; producer-facing intro naming what it governs, why it exists, its scope, and its relationship to the principles; MUST/SHOULD obligation sections; closing `## Verifying conformance` checklist). Links to sibling standards are same-directory relative (`principles.md`); links leaving the published set are absolute `https://…`. No tool names for media production anywhere in the page (decision 1). Planned sections:

- **Intro** — How every HexoKit toolkit repo evidences a change to observable behavior in its pull request. Exists because gig and hexokit independently converged on near-identical rules. **Scope `repo`**: obligations are met by the repo's files (the `just demo` recipe, committed demo inputs, the gitignored `.demo/` directory) and by its pull requests; nothing ships in the binary. Binds every toolkit repo — `shll`, `hop`, `wt`, `tu`, `idea`, `hexokit`, `fab-kit`, `gig`. Relationship to principles: a review-process contract, not a runtime one — it implements none of the ten principles directly; it is how a change to any principle's surface (stdout/stderr, help, exit codes, UI) is shown to a reviewer.
- **When evidence is required (MUST)** — any change to observable behavior: stdout, stderr, exit codes, help output, files a command writes, what a UI renders, how an interaction behaves. **CLI output in every repo** (decision 3): a change to what any CLI command prints or how it exits needs a transcript, including in a repo whose main surface is a UI. A backend/CLI change whose effect is visible in a UI needs evidence of that visible effect too. **No observable effect** (docs, pure refactor, test-only, internal) → the PR body states `No evidence: <reason>` and the validation performed (decision 2 — the single label).
- **Before and After (MUST)** — labeled **Before** / **After**; Before = the merge-base build (merge base of the change with its base branch), After = the PR build; both run the same commands / same scenario under comparable conditions. Bug fix: Before shows the reproduction, After the fix. Feature: Before shows the prior behavior or the absence of the capability. Each section names what it was built from (e.g. short SHA vs working tree) and the scenario.
- **Choosing the medium** — the medium-selection rule (decision 1) as a table: text output → transcript (fenced block: each command, its stdout, its stderr, its exit code); static visual change → screenshot; behavior over time / interaction → short recording that shows the outcome. Prefer the most searchable medium that shows the behavior; a screenshot of terminal text never substitutes for a transcript; a change touching both kinds of surface carries both. Tools and surface-specific requirements are the repo's to name.
- **The isolated rig (MUST)** — evidence produced on a throwaway rig isolated from the author's live config, state, daemons and sessions (e.g. temporary `HOME`, isolated ports/sockets, fake external CLIs where the behavior calls one); no credentials or secrets in evidence.
- **The `just demo` interface (MUST)** (decision 4) — `just demo <name> [--before [<ref>]]`: `<name>` selects committed demo inputs (format/location repo-chosen); no flag → After only, from the working tree; bare `--before` → also the same inputs against the merge base with the change's base branch; `--before <ref>` → against that ref; generated output in a gitignored `.demo/` at the repo root; on completion prints the produced files, a ready-to-paste PR-body Markdown block with labeled Before/After sections, and — only when binary media were produced — a single `gh pr edit --attach …` line naming them. A pass that could not run is reported in the output, never silently omitted. Report on stdout, diagnostics on stderr. Implementation is per-repo; the interface is shared so cross-repo tooling can invoke it uniformly.
- **Attachments, not commits (MUST)** — images and video are uploaded as GitHub attachments with `gh pr create --attach` / `gh pr edit --attach`, never committed; transcripts are pasted as text into the PR body; demo inputs are committed so Before and After are reproducible.
- **Incomplete evidence (MUST)** — an incomplete Before or After run is explained in the PR body, naming the missing evidence; the PR body reports only evidence actually produced; a missing tool that can be installed is not a limitation.
- **What each repo adds** — each repo's constitution/context names its tools per medium, its surface → evidence mapping, extra requirements (viewports, multiple recording lanes, agent coverage) and any platform it cannot record (stated with `No evidence: <reason>`). Repo rules may tighten this standard, never loosen it.
- **Adoption** — phased like the `skill` standard: the evidence obligations bind every repo's PRs from publication; the `just demo` recipe is adopted per repo on its own cadence — until then, evidence is produced by hand under the same rules and the PR body says `just demo` is not yet available. Repos with a different escape label migrate to `No evidence:`.
- **Conformance (verified 2026-12-05)** — gig: reference implementation (transcripts + recordings, `--before`, committed demo inputs, `.demo/` gitignored, attach line); hexokit: `just demo` recording lanes with `--before` and attach line, `.demo/` gitignored — pending the `No evidence:` label migration and transcript evidence for `rk` CLI output; shll, hop, wt, tu, idea, fab-kit: no `just demo` yet.
- **`## Verifying conformance`** — checklist for a repo (recipe interface, committed inputs, gitignored output, attach line, constitution names its tools/surfaces) and for a PR (Before/After labeled and same-scenario, medium matches behavior, rig isolated, no credentials, media attached not committed, `No evidence:` when nothing observable, gaps named).

### 2. Standards index updates: `docs/site/standards/principles.md`

Same three companion-set locations as the config-home addition:

- Intro companion enumeration — "Eight companion standards" becomes "Nine"; pr-evidence fits none of the existing category sentences (documentation/help, shll composition, per-tool configuration), so it gains its own clause, e.g. "One covers how changes are reviewed: [pr-evidence](pr-evidence.md) (labeled Before/After evidence in every pull request that changes observable behavior)".
- "The contracts" table — new row: `pr-evidence` | Implements: none directly (review-process contract) | scope `repo` | one-line summary.
- Closing "Consuming these standards" companion list gains `pr-evidence` ("eight" → "nine").

The ten principle sections are untouched.

### 3. Embed wiring (mechanical — this repo's architecture)

- `scripts/sync-standards.sh`: append `pr-evidence` to `STANDARDS=(…)`.
- `src/cmd/shll/standards.go`: append a tenth `standardsRoster` entry — `Name: "pr-evidence"`, one-line `Description` (e.g. "Before/After PR evidence for observable changes: isolated rig, medium rule, `just demo <name> [--before]`, `No evidence:` escape"), `Scope: "repo"`, `SourcePath: "docs/site/standards/pr-evidence.md"`, `EmbedName: "pr-evidence.md"`.
- Run `just sync-standards`; commit `src/cmd/shll/standards/pr-evidence.md` (new) and the refreshed `principles.md` copy.
- All `standards_test.go` tests are roster-driven (list, JSON, byte-identical reader, `TestStandardsEmbedMatchesCanonical`, `TestStandardsRosterIntegrity`) — no test-code changes expected; `repo` is already in the pinned scope vocabulary. Run `just test`.

### 4. shll's own conformance posture + deferral

shll is itself a toolkit repo bound by the new standard. shll has no `just demo` recipe today. Building one (a transcript runner with merge-base worktree builds) is a new subsystem — per this repo's deferral convention it goes to `fab/backlog.md` as a fresh 4-char item (`[dm4q]`), referenced from the conformance memory. Meanwhile this change's own PR dogfoods the standard by hand: `shll standards` output gains a row and `shll standards pr-evidence` becomes valid, so the PR body carries a hand-produced Before (merge-base build) / After (PR build) transcript and notes that `just demo` is not yet available in shll.

### Out of scope

- Editing gig's or hexokit's constitutions/context (they keep their repo-specific detail; slimming their PR Evidence sections to point at the standard, and hexokit's `No recording:` → `No evidence:` migration, are those repos' follow-ups).
- Implementing `just demo` in shll or any other repo (deferred: `[dm4q]` for shll).
- An automated conformance probe — none exists for any standard (`shll audit` is an explicitly deferred future design); repo-scope standards are verified by their "Verifying conformance" checklist.
- README.md reference list — precedent (w6ay, km8t) added no README bullet for new standards.
- fab-kit `/git-pr` integration with `just demo`.

## Affected Memory

- `cli/standards-content`: (modify) add the tenth standard document — `pr-evidence`'s contract (Before/After, medium rule, rig, `just demo` interface, attachments, `No evidence:` escape, incomplete-evidence rule, adoption), scope `repo`, and design decisions (medium-neutral, single escape label, CLI-transcript-everywhere, interface-not-implementation, implements-no-principle)
- `cli/standards`: (modify) roster/sync array/embed gain a tenth entry; "nine" counts become "ten"
- `cli/standards-conformance`: (modify) shll's posture against `pr-evidence` — not yet conformant on the `just demo` half (deferred `[dm4q]`), evidence obligations followed by hand starting with this change's own PR

## Impact

- `docs/site/standards/pr-evidence.md` — new (the deliverable)
- `docs/site/standards/principles.md` — intro enumeration, contracts table, consuming list
- `scripts/sync-standards.sh` — one array element
- `src/cmd/shll/standards.go` — one roster entry
- `src/cmd/shll/standards/` — new embed copy + refreshed principles copy
- `fab/backlog.md` — one new item `[dm4q]`
- CLI-visible: `shll standards` lists ten rows (pr-evidence last, scope `repo`); `shll standards pr-evidence` prints the document; `--json` gains one object. No other behavior changes.
- Renders on hexokit.com at `/shll/standards/pr-evidence` via the existing pull pipeline.

## Open Questions

*(none — the policy content is pre-decided by the requester; the registration playbook is fixed by precedent)*

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Standard named `pr-evidence` at `docs/site/standards/pr-evidence.md`, scope `repo`, registered via roster + sync array + embed, appended last | Requester named it and its kind; registration surfaces fixed by km8t/w6ay precedent | S:95 R:85 A:95 D:95 |
| 2 | Certain | Core contract = the requester's "shared contract" list verbatim (Before/After from merge base vs PR build, repro/absence, isolated rig + no credentials, `just demo <name> [--before [<ref>]]` with `.demo/` + paste block + single attach line, attachments not commits, `No evidence: <reason>`, explain incomplete runs) | Stated by the requester; both source constitutions agree | S:95 R:80 A:95 D:95 |
| 3 | Certain | Medium-neutral (no tool names), single `No evidence:` label, CLI transcripts required in every repo, `just demo` interface in-contract but implementation per-repo | Requester decisions 1–4 | S:95 R:85 A:95 D:95 |
| 4 | Confident | Principles table "Implements" cell states no single principle (review-process contract) rather than forcing a mapping | The standard governs review evidence, not runtime behavior; every other row maps a principle, so this row explains its exception instead of inventing one | S:50 R:90 A:65 D:55 |
| 5 | Confident | Adoption is phased for the `just demo` half (evidence rules bind immediately; repos without a recipe produce evidence by hand and say so) | Six of eight repos lack `just demo`; the `skill` standard's phased-adoption precedent; avoids declaring most of the toolkit instantly non-conformant on a recipe they cannot yet run | S:55 R:85 A:70 D:60 |
| 6 | Confident | shll's own `just demo` gap deferred to backlog `[dm4q]`; this PR carries hand-made Before/After transcript evidence of the `shll standards` change | Deferral convention in cli/standards-conformance; a new transcript-runner subsystem exceeds this change's scope | S:60 R:85 A:80 D:70 |
| 7 | Confident | Add a "Conformance (verified 2026-12-05)" section naming gig/hexokit/others' status, like config-home | config-home precedent; status verified by reading each repo's justfile and constitution | S:60 R:90 A:80 D:75 |
| 8 | Confident | README.md reference list untouched | w6ay and km8t precedent added no README bullet; list currently ends at shell-init | S:55 R:90 A:75 D:70 |
| 9 | Certain | `change_type` set to `docs` | Same shape as w6ay/km8t, both explicitly `docs` | S:80 R:95 A:95 D:90 |

9 assumptions (4 certain, 5 confident, 0 tentative, 0 unresolved).
