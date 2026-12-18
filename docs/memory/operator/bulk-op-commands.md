---
type: memory
description: "The `.agents/skills/` bulk-orchestration skills (symlinked into `.claude/skills/` for Claude Code) — `bulk-shll-op` primitive (fresh-worktree agent per roster repo via `fab agent`), `bulk-shll-fab-upgrade` (mechanical `fab upgrade-repo`; agent only for migrations), and `bulk-shll-release` (direct loop, no worktree/agent/PR): roster from `shll list --json` (plus extra fab repos for fab-upgrade), roots via `hop ls --json`, session/window conventions, and operator enrollment."
---
# operator/bulk-op-commands

**Domain**: operator

## Overview

Three repo-tooling skills authored in the [agentskills.io](https://agentskills.io) standard layout under `.agents/skills/` (with relative symlinks in `.claude/skills/` for Claude Code) that codify running one operation across the shll toolkit roster: a generic `bulk-shll-op` primitive plus two presets, `bulk-shll-fab-upgrade` and `bulk-shll-release`. These are operator-facing prompt tooling, not Go CLI surface — the first repo-tooling memory in a tree otherwise covering shll's Go binary (`cli`, `internal`, `ci`).

Files:

- `.agents/skills/bulk-shll-op/SKILL.md` (symlinked at `.claude/skills/bulk-shll-op`) — the generic per-repo spawn primitive.
- `.agents/skills/bulk-shll-fab-upgrade/SKILL.md` (symlinked at `.claude/skills/bulk-shll-fab-upgrade`) — zero-argument preset over the primitive.
- `.agents/skills/bulk-shll-release/SKILL.md` (symlinked at `.claude/skills/bulk-shll-release`) — patch-release preset (a direct loop, *not* the spawn primitive).

Wherever a bulk command needs to start an agent in a worktree, it does so via `fab agent` (a binary call that resolves and launches the repo's own configured session command) — the invoker never reads or composes another repo's session command.

## Roster

`bulk-shll-op.md` § Roster owns the roster for all three commands; the two presets point to it and never restate it. No command doc lists the tool repos — the roster is **derived** at run time from the installed shll binary. `bulk-shll-fab-upgrade` alone adds a short explicit list of extra non-tool fab repos (see its section).

1. **Repos** — `shll list --json | jq -r '[.[].repo] | unique | .[] | split("/")[-2:] | join("/")'` yields the distinct `<owner>/<repo>` slugs behind the tools shll manages; the repo name is the slug's last segment. Dedup is by repo, not tool (`rk-desktop` and `hexokit` share the `hexokit` repo). `shll list --json` covers the whole roster regardless of install status and carries the `repo` field. The roster is whatever the **installed** shll knows, so a newly added or renamed tool needs `shll update` first.
2. **Roots** — each slug is matched literally against the `url` of the `hop ls --json` entries (`.git` stripped, slug preceded by `/` or `:`, so SSH and HTTPS URLs both match and `shllai/shll-cli` never matches an unrelated `shll*` repo); the entry's `path` is the main-worktree root. `hop <repo> where` is not used — it substring-matches names, so `hop shll where` can be ambiguous and exits non-zero without a TTY.
3. **Failure rules** — never guess: no matching `hop ls --json` entry → ask the user for the location or skip the repo; more than one match → ask which path; `shll list --json` fails → ask the user for the repo list, never fall back to a hard-coded list; an explicit subset name absent from the derived roster → report it and leave it out.

## `bulk-shll-op` — the generic primitive

Runs a single per-repo operation as a batch. Inputs:

1. **Target repos** — default: every repo in the derived roster (§ Roster); an explicit subset of repo names may be passed, each checked against the roster.
2. **Per-repo task** — the recipe to run in each fresh worktree, expressed as the **single** prompt / slash command handed to the spawned agent (e.g. `/fab-new <description>` or `/fab-fff <change>`).
3. **PR-skip rule** — the dispatched prompt MUST instruct each agent to skip `/git-pr` when the recipe produced no diff. No empty PRs.

**Per-repo loop** — mirrors fab-operator §6's spawn sequence, minus the operator's enrollment steps. For each target repo:

1. Resolve the main-worktree root per § Roster.
2. `wt create --non-interactive` **with the target repo as the working directory**, so the worktree lands under `$(dirname <repo-root>)/<repo>.worktrees/` rather than the invoker's repo. Capture the generated worktree name `<wt>` and absolute path.
3. Start the agent in the worktree: `tmux new-window -t <bulk-session> -n "<wt>-<repo>" -c <worktree-path> "fab agent"` — `fab agent` resolves and launches the repo's own configured session command from the worktree.
4. Dispatch the task once the session is up: `tmux send-keys -t "<bulk-session>:<wt>-<repo>" "<task>" Enter`, sending **exactly one** slash command per agent (no `&&`-joined strings — a spawned agent reads one leading `/command` per prompt, per fab-operator §6).

## `bulk-shll-fab-upgrade` — fab-upgrade preset

A zero-argument preset over `bulk-shll-op`'s roster and conventions whose core move is **mechanical, not agent-driven**: `fab upgrade-repo` is a binary command — no fab change is created and no pipeline runs. Its targets are the derived roster plus the doc's `## Extra repos` list — fab-managed toolkit repos that are not shll tools, so `shll list --json` cannot derive them (`shllai/hexokit-website`, the hexokit.com docs site). Extras are deduplicated by slug (a listed repo that later becomes a tool appears once), are still added when the user supplies the repo list because `shll list --json` failed, and resolve with the same `hop ls --json` recipe and failure rules (§ Roster). `bulk-shll-op` and `bulk-shll-release` do not read the list. Per target repo, in its `<wt>-<repo>` window of the `bulk-fab-upgrade` session (an extra's `<repo>` is the slug's last segment, e.g. `<wt>-hexokit-website`): create a fresh worktree, run `fab upgrade-repo`, and branch on its console output. If "/fab-setup migrations" is **not** printed, commit/push/PR the diff directly (skipping entirely when there is no diff — the PR-skip rule). If it **is** printed, start an agent in that window via `fab agent`, run `/fab-setup migrations` in it, then ask the same agent to send the PR for the combined diff. The run has a tail driven from the operator's monitoring loop (it starts when tracking shows every repo shipped or skipped — the loop never pauses to wait): merge the created PRs (`gh pr merge --squash`), `git pull` each merged repo's **main worktree**, and run the binary command `fab sync` there so the pulled fab-kit redeploys its scaffolding. The recipe, PR-skip rule, tail, session/window conventions, and operator tracking apply unchanged to extra repos. (6sn4)

## `bulk-shll-release` — patch-release preset

Cuts a patch release of every roster repo via each repo's `just release` recipe (default bump: patch). Every roster repo is expected to carry a `release` recipe; shll's reference implementation is **tag-driven** — `scripts/release.sh` computes the next semver from the latest `v*` tag, creates and pushes the tag, and CI takes over (cross-compile, GitHub Release, Homebrew-tap bump). No tracked files change; the working tree must be clean.

Because `just release` writes no tracked files and opens no PR, this preset is a **direct sequential per-repo loop** run by the invoking agent — not the `bulk-shll-op` spawn loop. No worktree, no spawned agent, no PR. Per roster repo, in order:

1. Resolve the main-worktree root; run the release from the repo root itself.
2. Verify releasable: a `release` justfile recipe exists (`just --summary` lists it — the agent never improvises a release command), working tree clean (`git status --porcelain` empty), on `main`, at `origin/main` (via `git fetch origin`). A merely **stale** `main` (clean, strictly behind) is pulled up to date with `git pull --ff-only` and proceeds; a missing `release` recipe, dirty tree, off-`main` checkout, or diverged/ahead `main` records an **error** for the repo and moves on.
3. **Skip repos with no new commits since the last tag** — if `git describe --tags --exact-match HEAD` succeeds (HEAD already carries the latest tag), record a **skip**. This is the release-only-if-changed analogue of the primitive's PR-skip rule; a zero-commit release is pointless.
4. Run `just release` (patch) in the repo root; record the **new tag**.

The run ends with a per-repo outcome table: each repo is **new tag** (`v<x.y.z>`), **skip** (no new commits since last tag), or **error** (no `release` recipe / dirty / stale / failed).

### Confirmation gate

Before the **first** tag push, the agent computes each releasable repo's next version, presents the **repo → next-version** list (noting skips/errors), and obtains **explicit user confirmation**. A tag push publishes a release across every releasable roster repo and fires CI on the tag — outward-facing and not reversible in the "delete it quietly" sense — so the gate is mandatory.

## Operator tracking

The bulk commands are generally invoked from inside a fab operator session, and the operator MUST keep tracking spawned windows through its normal loop instead of pausing: each spawned window is enrolled per fab-operator §6 (operator state-file entry with pane/repo/session/branch, a `branch_map` entry, and the `»` window prefix via `fab pane window-name ensure-prefix`), and the operator resumes ticking immediately after the spawn sweep — completions, prompts, and failures surface on later ticks like any other monitored agent. Outside an operator session, enrollment is skipped and the session-per-task + `<wt>-<repo>` conventions keep the windows discoverable via `fab pane map --all-sessions`. (`bulk-shll-release` spawns no windows, so there is nothing to track.)

## Conventions

- **One tmux session per bulk task.** Create a dedicated session (default name `bulk-<task-slug>`) and open every per-repo window in it, so the group stays visible to the operator via `fab pane map --all-sessions`.
- **Repo-name window suffix.** Each window is named `<wt>-<repo>` (e.g. `swift-fox-hop`), self-identifying at a glance.

## Skill placement & `fab sync` coexistence

The canonical skills live under `.agents/skills/<name>/SKILL.md` (read natively by Pi, Codex, OpenCode, and Cursor), with relative directory symlinks `.claude/skills/<name>` → `../../.agents/skills/<name>` so Claude Code (which does not scan `.agents/skills/`) discovers the same single source of truth.

`fab sync` writes a per-directory manifest (`.agents/skills/.gitignore` and `.claude/skills/.gitignore`) listing **only** the skills fab-kit itself deploys — everything else in those directories is untracked by fab, not gitignored, and never pruned on sync. No root `.gitignore` carve-out is needed.

## Design Decisions

### Canonical skills under `.agents/skills/` with `.claude/skills/` symlinks (not `.claude/commands/` or a Go subcommand)
**Decision**: Author the bulk-op recipes as Agent Skills (`SKILL.md` with `name` + `description` frontmatter) under `.agents/skills/`, and check in relative symlinks under `.claude/skills/` for Claude Code.
**Why**: `.agents/skills/` is the open-standard location read natively by Pi, Codex, OpenCode, and Cursor, while Claude Code still requires `.claude/skills/`. Modern `fab sync` scopes both `.gitignore` and stale-skill pruning strictly to its own deployed manifest, so repo-owned skills and symlinks in both directories survive `fab sync` and `wt create` untouched. Relative symlinks preserve a single source of truth without duplicating files.
**Rejected**: Keeping them in `.claude/commands/` (Claude-Code-only; invisible to Pi/Codex/OpenCode/Cursor); `.agents/skills/` alone without symlinks (invisible to Claude Code); a `shll` Go subcommand (Constitution VII — Minimal Surface Area — bounces operator prompt tooling from the Go CLI).
*Introduced by*: 260719-hh4t-bulk-op-operator-commands (originally `.claude/commands/`; migrated to `.agents/skills/` + `.claude/skills/` symlinks)

### `bulk-shll-release` is a direct loop, not a spawn loop
**Decision**: Run the release preset as a direct sequential per-repo loop in the invoking agent — no worktree, no spawned agent, no PR.
**Why**: `just release` (`scripts/release.sh`) is tag-driven and modifies no tracked files, so there is nothing to PR and a per-repo worktree adds nothing; a confirmation gate before the first push covers the outward-facing risk.
**Rejected**: Reusing the `bulk-shll-op` spawn loop — it would spin up worktrees and agents for an op that produces no diff and no PR, pure overhead.
*Introduced by*: 260719-hh4t-bulk-op-operator-commands

### Roster derived from the shll binary, resolved via `hop ls --json`
**Decision**: The bulk commands derive their repo roster from `shll list --json` (deduplicated by `repo`) and resolve each root by literally matching the repo slug against `hop ls --json` URLs; `bulk-shll-op.md` § Roster owns the recipe and the presets point to it.
**Why**: The shll binary is the toolkit roster's contract (constitution § Tool Roster Source of Truth), so a tool added or renamed in shll's source reaches the bulk commands with no doc edit. `hop <repo> where` substring-matches names and cannot resolve `shll` (ambiguous with `shll.ai`) without a TTY.
**Rejected**: Re-listing the repo names in one shared section — fixes today's list but goes stale on the next roster change, as the earlier hard-coded list did when `run-kit` became `hexokit` and `gig` joined. `shll skill` as the source — plain text with no repo field, and it lists installed tools only.
*Introduced by*: 261204-wrud-derive-bulk-op-roster

### Explicit extra-repo list for `bulk-shll-fab-upgrade` only
**Decision**: `bulk-shll-fab-upgrade.md` carries a short explicit list of extra fab-managed repos that are not shll tools (`shllai/hexokit-website`); the run targets the derived roster plus these extras, deduplicated by slug and resolved with `bulk-shll-op` § Roster's `hop ls --json` recipe and failure rules. `bulk-shll-op` and `bulk-shll-release` do not read the list.
**Why**: The derived roster is tools-only by contract — `shll list --json` returns what shll manages — so a fab repo that is not a tool (the hexokit.com docs site) can never be derived, yet it must move with every fab-kit upgrade. A fab upgrade is the only bulk op that applies to such repos as a matter of course (`hexokit-website` has no `release` recipe; it deploys via CI), so the list lives with that one command; adding a repo is a one-line doc edit.
**Rejected**: Deriving eligibility by probing for `fab/project/config.yaml` — sweeps in every fab repo hop knows, not the toolkit. Having shll expose site/infra repos via a new field or command — widens shll beyond its tools-only roster contract (Constitution VII, § Tool Roster Source of Truth). Putting the list in `bulk-shll-op` § Roster for all three commands — release does not apply (no `release` recipe) and the generic primitive stays tools-only; the user names extras explicitly when wanted.
*Introduced by*: 261205-s9vc-fab-upgrade-extra-repos
