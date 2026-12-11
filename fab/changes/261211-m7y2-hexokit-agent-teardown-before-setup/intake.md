# Intake: Run hexokit agent teardown before setup

**Change**: 261211-m7y2-hexokit-agent-teardown-before-setup
**Created**: 2026-12-11

## Origin

> shll's agent-setup delegation must run `hexokit agent teardown --yes` and then `hexokit agent setup --yes`, after all roster tools are updated. The fix lives in shll only (not in hexokit).

Conversational, dispatched promptless via `/fab-proceed` (`promptless-defer`). The description was synthesized from a prior user discussion that settled the design. Key decisions from that discussion, all carried below:

1. Add the teardown in **shll** (user rejected a hexokit-side migration).
2. **Capability-probe** `hexokit agent teardown` via the parent help listing (`hexokit agent --help`) and skip silently on hexokits that lack it.
3. **Setup always runs**, even when teardown fails. When teardown succeeded but setup then fails, the warning must say the hooks were removed and name the restore command.
4. **Always run** teardown+setup on every update/install/setup (user accepted the churn over conditional detection).
5. **Reword** `shll update`'s refresh header and dry-run preview line. Keep one source of truth so preview and live run cannot drift.
6. Process execution through `internal/proc` with explicit arg slices (Constitution I). New argv slices and strings become named constants (code-quality.md).

## Why

**The upstream change.** hexokit PR sahil87/hexokit#1321 ("Hooks through gig events", step KC, merged 2026-12-11) moved agent-hook placement to gig:

- `xk agent setup` now installs hooks through `gig events install --by hexokit` and never edits another tool's config.
- The new `xk agent teardown` removes every hook hexokit installed, both gig's and the legacy run-kit-marked ones that older xk wrote. Its flags are `--yes`/`-y` (non-interactive consent) and `--dry-run` (preview; wins over `--yes`).
- `xk agent setup` *reports* legacy run-kit entries in its preview but never edits them.
- The PR's migration instruction is: "After upgrading, run once per machine: `xk agent teardown && xk agent setup`. Until then the old hooks keep working, and `xk doctor` points at teardown."

Release status: the change is **not** in hexokit v3.34.1 (latest). v3.34.2 (draft at time of writing) is the first release expected to carry it. The hexokit installed on this machine is v3.34.0. Its `hexokit agent --help` lists only `hook` and `setup`. Verified on this machine: `hexokit agent teardown --help` **exits 0** on v3.34.0, because cobra falls back to the parent help. That is why a subcommand exit-code probe is unusable.

**The problem.** shll composes agent wiring for the toolkit (`shll install` auto-run, `shll update` end-of-run refresh, `shll setup agent`), and today it only ever runs `hexokit agent setup [--yes]`. After the hexokit upgrade, shll would call the new `setup`, which installs gig-routed hooks and leaves the legacy run-kit-marked hooks in place. The machine then has two hook sets, and the migration never happens unless the user reads the hexokit PR or `xk doctor` and runs teardown by hand. shll is the manager that already owns this composition. It runs after every roster tool upgrades (including gig, which the new `setup` depends on), so it is the natural place to run the migration pair automatically.

**If we don't fix it**, every toolkit user keeps duplicate or legacy hooks until they notice `xk doctor`'s hint. The managed `shll update` path silently leaves machines half-migrated.

**Why this approach.**

- *Moving the migration into hexokit* (`xk agent setup --yes` removing legacy entries itself) was rejected by the user. The fix is shll-only.
- *Conditional teardown, only when legacy hooks are detected*, was rejected. shll would have to inspect agent config files or parse `xk doctor` output, which violates Constitution III (wrap, don't reinvent).
- *Always running teardown then setup* is idempotent. The user accepted the churn: agent config files are rewritten on every run, and there is a brief window with no hooks.

## What Changes

### 1. Teardown before setup on the install delegation path (`src/cmd/shll/agent_setup.go`)

Today every agent-setup path funnels through `delegateHexokitAgentSetup(ctx, uninstall, yes, stderr)`. That function runs `hexokit agent setup [--uninstall] [--yes]` via `proc.RunForeground`, skips silently on `proc.ErrNotFound`, and warns and continues (`shll setup agent: hexokit agent setup exited N (continuing)`) on other errors.

New behavior on the **install (non-uninstall) path only**, i.e. `runAgentInstall`:

```
hexokit agent --help                # capability probe (captured, via proc.Run, bounded timeout)
hexokit agent teardown [--yes]      # only when the probe lists `teardown`; RunForeground (inherited stdio)
hexokit agent setup [--yes]         # ALWAYS runs (existing delegation)
```

- `--yes` forwarding mirrors the existing setup forwarding. Teardown gets `--yes` exactly when setup does, i.e. when the caller passed `yes=true`. `shll update`'s refresh (`refreshArgv` = `shll setup agent --yes`) and `shll install`'s auto-run (`runAgentSetup(..., yes=true)`) always pass it. A standalone `shll setup agent` without `--yes` therefore leaves both hexokit confirmations to the user, consistent with the existing consent chain (memory `cli/setup` "Consent … rides an explicit `--yes` flag").
- The **`--uninstall` path is unchanged**: `runAgentUninstall` still delegates only `hexokit agent setup --uninstall [--yes]`. Per the hexokit PR, hexokit's uninstall already uses the teardown path internally. No probe and no teardown call happen there.
- **`--print` is unchanged.** It never delegates.
- Every caller inherits the new behavior because it lives under `runAgentInstall`: `shll setup agent`, bare `shll setup` (agent half), hidden `shll agent-setup`, `shll install`'s in-process auto-run (`runPostInstallSetup` → `runAgentSetup(ctx, env, stdout, stderr, false, false, true)`), and `shll update`'s `refreshPlacedAgentSkills` subprocess.

**Why update gets it on the same run.** `refreshPlacedAgentSkills` (called at `update.go` ~line 263, after the roster loop and the progress finalization) runs the **freshly installed** `shll` from PATH as a subprocess (`refreshArgv()` → `shll setup agent --yes`). The teardown logic therefore takes effect on the very `shll update` run that installs the new shll. It runs after every roster tool, gig included, has updated.

Suggested shape (apply may refine names). All argv and tokens are named constants per code-quality.md:

```go
// hexokitAgentTeardownArgs is HexoKit's hook-removal command (hexokit PR #1321,
// first expected in v3.34.2). Removes gig-routed and legacy run-kit-marked hooks.
var hexokitAgentTeardownArgs = []string{"agent", "teardown"}

// hexokitAgentHelpArgs is the capability probe: the PARENT `hexokit agent --help`
// listing. NOT `hexokit agent teardown --help`, which exits 0 on old hexokit
// (cobra falls back to the parent help).
var hexokitAgentHelpArgs = []string{"agent", "--help"}

// hexokitAgentTeardownToken is the subcommand name the probe looks for in the
// parent help listing.
const hexokitAgentTeardownToken = "teardown"
```

```go
// runAgentInstall (sketch)
torn := delegateHexokitAgentTeardown(ctx, yes, stderr) // true only when teardown ran AND exited 0
delegateHexokitAgentSetup(ctx, false, yes, torn, stderr)
```

### 2. Capability probe (mirror `toolSupportsSkipFlag`)

Mirror the existing `<tool> update --help` probe in `update.go` (`toolSupportsSkipFlag`): run `proc.Run(ctx, hexokitToolName, hexokitAgentHelpArgs...)` and do a **literal substring** check (never a regex, per the code-quality.md anti-pattern) for the `teardown` token in the captured output.

- Probe transport error, `proc.ErrNotFound`, or token absent → teardown is **skipped silently**: no warning, no stderr line. The existing setup delegation then runs exactly as today. With hexokit absent, setup also hits `ErrNotFound` and skips silently.
- Bound the probe with a short timeout, like other capability probes (`versionTimeout` / `skillProbeTimeout` are 2s), via `context.WithTimeout` when the incoming ctx has no deadline. The agent-setup call sites (cobra ctx, install auto-run) do not otherwise bound a captured `--help`.
- This is a **deliberate, scoped exception** to memory `cli/setup`'s Design Decision "No probe, no old-spelling fallback for rk < v3.16.23". That decision covers the long-shipped `agent setup` family, where the dominant path has just upgraded hexokit. The `teardown` boundary is different. It is absent from the *latest* release (v3.34.1), so most machines will lack it for a while, and an unprobed call would warn on every update. Without the probe, cobra's unknown-command handling would exit non-zero and print a `(continuing)` warning on every update/install/setup.

### 3. Failure semantics (warn-and-continue; setup always runs)

| Teardown outcome | Setup outcome | stderr |
|---|---|---|
| skipped (probe: unsupported / hexokit absent) | any | unchanged from today (setup's own existing warnings only) |
| exit 0 | exit 0 | nothing extra |
| non-zero / error | any | `shll setup agent: hexokit agent teardown exited N (continuing)` (or `…: <err> (continuing)`), then setup's normal warnings if it fails |
| exit 0 | non-zero / error | **hooks-removed warning**: says clearly that teardown already removed the hooks, and names the restore command |

The hooks-removed warning exists because "teardown ok, setup failed" is **worse than the pre-change state**: before, the old hooks kept working, and now there are none. Example wording (apply may refine; it must be a named constant/format):

```
shll setup agent: hexokit agent setup exited 1 after hexokit agent teardown removed the agent hooks — the hooks are NOT installed; restore them with `shll setup agent` (or `hexokit agent setup`)
```

Agent-setup failures (teardown or setup) never fail skill placement and never change the exit code of `shll setup agent`, `shll install`, or `shll update`. Placement remains the agent half's core work and the hexokit delegation remains the best-effort adjunct. The existing install memory decision "A hexokit delegation failure does not trigger the agent-setup nudge" extends unchanged to teardown failures.

### 4. Reword `shll update`'s refresh header and dry-run preview line

The end-of-run step now re-wires agent hooks as well as refreshing placed skills.

- `agentSkillRefreshHeader` (`agent_setup.go`), currently `"Refreshing placed agent skills (shll setup agent)…"`. Proposed: `"Refreshing agent skills and hooks (shll setup agent)…"`. The constant may be renamed (e.g. `agentRefreshHeader`).
- `updatePreviewSkillRefreshFmt` (`update.go`), currently `"Then: %s (refresh placed agent skills)"` → preview `Then: shll setup agent --yes (refresh placed agent skills)`. Proposed: `"Then: %s (refresh agent skills and re-wire agent hooks)"`.
- **Single source of truth**: the preview still takes its argv from `refreshArgv()`. The descriptive phrase shared by header and preview should come from one named constant (e.g. `agentRefreshPurpose = "refresh agent skills and re-wire agent hooks"`) so the two cannot drift. Update `updateYesUsage` and the `refreshPlacedAgentSkills` doc comment if they describe the step.
- The preview **does not** list the inner `hexokit agent teardown/setup` calls. It shows only the shll subprocess argv, as today, because the probe outcome depends on the post-upgrade hexokit that a dry run cannot know.

### 5. Help, README and docs-site prose

Prose that says the agent half "delegates … to `hexokit agent setup`" now becomes "runs `hexokit agent teardown` (when supported) then `hexokit agent setup`":

- `setupAgentLong` (`src/cmd/shll/setup.go` ~line 88). This changes CLI help, so `docs/site/standards/` (help/principles) must be checked first per the constitution's Toolkit Standards clause.
- `README.md` § `shll setup agent` (~line 289) and the commands table row (~line 310).
- `docs/site/skill.md` lines 28 and 40.
- `docs/site/standards/install-composition.md` line 38 ("delegated to `hexokit agent setup --yes`"). This is a binding standard. Amend it only if needed to keep it accurate; the teardown is a shll-manager detail.
- Doc comments in `agent_setup.go`: the file header ("ONE subprocess") and `delegateHexokitAgentSetup`'s comment.

**Standards check**: `docs/site/standards/update.md` § "Prompt-free, unconditionally" binds `shll update`. The teardown must run with `--yes` under update, which is guaranteed because `refreshArgv` always carries `--yes` and it is forwarded to teardown. A dry-run-only teardown (`--dry-run`) is not used.

### 6. Known limitation (record, do not change)

`shll update`'s refresh is gated on `agentSkillPlacementState` (shll's skill files exist). Users who wired hooks only via `xk agent setup` directly, or who installed with `--no-agent-setup`, are **not** migrated by `shll update`. `xk doctor` points them at teardown. The gate is unchanged in this change. Record the limitation in memory (`cli/update`, `cli/setup`).

### 7. Tests (test-alongside, fake `proc` runner)

`src/cmd/shll/agent_setup_test.go` (fakeRunner; see `hexokitAbsentFake` and existing delegation tests around lines 380–450 and 720–812):

- Probe lists `teardown` → recorded calls in order: `hexokit agent --help`, `hexokit agent teardown --yes`, `hexokit agent setup --yes` (with `yes=true`).
- Probe without `teardown` (v3.34.0-style help: `hook`, `setup` only) → no teardown call, setup still called, no extra stderr.
- `yes=false` → `hexokit agent teardown` with no `--yes`, then `hexokit agent setup` with no `--yes`.
- Teardown exits non-zero → `(continuing)` warning, setup still called, placement return unaffected.
- Teardown exits 0 and setup exits non-zero → stderr contains the hooks-removed warning and the restore command.
- `--uninstall` → no probe, no teardown, only `hexokit agent setup --uninstall [--yes]`.
- `--print` → no subprocess calls.
- hexokit absent (`ErrNotFound`) → silent, no stderr.

`update_test.go`: adjust header/preview golden strings (`TestUpdate_DryRunPreviewsSkillRefresh`, `TestUpdate_RefreshesPlacedAgentSkills`, etc.).
`install_test.go`: the auto-run delegation now issues the probe (plus teardown when the fake advertises it) before `hexokit agent setup --yes`. Update any exact-call-list assertions.
`setup_test.go`: `TestSetup_YesForwardsToAgentHalf` and similar exact-call assertions may need the probe/teardown calls.

### 8. PR evidence (`just demo`)

Per `context.md` § PR evidence, a change to how `setup`/`install`/`update` calls a roster tool needs a demo that captures the `fake hexokit: …` calls. The default demo rig's fake `hexokit` prints `fake hexokit: agent --help`, which does not contain `teardown`, so the probe would report "unsupported" and the transcript would show only `agent setup`. The demo should show both branches. One approach is a `docs/demos/<name>.demo` whose first lines write a teardown-advertising fake `hexokit` into `$HOME/bin` and prepend it to `PATH` for the `shll setup agent --yes` line, alongside a plain-rig run that shows the skip. Also show `shll update --dry-run` with a placement for the reworded preview line.

## Affected Memory

- `cli/setup`: (modify) Agent half: the install path runs the capability-probed `hexokit agent teardown [--yes]` before `hexokit agent setup [--yes]`. Covers the probe (parent `agent --help` listing, literal `teardown` substring, silent skip), the failure table including the hooks-removed warning, the unchanged uninstall/print paths, and a new Design Decision explaining why teardown is probed when the `setup` family is not (scoped exception to "No probe, no old-spelling fallback"). Also records the known limitation.
- `cli/update`: (modify) End-of-run refresh section: new header/preview wording and shared purpose constant. The refresh now migrates hooks (teardown then setup) on the same run that installs the new shll, after all roster tools including gig. Records the placement-gate limitation (direct-`xk agent setup` and `--no-agent-setup` users are not migrated; `xk doctor` points at teardown).
- `cli/install`: (modify) Step 2 agent wiring: the auto-run's delegation now runs teardown before setup (both `--yes`). A teardown failure does not trigger the nudge.
- `cli/commands`: (modify) The `agent_setup.go` row gains the teardown delegation, probe and new named constants, and "ONE subprocess" becomes the probe+teardown+setup trio.

## Impact

- **Code**: `src/cmd/shll/agent_setup.go` (new teardown delegation, probe, constants, header constant, setup-failure warning variant), `src/cmd/shll/update.go` (`updatePreviewSkillRefreshFmt`, maybe `updateYesUsage` wording), `src/cmd/shll/setup.go` (`setupAgentLong` help text).
- **Tests**: `agent_setup_test.go`, `update_test.go`, `install_test.go`, possibly `setup_test.go`.
- **Docs**: `README.md`, `docs/site/skill.md`, `docs/site/standards/install-composition.md` (minimal accuracy amendment), new `docs/demos/<name>.demo`.
- **External command surface**: new invocations `hexokit agent --help` (captured probe) and `hexokit agent teardown [--yes]` (foreground). Both go through `internal/proc` with explicit arg slices (Constitution I). Add them to `context.md`'s "External commands shll invokes" list if apply touches it (optional).
- **Dependencies**: hexokit ≥ the release carrying PR #1321 (expected v3.34.2) for teardown to run. Older hexokit degrades to today's behavior via the probe.
- **Constitution**: I (proc + arg slices) satisfied. III/IV: composes hexokit's own CLI and inspects no agent config. V: silent skip on absent or old hexokit, and warn-and-continue. VII: no new subcommand or flag.
- **Behavioral churn (accepted)**: every update/install/setup rewrites agent config files via teardown+setup, with a brief hook-less window.

## Open Questions

- Should shll skip the teardown when `gig` is not on PATH? hexokit's new `agent setup` depends on `gig events`, so teardown-then-setup on a gig-less machine produces the "hooks removed, setup failed" state. Default chosen: no gig guard. That encodes no hexokit-internal dependency (Constitution III), and the hooks-removed warning names the restore command. Under `shll update`, gig is a roster tool and is installed or updated before the refresh.
<!-- assumed: no gig-on-PATH guard before teardown — a guard would encode hexokit internals (Constitution III); the hooks-removed warning covers the failure; the user did not address it -->
- Exact wording of the reworded header, preview line and hooks-removed warning (see the defaults above).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Fix lives in shll only; no hexokit change | Discussed — user rejected moving the migration into hexokit | S:95 R:70 A:95 D:95 |
| 2 | Certain | On the install (non-uninstall) delegation path, run `hexokit agent teardown` immediately before `hexokit agent setup` | Discussed — user decision 1; all callers funnel through runAgentInstall | S:95 R:75 A:90 D:90 |
| 3 | Certain | Teardown gets `--yes` exactly when setup does (caller's yes); update/install always pass yes | Discussed — "forward the caller's yes semantics consistently"; matches existing consent chain | S:90 R:80 A:90 D:85 |
| 4 | Certain | Uninstall path unchanged — no probe/teardown; `--print` never delegates | Discussed — hexokit's uninstall already uses teardown internally per PR #1321 | S:90 R:85 A:90 D:90 |
| 5 | Certain | Probe the PARENT `hexokit agent --help` listing for `teardown`; skip silently when absent | Discussed — decision 2; verified locally that `hexokit agent teardown --help` exits 0 on v3.34.0 | S:90 R:85 A:90 D:85 |
| 6 | Confident | Probe uses a literal substring check (mirrors `toolSupportsSkipFlag`), not regex or line parsing | code-quality.md forbids regex for this; existing probe precedent; old help never mentions teardown, so no false positive | S:70 R:90 A:80 D:70 |
| 7 | Certain | Setup always runs even if teardown fails; teardown failure warns `(continuing)` | Discussed — user decision 3 | S:95 R:85 A:90 D:90 |
| 8 | Certain | Teardown-ok + setup-failed → distinct warning stating hooks were removed and naming `shll setup agent` / `hexokit agent setup` | Discussed — user decision 3, explicit | S:95 R:85 A:90 D:85 |
| 9 | Certain | Always run teardown+setup on every update/install/setup (no legacy detection) | Discussed — user decision 4; conditional detection rejected (Constitution III) | S:95 R:70 A:90 D:90 |
| 10 | Certain | Delegation failures never change exit codes or fail skill placement | Existing warn-and-continue contract in agent_setup.go and install/update memory | S:85 R:85 A:95 D:90 |
| 11 | Certain | Subprocesses via `internal/proc` with explicit arg slices; argv/tokens as named constants | Constitution I + code-quality.md; user decision 6 | S:95 R:90 A:100 D:95 |
| 12 | Confident | Header → "Refreshing agent skills and hooks (shll setup agent)…"; preview → "Then: %s (refresh agent skills and re-wire agent hooks)", with the purpose phrase in one shared constant | User asked for rewording + single source of truth but no exact wording | S:60 R:90 A:55 D:40 |
| 13 | Confident | Preview keeps showing only the `shll setup agent --yes` argv, not the inner hexokit calls | Probe outcome depends on post-upgrade hexokit; dry run can't know it; existing refreshArgv pattern | S:55 R:85 A:75 D:65 |
| 14 | Confident | Probe bounded by a short timeout (2s, existing probe-timeout pattern) | Constitution I requires context/timeout; agent-setup ctx has no deadline otherwise | S:45 R:90 A:75 D:70 |
| 15 | Tentative | No gig-on-PATH guard before teardown | User's warning-based handling covers the failure; a gig guard would encode hexokit internals (Constitution III); user didn't address it | S:30 R:75 A:40 D:40 |
| 16 | Confident | Minimally amend `docs/site/standards/install-composition.md` line 38, plus README, docs/site/skill.md and `setupAgentLong`, to say teardown-then-setup | Constitution Toolkit Standards clause; keeps prose accurate; standard binds only shll's manager behavior | S:50 R:85 A:60 D:45 |
| 17 | Confident | Demo shows the teardown-supported branch via a per-demo fake hexokit in `$HOME/bin`, not by changing the shared demo rig | Default rig fake can't advertise `teardown`; context.md requires captured fake calls | S:45 R:90 A:50 D:40 |
| 18 | Certain | Known limitation (placement-gated update refresh misses direct-xk / `--no-agent-setup` users) recorded, gate unchanged | Discussed — explicitly out of scope; `xk doctor` covers them | S:90 R:85 A:90 D:90 |
| 19 | Confident | Teardown runs via `proc.RunForeground` (inherited stdio) like the setup delegation | Users see hexokit's own output and, without `--yes`, its prompt; mirrors existing delegation | S:60 R:85 A:80 D:75 |

19 assumptions (11 certain, 7 confident, 1 tentative, 0 unresolved).
