---
name: bulk-shll-release
description: "Cut a patch release of every shll toolkit repo via `just release` — a direct sequential per-repo loop (no worktrees, no agents, no PRs) that skips unchanged repos and confirms the repo→version list before the first tag push."
---

# /bulk-shll-release

Release a patch version of every shll toolkit repo (the roster derived per `bulk-shll-op` § Roster) via each repo's `just release` recipe (default bump: **patch**).

Every roster repo is expected to carry a `release` justfile recipe. shll's reference implementation is **tag-driven**: `scripts/release.sh` computes the next semver from the latest `v*` tag, creates and pushes the tag, and CI takes over (cross-compile, GitHub Release, Homebrew tap bump). No tracked files change, and the working tree must be clean.

> **Not the spawn loop.** Because `just release` writes no tracked files and opens no PR, this preset does **not** use the `bulk-shll-op` spawn loop — no worktree, no spawned agent, no PR. It is a **direct sequential per-repo loop** run by the invoking agent.

## Per-repo loop

For each roster repo, in order:

1. **Resolve the main-worktree root** — per `bulk-shll-op` § Roster; on failure, ask the user for the location or record a **skip** for the repo. Run the release from the repo root itself, not a worktree.
2. **Verify the repo is releasable** (pulling a stale `main` up to date first):
   - Has a `release` justfile recipe (`just --summary` lists `release`) — never improvise a release command.
   - Working tree is clean (`git status --porcelain` empty).
   - **On `main`**: `git fetch origin`, then confirm the current branch is `main` (`git branch --show-current`).
   - **At `origin/main`** — if local `HEAD` is strictly **behind** `origin/main` (clean tree, on `main`), run `git pull --ff-only` and proceed: a merely stale `main` is routine and safely fixable. After the pull (or if already equal), local `HEAD` must equal `origin/main` (`git rev-parse HEAD` == `git rev-parse origin/main`). `scripts/release.sh` tags the current `HEAD` on whatever branch it runs from — releasing off a feature branch or a diverged/ahead `main` would tag the wrong commit, so those still require a human.
   - On any remaining failure (no `release` recipe, dirty tree, off-`main` checkout, diverged or ahead `main`, failed pull), record an **error** for this repo and move on.
3. **Skip repos with no new commits since the last tag** — if `git describe --tags --exact-match HEAD` succeeds (HEAD already carries the latest tag), there is nothing to release: record a **skip** and move on. This is the release-only-if-changed analogue of the PR-skip rule; a zero-commit release is pointless.
4. **Release** — run `just release` (patch) in the repo root. Record the **new tag**.

## Confirmation gate

Pushing a tag publishes a release across every releasable roster repo, and CI fires on the tag — this is outward-facing and not reversible in the "delete it quietly" sense. Therefore, **before the first tag push**:

1. Compute each releasable repo's next version (and note which repos will be skipped / errored).
2. Present the **repo → next-version** list to the user.
3. Obtain **explicit confirmation** before pushing any tag.

## Summary

Report a per-repo outcome table: for each repo, one of **new tag** (`v<x.y.z>`), **skip** (no new commits since last tag), or **error** (no `release` recipe/dirty/stale/failed), so the whole release wave is auditable at a glance.
