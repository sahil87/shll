# Intake: Derive the Bulk-Op Repo Roster

**Change**: 261204-wrud-derive-bulk-op-roster
**Created**: 2026-12-04

## Origin

One-shot `/fab-new` invocation. Raw input:

> The bulk-shll-op, bulk-shll-fab-upgrade and bulk-shll-release commands in .claude/commands/ hard-code the repo roster (fab-kit, hop, idea, run-kit, shll, tu, wt). That is stale: run-kit was renamed hexokit and gig is missing. Replace the hard-coded roster with a derived one (e.g. from `shll skill` / the toolkit roster the shll binary knows, resolved via `hop ls --json`), or at minimum a single shared source of truth, and update docs/memory/operator/bulk-op-commands.md to match.

No prior discussion. During intake the agent probed the live tooling to pick the derivation source (findings below are verified on this machine, 2026-12-04, shll binary at the roster after `261202-bs53-register-gig-toolkit-tool` and `260928-guq7-hexokit-roster-rename`):

- `shll list --json` emits the full roster (regardless of install status) with a `repo` URL per tool. Unique repo URLs: `https://github.com/sahil87/{fab-kit,gig,hexokit,hop,idea,shll,tu,wt}` — 8 repos. `rk-desktop` shares `https://github.com/sahil87/hexokit` with `hexokit`, so dedup-by-repo is required.
- `shll skill` (no args) is a plain-text list of tool names + descriptions, with no repo field, and its help says it lists *installed* tools — unsuitable as a repo-roster source.
- `hop shll where` is **ambiguous**: it exits 3 with `hop: no TTY for interactive selection — pass a repo name or use `hop ls --json`` because `shll` also substring-matches the `shll.ai` repo. So the current `hop <repo> where` root resolution is already broken for `shll` in a non-interactive agent.
- `hop ls --json` emits `[{name, path, url, group}]`, with `url` in SSH form (`git@github.com:sahil87/shll.git`). Every one of the 8 roster repos is present.
- All 8 repos currently carry a `release` justfile recipe (`grep '^release' justfile`).

## Why

1. **Problem**: the three bulk-orchestration slash-command docs (and their memory file) list the roster literally as `fab-kit, hop, idea, run-kit, shll, tu, wt`. `run-kit` was renamed `hexokit` (change `260928-guq7-hexokit-roster-rename`, repo slug `260928-ad37-hexokit-repo-slug`) and `gig` joined the toolkit (`261202-bs53-register-gig-toolkit-tool`). The list was copied into four places (`bulk-shll-op.md`, `bulk-shll-fab-upgrade.md`, `bulk-shll-release.md`, `docs/memory/operator/bulk-op-commands.md`), plus a literal count ("7-repo", "All 7 roster repos", "up to 7 repos") — so each roster change silently rots four files.
2. **Consequence if unfixed**: a bulk fab upgrade or release wave skips `gig` entirely (never upgraded, never released) and tries to resolve `run-kit`, which `hop` no longer knows — the agent stalls on an ask-or-skip prompt every run. And `hop shll where` fails non-interactively, so the shll repo itself drops out of every bulk run.
3. **Why derive instead of re-listing**: the shll binary already owns the roster — Constitution § Tool Roster Source of Truth makes shll's hardcoded source the versioned contract, and `shll list --json` exposes it with repo URLs. Deriving from it means a roster change in shll's Go source flows to the bulk commands with zero doc edits. Re-listing the 8 names in one shared section would fix today's staleness but recreate the drift the next time a tool is added or renamed.

## What Changes

All changes are prose in tracked Markdown — no Go code, no CLI surface change.

### 1. `bulk-shll-op.md` becomes the single owner of the roster recipe

Replace the `Inputs → 1. Target repos` default bullet and root-resolution bullet with a new `## Roster` section (owned here, referenced by both presets). Content to convey:

- **Derive, never list.** The roster is the set of distinct GitHub repos behind the tools the installed `shll` binary manages:

  ```sh
  shll list --json | jq -r '[.[].repo] | unique | .[]'
  # https://github.com/sahil87/fab-kit
  # https://github.com/sahil87/gig
  # https://github.com/sahil87/hexokit
  # ...
  ```

  The repo name is the URL's last path segment (`fab-kit`, `gig`, `hexokit`, `hop`, `idea`, `shll`, `tu`, `wt` today). Dedup is by repo, not tool — `rk-desktop` and `hexokit` share the `hexokit` repo, so it appears once. The doc MUST NOT spell out the current names as the authoritative list (an illustrative example output is fine, clearly marked as an example).
- **Why `shll list --json`, not `shll skill`**: it covers the whole roster regardless of install status and carries the `repo` field.
- **Staleness note**: the derived roster is whatever the *installed* shll binary knows. If a tool was added/renamed in a newer shll release, run `shll update` first.
- **Root resolution** — resolve each repo's main-worktree root from `hop ls --json` by matching the repo's `<owner>/<repo>` slug against each entry's `url` (normalize both `git@github.com:<owner>/<repo>.git` and `https://github.com/<owner>/<repo>` forms), taking that entry's `path`. Example:

  ```sh
  hop ls --json | jq -r --arg slug "sahil87/shll" \
    '.[] | select(.url | sub("\\.git$";"") | endswith($slug)) | .path'
  ```

  Ensure the match is anchored so `sahil87/shll` does not match `sahil87/shll.ai` (`endswith` after stripping `.git` is anchored at the end; `shll.ai` ends in `shll.ai`, so it does not match). Do **not** use `hop <repo> where`: it substring-matches names and is ambiguous for `shll` vs `shll.ai` (exits 3 with no TTY).
- **Failure rules (preserved, extended)**: if a repo has no matching `hop ls --json` entry, ask the user for the location or skip that repo — never guess a path (existing rule). If `shll list --json` itself fails (shll missing/too old to have `list --json`), ask the user for the repo list — never fall back to a hard-coded list.
- **Subset**: an explicit list of repo names may still be passed to run against fewer repos; names are matched against the derived roster (an unknown name is reported, not silently run).

Update the per-repo loop step 1 ("Resolve the main-worktree root — `hop <repo> where` …") to point at § Roster's resolution instead. Update the frontmatter `description` only if needed to stay accurate (it currently says "reuses its roster and conventions", which remains true).

### 2. `bulk-shll-fab-upgrade.md` references, doesn't restate

- Line 7: drop `(`fab-kit, hop, idea, run-kit, shll, tu, wt`)`; say it runs across the full roster as derived in `bulk-shll-op` § Roster.
- Per-repo recipe step 1 (`hop <repo> where`) and the tail's "resolved earlier via `hop <repo> where`": point to § Roster's root resolution.

### 3. `bulk-shll-release.md` references, doesn't restate

- Line 7: drop the literal list; reference `bulk-shll-op` § Roster.
- Line 9 "All 7 roster repos carry a `release` justfile recipe": reword without a count — every roster repo is expected to carry a `release` recipe; a repo without one records an **error** for that repo (do not invent a release command).
- Per-repo loop step 1: point to § Roster's root resolution (keep "run from the repo root itself, not a worktree").
- Confirmation gate "across up to 7 repos": reword without a count ("across every releasable roster repo").

### 4. `docs/memory/operator/bulk-op-commands.md` (hydrate)

Update to match: replace the literal 7-repo roster sentence and `hop <repo> where` resolution with the derived-roster + `hop ls --json` URL-match description; remove the "7"/"up to 7" counts in the `bulk-shll-op` inputs, release preset, and confirmation gate; add a Design Decision "Roster derived from `shll list --json`, resolved via `hop ls --json`" (why: shll's binary is the roster contract per the constitution; `hop <repo> where` is ambiguous for `shll`/`shll.ai`; rejected: re-listing names in one shared section — fixes today, rots on the next roster change; rejected: `shll skill` — no repo field, installed-only). Update the frontmatter `description` and `operator/index.md` row if they mention the hard-coded roster or `hop <repo> where` (they currently mention "ask-or-skip root resolution", which remains true).

## Affected Memory

- `operator/bulk-op-commands`: (modify) roster is derived from `shll list --json` (dedup by repo) and roots resolved via `hop ls --json` URL match; drop the hard-coded 7-repo list and counts; new Design Decision for the derivation.

## Impact

- Files: `.claude/commands/bulk-shll-op.md`, `.claude/commands/bulk-shll-fab-upgrade.md`, `.claude/commands/bulk-shll-release.md`, `docs/memory/operator/bulk-op-commands.md` (and `docs/memory/operator/index.md` only if regenerated by `fab docs-index`).
- No Go source, tests, CLI surface, README, or `docs/site/` changes — Toolkit Standards check is not triggered.
- Runtime dependency added to the bulk commands: `shll list --json` and `jq` (both already on every toolkit machine; `hop ls --json` replaces `hop <repo> where`).
- Out of scope: the "7 tools" wording in `docs/memory/cli/help-dump-contract.md` and `docs/memory/cli/standards-content.md` — a different concern (the help-dump producer set), not the bulk-op roster.

## Open Questions

- None blocking. (Whether to also extract the jq snippets into a helper script was considered and deferred — see Assumptions #6.)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Derive the roster from `shll list --json`, deduped by `repo` URL | Verified live: covers the whole roster regardless of install status and carries `repo`; the user named "the toolkit roster the shll binary knows"; Constitution makes shll's source the roster contract | S:85 R:85 A:90 D:85 |
| 2 | Certain | Resolve roots via `hop ls --json` matched on repo URL slug, not `hop <repo> where` | User suggested `hop ls --json`; verified `hop shll where` exits 3 (ambiguous with `shll.ai`) non-interactively | S:85 R:90 A:90 D:85 |
| 3 | Confident | `bulk-shll-op.md` owns a `## Roster` section; the two presets and memory point to it (owner-or-pointer) | Matches the existing "preset over bulk-shll-op's roster and conventions" framing; user asked for at minimum a single shared source | S:70 R:85 A:80 D:70 |
| 4 | Confident | Failure rules: unmatched repo → ask-or-skip (unchanged); `shll list --json` failure → ask the user for the list, never a hard-coded fallback | Preserves the existing never-guess-a-path rule; a hard-coded fallback would reintroduce the drift being removed | S:65 R:85 A:75 D:70 |
| 5 | Certain | Drop all literal roster counts ("7-repo", "All 7", "up to 7"); a release repo without a `release` recipe records an error | Counts drift with the roster; all 8 repos have the recipe today, so the error path is a guard, not a behavior change | S:70 R:90 A:80 D:75 |
| 6 | Confident | Keep the derivation as inline `jq` snippets in the command doc; no new helper script under `scripts/` | `scripts/` is the build/release home (Constitution VI); these are operator prompt docs, and a two-line jq pipe doesn't warrant a tracked script | S:60 R:85 A:70 D:65 |
| 7 | Confident | Explicit subset names are validated against the derived roster; unknown names are reported | Prevents a typo'd or stale name (e.g. `run-kit`) from silently running or stalling | S:60 R:90 A:70 D:70 |
| 8 | Certain | Leave the "7 tools" wording in `cli/help-dump-contract` and `cli/standards-content` untouched | Different concern (help-dump producer set), outside the bulk-op commands the user named | S:80 R:90 A:85 D:85 |

8 assumptions (4 certain, 4 confident, 0 tentative, 0 unresolved).
