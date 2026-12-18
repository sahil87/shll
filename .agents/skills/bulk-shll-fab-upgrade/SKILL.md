---
name: bulk-shll-fab-upgrade
description: "Run fab upgrade-repo across all shll toolkit repos (the derived roster plus listed extra fab repos such as hexokit-website) — a mechanical per-repo move in a fresh worktree; an agent is started only when the upgrade prints that /fab-setup migrations is required. Ships a PR per repo only if anything changed, then merges the PRs, git-pulls each merged repo's main worktree, and runs fab sync there. Zero-argument preset over bulk-shll-op's roster and conventions."
---

# /bulk-shll-fab-upgrade

Zero-argument preset over `/bulk-shll-op`'s roster and conventions. Runs the recurring fab upgrade across the full shll toolkit roster, derived per `bulk-shll-op` § Roster, plus the extra fab repos listed in § Extra repos.

Unlike the generic `bulk-shll-op` loop, the core move here is **mechanical, not agent-driven**: `fab upgrade-repo` is a binary command, not a prompt handed to a spawned agent. No fab change is created and no pipeline (`/fab-fff`) runs. An agent enters the picture **only** when the upgrade reports that migrations are required.

This codifies the op improvised ad hoc in change 260718.

## Extra repos

Some fab-managed repos in the toolkit are not shll-managed tools, so `shll list --json` cannot derive them. They are listed here explicitly; adding one is a doc edit to this list. Only this command reads it — `/bulk-shll-op` and `/bulk-shll-release` stay tools-only.

- `shllai/hexokit-website` — the hexokit.com docs site (fab repo, not a shll tool)

The run's targets are formed as:

1. **Derive the roster** — per `bulk-shll-op` § Roster step 1.
2. **Add the extras** — append the repos above, deduplicated by slug, so a listed repo that later becomes a tool appears once. If `shll list --json` fails and the user supplies the repo list instead, the extras are still added.
3. **Resolve every target** — extras included, per `bulk-shll-op` § Roster steps 2–3: the same `hop ls --json` slug match and the same failure rules. Never guess a path.

Everything below — the per-repo recipe, the PR-skip rule, and the after-run tail — applies unchanged to extra repos. The `<repo>` in a `<wt>-<repo>` window name is the slug's last segment (e.g. `<wt>-hexokit-website`).

## Per-repo recipe

For each target repo (derived roster plus extra repos), in its own `<wt>-<repo>` window of the dedicated bulk session (default `bulk-fab-upgrade`):

1. **Resolve the main-worktree root** — per `bulk-shll-op` § Roster; on failure, ask the user for the location or skip the repo.
2. **Create a fresh worktree** — `wt create --non-interactive` with the target repo as the working directory. Capture `<wt>` and the worktree path.
3. **Run the binary command** `fab upgrade-repo` in the worktree and capture its console output.
4. **Branch on the output**:
   - **"/fab-setup migrations" NOT printed** — the diff is complete as-is. If the upgrade produced a diff, commit, push, and open a PR directly (no agent needed). If there is no diff, skip the PR entirely — no empty PRs (the `bulk-shll-op` PR-skip rule).
   - **"/fab-setup migrations" printed** — start an agent in that window using `fab agent` (also a binary command — it reads the repo's configured session command and launches the session) and run `/fab-setup migrations` in it. Once the migrations are done, ask the **same agent** to send the PR for the combined diff.

## After the per-repo runs

Driven from the operator's monitoring loop — the tail starts when tracking shows every repo has either shipped a PR or been skipped (no diff), not by pausing the loop to wait:

1. **Merge the PRs** — merge each PR created by this run (`gh pr merge --squash`). Repos that produced no PR are skipped.
2. **Pull the merged changes** — for each repo whose PR was merged, run `git pull` in the repo's **main worktree** root (resolved earlier per `bulk-shll-op` § Roster) so main picks up the merge.
3. **Re-sync fab scaffolding** — run the binary command `fab sync` in each merged repo's main worktree, so the freshly pulled fab-kit version redeploys its skills/scaffolding there.

## Conventions (inherited from `bulk-shll-op`)

- One dedicated tmux session for the whole run (default `bulk-fab-upgrade`).
- `<wt>-<repo>` window names, one window per repo.
- Operator tracking — spawned windows are enrolled in the operator's monitored set and watched via its normal loop; the operator keeps ticking throughout the run (see `bulk-shll-op` § Operator tracking).
