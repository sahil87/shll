---
type: memory
description: "`shll check-updates` — Brew-free read-only update-check surface for shll-self, every roster tool, and managed `shllai/tmux`: `--source released|github` (default `released`), legacy-name manifest fallback, direct/PATH/optional-brew probes, `--json` contract (schema 1), `notable` threshold semantics, human table, and 0/1/2 exit codes."
---
# cli/check-updates

`shll check-updates` — the toolkit's single update-check surface. It reports, for shll itself plus every roster tool, the installed version vs the latest available version, and (on the released backend) whether a pending bump crosses the tool's notify threshold. It is **check-only** — no brew mutation, no self-upgrade, no file writes, no caching. To apply updates the user runs `shll update`.

Source: `src/cmd/shll/check_updates.go`; the latest-version resolver seam in [internal/versions](/internal/versions.md); GitHub fetch/version compare in [internal/changelog](/internal/changelog.md). (puxw)

## Constitution VII justification

`check-updates` is a new top-level subcommand: a machine primitive for an external consumer (HexoKit's update-check daemon — `internal/updatecheck` in the run-kit repo — which runs `shll check-updates --json` — the released backend is the default) plus an internal consumer (`shll changelog`, which shares the resolver seam). It makes shll the single policy authority so consumers never compile in `versions.json` parsing, version comparison, or notify-threshold policy — future schema evolution is absorbed once, in [internal/versions](/internal/versions.md).

- **Cannot be a flag on `update`** — `update`'s contract is to *perform writes* (even `update --dry-run` previews brew commands rather than resolving latest versions), whereas `check-updates` resolves latest versions and writes nothing.
- **Cannot live in a per-tool CLI** — whole-roster version resolution against the toolkit manifest is inherently the meta-tool's job (Constitution IV).
- **`changelog` is the nearest neighbor but answers a different question** — "what are the release *notes*?" (prose, no policy verdicts, no machine contract) vs. "is anything outdated, and does it cross the notify threshold?" (data). The registration is in [cli/commands](/cli/commands.md#cobra-root).

## Command surface

`newCheckUpdatesCmd()` — `Use: "check-updates"`, `cobra.NoArgs` (no positional tool args in v1 — whole-roster sweep only), a layered `Long` help block (summary, the backend selector, concrete examples, exit codes). The cobra factory delegates to the writer-seam `runCheckUpdates(ctx, stdout, stderr, source string, jsonOut bool)` (explicit `io.Writer`s, mirroring `runList`/`runChangelog`), driven directly by `check_updates_test.go` with `bytes.Buffer` writers, a fake `proc.Runner`, and the `internal/versions` + `internal/changelog` transport seams.

Two flags:

- **`--source`** (string, default `released`, no shorthand) — the backend selector, an enum over the source constants `sourceReleased` (`released`) and `sourceGithub` (`github`):
  - `released` (the **default backend** — running with no `--source` behaves as `--source released`): resolve latest versions + notify policy from the shll.ai versions manifest (`https://shll.ai/versions.json`).
  - `github`: resolve latest release tags via GitHub `/releases/latest` redirects (no API quota). The value is deliberately `github`, **not** `homebrew`: the source is GitHub releases, not brew. No notify policy exists in this backend.
  The two values double as the `--json` envelope's `source` field values — flag name, flag value, and envelope output are one vocabulary. `cobra.RunE` reads the flag via `cmd.Flags().GetString(sourceFlag)` and passes it raw to the seam; validation lives in the seam (see § Exit codes and § Design Decisions), not in cobra.
- **`--json`** (the shared `jsonFlag` constant from `list.go`) — emit the machine contract instead of the human table.

The flag name, usage string, source names (`sourceReleased`/`sourceGithub`, reused as the enum values), the invalid-value diagnostic (`invalidSourceErrFmt`), schema tag (`checkUpdatesSchema = 1`), and status labels are all named constants (code-quality.md — no magic strings).

## The sweep target set — shll-first, roster order, then managed `tmux`

`checkUpdateTargets()` builds the sweep: **shll itself first** (`repo: shllSelf.Repo` = `"shll-cli"`, the unified [shll-first ordering principle](/cli/commands.md#unified-shll-first-ordering--the-principle)), then every `Roster` tool in roster order, then managed `shllai/tmux` (`name: "tmux"`, `formula: "tmux"`, `repo: releases.TmuxRepo`, `isTmux: true`). Neither `shll` nor `tmux` is added to `Roster` (Constitution III — `TestShllSelf_NotInRoster` / `TestRosterOrder`). (6sn4)

shll-self's installed anchor is its direct-managed version (falling back to brew when `sahil87/tap` is tapped or non-`dev` `shllSelfVersion()`). Each `checkTarget` carries the tap-relative `formulaLeaf` (`strings.TrimPrefix(Formula, formulaPrefix)` → `hexokit`, `shll`) emitted as the JSON `formula` field, the fully-qualified `brewFormula`, the `repo` slug, and the roster `tool` itself (zero for shll-self and `tmux`). A **delegated (non-brew) roster tool carries no `brewFormula`** (t26g): its `formulaLeaf` falls back to its `Name` and its installed anchor resolves through its `Probe` spec (`probeToolInstalledVersion` → `rk desktop status`), never a brew read — see [cli/version §the shared install probe](/cli/version.md#the-shared-install-probe).

### Managed `tmux` row (`resolveTmuxTarget`)

- **Installed version (`probeTmuxCheckInstalled`)**: checks `releases.InstalledVersion(home, "tmux", "tmux")` first (`tmuxManaged: true`). When managed `tmux` is absent (`tmuxManaged: false`), probes non-managed `PATH` `tmux -V` (skipping paths under `home`, parsed via `releases.ParseTmuxVersion`) and falls back to `"none"` (`tmuxNoneInstalled`) when absent or unparseable. Does not call `probeTmuxFeatures` (no ephemeral tmux server spawn).
- **Latest version**: on `--source released`, checks `manifest.Tools["tmux"]` first (defaulting empty `notify` to `versions.NotifyMinor`) and falls back to `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` with `notify: "minor"` when `"tmux"` is absent from the fetched manifest; if the fallback also fails, degrades per-tool (`unavailable` in table, omitted from `--json`, exit 0). On `--source github`, resolves via `versions.LatestGitHubTag(ctx, releases.TmuxRepo)` and omits `notify`/`notable`.
- **Update & notable comparison**: `rowUpdateAvailable` returns `true` whenever `!r.tmuxManaged` (even when stock system `tmux 3.8a` or `"none"` is reported), and uses `releases.CompareTmuxVersion(r.latest, r.installed) > 0` when `r.tmuxManaged` (because `changelog.CompareVer` ignores letter/`-hk<N>` suffixes). `rowNotable` returns `rowUpdateAvailable(r) && r.notify != versions.NotifyNever` on `--source released` so absent or behind managed `tmux` emits `update_available: true, notable: true` and current managed `tmux` emits `update_available: false, notable: false`.

## Backends

### `released` — the manifest is the roster + policy authority

One manifest fetch per invocation (`https://shll.ai/versions.json`) via [`versions.FetchManifest`](/internal/versions.md) (no caching — Constitution II). `latest` and `notify` come from the manifest, looked up by tool **name** with a legacy-name fallback (below). Because it is the single latest+policy source, a manifest fetch failure (transport error, timeout, non-200, decode failure, or an unsupported `schema`) **fails the whole check**: a stderr diagnostic + `errSilent` (exit 1). Pinned by `TestCheckUpdates_ManifestFetchFailureExit1`, `TestCheckUpdates_UnsupportedSchemaFailsCheck`. Selected by `--source released` (the default).

#### Manifest lookup falls back to legacy names

`manifestEntry(m, tgt)` looks the manifest row up by the target's roster `Name` first, then by each of the tool's `LegacyNames` in order, returning the first key present. The current name wins when both it and a legacy key are present. For hexokit the chain is `hexokit` → `rk` → `run-kit`; the `shll.ai` manifest (`versions-policy.json`) publishes both `hexokit` and legacy `run-kit` rows for backward compatibility across older binaries. shll-self is a zero `Tool` with no `LegacyNames`, so its lookup is by name only. A target that matches no key reports `not in manifest`. The JSON row's `name`/`formula` always come from the roster (`hexokit`), never from the matched manifest key. Pinned by `TestManifestEntry_LegacyKeyFallback` (legacy key only → resolves; both keys → `hexokit` wins; neither → not in manifest) and `TestCheckUpdates_JSONResolvesHexokitFromLegacyManifestKey`.

### `github` — delegated, concurrent, per-tool degradation

Each tool's latest release tag resolves via [`versions.LatestGitHubTag`](/internal/versions.md) (a thin delegation to `internal/releases.LatestTag` using `/releases/latest` redirects — zero GitHub API quota, no duplicated HTTP code). No notify policy exists here. A per-tool fetch failure **degrades per-tool** — the JSON row is omitted, the human row shows `unavailable` — and the run still exits 0 (the changelog degradation precedent, Constitution V). Pinned by `TestCheckUpdates_GithubPerToolFailureDegrades`. Selected by `--source github`.

The freshness caveat is accepted: `versions.json` regenerates on site deploys from daily-refreshed help envelopes, so it can lag/lead the tap — fine for a check/notify surface.

## Resolution — concurrent, order-preserving

`resolveCheckUpdates` resolves every target **concurrently** (one goroutine per target, results written into a fixed-size slice **indexed by position** so output stays shll-first roster order — the `resolveChangelog`/`probeInstalled` pattern). `resolveOneTarget` resolves the installed version via `probeInstalledVersionAny(ctx, home, ..., hasLegacyTap)` (checking direct managed `libexec/<tool>/current` first, then `--version` on `PATH` / delegated `Probe` spec, and falling back to `brew list` only when the per-invocation `newLegacyBrewTapChecker(ctx)` reports `sahil87/tap` tapped; for `shll`, checking `libexec/shll/current`, then optional `brew list` when `sahil87/tap` is tapped, then non-`dev` `shllSelfVersion()`). Homebrew is not required. (371o)

`rowResolved` (both `installed` and `latest` non-empty) is the JSON unresolvable-row emit condition. `rowUpdateAvailable` is `installed < latest` via `changelog.CompareVer`.

## Brew-free execution

`shll check-updates` has no Homebrew precondition and runs cleanly on Brew-free machines installed via direct GitHub Releases. Homebrew is consulted only as a fallback in `probeInstalledVersionAny` when a tool is not directly managed under `<shll-home>` or on `PATH`, gated by a lazy per-invocation `brew tap` check (`HOMEBREW_NO_AUTO_UPDATE=1`, stderr captured) so non-tap hosts execute at most one `brew tap` call and zero per-formula `brew list` calls. (371o)

## `--json` machine contract

The envelope is `checkUpdatesReport{Schema, Source, Tools}` → `{"schema": 1, "source": "released"|"github", "tools": [...]}`, one `checkUpdateItem` per **resolved** tool:

```json
{
  "schema": 1,
  "source": "released",
  "tools": [
    { "name": "hexokit", "formula": "hexokit",
      "installed": "3.8.1", "latest": "3.8.2",
      "notify": "minor", "update_available": true, "notable": false }
  ]
}
```

- **`source`** names the backend that produced the data.
- **Unresolvable-row rule** — a row is emitted only when both `installed` and `latest` resolve. Not-installed, missing-from-manifest (`released` backend), or fetch-failed (`github` backend) tools are **omitted** from `tools[]` (absent row = never matches for consumers). Human output still reports those tools (below), so nothing is hidden from humans.
- **`notify` / `notable` are released-backend-only.** On released rows both are present — including an explicit `"notable": false`. `github` rows omit both keys (no policy source exists there — honest omission over invented defaults). This is why `Notable` is a `*bool` with `omitempty` (nil on github rows, `&value` on released rows) and `Notify` is `string,omitempty` — a plain `bool` + `omitempty` would wrongly drop a legitimate `false`.
- **`update_available`** is `installed < latest` (`changelog.CompareVer`); **`notable`** is [`versions.Notable`](/internal/versions.md).
- **Encoding** follows the `list`/`doctor` precedent: `json.Encoder`, `SetEscapeHTML(false)`, 2-space indent, trailing newline. An empty resolved set emits `"tools": []`, never `null` (`make([]checkUpdateItem, 0, …)` guarantees non-nil — `TestCheckUpdates_EmptyResolvedSetEmitsEmptyArray`).
- **Evolution rule** (external): consumers tolerate unknown fields; additions are additive-only, so HexoKit's update-check consumer can vendor the output as a test fixture.

Pinned by `TestCheckUpdates_JSONContractReleased` (field values incl. the literal `"notable": false`, unresolved-row omission) and `TestCheckUpdates_GithubJSONOmitsNotifyNotable` (`source:"github"`, no `notify`/`notable` keys).

## Notify-threshold (`notable`) semantics

`notable` is true iff an update is available **and** the pending bump crosses the tool's notify threshold, computed by [`versions.Notable(notify, installed, latest)`](/internal/versions.md#requirement-notify-threshold-notable): `never` → never notable; `patch` → any pending bump notable; `minor` → notable iff a minor-or-higher component increases (a patch-only bump is not); a major bump crosses every non-`never` threshold; an unknown/future `notify` value is treated as `minor` (forward-compat conservatism). The worked example is consistent: `notify: minor` + a 3.8.1→3.8.2 patch bump → `update_available: true, notable: false`.

## Human (non-`--json`) output

`writeCheckUpdatesTable` — a column-aligned, self-labeling `tabwriter` table in the `shll version` style (same tabwriter config; shll first, roster order): `name`, the version cell, the status cell. Deliberately **no** `▸`/`==>` per-tool headers and **no** summary tail — the per-tool-output-separation spec scopes headers to commands that stream sub-tool output and excludes read-only self-labeling aggregations (the `version` precedent). `check-updates` streams no sub-tool output.

`checkUpdateCells` derives one row's version + status:

| Row state | Version cell | Status cell |
|-----------|--------------|-------------|
| Not installed (`installed == ""`) | `not installed` (`notInstalledLabel`, reused from `version.go`) | *(empty)* |
| `github` backend, per-tool fetch failed | installed version | `unavailable` |
| `released` backend, name and every legacy name absent from manifest | installed version | `not in manifest` |
| Up to date (`installed ≥ latest`) | installed version | `up to date` |
| Update available | `installed → latest` (arrow degrades to `->`) | `update available`, plus ` (notable)` when the `released` backend and the bump is notable |

The transition arrow degrades from `→` to `->` on a non-TTY / `NO_COLOR` stream via the shared `arrow(color)` helper ([ui.go](/cli/commands.md#shared-ui-helper-uigo)); the color decision is computed once via `colorEnabled(stdout)`. A `bytes.Buffer` test writer is never a TTY, so tests deterministically assert the ASCII forms. Pinned by `TestCheckUpdates_ReleasedHappyPathTable`, `TestCheckUpdates_NotInManifestRow`.

The `not in manifest` label (a released tool absent from the manifest) is distinct from `unavailable` (a github-backend per-tool fetch failure) so the two unresolved causes stay distinguishable for humans.

## Exit codes (the toolkit 0/1/2 convention)

Follows `translateExit` ([cli/commands §exit-code translation](/cli/commands.md#exit-code-translation)):

| Condition | Exit |
|-----------|------|
| Check ran successfully — regardless of whether updates are pending (verdicts live in the JSON/output) | 0 |
| Check itself failed: `released`-backend manifest fetch/schema failure, or brew missing | 1 (`errSilent` after a stderr diagnostic) |
| Usage error: unknown `--source` value, unknown flag/arg | 2 (`errExitCode{code: usageExitCode}`) |
| `github`-backend per-tool fetch failure | degrade per-tool (row omitted / `unavailable` note), run still exits 0 |

There is **no distinct exit code for "notable updates exist"** — verdicts are data, not exit codes; a third code would overload HexoKit's update-check skip-on-nonzero contract (it treats any non-zero/unparseable exit as "skip silently this pass"). The asymmetry — the `released` backend fails the whole check while `github` degrades per-tool — follows from cardinality: `released` has exactly one fetch, `github` has N (Constitution V). The unknown-`--source`-value usage error is pinned by `TestCheckUpdates_UnknownSourceValueUsageError` (probes with `"bogus"`; also asserts zero recorded subprocess calls — the usage error fires before any network/brew access).

## Design Decisions

### Enum validation in the run seam, not cobra machinery
**Decision**: `runCheckUpdates` receives the raw `--source` string and validates it as the first check — a value that is neither `sourceReleased` nor `sourceGithub` returns `&errExitCode{code: usageExitCode, msg: fmt.Sprintf(invalidSourceErrFmt, ...)}` (exit 2, naming the offending value and the valid set), before the brew gate and any network access.
**Why**: pflag has no native enum type, and cobra-side rejection (a custom `pflag.Value`, `MarkFlagsMutuallyExclusive`, or `PreRunE`) surfaces a plain error that matches none of `cobraUsageErrorPrefixes`, so it would exit 1 — the contract pins usage errors at exit 2. Validating in the seam keeps exit-code policy out of cobra's hands, follows the `shell-init`/`setup shell` precedent (`errExitCode{code: 2}` for user-invocation errors), and keeps the case testable through the writer seam (zero recorded subprocess calls, empty stdout).
**Rejected**: a custom `pflag.Value` enum type (its parse error routes through cobra's error path, exiting 1 unless coupled to cobra-internal message shapes); cobra `PreRunE` validation (same exit-code coupling, less testable through the seam).
*Introduced by*: 260720-ubys-check-updates-source-flag

### `--source released|github`, not `--backend shll|github`
**Decision**: the backend selector is a single string flag named `--source`, and its enum values are the existing envelope source constants `released`/`github`.
**Why**: the `--json` envelope already carries `"source": "released"|"github"` — naming the flag `--source` with those same values makes flag name, flag value, and envelope output one vocabulary, so a consumer reading the JSON can write the flag back verbatim.
**Rejected**: `--backend shll|github` (vocabulary mismatch with the envelope; `shll` is ambiguous as a source name — reads as the binary — and renaming the value would either mismatch the envelope's `"source": "released"` or force a breaking schema-2 change for zero gain); keeping the removed `--released`/`--github` bools as hidden deprecated aliases (not warranted for a day-old surface); bumping the JSON schema (nothing in the envelope changes).
*Introduced by*: 260720-ubys-check-updates-source-flag

### `notable` as `*bool` with `omitempty`
**Decision**: the JSON row's `Notable` field is `*bool` with `json:"notable,omitempty"` (nil on `github` rows, `&value` on `released` rows); `Notify` is `string` with `json:"notify,omitempty"`.
**Why**: the contract requires `"notable": false` to be emitted on released rows (the worked example) while the key is omitted entirely on github rows — a plain `bool` + `omitempty` would wrongly drop `false` everywhere.
**Rejected**: two row struct types per backend (more code, same bytes); always emitting `notable` with an invented default on github rows (the intake chose honest omission).
*Introduced by*: 260720-puxw-check-updates-command

### Legacy-name manifest-key fallback
**Decision**: the released backend resolves a tool's manifest row by roster `Name`, then by each `LegacyNames` entry in order (`manifestEntry`), preferring the current name when several keys are present.
**Why**: `versions.json` is published by the hexokit-website repo on its own deploy schedule, independent of shll releases, so across a rename the manifest can still key a tool under a prior name (hexokit's row is `run-kit`). Tolerating both keys lets shll and the site ship in either order without a window where the tool reads `not in manifest`.
**Rejected**: coupling release order (requiring the site to rename its row before or in lockstep with shll — a cross-repo sequencing constraint for a lookup a loop absorbs); a manifest-side alias table (a schema change for a shll-side concern); inlining the loop in `resolveOneTarget` (a named helper keeps the lookup testable and single-sourced).
*Introduced by*: 260928-guq7-hexokit-roster-rename

#### Managed `tmux` row appended after `Roster` using `releases.CompareTmuxVersion`
**Decision**: Append a dedicated `tmux` target after `Roster` in `checkUpdateTargets()` (outside `Roster`), probe managed `releases.InstalledVersion` with fallback to system `tmux -V` or `"none"` (without spawning an ephemeral tmux server), resolve `latest` from `manifest.Tools["tmux"]` with a `versions.LatestGitHubTag` fallback on `--source released`, and evaluate `update_available` via `!tmuxManaged || releases.CompareTmuxVersion(latest, installed) > 0` and `notable` via `rowUpdateAvailable(r) && notify != versions.NotifyNever`.
**Why**: `changelog.CompareVer` compares only leading numeric dot-components (`3.8` vs `3.8` → `0`) and ignores letter/`-hk<N>` suffixes (`3.8a-hk1` vs `3.8a-hk3`), which would falsely treat behind or stock tmux as up to date. Appending `tmux` after `Roster` matches `shll doctor` ordering and keeps `Roster` unchanged (Constitution III).
**Rejected**: Adding `tmux` to `Roster` (violates Constitution III and `TestRosterOrder`); using `changelog.CompareVer`/`versions.Notable` (returns `false` on `3.8a → 3.8a-hk3` and `3.8a-hk1 → 3.8a-hk3`); calling `probeTmuxStatus` directly (spawns an ephemeral tmux server for `#{hexokit_features}`).
*Introduced by*: 261217-qneo-check-updates-tmux-login-path-wiring

## Cross-references

- The latest-version resolver seam (manifest fetch, `Notable`, `LatestGitHub`): [internal/versions](/internal/versions.md).
- GitHub fetch, version normalize/compare, and the `FirstDiffComponent` bump classifier: [internal/changelog](/internal/changelog.md).
- The internal consumer sharing the resolver seam: [cli/changelog](/cli/changelog.md#the-bare-sweep-no-args).
- Root wiring, exit-code translation, the shll-first ordering principle, the `Roster`: [cli/commands](/cli/commands.md).
- ASCII-degrade rule and per-tool-header scoping: `docs/specs/per-tool-output-separation.md`.
