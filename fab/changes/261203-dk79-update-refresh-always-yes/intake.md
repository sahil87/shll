# Intake: shll update's agent-skill refresh is always prompt-free

**Change**: 261203-dk79-update-refresh-always-yes
**Created**: 2026-12-03

## Origin

Conversational. The user shared a screenshot of an **attended** `shll update` run and observed that people miss questions asked at the end of a long update. The discussion analysed the run, weighed alternatives, and ended with a recommendation the user accepted with "proceed". This intake was then created promptlessly (`/fab-proceed` create-new dispatch, `{questioning-mode} = promptless-defer`) from the synthesized description below.

> **Change**: Make `shll update`'s end-of-run agent-skill refresh prompt-free by default — it always forwards `--yes`, so default `shll update` behaves like today's `shll update -y`.

What the screenshot showed: after the roster upgrades, the `Refreshing placed agent skills (shll setup agent)…` step delegated to `hexokit agent setup`, which printed a screen of "nothing to do" lines and then stopped on:

```
Run `gig hook add hexokit -- xk gig-context`? [y/N]
```

Key decisions reached in the discussion (each is recorded in `## Assumptions`):

1. The end-of-run refresh always runs `shll setup agent --yes`, regardless of whether `--yes`/`-y` was passed to `shll update`.
2. `shll update --yes` / `-y` stays **accepted as a no-op** for compatibility (HexoKit's dashboard update button passes it). Its help/usage text is updated to say so.
3. Standalone `shll setup agent` is **unchanged** — without `--yes` it still lets hexokit prompt on an attended run.
4. `shll install` is unchanged (already `yes=true`).
5. `refreshArgv` stays the single source of truth for the live refresh and the `--dry-run` preview.
6. Placement gating, subprocess execution, ordering, best-effort semantics, and the per-tool delegated argvs are all unchanged.

One point was explicitly **left undecided** in the discussion and is graded here rather than asked: whether the now-no-op `--yes` flag stays visible in `shll update --help` or is hidden (Assumption 11).

## Why

### The pain point

`shll update` ends its write phase by re-running `shll setup agent` as a subprocess when a prior placement exists. That subprocess delegates to `hexokit agent setup`, which asks for confirmation whenever it has something new to write. On the run in the screenshot the question was the gig context-hook registration. Three things make this a bad place for a question:

- **The refresh runs BEFORE the summary tail and the "What changed:" digest.** In `runUpdate` (`src/cmd/shll/update.go`) the `refreshPlacedAgentSkills(...)` call (memory's Behavior contract step 9) precedes `printSummaryTail` and `printUpdateDigest` (step 10). A walked-away run therefore never prints either, and never exits.
- **hexokit's prompt defaults to N.** A reflexive Enter silently skips the write and leaves the machine half-wired. The prompt appears only when hexokit has something new to write, so it is intermittent — exactly the kind of question people stop expecting.
- **It contradicts shll's own published standard.** `docs/site/standards/update.md` § "Prompt-free, unconditionally" requires an `update` to "run to completion without any interactive prompt, in every environment — including when stdin is a TTY", says "the obligation covers wrapped subprocesses too", and says "invoking `update` *is* the consent. A tool that wants a guard can offer `--dry-run`, never a prompt." shll is formally out of that page's *producer* scope (it covers the roster tools), but `shll update` is the command that standard exists to keep unblocked, and today it carries the one prompt in the whole compose.

### The consent the prompt protects is thin

- The refresh is **placement-gated**: it only runs when a prior `shll setup agent` placement exists, i.e. the user already opted in to agent wiring on this machine.
- `shll install`'s auto-run already forwards `--yes` unconditionally.
- Memory (`docs/memory/cli/setup.md`, Design Decision "Install's auto-run always forwards `--yes`") records hexokit's merge as verified idempotent and non-clobbering — "the prompt is a consent gate, not a data-loss guard".
- hexokit still prints one line per harness / artifact family, so the writes stay visible in the scrollback.

### If we don't fix it

Attended runs keep stalling (or silently skipping wiring) on an intermittent end-of-run question, and unattended callers that forget `--yes` hang indefinitely on a pane TTY — the exact pathology the update standard's failure-mode paragraph describes.

### Why this approach over the alternatives

- **Replace the prompt with a "run `shll setup agent` to apply new wiring" notice** — rejected: it unblocks the run, but people miss notices just as they miss prompts, and the machine stays half-wired.
- **Flip hexokit's prompt default to `[Y/n]`** — rejected: it lives in the hexokit repo and does not fix the walked-away hang.
- **TTY detection / timed prompt** — rejected in earlier changes: a pane-TTY-but-unattended session is structurally undetectable.

### Accepted consequences

- **This reverses a recorded Design Decision.** Change `260815-3ovi-yes-flag-update-agent-setup` recorded in `docs/memory/cli/setup.md` § "Explicit `--yes` plumbing, not TTY detection", under **Rejected**: "making `shll update`'s agent-skill refresh unconditionally `--yes` (removes user consent for hexokit's hook writes on attended runs)". The user accepted the trade: an update can now introduce a new kind of write into another tool's config (the gig context hook in the screenshot) without a prompt.
- **One-run lag.** After a brew self-upgrade the OLD running binary composes the refresh argv, so the first `shll update` after this ships still runs `shll setup agent` without `--yes` and can prompt once. Accepted; no workaround is planned.
- The hidden `shll agent-setup` compat command and the cross-release compat contract are unaffected.

## What Changes

### 1. `refreshArgv` always carries `--yes` (`src/cmd/shll/agent_setup.go`)

Today:

```go
func refreshArgv(yes bool) []string {
	argv := []string{shllTargetToken, setupSub, setupAgentLeaf}
	if yes {
		argv = append(argv, "--"+yesFlag)
	}
	return argv
}
```

After: the returned argv is **always** `[shll, setup, agent, --yes]` — built from the same `shllTargetToken` / `setupSub` / `setupAgentLeaf` / `yesFlag` constants (no new magic strings). `refreshArgv` remains the single source of truth shared by the live subprocess (`refreshPlacedAgentSkills`) and `shll update --dry-run`'s preview line.

The forwarding chain is otherwise untouched: `shll setup agent --yes` → `runAgentSetup(..., yes=true)` → `delegateHexokitAgentSetup` appends `--yes` → `hexokit agent setup --yes`.

Verified against the hexokit checkout (v3.24.9, `app/backend/cmd/rk/agent_setup_gig_hook.go` + `agent_setup.go`): the gig-hook question in the screenshot goes through the same `consent.authorizeWrite`, which returns `true` immediately when `--yes` is set — so forwarding `--yes` does suppress that specific prompt.

### 2. `shll update` no longer threads the flag (`src/cmd/shll/update.go`)

- The dry-run preview (`fmt.Fprintf(stdout, updatePreviewSkillRefreshFmt+"\n", argvString(refreshArgv(yes)...))`) and the live call (`refreshPlacedAgentSkills(ctx, env, yes, stdout, stderr)`) stop depending on the flag value.
- The `yes bool` parameter is removed from `refreshArgv`, `refreshPlacedAgentSkills`, and `runUpdate` (Assumption 12) — a parameter that is accepted and ignored misreads as live plumbing. This is a mechanical signature change: `runUpdate(` has 71 call sites in `src/cmd/shll/update_test.go` plus the one in `newUpdateCmd`'s `RunE`.
- `newUpdateCmd` **keeps registering** the flag: `cmd.Flags().BoolP(yesFlag, yesFlagShorthand, false, updateYesUsage)`. `RunE` no longer reads it. `shll update --yes`, `shll update -y`, and `shll update --dry-run --yes` all parse and behave exactly like the flag-less forms.

### 3. `--yes` / `-y` on `shll update` is a documented, visible no-op

The flag stays **visible** in `shll update --help` (not `MarkHidden`, not `MarkDeprecated`) with reworded text (Assumption 11).

`updateYesUsage` — today `"forward --yes to the end-of-run shll setup agent refresh (assume yes — for unattended runs)"` — becomes wording to this effect:

```go
const updateYesUsage = "accepted for compatibility; has no effect (the end-of-run shll setup agent refresh always forwards --yes)"
```

The `Long` help paragraph — today:

```
When agent skills were previously placed via `shll setup agent`, the run ends by
re-running `shll setup agent` so the placed skills track the freshly upgraded
binaries (best-effort; skipped entirely when no placement exists). Pass `--yes`
(or `-y`) to forward `--yes` through that refresh into the hexokit delegation,
skipping its confirmation prompt — for unattended runs (an agent-driven pane, the
HexoKit dashboard's update button). Nothing else about the run prompts.
```

becomes wording to this effect:

```
When agent skills were previously placed via `shll setup agent`, the run ends by
re-running `shll setup agent --yes` so the placed skills track the freshly upgraded
binaries (best-effort; skipped entirely when no placement exists). `--yes` is always
forwarded through that refresh into the hexokit delegation, so its confirmation
prompt never fires — nothing about an update prompts. `--yes` (or `-y`) on
`shll update` itself is still accepted for compatibility and has no effect.
```

Constraints on the help edit:

- The literal `--skip-brew-update` MUST remain in `Long` — it is a frozen textual contract (`TestUpdate_YesFlagWiredThroughCobra` already asserts it).
- `MarkDeprecated` is ruled out: cobra would print a deprecation line on every dashboard-triggered run. Memory records the same reasoning for the hidden compat commands (`docs/memory/cli/setup.md` § "Hidden top-level commands, not cobra aliases" rejects `Deprecated:` messages that "leak through the update refresh").

### 4. `--dry-run` preview

Under the unchanged placement gate (`agentSkillPlacementState(env)` reports `placed`), the preview line is now unconditionally:

```
Then: shll setup agent --yes (refresh placed agent skills)
```

With no placement the line is still omitted. `updatePreviewSkillRefreshFmt` (`"Then: %s (refresh placed agent skills)"`) is unchanged; only its doc comment (which says the argv is "`shll setup agent` or `shll setup agent --yes`") needs correcting.

### 5. What does NOT change

- **Standalone `shll setup agent`** — without `--yes` it still lets hexokit prompt on an attended run. `buildAgentSetupCmd`, `runAgentSetup`, `delegateHexokitAgentSetup`, and `agentSetupYesUsage` are untouched. Bare `shll setup` and the hidden `shll agent-setup` likewise.
- **`shll install`** — already calls `runAgentSetup(ctx, env, stdout, stderr, false, false, true)`.
- **Placement gating** — no prior placement → no refresh, no header, no preview line.
- **Subprocess, not in-process** — the refresh still resolves `shll` from PATH so the freshly upgraded binary places its own skill bytes.
- **Ordering** — still after the roster loop and before the summary tail / digest. (Reordering the refresh after the tail was not requested.)
- **Best-effort** — `shll` missing from PATH → silent skip; any other failure warns `(continuing)`; the refresh never changes the exit code.
- **Per-tool delegated argvs** — `<tool> update [--skip-brew-update]` and the `brew upgrade sahil87/tap/shll` self-upgrade never carry `--yes`.
- **Refresh transport** — stays `proc.RunForeground` (inherited stdio); see Assumption 13. Its recorded rationale changes (see Affected Memory).
- **The refresh header** — `agentSkillRefreshHeader` (`"Refreshing placed agent skills (shll setup agent)…"`) is a section label, not an argv echo, and stays as is (Assumption 14).

### 6. Code comments that go stale

Rewrite alongside the code: the `updatePreviewSkillRefreshFmt` and `updateYesUsage` doc comments and the `runUpdate` doc paragraph about `yes` in `update.go`; the `refreshPlacedAgentSkills` paragraph ("yes threads `shll update --yes` through…") and the `refreshArgv` doc comment (`shll setup agent [--yes]`) in `agent_setup.go`. The compat notes about an OLD binary composing `shll agent-setup [--yes]` stay true and stay.

### 7. Tests (test-alongside; specs are the source of truth, tests conform)

`invocationsContain` matches on **exact argv length**, so every assertion or fixture keyed on the two-token `setup agent` refresh argv must move to the three-token `setup agent --yes` form — several would otherwise fail, and the negative ones would silently become vacuous.

| Test (`src/cmd/shll/`) | Change |
|------|--------|
| `TestRefreshArgv_NewSpelling` (`setup_test.go`) | Assert the single always-`--yes` argv `[shll setup agent --yes]`. |
| `TestUpdate_RefreshesPlacedAgentSkills` | With no flag passed, the refresh subprocess argv is `shll setup agent --yes`. |
| `TestUpdate_NoPlacementSkipsRefresh` | Negative assertion must target the new argv (no `shll setup agent --yes` spawned). |
| `TestUpdate_DryRunPreviewsSkillRefresh` | With no flag, preview line is `Then: shll setup agent --yes (refresh placed agent skills)`; nothing spawned. |
| `TestUpdate_DryRunNoPlacementOmitsRefreshLine` | Absence check must key on the new preview string (or the `Then:` prefix) so it stays meaningful. |
| `TestUpdate_RefreshFailureWarnsAndContinues` | Fixture matches `len(req.Args) == 2`; widen to the new argv so the exit-2 simulation still fires. |
| `TestUpdate_RefreshSubprocessKeepsForegroundTransport` | Same `len(c.Args) == 2` match; update the match and the comment's rationale ("may legitimately confirm interactively when --yes is absent" no longer applies to this path). |
| `TestUpdate_YesThreadsIntoRefresh` | Superseded — fold into the default-path test above, or re-purpose as "the flag changes nothing" driven through cobra. |
| `TestUpdate_DryRunPreviewsYesRefresh` | Superseded by the unconditional preview test; keep one case proving `--dry-run --yes` ≡ `--dry-run`. |
| `TestUpdate_YesLeavesToolArgvsUntouched` | Keep the invariant with the flag removed from the seam: no `--yes` in any non-refresh argv. Worth strengthening by running it **with** a placement so the refresh's `--yes` is proven not to leak into `<tool> update`. |
| `TestUpdate_YesFlagWiredThroughCobra` | Keep: flag registered, shorthand `y`, usage equals the new `updateYesUsage`, `Long` still contains `--skip-brew-update`. Add an execution case proving `shll update --yes` / `-y` is accepted (no unknown-flag error) and yields the same refresh argv as the flag-less run. |
| all other `runUpdate(...)` callers | Mechanical: drop the removed `yes` argument. |

Unchanged and still required to pass: `agent_setup_test.go`'s standalone `--yes` forwarding tests, `setup_test.go`'s parent-flag tests, `install_test.go`'s `hexokit agent setup --yes` assertions, and `help_dump_test.go` (byte-for-byte `-h` fidelity is computed from the live tree, so it follows the help edit automatically).

### 8. User-facing docs

- **`README.md` § `shll update`** — the paragraph "the run ends by re-running `shll setup agent` (as a subprocess…)" gains the fact that the refresh runs with `--yes` and never prompts. Likewise the sentence in § `shll setup agent` ("`shll update` ends each run by re-running `shll setup agent`").
- **`docs/site/skill.md`** line for `shll update` ("Reruns `shll setup agent` when a placement exists.") gains the prompt-free fact. This file is the canonical source of an embedded copy: after editing, run `scripts/sync-standards.sh` so `src/cmd/shll/skill/skill.md` matches (`TestSkillEmbedMatchesCanonical` guards the drift).
- **`docs/site/workflows.md` § day-to-day `shll update`** — currently silent on the refresh; no edit required.
- No user-facing doc currently advertises `shll update --yes` / `-y` (grep of `README.md` and `docs/site/` found none), so nothing has to be retracted.

### 9. Toolkit Standards check (constitution § Toolkit Standards)

Read directly under `docs/site/standards/` for this CLI-surface / help-output change:

- **`update.md`** — the change moves `shll update` *toward* § "Prompt-free, unconditionally". No edit to the standard is needed: it is producer-facing for the roster tools, and its failure-mode sentence ("`shll update`'s delegated argv is fixed (`<tool> update [--skip-brew-update]`; there is no way to thread `--yes` through)") stays accurate, because per-tool argvs still never carry `--yes` (Assumption 15).
- **`help-dump.md`** — filter rules drop hidden **command nodes** only; each node's `text` is the raw `-h` output byte-for-byte. A visible flag with reworded usage flows through unchanged in shape. The standard is silent on hidden *flags*.
- **`principles.md`** — №1 (non-interactive by default) and №3 (help is a published contract) are served: the run needs no human, and the accepted-but-inert flag is documented rather than silently swallowed. №5's dry-run accuracy holds because the preview and the live run share `refreshArgv`.

## Affected Memory

- `cli/update`: (modify) Behavior contract step 9 (signature without `yes`; refresh is no longer an "interactive path"); § "Probe capture vs. write transports" table row `shll setup agent [--yes]` → always `--yes`, rationale reworded; § "Null-stdin streamed children" bullet naming the refresh as "the one exception… a documented interactive path when `--yes` is absent"; § "End-of-run agent-skill refresh + `--yes`" (flag is an accepted no-op, refresh always forwards `--yes`, preview line unconditional, one-run lag, updated test names); Design Decision "Stdin hardening scoped to the write-phase children only" (its *Why* is stale — the refresh still uses `proc.RunForeground`, but no longer because hexokit may prompt); new Design Decision recording the unconditional `--yes` refresh and the supersession of 3ovi's rejected alternative.
- `cli/setup`: (modify) § "hexokit delegation" `yes` bullet and § "The update self-refresh argv (`refreshArgv`)" (`refreshArgv()` returns `[shll, setup, agent, --yes]`, preview line always carries `--yes`); § Touchpoints bullet "consent-gated by update's own `--yes` chain"; Design Decision "Explicit `--yes` plumbing, not TTY detection" (its Rejected entry "making `shll update`'s agent-skill refresh unconditionally `--yes`" is now the adopted behavior — TTY detection stays rejected; the explicit chain survives for standalone `shll setup agent` / `shll setup`); Design Decision "Install's auto-run always forwards `--yes`" (the clause "distinct from `shll update`'s attended-refresh path, which keeps the consent gate" becomes stale).

Checked and expected to need **no** change: `cli/install` (its only consent text concerns install's own auto-run) and `cli/commands` (the `update.go` / `setup.go` / `agent_setup.go` rows do not describe update's `--yes` threading). Hydrate should re-verify both.

## Impact

- **Source**: `src/cmd/shll/update.go` (`updateYesUsage`, `Long` help, `runUpdate` signature, dry-run preview, refresh call, comments); `src/cmd/shll/agent_setup.go` (`refreshArgv`, `refreshPlacedAgentSkills`, comments).
- **Tests**: `src/cmd/shll/update_test.go` (71 `runUpdate(` call sites + the refresh/`--yes` tests listed above), `src/cmd/shll/setup_test.go` (`TestRefreshArgv_NewSpelling`).
- **Docs**: `README.md`, `docs/site/skill.md` (+ synced embed `src/cmd/shll/skill/skill.md`), memory `cli/update` and `cli/setup`.
- **Published help**: `shll update --help` text changes, so the `help-dump` `text` for the `update` node and hexokit.com's rendered command reference change on the next pull. Shape is unchanged.
- **External callers**: HexoKit's dashboard update button (`handleShllUpdate`, hexokit repo `app/backend/api/update.go`) builds `[]string{shllPath, "update", "--yes"}` — verified in the local checkout. It keeps working because the flag is still accepted; its `--yes` simply becomes redundant.
- **Behavioral**: an attended `shll update` on a machine with a placement now lets hexokit write new wiring (e.g. the gig context hook) without asking. No new subprocess, no new top-level command (Constitution VII untouched), no state (Constitution II), all subprocess calls still via `internal/proc` (Constitution I).
- **Out of scope**: making `shll update --dry-run` delegate to `hexokit agent setup --dry-run` for a real preview of hook writes; any hexokit/run-kit repo change (e.g. the dashboard dropping its redundant `--yes`); changing standalone `shll setup agent`; reordering the refresh relative to the summary tail.

## Open Questions

None blocking. Two agent-graded calls are worth a glance at `/fab-clarify` because the discussion did not settle them:

- Should the inert `--yes` / `-y` flag stay visible in `shll update --help` (assumed), or be hidden via `MarkHidden`? (Assumption 11)
- Should the refresh subprocess move to the null-stdin streamed transport now that no interactive path remains on the update side — fail-fast instead of hang if a future delegated prompt escapes `--yes` — or stay on `proc.RunForeground` (assumed, minimal scope)? (Assumption 13)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | `shll update`'s end-of-run refresh always runs `shll setup agent --yes`, whether or not `--yes`/`-y` was passed to `shll update` | Discussed — user said "proceed" to this recommendation; `docs/site/standards/update.md` § Prompt-free backs it | S:95 R:70 A:85 D:95 |
| 2 | Certain | `shll update --yes` / `-y` stays accepted as a no-op | Discussed — removing it would break HexoKit's dashboard, whose argv `[shllPath, "update", "--yes"]` was verified in the hexokit checkout | S:95 R:80 A:90 D:90 |
| 3 | Certain | Standalone `shll setup agent` (and bare `shll setup`, hidden `shll agent-setup`) is unchanged — no `--yes` still lets hexokit prompt | Discussed — only the composed `shll update` path changes | S:95 R:85 A:90 D:95 |
| 4 | Certain | `shll install` is unchanged | Discussed — its auto-run already passes `yes=true` (`runAgentSetup(..., false, false, true)`) | S:95 R:90 A:95 D:95 |
| 5 | Certain | `refreshArgv` stays the single source of truth for the live refresh and the dry-run preview; the preview line is unconditionally `Then: shll setup agent --yes (refresh placed agent skills)` under the same placement gate | Discussed — exact line agreed; principle №5 (preview shares the live code path) | S:95 R:90 A:90 D:95 |
| 6 | Certain | Placement gating, subprocess-not-in-process execution, ordering after the roster loop, best-effort/never-changes-exit-code semantics, and per-tool `<tool> update [--skip-brew-update]` argvs are unchanged | Discussed — enumerated as unchanged | S:90 R:85 A:90 D:90 |
| 7 | Certain | The 3ovi Design Decision's rejected alternative (unconditional `--yes` refresh) is deliberately reversed; memory records the supersession | Discussed — user accepted that an update may now write new config into another tool (e.g. the gig context hook) without a prompt | S:90 R:70 A:85 D:85 |
| 8 | Certain | The one-run lag (old running binary composes the refresh argv without `--yes` on the first update after release) is accepted; no workaround | Discussed — explicitly accepted | S:90 R:85 A:80 D:90 |
| 9 | Certain | Not pursued: a "run `shll setup agent`" notice, flipping hexokit's prompt default to `[Y/n]`, TTY detection / timed prompt | Discussed — each rejected with a stated reason | S:90 R:85 A:85 D:90 |
| 10 | Certain | Out of scope: `shll update --dry-run` delegating to `hexokit agent setup --dry-run`; any hexokit/run-kit repo change | Discussed — mentioned as optional, not requested | S:90 R:90 A:85 D:90 |
| 11 | Confident | The inert `--yes`/`-y` flag stays VISIBLE in `shll update --help` with reworded usage + Long text; not `MarkHidden`, not `MarkDeprecated` | Not decided in discussion. Standards are silent on hidden flags (help-dump filters hidden command nodes only); principle №3 favors documenting a flag a first-party caller passes; the brief says the help text "must be updated to say so"; no hidden-flag precedent in `src/`; `MarkDeprecated` would print on every dashboard run. One-line flip if wrong | S:35 R:90 A:60 D:55 |
| 12 | Confident | Remove the dead `yes bool` parameter from `refreshArgv`, `refreshPlacedAgentSkills`, and `runUpdate` (flag still registered, value never read) rather than keeping an ignored parameter | code-quality.md: readability over cleverness — an accepted-and-ignored parameter reads as live plumbing. Cost is mechanical churn across 71 `runUpdate(` test call sites | S:40 R:90 A:75 D:65 |
| 13 | Confident | The refresh subprocess keeps `proc.RunForeground` (inherited stdio); only its recorded rationale changes | Brief lists execution semantics as unchanged but is silent on transport. Minimal scope; a pinned test (`TestUpdate_RefreshSubprocessKeepsForegroundTransport`) and a memory Design Decision cover it. Null-stdin hardening is a separable follow-up | S:45 R:85 A:55 D:50 |
| 14 | Confident | `agentSkillRefreshHeader` (`Refreshing placed agent skills (shll setup agent)…`) is left unchanged | It is a section label, not an argv echo; the exact argv is shown by the dry-run preview. Avoids churn in header assertions | S:30 R:95 A:60 D:60 |
| 15 | Confident | No edit to `docs/site/standards/update.md` (or any other standards page); user-doc edits are limited to `README.md` and `docs/site/skill.md` (+ embed sync) | Standards page is producer-facing for roster tools and stays accurate — per-tool argvs still never carry `--yes`; grep found no user doc advertising `shll update --yes` | S:60 R:90 A:75 D:75 |
| 16 | Confident | Change type is `fix` — it removes a prompt that hangs/half-wires attended runs and contradicts the published update standard — rather than `feat` | No new capability or surface is added; the flag surface is unchanged. Recent repo history uses `fix:` for behavior corrections of this size | S:50 R:95 A:70 D:65 |

16 assumptions (10 certain, 6 confident, 0 tentative, 0 unresolved).
