# Intake: Register gig as a toolkit tool

**Change**: 261202-bs53-register-gig-toolkit-tool
**Created**: 2026-12-02

## Origin

> Execute step S1 (Register gig as a toolkit tool) of the plan at /home/sahil/code/sahil87/gig/fab/plans/sahil/26-12-01-gig-first-cut.md. Read the whole plan first (Decisions and Rules bind you), then implement only the S1 Brief.

One-shot `/fab-new`, dispatched as plan step **S1** of the gig first-cut plan (gig repo, `fab/plans/sahil/26-12-01-gig-first-cut.md`). The S1 Brief, verbatim:

> **S1 — Register gig with shll (shll).** Add gig to the toolkit's tool list so `shll install gig`, `shll skill gig`, `shll update` and the standards probes cover it, following how `wt` or `hop` is registered. Find the registry at intake. Tests first, per the shll repo's conventions.

Binding plan rules that apply to this step (from "Rules for the operator executing this plan"):

- **Rule 5 — Tests first, visibly.** The failing tests are written before the code and committed **separately, first**, with a commit message starting `test:`. The implementation follows in later commits. Review rejects a step whose tests arrive in the same commit as the code they cover.
- **Rule 7 — Docs with the code.** Update `docs/site/skill.md` (then the repo's sync recipe — in shll that is `just sync-standards`, which also syncs the skill bundle), `README.md`, the help-dump expectations, and the memory files touched, in the same change. The skill page must never describe a command that does not exist.
- **Rule 10 — Nothing installs or restarts.** No step installs a binary or edits the user's real config. Tests use shll's existing fakes; no real `brew install`.

**Precondition (plan rule 4) verified at intake**: R1 is released — `gig` v0.2.0 is installed at `/home/linuxbrew/.linuxbrew/bin/gig` from `sahil87/tap/gig` (`brew info --json=v2 sahil87/tap/gig` → stable 0.2.0), and `gig who --json` prints a `"schema": 1` envelope.

**Open decision "S1: Where shll keeps its tool registry" — resolved at intake**: the registry is the hardcoded `Roster` slice in `src/cmd/shll/tools.go` (Constitution § Tool Roster Source of Truth — "The list of sub-tools shll knows about is hardcoded in shll's source. Adding a new tool to the HexoKit toolkit requires a shll release"). Every roster-driven surface (`install`, `update`, `uninstall`, `list`, `doctor`, `version`, `check-updates`, `changelog`, `skill`, `shell-init`, `setup agent`'s generated skill description) iterates `Roster`, so one entry plus tests and docs is the whole registration.

## Why

1. **Problem.** gig is now a released toolkit tool (agent CLI roster: which agent CLI, model and effort plays each role, and how to start it), but shll does not know it exists. `shll install gig` fails with `unknown target "gig"`, `shll update` never upgrades it, `shll skill gig` cannot serve its bundle, `shll version`/`list`/`doctor` do not show it, and the toolkit's standards probes (`<tool> --version`, `<tool> update --help` → `--skip-brew-update`, formula trust in `doctor`) never exercise it.
2. **Consequence.** The plan's later steps (F1 — fab resolves through gig; H1/H2 — hexokit asks gig) make gig a runtime dependency of fab-kit and hexokit. Without shll registration a user who bootstraps via `curl … | sh` / `shll install` gets fab and hexokit but not gig, so fab silently falls back to Claude Code for every role, and `shll update` leaves gig stale forever.
3. **Approach.** Constitution § Tool Roster Source of Truth forbids dynamic discovery, so the only correct mechanism is a hardcoded `Roster` entry, exactly as `wt`/`hop`/`idea` are registered. No new subcommand, no new seam — gig is an ordinary brew-managed tool shaped like `idea` (brew formula, own `update`, own `skill`, no shell integration).

## What Changes

### 1. Roster entry — `src/cmd/shll/tools.go`

Add one brew-managed entry to `Roster`, shaped like `idea` (no `ShellInit` — gig ships no `shell-init`, verified from `gig --help`; no `Skill` override — `gig skill` exists, so the default `{Name, "skill"}` = `{"gig", "skill"}` applies):

```go
{Name: "gig", Formula: formulaPrefix + "gig", Update: []string{"gig", "update"}, Repo: "gig", Description: "Agent CLI roster — which agent CLI, model and effort plays each role, and how to start it", SkillHint: "agent CLI roles and presets"},
```

Facts verified against the installed gig v0.2.0:

| Field | Value | Evidence |
|---|---|---|
| `Name` | `gig` | binary on PATH |
| `Formula` | `sahil87/tap/gig` | `brew info --json=v2 sahil87/tap/gig` → `full_name: sahil87/tap/gig` |
| `Update` | `{"gig","update"}` | `gig update --help` lists `--skip-brew-update` (the toolkit update-standard contract flag) and `--no-brew-update` alias |
| `ShellInit` | empty | `gig --help` has no `shell-init` / `shell-setup` subcommand |
| `Skill` | empty (default `gig skill`) | `gig skill` prints the bundle (`# gig skill bundle`) |
| `Repo` | `gig` | brew `homepage: https://github.com/sahil87/gig` |
| `--version` | `gig version v0.2.0` | same shape as other roster tools; `normalizeVersion` handles it |

**Roster position**: insert **after `fab-kit`, before `wt`** — new order `hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop`. The roster is importance-descending with dependency adjacency (tools.go doc comment); gig is the agent roster that both hexokit and fab-kit consult, so it sits with that tier rather than after the leaf utilities. `rk-desktop` stays immediately after `hexokit`.

Description and SkillHint wording: the Description is a one-liner for `shll list` (paraphrasing gig's own brew `desc`: "Agent CLI roster: which agent plays which role, and how to start it"); the SkillHint "agent CLI roles and presets" is woven into the generated `shll setup agent` skill description. No `ProactiveHint` (reserved for hexokit only; the sprawl guard in the field's doc comment). The generated description MUST stay ≤ 1024 bytes (`TestAgentSetup_DescriptionWithinAgentSkillsCap`).

### 2. Tests first (separate `test:` commit, plan rule 5)

Update/add tests under `src/cmd/shll/` before touching `tools.go`, committed alone with a `test:` message, and confirmed failing:

- `TestRosterOrder` — `want` becomes `{"hexokit", "rk-desktop", "fab-kit", "gig", "wt", "idea", "tu", "hop"}`.
- A new `TestRosterGigEntry` (pattern: `TestRosterHexokitEntry`) pinning: `Formula == "sahil87/tap/gig"`, `brewManaged()`, `Update == {"gig","update"}`, empty `ShellInit`, empty `Skill` (default skill argv), `Repo == "gig"`, non-empty `Description` and `SkillHint`, no `Install`/`Probe`, no `LegacyNames`.
- `resolveTargets`: `shll install gig` / `shll update gig` resolve to the gig Tool; the unknown-target error's valid-targets list includes `gig` in roster position.
- Behavioral coverage of each surface the Brief names, using the existing fakes in each test file (fake `brew`, fake tool binaries on PATH, recorded argv):
  - **install**: `shll install gig` runs `brew trust --formula sahil87/tap/gig` then `brew install sahil87/tap/gig`.
  - **update**: the whole-roster sweep delegates to `gig update --skip-brew-update` when gig is installed and its `update --help` advertises the flag; skipped silently when gig is not installed.
  - **skill**: `shll skill gig` invokes `gig skill` and passes its output through; `shll skill` (the index) lists gig.
  - **version / list / doctor**: gig appears as a row in roster position (doctor: the trust check covers `sahil87/tap/gig`; no wiring check since gig has no shell-init).
  - **shell-init**: gig contributes nothing (no ShellInit) and the output stays eval-safe.
- Existing tests that hardcode the 7-tool roster list or count (in `version_test.go`, `ui_test.go`, `install_test.go`, `uninstall_test.go`, `check_updates_test.go`, `skill_test.go`, `update_test.go`, `doctor_test.go`, `list_test.go`) are updated to the 8-tool roster in the same `test:` commit.
- `help_dump` expectations: any help text that enumerates the roster (e.g. `uninstall`'s Long text) changes, so the help-dump expectation is updated with it.

### 3. Help text that hardcodes the roster

- `src/cmd/shll/uninstall.go` Long text: ``(`hexokit`, `fab-kit`, `wt`, `idea`, `tu`, `hop`)`` → ``(`hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`)``.
- `install.go` / `update.go` examples (`shll install hop wt`) and `shell_init.go` ("tu, hop, and wt are the roster tools with shell integration") stay as they are — still true.

### 4. Docs (plan rule 7)

Every roster enumeration `hexokit, rk-desktop, fab-kit, wt, idea, tu, hop` becomes `hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop`, and "six brew tools" counts become seven:

- `README.md` — lines 7, 15, 57, 82, 154 (roster lists), the shell-init "what each roster tool is for" table if it lists every tool, the `shll list`/`version`/`doctor` example outputs where they show every tool, and the "Per-tool repos" footer (add `[gig](https://github.com/sahil87/gig)`).
- `docs/site/skill.md` — line 3 roster list; then run `just sync-standards` so `src/cmd/shll/skill/skill.md` stays byte-identical (`TestSkillEmbedMatchesCanonical`, ≤150 lines).
- `docs/site/install.md` (lines 57, 154) and `docs/site/workflows.md` (line 21, incl. "owns trust for the six brew tools" → seven).
- `fab/project/context.md` — Overview tool list and the "Tool roster" table gain a `gig` row (`sahil87/tap/gig`, update yes, shell-init no).
- `docs/site/standards/*` are NOT edited: they are toolkit-wide standards, and their tool mentions are examples, not the roster.

### 5. Out of scope (follow-ups, not this change)

- **hexokit.com versions manifest**: `https://hexokit.com/versions.json` (built by the `hexokit-site` repo) has no `gig` key today, so `shll check-updates` will report gig as `not in manifest` on the released backend until hexokit-site adds it. That is a hexokit-site change; shll needs no code for it (`manifestEntry` looks up by roster Name).
- **gig's reserved `topics` topic**: `gig skill topics` exits non-zero (`unknown command "topics"`), a gig-side gap against the `skill` standard's reserved-topic mandate. Report it; fix belongs in the gig repo.
- **Bulk-op repo roster** (`.claude/commands/bulk-shll-*.md`, `docs/memory/operator/bulk-op-commands.md`): the operator's repo list (`fab-kit, hop, idea, run-kit, shll, tu, wt`) is a separate repo-tooling list, not the shll tool roster the Brief names; not touched here.
- The hexokit-site toolkit page (`hexokit.com/toolkit/`) listing gig.

## Affected Memory

- `cli/commands`: (modify) roster list / order now includes gig after fab-kit
- `cli/install`: (modify) roster walk includes gig; brew-managed count seven
- `cli/update`: (modify) sweep delegates to `gig update --skip-brew-update`
- `cli/uninstall`: (modify) Long-text roster list and reverse-roster order include gig
- `cli/list`: (modify) gig row
- `cli/doctor`: (modify) gig row (trust check, no wiring check)
- `cli/version`: (modify) gig row
- `cli/skill`: (modify) `shll skill gig` delegates to `gig skill`; index lists gig
- `cli/shell-init`: (modify) roster-order list mentions gig (contributes no shell-init)
- `cli/changelog`: (modify) only if it enumerates the roster
- `cli/standards-conformance`: (modify) note that the gig roster pass opened no new shll deferrals (mirrors the rk-desktop note)

## Impact

- **Code**: `src/cmd/shll/tools.go` (one Roster entry), `src/cmd/shll/uninstall.go` (help text). No new package, no new subcommand (Constitution VII untouched), no new seam — gig rides the existing brew-managed path.
- **Tests**: `src/cmd/shll/*_test.go` that pin the roster, plus new gig-specific cases. `go test ./...` from `src/` (`just test`).
- **Docs**: `README.md`, `docs/site/{skill,install,workflows}.md`, `src/cmd/shll/skill/skill.md` (synced), `fab/project/context.md`, memory files above.
- **Downstream**: once released, `curl … | sh` / `shll install` installs gig for every user; fab (F1) and hexokit (H1) can assume gig is normally present. The release itself is the user's (plan rule 10) — this change only merges.
- **`shll setup agent`**: the regenerated skill description gains the gig SkillHint; an already-placed skill reads stale to `doctor` until `shll update`/`shll setup agent` refreshes it — existing, intended behavior.

## Open Questions

- None blocking. Roster position is recorded as an assumption (#7) below and can be moved with a one-line edit plus the `TestRosterOrder` expectation.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | The tool registry is the hardcoded `Roster` slice in `src/cmd/shll/tools.go` | Constitution § Tool Roster Source of Truth names it; every surface iterates it | S:90 R:90 A:95 D:95 |
| 2 | Certain | R1 precondition holds: gig v0.2.0 installed from `sahil87/tap/gig`, `gig who --json` prints a schema-1 envelope | Verified at intake on this machine | S:90 R:85 A:95 D:95 |
| 3 | Certain | gig entry is brew-managed, `Formula: sahil87/tap/gig`, `Update: {gig, update}`, no ShellInit, default Skill argv, `Repo: gig` | Verified against `gig --help`, `gig update --help`, `gig skill`, `brew info` | S:85 R:85 A:95 D:90 |
| 4 | Certain | Failing tests land first in a separate `test:` commit, implementation in later commits | Plan rule 5 (binding); review rejects otherwise | S:95 R:70 A:95 D:95 |
| 5 | Certain | Docs (README, docs/site/skill.md + sync, install/workflows pages, help-dump expectations, memory) update in this change | Plan rule 7 and Constitution § Toolkit Standards | S:90 R:85 A:90 D:90 |
| 6 | Confident | Description "Agent CLI roster — which agent CLI, model and effort plays each role, and how to start it"; SkillHint "agent CLI roles and presets"; no ProactiveHint | Paraphrases gig's brew desc and help; ProactiveHint is reserved for hexokit by its doc comment | S:60 R:90 A:75 D:65 |
| 7 | Confident | Roster position: after `fab-kit`, before `wt` (`hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop`) | Importance-descending with adjacency to its consumers (hexokit, fab-kit); a preference call, one-line reorder if wrong | S:35 R:90 A:45 D:40 |
| 8 | Confident | Out of scope: hexokit.com versions.json gig key (hexokit-site), gig's `skill topics` gap (gig repo), the bulk-op repo roster, the hexokit.com toolkit page | Brief names only the shll tool list; these live in other repos or are separate lists | S:65 R:85 A:70 D:65 |
| 9 | Confident | `docs/site/standards/*` are not edited | Their tool mentions are illustrative, not the roster; standards changes would need their own change | S:60 R:85 A:75 D:70 |

9 assumptions (5 certain, 4 confident, 0 tentative, 0 unresolved).
