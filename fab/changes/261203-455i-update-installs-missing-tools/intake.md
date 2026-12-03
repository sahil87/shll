# Intake: shll update installs missing roster tools

**Change**: 261203-455i-update-installs-missing-tools
**Created**: 2026-12-03

## Origin

Initiated from a design discussion with the user, then dispatched as a promptless intake creation (`{questioning-mode} = promptless-defer`): no questions were asked while writing this file, and the one decision that would have been asked is recorded as a deferred Unresolved row in `## Assumptions`.

> A plain `shll update` does not install `gig` for a person who doesn't have it. The user's requirement, verbatim in substance: "`shll update` should just install everything — whatever's not present."

How the decisions were reached:

- The discussion first established that today's behaviour is designed, so this is a **contract change, not a bug fix** (see `## Why`).
- Four recommendations were then put to the user, who said "proceed" to all four without amending them. They are recorded below as decided behaviour (`## What Changes` §1, §4, §5, §6).
- One point was explicitly **not** discussed: what `shll update shll` should do on a non-brew dev build of shll. It is deferred (Assumptions #20).
- Everything else in this intake that the discussion did not settle is a graded assumption, called out as such where it appears.

## Why

**The problem.** `shll update` only touches roster tools that are already installed. A tool that joins the roster after someone installed the toolkit never reaches them through `shll update`. They get it only by running `shll install` or re-running the `curl | sh` bootstrap, and nothing tells them to. `gig` is the live example: it was registered in the roster on 2026-12-02 (change `261202-bs53-register-gig-toolkit-tool`), and an existing user's `shll update` skips it without a word.

**Why today's behaviour is designed.**

- Constitution V (`fab/project/constitution.md`) says: "In a whole-roster run, `shll update` MUST skip a missing sub-tool without erroring."
- The same Principle V was amended on 2026-12-02 (v1.2.0) to say the toolkit "is installed and removed as a whole". Update-skips-missing is the leftover from the older pick-and-choose model, where a user chose which tools to have.
- Memory records the earlier decision the other way. `docs/memory/cli/install.md` § Constitution VII justification says install "cannot be cleanly expressed as a flag on `update` because `update`'s installed-only precondition would have to invert", and lists `shll update --install-missing` as rejected. `docs/memory/cli/commands.md` repeats it in the `install` per-subcommand justification. This change drops update's installed-only precondition by default, so both passages need rewriting. It does not add the rejected flag, and `shll install` stays as its own command.

**Why the formula `depends_on` work does not cover this.** PR #115 (change `261202-sk03-shll-formula-suite-dependencies`) makes the shll formula the suite bundle, but:

1. "Release 2" has not shipped. The live formula at v0.3.1 reports `dependencies: []`, and `.github/formula-template.rb` carries no `depends_on`.
2. Even once live, it is not a repair path. That change's `brew-verification.md` test 3: with shll current and gig removed, `brew upgrade sahil87/tap/shll` says "already installed" and gig stays missing; only a per-formula `brew install sahil87/tap/gig` repairs it. Its design consequence 4: "Repair = per-formula `brew install` of missing roster tools — exactly `shll install`'s existing missing-tool loop. `brew upgrade shll` is not a repair path."

**The two mechanisms are complementary, and both stay.**

| Mechanism | Covers |
|-----------|--------|
| Formula `depends_on` (release 2) | A new tool arriving with a new shll release, which the old running binary's compiled `Roster` does not know about |
| Install-missing in `shll update` (this change) | Everything else: shll already current, pre-release-2 machines, out-of-band removals |

**If we don't do this.** Every roster addition silently fails to reach existing users, and "the toolkit is installed as a whole" stays untrue for anyone who only ever runs `shll update` — including HexoKit's dashboard update button, which runs `shll update --yes`.

**Why this approach.** The repair primitive already exists and is tested: `shll install`'s per-formula trust → `brew install` loop. Running that same logic inside `shll update` gives one definition of "missing" for both commands and adds no new command or flag (Constitution VII).

## What Changes

### 1. Whole-roster run: missing roster tools are installed, not skipped

In a whole-roster `shll update` (no positional args), every roster tool that is not installed is **installed** during the run. It is no longer skipped.

Decided, with the rejected alternatives:

- rk-desktop is included, on `shll install`'s terms (§4). Rejected: installing brew-managed tools only.
- There is no opt-out flag (§6). Rejected: `--no-install`.

### 2. Run sequence

The flow the user approved. Steps a–b are unchanged from today.

| # | Step | Notes |
|---|------|-------|
| a | `brew update --quiet` once | Unchanged (`update.go:337`). |
| b | Formula trust step, then shll self-upgrade | Unchanged: `trustShllFormulaDependencies`, then `brew upgrade sahil87/tap/shll` with `HOMEBREW_NO_AUTO_UPDATE=1` (`update.go:386–414`). Only when shll is brew-installed and selected. |
| c | **Re-probe the roster after the self-upgrade** | New. A release-2 self-upgrade may already have pulled missing tools in as formula dependencies. Today the roster loop uses the snapshot `probeRoster` took *before* the self-upgrade (`update.go:199`). Only the install fact of the tools that were missing needs re-reading. |
| d | **Install whatever is still missing** | New. Same per-formula trust → `brew install sahil87/tap/<formula>` step `shll install` uses, plus rk-desktop's delegated install (§3, §4). |
| e | Delegated `<tool> update [--skip-brew-update]` | Runs **only for tools that were already present** in the pre-run snapshot. Freshly installed tools are already at latest and are not delegated an update. |

Consequences that follow from this sequence:

- A tool the self-upgrade pulled in as a formula dependency is a fresh install too: step d does not `brew install` it (the re-probe finds it present) and step e does not update it (it was absent from the pre-run snapshot).
- If the self-upgrade fails or is not selected (a dev-build shll, or a subset run that does not name `shll`), steps c–e still run. Per-formula `brew install` is exactly the repair path and does not depend on the self-upgrade.
- Header order becomes: `shll (self)`, then installs, then updates. It is no longer one pure roster-order walk. Within the install phase the order is `shll install`'s: missing brew-managed tools in roster order, then delegated tools.
- The `--skip-brew-update` help probe (`toolSupportsSkipFlag`) still runs only for tools present in the pre-run snapshot.

### 3. Reuse `install.go`'s logic; do not duplicate it

`code-quality.md` forbids duplicating this. `runInstall` (`src/cmd/shll/install.go:133`) currently holds three pieces inline that `runUpdate` now also needs:

1. **The partition** (`install.go:157–176`): walk the roster; brew-managed tools probe via `isInstalled(ctx, t.Formula)` into `missingBrew`; delegated tools classify via `delegatedInstallState(ctx, t)` into `missingDelegated` (`delegatedAbsent`) or a skip note (`delegatedRefused` / `delegatedUnprobed`).
2. **The brew-managed install step** (`install.go:267–299`): when trust is enabled, `brewTrustFormula(ctx, stdout, stderr, t.Formula)`; a trust failure warns and continues, and never sets the failure flag; then `runChild(brewBinary, "install", t.Formula)`.
3. **The delegated install step** (`install.go:309–332`): re-probe with `delegatedInstallState`; anything other than `delegatedAbsent` prints its note and is skipped; otherwise `runChild(t.Install...)`.

Extract these into helpers both commands call. The exact helper shape is the plan's call. Requirements on it:

- `shll install`'s observable behaviour, output and goldens do not change.
- The stderr prefixes hardcoded as `shll install: …` (`install.go:280`, `282`, `288`, `321`) take the calling command's name, so update reports `shll update: gig: …`.
- The two-phase order is preserved: brew-managed first, then delegated with the per-tool re-probe, so a failed hexokit install cascades rk-desktop to a skip-with-note.
- Children keep running through `runStreamedChild` (`brew.go:29`) — see §11.

Trust inside update's install step: it runs whenever `brewTrustAvailable(ctx)` is true. `shll update` gains no `--no-trust` flag (Assumptions #11); it already writes formula trust for the self-upgrade with no opt-out.

### 4. rk-desktop: mirror `shll install` exactly

One definition of "missing", shared by install and update. For rk-desktop that definition is `delegatedInstallState` (`install.go:381`):

| Probe outcome (`rk desktop status`) | State | Update does |
|---|---|---|
| Exit 0, `Installed: not installed` | `delegatedAbsent` | Install via the roster's `Install` argv: `rk desktop install` |
| Exit 0, any other `Installed:` value | `delegatedPresent` | Delegated update: `rk desktop update` (unchanged) |
| Non-zero exit carrying `rk desktop is macOS-only` | `delegatedRefused` | Skip with note. Never a failure. |
| Transport error (`rk` missing) or any other non-zero exit | `delegatedUnprobed` | Skip with note. Never a failure. |

The notes are the existing constants: `note: %s skipped — %s` (`delegatedSkipRefusalFmt`) and `note: %s skipped — prerequisite unavailable (%s)` (`delegatedSkipPrereqFmt`).

Two visible consequences of mirroring install:

- **The skip is no longer silent.** Today a platform-refused rk-desktop is skipped silently by update (`TestUpdate_RkDesktopRefusalSkipsSilently`). Under "skip-with-note", every whole-roster `shll update` on Linux prints one `note: rk-desktop skipped — rk desktop is macOS-only (…)` line. This is the decided behaviour read literally; it is listed in `## Open Questions` so the user can confirm the extra line is wanted.
- **Same-run prerequisite.** As `install.go` reads today, a delegated tool is classified at partition time. If `rk` is not on PATH then (hexokit itself is missing and is being installed in this run), rk-desktop is `delegatedUnprobed` and is skipped with the prerequisite note; the next run picks it up. Update inherits that along with the shared logic. This change does not alter it.

### 5. Named-but-missing target: install it

`shll update gig` when gig is absent is a hard error today: `shll update: gig: not installed`, exit 1 (the `missingNamed` block, `update.go:233–247`). Change it to **install the tool**. A named roster target is then handled exactly as it would be in a whole-roster run, restricted to the named subset.

Unchanged: unknown or typo'd names still hard-error before any work (`resolveTargets`); the legacy aliases `rk` / `run-kit` still resolve to `hexokit` with the one-line notice, and then install hexokit if it is absent.

Two edges the discussion did not settle:

- **`shll update shll` on a non-brew dev build** (`selfSelected && !shllInstalled`). shll is not a roster tool and has no install path from within update. **Not discussed — deferred** (Assumptions #20). If it is still unanswered when the plan is written, the provisional default is to keep today's behaviour: `shll update: shll: not installed`, exit 1, before any brew write.
- **A named `rk-desktop` that cannot be installed** (platform refusal or unavailable prerequisite). Assumed: skip-with-note and exit 0, as in a whole-roster run — "never a failure" (Assumptions #16).

### 6. No opt-out flag

No `--no-install` or equivalent. It would re-legitimise partial suites, which Principle V no longer describes. `shll update --dry-run` remains the guard, as the update standard prescribes ("A tool that wants a guard can offer `--dry-run`, never a prompt").

### 7. Ripple effects inside `runUpdate`

**Nothing-to-do short-circuit** (step 5 and Design Decision #9 in `docs/memory/cli/update.md`; `update.go:267–270`). Today `total == 0` prints `No shll tools installed.` and returns 0 with no `brew update`. Zero installed now means "install everything", so in a whole-roster run this branch is unreachable: the seven brew-managed tools are always actionable. Assumed handling (Assumptions #12):

- `shll update` stops printing `No shll tools installed.`. The `noToolsInstalledMsg` constant stays, because `shll changelog` shares it (`changelog.go`).
- The only remaining zero-actionable case is a subset run whose every target is a skipped delegated tool (e.g. `shll update rk-desktop` on Linux). It prints the skip note(s) and exits 0, with no `brew update`.
- Design Decision #9 is rewritten to that narrower meaning.

**`[N/M]` header denominator and summary tail** (Assumptions #13). `M` is still computed up front, before the first header, and now counts the self step, every tool to be installed, and every tool to be updated. The tail wording does not change: `Done — N of M tools succeeded in <dur>.` and `X succeeded, Y failed in <dur> — see above.` are already outcome-neutral, so the honesty constraint (never claim "updated" vs "up-to-date") holds for installs too. Suggested handling for a tool that was missing up front but that the self-upgrade pulled in: it keeps its slot — its header prints, followed by a one-line note that it was installed with shll as a formula dependency — and it counts as succeeded. That keeps `M` stable after `[1/M] shll (self)` has printed.

Sketch of a whole-roster run on Linux with shll brew-installed and gig missing (plain, non-TTY; the remaining update steps elided). The skip note prints before any header, as it does in `shll install`:

```
Checking installed shll tools…
note: rk-desktop skipped — rk desktop is macOS-only (the shell is packaged as a macOS .app)
==> [1/8] shll (self)
<brew upgrade output…>

==> [2/8] gig
<brew trust --formula sahil87/tap/gig, then brew install sahil87/tap/gig output…>

==> [3/8] hexokit
<hexokit update output…>
…
Done — 8 of 8 tools succeeded in 1m12s.
```

**`--dry-run` preview** (Assumptions #14). The preview must list the install commands as well as the update commands, built by the same builders the live run uses (principle №5: "a dry-run that drifts from the live path is worse than none"). Suggested shape:

- Rows in live-run order: `shll (self)` rows (trust writes, then `brew upgrade sahil87/tap/shll`), then install rows, then update rows.
- Install rows are what `shll install --dry-run` renders: `brew install sahil87/tap/<formula>` for a brew-managed tool, the `Install` argv (`rk desktop install`) for rk-desktop.
- The header stays `Would update N tools (brew metadata refresh first):` when nothing is missing, and names both counts when something is, e.g. `Would install 1 and update 7 tools (brew metadata refresh first):`.
- Delegated skip notes print in the preview as they would in the live run.
- Still zero writes: no `brew update`, no trust write, no install, no upgrade.
- The preview cannot know what a release-2 self-upgrade would pull in, so it lists every currently-missing tool as an install.

**"What changed:" digest** (Assumptions #15). `makeBump` needs a before-version, so a fresh install produces no digest entry today. Suggested: a freshly installed tool gets one bold line under `What changed:` giving its installed version, with no release notes:

```
What changed:
  gig installed 0.2.0
```

The version comes from the existing post-step re-read (`toolAfterVersion`); if it is unreadable the line is omitted. The header prints when there is at least one bump or one install. Still presentation-only: it never affects the exit code.

**Exit code.** A failed install counts as a failure, exactly as in `shll install`: best-effort across the roster, the loop never aborts, `anyFailed` → `errSilent` → exit 1 after everything was attempted. A trust-step failure warns and proceeds to the install attempt and does not itself set `anyFailed`. A delegated skip-with-note is never a failure.

**OSC 9;4 progress and the silence heartbeat.** Install steps go through the same header closure and `runStreamedChild`, so they get the determinate progress `set` at each boundary, the `errorState` pulse on failure, and the 30s still-waiting line, with no extra work.

**Agent-skill refresh.** Unchanged: still placement-gated, still always `--yes`, still after all tool steps. `shll update` does not gain `shll install`'s shell/agent machine wiring (`runPostInstallSetup`) (Assumptions #17). A newly installed tool's shell integration arrives on the next shell start through the already-wired `eval "$(shll shell-init …)"` line.

### 8. Help text (`src/cmd/shll/update.go`)

`newUpdateCmd`'s `Short` and `Long` describe the old contract and must be rewritten. The passages that become false:

- `Short`: "brew update + per-tool update for shll and every installed shll tool".
- "It then delegates to each installed roster tool's own `update` subcommand …".
- "rk-desktop … (and is skipped when `rk` is absent or the platform is unsupported)" — it is now installed when its probe permits, else skipped with a note.
- "Uninstalled tools (including shll itself, e.g. on a `go install` dev build) are skipped silently."
- "An unknown name, or a named tool that is not installed, is a hard error (a named tool, unlike the whole-roster sweep, is not silently skipped)."

The `runUpdate` doc comment (`update.go:133–153`) and the comments around the subset block need the same correction. `--help` must keep the literal `--skip-brew-update` (pinned by `TestUpdate_YesFlagWiredThroughCobra`).

### 9. Constitution V amendment (`fab/project/constitution.md`)

Replace the sentence "In a whole-roster run, `shll update` MUST skip a missing sub-tool without erroring." Proposed wording for the second paragraph of Principle V (Assumptions #10):

> `shll update` MUST install a missing roster tool, subject to the same platform and prerequisite checks as `shll install`, instead of skipping it. `shll shell-init` omits init for missing tools and MUST always produce eval-safe output regardless of which sub-tools are present. `shll version` reports `not installed` for missing tools.

Governance line: bump **Version** `1.2.0` → `1.3.0` and set **Last Amended** to `2026-12-03`. The previous change to this same sentence (2026-12-02) took the version from 1.1.1 to 1.2.0, so a minor bump matches precedent.

### 10. Docs to update

Named in the discussion:

- `docs/site/workflows.md` — § Day-to-day: "One command to upgrade everything you have installed", step 3 ("For each *installed* roster tool"), "Uninstalled tools are skipped (graceful degradation)", the `--dry-run` paragraph, and "A named-but-not-installed target is an error here (unlike a whole-roster run, which silently skips it)"; the `shll update` row of the composition-model table.
- `docs/site/install.md` — "`shll install` does **not** upgrade — it only installs what's missing. Use `shll update` for upgrades." stays true but should say update also installs what is missing; "Use `shll install` to repair missing roster tools on an existing installation."; the bootstrap bullets ("then upgrades installed tools", "Freshly installed tools are cheap no-op updates"); and the from-source caveat (a non-brew shll "is **not** self-upgraded by `shll update`" — still true; it should add that the roster tools are still installed and updated).
- `fab/project/context.md` — the `shll update` row of the subcommand table, the paragraph beginning "Every brew-managed tool exposes an `update` subcommand. `shll update` upgrades each installed tool…", and the "External commands" list (`brew install` and the trust calls now also run under `shll update`).

Found while reading the repo (same contract, not named in the discussion):

- `README.md` — "Skips ones you don't have." (line 32), "Does NOT upgrade — use `shll update` for that." (51), "Re-run `shll install` to repair any missing roster tools." (57), the `shll update` usage comments (70–73) and paragraph (76), and the composition table row (273). The README is a standards-governed surface (`docs/site/standards/readme-extraction.md`).
- `docs/site/skill.md` — the `shll update [tool...]` capability line (21), "A whole-roster update skips missing tools. Run `shll install` to repair the suite." (40), and "run `shll install` (a whole-roster `shll update` skips missing tools)" (53). `src/cmd/shll/skill/skill.md` is the embedded copy; refresh it with `scripts/sync-standards.sh` (drift is a test failure in `skill_test.go`).
- `docs/specs/per-tool-output-separation.md` (line 146) cites the `Checking installed shll tools…\nNo shll tools installed.\n` golden. Specs are human-curated: flag it to the user; do not rewrite the spec as part of this change.

Unchanged on purpose: `scripts/install.sh` still runs `shll install "$@"` and then `exec shll update`. Install is still what takes the forwarded flags and wires the machine.

### 11. Toolkit Standards check

The constitution's Toolkit Standards clause applies: this change touches the CLI surface, help output, `README.md` and `docs/site/`. Read these before changing those surfaces, and record the result:

- `docs/site/standards/update.md` — two clauses bind the new install children:
  - **"Prompt-free, unconditionally"** — installs must never prompt. They run through `runStreamedChild` (null stdin), like every other write-phase child.
  - **Brew-handling safety** — no `SIGKILL`, no short hard timeout, no deadline on brew children. `runStreamedChild` passes the caller's context with no deadline; the heartbeat only prints.
  - The standard is producer-facing and says the consumer side "is shll's job and lives in its own memory", so no normative edit is expected here.
- `docs/site/standards/install-composition.md` — Policy A is unaffected (no formula edge is added). Its opening line "`shll install` installs the whole roster and repairs missing tools" stays true.
- `docs/site/standards/principles.md` — №5 (the dry-run must be accurate and share the live code path), №8 ("a missing optional dependency is a skip, not an error" — installing the tool is not erroring on it, and the delegated skip-with-note path is the skip), №9 (the extra note line is bounded output).
- `docs/site/standards/help-dump.md` and `readme-extraction.md` — the command tree does not change; only `update`'s `Short`/`Long` text and README prose do.

If any standards sentence turns out to be contradicted, edit the canonical file under `docs/site/standards/` and re-sync the embedded copy (`scripts/sync-standards.sh`). None is expected (Assumptions #18).

### 12. Tests (`src/cmd/shll/update_test.go`, `install_test.go`)

Test strategy is test-alongside, and Constitution "Test Integrity" applies: the tests change to match the new contract. Existing tests that pin the old one and must be rewritten:

- `TestUpdate_NoToolsInstalled`, `TestUpdate_EmptyCaseNoHeaderNoTail`, `TestUpdate_DryRunEmptyCase` — the nothing-to-do short-circuit.
- `TestUpdate_PartialInstalled`, `TestUpdate_DryRunGracefulDegradation`, `TestUpdate_OnlyShllInstalled`, and every test using `installedOnly(...)` with some tools absent — absent tools are now installed, so the recorded calls and the `[N/M]` goldens change.
- `TestUpdate_SubsetNamedNotInstalledErrors` — now an install. `TestUpdate_SubsetShllSelfNotBrewInstalledErrors` — depends on Assumptions #20.
- `TestUpdate_RkDesktopAbsentIsSkipped`, `TestUpdate_RkDesktopRefusalSkipsSilently` — now install, and skip-with-note.
- `TestUpdate_HeadersAndTail`, `TestUpdate_DryRunPreview*`, the `TestUpdate_Progress*` wiring tests — goldens where a tool is absent.

New coverage needed: missing tool installed with trust before install; freshly installed tool not delegated an update; re-probe after the self-upgrade (a tool that appears is neither installed nor updated); failed install → exit 1 with the loop continuing; named-but-missing target installed; rk-desktop absent → `rk desktop install`; rk-desktop refused → note, exit 0; dry-run install rows with zero writes; the digest line for an install. `install_test.go` must stay green unchanged, as the proof that the extraction did not alter `shll install`.

### Unchanged / non-goals

- `shll install` semantics do not change in the other direction: install still does not upgrade, still takes no tool names, still does the shell and agent wiring.
- `.github/formula-template.rb` and the two-release `depends_on` rollout are not touched.
- No new subcommand and no new flag (Constitution VII).
- No change in the hexokit repo. HexoKit's dashboard update button runs `shll update --yes` unattended, so it will now also install unattended. Judged acceptable in the discussion: update already writes formula trust unattended.
- `shll doctor`, `shll skill` and `shll list` keep suggesting `shll install` for a missing tool; that advice remains correct.

## Affected Memory

- `cli/update`: (modify) Behaviour contract (probe, re-probe after self-upgrade, install-missing step, update only for already-present tools); subset targeting (named-but-missing installs); the nothing-to-do short-circuit and Design Decision #9; `--dry-run`; `[N/M]` / tail / digest; exit-code table; the self-upgrade section's "roster loop uses the installed-tool snapshot from before the self-upgrade"; test seam; a new Design Decision recording install-missing and its rejected alternatives (brew-managed only; `--no-install`).
- `cli/install`: (modify) The partition/trust/install logic is now shared with update; rewrite the "Constitution VII justification" passage and Design Decision #2 where they rest on update's installed-only precondition and on the rejected `shll update --install-missing`.
- `cli/commands`: (modify) The `install` and `update` per-subcommand justifications; the `update.go` / `install.go` file-layout rows; the `[N/M]` definition of `M` for update; the Constitution V cross-reference ("missing tools are skipped silently").
- `cli/skill`: (modify) Only if it quotes the `docs/site/skill.md` lines that change.
- `cli/standards-conformance`: (modify) Record this change's standards check against `update`, `install-composition` and `principles`, if hydrate finds its per-standard rows describe update as installed-only.
- `ci/install-bootstrap`: (modify) The bootstrap's closing `exec shll update` pass now also installs anything still missing, not only upgrades.

## Impact

**Code**

- `src/cmd/shll/update.go` — `runUpdate` (subset block and `missingNamed` check, `total`, short-circuit, dry-run branch, post-self-upgrade re-probe, new install phase, roster loop restricted to pre-run-present tools, digest input), `newUpdateCmd` help text, `printUpdateDigest` (install line), constants.
- `src/cmd/shll/install.go` — extract the partition, the brew-managed install step and the delegated install step into shared helpers; parameterise the `shll install:` stderr prefix. No behaviour change.
- `src/cmd/shll/ui.go` — preview header for a mixed install/update plan (`updatePreviewHeaderFmt`, `printUpdatePreview`).
- `src/cmd/shll/brew.go`, `src/cmd/shll/tools.go` — read-only context (`runStreamedChild`, `brewTrustAvailable`, `brewTrustFormula`, `isInstalled`; `Roster`, `brewManaged()`, `Install` / `Probe`). No change expected.
- `src/cmd/shll/update_test.go`, `install_test.go`, `ui_test.go` — see §12.
- `src/cmd/shll/skill/skill.md` — regenerated embedded copy.

**Docs and project files**: `fab/project/constitution.md`, `fab/project/context.md`, `README.md`, `docs/site/workflows.md`, `docs/site/install.md`, `docs/site/skill.md`.

**External commands**: no new ones. `brew install sahil87/tap/<formula>`, `brew trust --help` / `brew trust --formula <formula>`, and `rk desktop status` / `rk desktop install` now also run under `shll update`. All still route through `internal/proc` with explicit argv slices (Constitution I).

**Behavioural reach**

- Every existing user's next `shll update` installs whatever they lack — gig today.
- HexoKit's dashboard update button (`shll update --yes`) installs unattended.
- The bootstrap's `exec shll update` becomes a second repair pass after `shll install`.
- On Linux, a whole-roster `shll update` gains the one-line rk-desktop skip note.
- An install adds run time to an update: a `brew install` per missing tool.

**Read-only context**: `docs/memory/ci/release-workflow.md` (the two-release rollout state) and `fab/changes/261202-sk03-shll-formula-suite-dependencies/brew-verification.md` (tests 3 and 5).

## Open Questions

- What should `shll update shll` do on a non-brew dev build of shll? Keep the hard error `shll update: shll: not installed` (exit 1), or degrade to a note and exit 0? Deferred — Assumptions #20.
- "Mirror `shll install` exactly" means a platform-refused rk-desktop prints a skip note on every whole-roster `shll update` on Linux, where today it is silent. Is that extra line wanted?
- For a named `rk-desktop` that cannot be installed (`shll update rk-desktop` on Linux): skip-with-note and exit 0 (assumed), or an error?
- Is the suggested presentation right — the `installed` line in the "What changed:" digest, the `Would install K and update N tools` preview header, and a dependency-installed tool keeping its `[N/M]` slot with a note?
- Should `shll update` also run shell/agent wiring after it installs tools on a machine that was never wired? Assumed no.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | In a whole-roster `shll update`, missing roster tools are installed, not skipped. | Discussed — the user's stated requirement ("install everything — whatever's not present") and approved recommendation 1. | S:95 R:70 A:90 D:90 |
| 2 | Certain | Run sequence: `brew update` → trust + self-upgrade (unchanged) → re-probe the roster → install what is still missing → delegated update only for tools present in the pre-run snapshot. Fresh installs, including ones the self-upgrade pulled in, are not delegated an update. Installs still run when the self-upgrade fails or is not selected. | Discussed — the approved flow. The failed/unselected-self-upgrade case follows from per-formula install being the repair path (sk03 `brew-verification.md` test 3). | S:85 R:75 A:85 D:80 |
| 3 | Certain | The install step reuses `install.go`'s partition / trust / install logic through shared helpers, with `shll install` behaviour unchanged. The helper shape is left to the plan. | Discussed, and required by `code-quality.md` (no duplicated logic). | S:85 R:85 A:90 D:75 |
| 4 | Certain | rk-desktop mirrors `shll install` exactly: install via `rk desktop install` when its probe reports absent; skip-with-note on a platform refusal or unavailable prerequisite; never a failure. One definition of "missing" for both commands. The skip therefore prints a note where update is silent today. | Discussed — approved recommendation 2; brew-managed-only was rejected. The note is "skip-with-note" read literally. | S:90 R:80 A:90 D:85 |
| 5 | Certain | A named-but-missing roster target (`shll update gig`) is installed and is no longer a hard error. Unknown names still hard-error before any work. | Discussed — approved recommendation 3. | S:90 R:80 A:85 D:85 |
| 6 | Certain | No opt-out flag (`--no-install`). `--dry-run` is the only guard. | Discussed — approved recommendation 4; an opt-out flag was rejected because it re-legitimises partial suites. | S:95 R:85 A:90 D:90 |
| 7 | Certain | A failed install counts as a failure: best-effort across the roster, `anyFailed` → exit 1. A trust-step failure warns and continues without setting the failure flag. | Discussed — "as in `shll install`"; the trust detail is `install.go`'s existing behaviour, inherited through the shared logic. | S:90 R:85 A:90 D:90 |
| 8 | Certain | Formula `depends_on` and install-missing are complementary and both stay. `shll install` semantics, `.github/formula-template.rb`, the two-release rollout and `scripts/install.sh` are not changed. | Discussed — stated explicitly. `install.sh` is unchanged because install still owns flag forwarding and machine wiring. | S:85 R:85 A:85 D:85 |
| 9 | Certain | Unattended installs through HexoKit's dashboard (`shll update --yes`) are acceptable; no hexokit-repo change. | Discussed — judged acceptable because update already writes formula trust unattended. | S:90 R:80 A:85 D:90 |
| 10 | Confident | Constitution V's sentence is replaced with the wording in §9; version 1.2.0 → 1.3.0, Last Amended 2026-12-03. | The amendment itself was discussed. The exact wording is drafted here. The minor bump follows the 2026-12-02 precedent for the same sentence (1.1.1 → 1.2.0). | S:70 R:90 A:80 D:70 |
| 11 | Confident | Update's install step records per-formula trust whenever `brew trust` is available. `shll update` gains no `--no-trust` flag. | Not discussed. Update already writes trust for the self-upgrade with no opt-out, and Constitution VII argues against a new flag. | S:50 R:85 A:75 D:70 |
| 12 | Confident | `shll update` stops printing `No shll tools installed.` (the constant stays for `shll changelog`). The only zero-actionable case left — a subset of skipped delegated tools — prints its notes and exits 0 with no `brew update`. Design Decision #9 is rewritten to that. | The discussion noted the short-circuit "disappears or changes meaning". This follows from brew-managed tools always being actionable. | S:65 R:85 A:75 D:65 |
| 13 | Confident | `M` counts the self step, installs and updates, computed up front. Tail wording is unchanged. A tool the self-upgrade pulled in keeps its slot with a one-line note and counts as succeeded. | The discussion said the denominator and tail must account for installs. The slot handling for a dependency-installed tool is drafted here; it keeps `M` stable after the first header. | S:55 R:90 A:70 D:60 |
| 14 | Confident | The dry-run preview lists install rows (the rows `shll install --dry-run` renders) between the self rows and the update rows; the header names both counts when something is missing. | The discussion said the preview must account for installs. Principle №5 requires it to share the live builders. Header wording is drafted here. | S:50 R:90 A:70 D:55 |
| 15 | Confident | A freshly installed tool gets one `{tool} installed {version}` line in the "What changed:" digest, with no release notes. | The discussion noted the digest shows nothing for an install "unless a line is added". The format is drafted here; there is no existing precedent for an entry without a before-version. | S:50 R:90 A:55 D:50 |
| 16 | Confident | A named `rk-desktop` that cannot be installed (platform refusal or unavailable prerequisite) is skipped with a note and exits 0. | Not discussed for named targets. Extends the approved "never a failure" and the shared definition of missing. | S:55 R:80 A:65 D:55 |
| 17 | Confident | `shll update` does not gain `shll install`'s shell/agent wiring. The existing placement-gated agent-skill refresh is unchanged. | Not discussed. The requirement was about tools. Update's refresh is placement-gated so it makes no unsolicited writes, and shell integration composes at shell start. | S:35 R:85 A:65 D:60 |
| 18 | Certain | Docs scope is the surfaces in §8–§10, including `README.md` and `docs/site/skill.md` with its embedded copy, which the repo read turned up. The standards under `docs/site/standards/` are checked; no normative edit is expected. The human-curated spec is flagged, not edited. | Discussed for the named surfaces. The additions carry the same stale sentences. Required by the constitution's Toolkit Standards clause. | S:80 R:90 A:80 D:75 |
| 19 | Certain | Change type is `feat`. | The discussion classed this as a contract change, not a bug fix; it adds behaviour to an existing command. | S:80 R:95 A:85 D:85 |
| 20 | Unresolved | `shll update shll` on a non-brew dev build: keep the hard error (`shll update: shll: not installed`, exit 1) or degrade to a note with exit 0. Provisional default if unanswered: keep the hard error. | Deferred — promptless dispatch | S:15 R:80 A:45 D:40 |

20 assumptions (11 certain, 8 confident, 0 tentative, 1 unresolved).
