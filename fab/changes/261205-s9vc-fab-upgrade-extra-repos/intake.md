# Intake: Fab-Upgrade Extra Repos

**Change**: 261205-s9vc-fab-upgrade-extra-repos
**Created**: 2026-12-05

## Origin

> Add hexokit-site to the `/bulk-shll-fab-upgrade` roster as an explicit extra repo, alongside the derived roster.

Conversational. The user and the agent discussed it before `/fab-proceed`, which dispatched this intake in `promptless-defer` mode with a synthesized description. The user made these decisions in that conversation:

- **Explicit list, not derivation.** Extra non-tool repos are named in an explicit list. The user rejected two alternatives:
  - Probing repos for `fab/project/config.yaml` to decide eligibility.
  - Having shll expose site and infra repos through a new field or command. The user judged this too much for shll under Constitution VII (Minimal Surface Area) and the contract that the roster is tools.
- **Scope: `bulk-shll-fab-upgrade.md` only.** The user said "that's it". The list does **not** go into `bulk-shll-op` or `bulk-shll-release`. If the user wants hexokit-site during a `bulk-shll-op` run, they will name it explicitly to the agent.
- **Initial list content:** `sahil87/hexokit-site`.

These facts were verified before intake:

- `/home/sahil/code/sahil87/hexokit-site/fab/project/config.yaml` exists, so hexokit-site is a fab repo.
- The existing `hop ls --json` slug-match recipe resolves `sahil87/hexokit-site` to exactly one path, `/home/sahil/code/sahil87/hexokit-site`.
- hexokit-site's justfile has no `release` recipe. It deploys through CI (`deploy.yml`), so it is not releasable.

## Why

**Problem.** `/bulk-shll-fab-upgrade` runs `fab upgrade-repo` across the toolkit so every fab-managed repo moves to the new fab-kit version together. Its targets come only from the roster that `bulk-shll-op` § Roster derives from `shll list --json`. That command returns the unique repo slugs of the tools shll manages. Today those repos are fab-kit, gig, hexokit, hop, idea, shll, tu and wt. `sahil87/hexokit-site` is the hexokit.com docs site. It is a fab repo, but it is not a tool, so shll never lists it and the derived roster can never include it.

**Consequence if not fixed.** Every fab-kit upgrade sweep skips hexokit-site, and its fab version drifts behind the rest of the toolkit. Today someone has to remember to upgrade it by hand each time, and that is exactly the kind of chore the bulk command exists to remove.

**Why this approach.** Change 261204-wrud-derive-bulk-op-roster (PR #120) chose derivation over hard-coded lists. That reasoning holds for **tools**, because shll's binary is their source of truth (constitution § Tool Roster Source of Truth). No binary is the source of truth for fab-managed **non-tool** repos. The user ruled out the alternatives:

- Probing the filesystem for `fab/project/config.yaml` would pull in every fab repo on disk that hop knows about, which is not the toolkit.
- Teaching shll about site and infra repos would widen shll's surface beyond tools (Constitution VII).

A small explicit list, scoped to the one command that needs it, is the minimal fix. Adding another such repo later is a one-line doc edit.

## What Changes

No Go code, no specs and no CLI surface change. Two files change.

### 1. `.claude/commands/bulk-shll-fab-upgrade.md`

**Intro paragraph.** It currently says the command runs "across the full shll toolkit roster, derived per `bulk-shll-op` § Roster". Update it to say the targets are the derived roster **plus** the explicit extra repos listed in this doc, and point to the new section.

**New section `## Extra repos`.** Place it after the intro and before `## Per-repo recipe`. It must state:

- **What the extras are.** Fab-managed repos in the toolkit that are not shll-managed tools. `shll list --json` cannot derive them, so this doc lists them explicitly. Adding a new such repo is a doc edit here.
- **The list**, as `<owner>/<repo>` slugs, one bullet each with a short note:

  ```markdown
  - `sahil87/hexokit-site` — the hexokit.com docs site (fab repo, not a shll tool)
  ```

- **How the run's targets are formed:**
  1. Take the derived roster, per `bulk-shll-op` § Roster step 1.
  2. Add the extra repos listed here, deduplicating by slug. If a listed repo ever becomes a tool, it appears once.
  3. Resolve every target, extras included, to its main-worktree root with the same `hop ls --json` slug-match recipe and the same failure rules from `bulk-shll-op` § Roster steps 2 and 3. No match means ask the user or skip. More than one match means ask which path. Never guess.
- **What applies unchanged to extra repos:** the per-repo recipe (fresh worktree, `fab upgrade-repo`, branch on "/fab-setup migrations"), the PR-skip rule, and the after-run tail (merge the PRs, `git pull` in the main worktree, `fab sync`). The repo name used in `<wt>-<repo>` window names is the slug's last segment, for example `<wt>-hexokit-site`.
- **Scope note.** The list belongs to `/bulk-shll-fab-upgrade` only. `bulk-shll-op` and `bulk-shll-release` do not read it.

**Wording that says "roster repo".** The Per-repo recipe starts "For each roster repo". Reword it to "For each target repo (derived roster plus extra repos)", or equivalent, so the recipe clearly covers extras.

**Frontmatter `description`.** It currently says "Run fab upgrade-repo across all shll toolkit repos … Zero-argument preset over bulk-shll-op's roster and conventions." Adjust it minimally so it reads as the derived roster plus an explicit list of extra fab repos. Example: "…across all shll toolkit repos (the derived roster plus listed extra fab repos such as hexokit-site)…". Keep the rest of the description unchanged.

### 2. `.claude/commands/bulk-shll-op.md` and `.claude/commands/bulk-shll-release.md`

**Unchanged in behavior.** Do not add the extras list or any reference to it.

There is one known interaction, flagged here and **not** changed in this change. `bulk-shll-op` § Roster step 3 says: "An explicit subset name that is not in the derived roster (e.g. a renamed repo): report it and leave it out — do not run it or stall on it." An agent that follows that rule literally drops `hexokit-site` from a `bulk-shll-op` run even when the user names it. The user has said they will name it explicitly when they want it. Whether to soften the rule is recorded as an open question; see Open Questions. Note that § Roster also says "`/bulk-shll-fab-upgrade` and `/bulk-shll-release` point here rather than restating it". That stays true: fab-upgrade still points there for derivation and resolution, and it only *adds* extras.

### 3. Memory: `docs/memory/operator/bulk-op-commands.md`

- **`## Roster` section.** The claim "No command doc lists the repos — the roster is **derived** at run time" will no longer be strictly true. Reword it. Example: no command doc lists the **tool** repos, which are derived; `bulk-shll-fab-upgrade` alone adds a short explicit list of extra non-tool fab repos (see that section).
- **`## bulk-shll-fab-upgrade` section.** State that the run's targets are the derived roster plus the doc's explicit extra repos, deduplicated by slug and resolved with the same `hop ls --json` recipe and failure rules. Name the initial extra, `sahil87/hexokit-site`. State that the per-repo recipe and the merge, pull and `fab sync` tail apply unchanged.
- **Frontmatter `description`**, and the matching row in `docs/memory/operator/index.md` (regenerated by `fab docs-index`). Add a brief mention of the explicit extras for fab-upgrade, staying within the description-length cap.
- **New Design Decision**, appended under `## Design Decisions`:

  ```markdown
  ### Explicit extra-repo list for `bulk-shll-fab-upgrade` only
  **Decision**: `bulk-shll-fab-upgrade.md` carries a short explicit list of extra fab-managed repos that are not shll tools (initially `sahil87/hexokit-site`); the run targets the derived roster plus these extras, deduplicated by slug and resolved with `bulk-shll-op` § Roster's `hop ls --json` recipe and failure rules. `bulk-shll-op` and `bulk-shll-release` do not read the list.
  **Why**: The derived roster is tools-only by contract — `shll list --json` returns what shll manages — so a fab repo that is not a tool (the hexokit.com docs site) can never be derived, yet it must move with every fab-kit upgrade. A fab upgrade is the only bulk op that applies to such repos as a matter of course (hexokit-site has no `release` recipe; it deploys via CI), so the list lives with that one command; adding a repo is a one-line doc edit.
  **Rejected**: Deriving eligibility by probing for `fab/project/config.yaml` — sweeps in every fab repo hop knows, not the toolkit. Having shll expose site/infra repos via a new field or command — widens shll beyond its tools-only roster contract (Constitution VII, § Tool Roster Source of Truth). Putting the list in `bulk-shll-op` § Roster for all three commands — release does not apply (no `release` recipe) and the generic primitive stays tools-only; the user names extras explicitly when wanted.
  *Introduced by*: 261205-s9vc-fab-upgrade-extra-repos
  ```

  The existing Design Decision "Roster derived from the shll binary, resolved via `hop ls --json`" stays. It still governs the tool roster.

## Affected Memory

- `operator/bulk-op-commands`: (modify) Update the Roster section's "no command doc lists the repos" claim and the `bulk-shll-fab-upgrade` section to describe the explicit extra-repo list (initially `sahil87/hexokit-site`), its dedupe and resolution rules, and its fab-upgrade-only scope. Add the "Explicit extra-repo list for `bulk-shll-fab-upgrade` only" Design Decision.

## Impact

- **Files touched:** `.claude/commands/bulk-shll-fab-upgrade.md` and `docs/memory/operator/bulk-op-commands.md`. The memory index rows are regenerated by `fab docs-index` during hydrate.
- **Not touched:** Go source (`src/`), specs (`docs/specs/`), the CLI surface, `.claude/commands/bulk-shll-op.md` and `.claude/commands/bulk-shll-release.md`.
- **Runtime effect:** The next `/bulk-shll-fab-upgrade` run also opens a `<wt>-hexokit-site` window in the `bulk-fab-upgrade` session and runs `fab upgrade-repo` in a fresh hexokit-site worktree. A hexokit-site PR, if any, is merged, pulled into `/home/sahil/code/sahil87/hexokit-site` and `fab sync`ed. The hexokit-site PR merge triggers its CI deploy (`deploy.yml`). That is acceptable, because a fab scaffolding upgrade does not change site content.
- **Constitution:** No Go code, so Principles I through VI are not engaged. Principle VII is respected: no new shll subcommand or field. § Tool Roster Source of Truth is untouched, because the extras are explicitly *not* tools.

## Open Questions

- **Follow-up, out of scope here.** Should `bulk-shll-op` § Roster step 3 ("an explicit subset name absent from the derived roster → report it and leave it out") be softened? One option is to let an explicitly user-named `<owner>/<repo>` that resolves uniquely via `hop ls --json` run even though it is not in the derived roster. As written, an agent following the doc literally drops `hexokit-site` from a `bulk-shll-op` run even when the user names it. The user said `bulk-shll-op` stays unchanged and they will name hexokit-site explicitly. This change leaves the rule as is and records the question for a possible later change.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use an explicit list of extra non-tool repos; reject probing for `fab/project/config.yaml` and reject a shll field or command for site/infra repos | Discussed: the user chose the explicit list and rejected both alternatives, the second on Constitution VII and roster-is-tools grounds | S:95 R:85 A:90 D:90 |
| 2 | Certain | The list lives only in `.claude/commands/bulk-shll-fab-upgrade.md`; `bulk-shll-op.md` and `bulk-shll-release.md` stay unchanged in behavior | Discussed: the user said "that's it", and they will name hexokit-site explicitly for a bulk-shll-op run | S:95 R:85 A:90 D:90 |
| 3 | Certain | Initial list content is exactly `sahil87/hexokit-site` | Discussed: user-specified; verified as a fab repo that resolves uniquely through `hop ls --json` | S:95 R:90 A:95 D:95 |
| 4 | Certain | Run targets = derived roster ∪ extras, deduplicated by slug; each resolved with the same `hop ls --json` recipe and failure rules from `bulk-shll-op` § Roster | Discussed: user-specified behavior to document | S:90 R:85 A:90 D:85 |
| 5 | Certain | The per-repo recipe, the PR-skip rule and the merge, pull and `fab sync` tail apply unchanged to extra repos | Discussed: user-specified | S:90 R:85 A:90 D:90 |
| 6 | Certain | Memory `operator/bulk-op-commands` is modified (Roster claim, fab-upgrade section, new Design Decision recording the choice, its scope and the rejected alternatives); no Go code, specs or CLI change | Discussed: user-specified constraints | S:90 R:85 A:90 D:90 |
| 7 | Confident | Leave `bulk-shll-op` § Roster step 3 (absent subset names are dropped) unchanged; flag softening it as a follow-up open question | The user directed that bulk-shll-op stays unchanged and that this be treated as an open question rather than changed here; it does not block this change | S:85 R:80 A:75 D:70 |
| 8 | Confident | Put the list in a new `## Extra repos` section after the intro and before `## Per-repo recipe`, as `<owner>/<repo>` bullets with a one-line note each; reword "For each roster repo" so the recipe covers extras | Matches the doc's section style and the slug form used by § Roster; cosmetic and easily changed | S:65 R:90 A:80 D:65 |
| 9 | Confident | Minimally update the frontmatter `description` of `bulk-shll-fab-upgrade.md`, and the memory file's description, to mention the listed extra fab repos | Keeps skill listings and the memory index accurate; low risk, one-line edits | S:55 R:90 A:75 D:65 |
| 10 | Confident | If `shll list --json` fails and the user supplies the repo list, the explicit extras are still added | The extras are independent of shll's output; this follows from "derived roster plus extras" | S:50 R:85 A:70 D:65 |
| 11 | Certain | The window-name repo segment for an extra is the slug's last segment (`<wt>-hexokit-site`) | Follows § Roster's "the repo name is the slug's last segment" | S:60 R:90 A:85 D:80 |

11 assumptions (7 certain, 4 confident, 0 tentative, 0 unresolved).
