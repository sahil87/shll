---
type: memory
description: "`shll version` and its plain-text table, build stamping, and root version flags. Covers bounded shared install probes, legacy executable names used by telemetry status, and the delegated desktop probe."
---
# cli/version

`shll version` — prints a column-aligned plain-text table with the version of `shll` itself plus every roster tool.

Source: `src/cmd/shll/version.go`. Uses the shared brew helpers in `src/cmd/shll/brew.go` and the `Roster` from `src/cmd/shll/tools.go`.

## Output shape

```
shll        v0.1.0
hexokit     v0.1.0
rk-desktop  v0.1.0
fab-kit     v0.1.0
wt          v0.1.0
idea        not installed
tu          v0.1.0
hop         v0.1.0
```

- Exactly **9 rows**: one for `shll`, then one per roster tool in roster order (`hexokit`, `rk-desktop`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop` — importance-descending with dependency adjacency, t26g). `version` output is order-agnostic in test (assertions are index-paired to `Roster`, so reorder moves expected and actual in lockstep); only this example's ordering reflects the slice. The `hexokit` row displays `hexokit` regardless of whether the primary `hexokit --version` probe or a legacy `rk --version` / `run-kit --version` fallback succeeded (see [The legacy-name PATH-probe fallback](#the-legacy-name-path-probe-fallback)). The `rk-desktop` row's value comes from the delegated `rk desktop status` probe's `Installed:` line, fed through the same `normalizeVersion` pipeline as every other row (see [The shared install probe](#the-shared-install-probe)). See [cli/commands](/cli/commands.md#hardcoded-tool-roster).
- Column-aligned via `text/tabwriter` (`src/cmd/shll/version.go:57`) — minwidth 0, tabwidth 0, padding 2, padchar space, no flags.
- When a row's probed output (`--version` stdout, or the delegated probe's synthetic `<Name> version <value>` line) contains a SemVer-shaped token, the row is normalized to a `v`-prefixed token (e.g. `v1.9.4`). When no such token is present, the row falls through the prefix-strip and raw-passthrough branches and may emit a non-`v` string (e.g. `dev`, or an unparseable banner verbatim) — see the `normalizeVersion` pipeline below for the full contract.
- **Plain text only.** No ANSI escapes, no JSON, no colors. The output is meant to paste cleanly into bug reports.

## Behavior contract

`runVersion(ctx, stdout)` (`src/cmd/shll/version.go:53`) is the implementation seam. The `runVersion`/`toolVersion` output contract — `normalizeVersion`, the `not installed` label, the per-tool timeout, and the plain-text-no-JSON shape (the probe itself is a shared helper — see [The shared install probe](#the-shared-install-probe)):

1. Construct a `tabwriter.Writer` over stdout.
2. Write `shll\t<normalizeVersion(version)>\n` first, where `version` is the package-level variable (see Ldflags injection below). The shll row goes through the same normalizer as roster rows, so the column is uniform.
3. For each tool in `Roster` (in order), write `<tool.Name>\t<toolVersion(ctx, tool)>\n`.
4. `w.Flush()` — propagates any write error up.

`toolVersion(ctx, tool)` (`src/cmd/shll/version.go:208`) is the per-tool resolver:

1. Call `probeToolVersion(ctx, tool)` — the shared probe (see [The shared install probe](#the-shared-install-probe) below). For a brew-managed tool it runs `<tool.Name> --version` under a `versionTimeout` deadline (via `probeVersionByName`), retrying each `tool.LegacyNames` entry in order while the previous probe was `proc.ErrNotFound` (the legacy-name fallback); for a delegated (non-brew) tool carrying a `Probe` spec (rk-desktop) it runs the spec's argv (`rk desktop status`) and parses the `Installed:` line.
2. On any error (`proc.ErrNotFound` for missing binary, exit non-zero, deadline exceeded, an absent/refused probe status, etc.) → return `notInstalledLabel = "not installed"`.
3. On success → return `normalizeVersion(string(out))`.

For brew-managed tools, "installed" is detected via `proc.ErrNotFound` (binary not on PATH) rather than a brew probe; for the delegated rk-desktop entry it is the Probe spec's classification of the `Installed:` line. Either way the probe is brew-free — install-mechanism agnostic, and saves ~400ms per tool (no Homebrew/Ruby startup tax).

`shll doctor` (d0ct) reuses the version probe through its own `probeVersion` helper — which **calls `probeToolVersion` directly** (9bak) (not just the same primitives), so the bounded invocation AND the legacy-name fallback chain live in exactly one place (`version.go`) and cannot drift. `doctor` does NOT call `toolVersion` because `toolVersion` collapses the missing case and the unreportable (stale-brew-link) case into the single `notInstalledLabel`, whereas `doctor` needs them apart (install vs. reinstall suggestion); `probeVersion` adds only the three-way classification on top of `probeToolVersion`, leaving `toolVersion` untouched. See [cli/doctor](/cli/doctor.md#the-version-probe--probeversion-why-a-local-helper).

`normalizeVersion(raw string) string` (`src/cmd/shll/version.go`) is the single point of normalization shared by the shll row and every roster row. It is purely shape-based — there is no per-tool branching — so independent upstream `--version` standardization (e.g., tu/hexokit/fab-kit cleaning up their own output in parallel) is absorbed without shll code changes.

The normalization pipeline runs in this order on the input:

1. **First non-empty line.** Split on `\n`, find the first line whose `strings.TrimSpace` is non-empty, use that trimmed value. Empty / whitespace-only input returns `""`.
2. **Version-token regex.** Search the line for the first match of `versionTokenRE = v?\d+(\.\d+)*([.-][\w.+-]+)?` (`src/cmd/shll/version.go:31`). The token requires at least one numeric component; additional `.`-separated numerics and an optional `[.-]<suffix>` (pre-release / build metadata) are accepted, so `1`, `1.2`, `1.2.3`, `v1.2.3`, `1.2.3-rc1`, `1.2.3-rc1+build.42` all match. If a token is found, return it with a `v` prepended when absent (existing `v` is retained, never doubled).
3. **Generic prefix-strip heuristic.** If no version token was found, match the line against `versionPrefixRE = ^\S+\s+(?i:version)\s+(.+)$` (`src/cmd/shll/version.go:35`). The literal word `version` is case-insensitive (so `<word> Version <rest>` and `<word> version <rest>` are handled identically). On match, return the trimmed `<rest>` capture. The heuristic does NOT reference any tool name — it strips a leading `<word> version ` prefix regardless of what `<word>` is, which collapses `shll version dev` to `dev` without per-tool logic.
4. **Raw passthrough.** Otherwise, return the trimmed first non-empty line verbatim. This preserves whatever the tool emitted for the bug-report use case — losing information would be worse than displaying an unparseable banner.

The `v` prefix is **always-on**: matched tokens that lack `v` get one prepended; matched tokens that already start with `v` are returned unchanged. This matches SemVer tag convention and yields a uniform column.

The parser is **first-line-only**. It never scans deeper lines for a version token — even when the first non-empty line falls through to the raw-passthrough branch. If a tool puts a banner on line 1 and the version on line 2, the banner wins. The contract is predictable and testable as a single string-equality assertion.

The two regexes are compiled once via `regexp.MustCompile` at package scope; they are not recompiled per call.

## The shared install probe

The install probe is a **shared helper** (lst7), so `version` is not the sole definition of "installed = runnable":

- `probeToolVersionWithName(ctx, tool) ([]byte, string, error)` returns the probe output, executable name, and error. `probeToolVersion` wraps it and returns the output and error. [Telemetry status](/cli/telemetry.md#status-text-and-version-probes) passes the returned name to `proc.Path` to identify the install channel, including for a legacy alias. The probe branches on the tool's install seam.
  - **Delegated (non-brew) tool — `tool.Probe != nil` (rk-desktop).** There is no `--version` surface; `probeDelegatedVersion` (`src/cmd/shll/version.go:110`) runs the spec's argv (`rk desktop status`) via `proc.RunCaptured` — both streams captured, so a platform-refusal message on either stream is visible — under the same `versionTimeout` bound, then `parseProbeStatusLine` (`src/cmd/shll/version.go:157`) scans stdout for the first line whose first whitespace field is the trimmed `LinePrefix` (`Installed:`): value == `AbsentValue` (`not installed`) → not installed; any other value → installed, and the value IS the version, returned as a synthetic `<Name> version <value>` line that flows through the existing `normalizeVersion` pipeline (`rk desktop status`'s `v<X>` passes through verbatim; a prefix line with no value reports not-installed). No matching line, a transport error, or a non-zero exit (including `rk desktop`'s unsupported-platform refusal) → an error, which every caller maps to its not-installed representation.
  - **Brew-managed tool.** The bounded `<tool.Name> --version` PATH invocation (`subCtx, cancel := context.WithTimeout(ctx, versionTimeout)`, `proc.Run(subCtx, name, "--version")`, capture transport, Constitution I), carrying the **legacy-name fallback** (below, 9bak).

  ANY error (`proc.ErrNotFound`, non-zero exit, timeout, an absent/refused probe status) means "not installed" — callers map that to their own representation.
- `probeVersionByName(ctx, name) ([]byte, error)` (`src/cmd/shll/version.go:179`) is the bounded `<name> --version` invocation, factored out so the fallback retry reuses the exact same deadline/transport.
- `toolInstalled(ctx, tool) bool` (`src/cmd/shll/version.go:192`) layers on `probeToolVersion` and returns `err == nil`. This is the boolean install-status helper consumed by `shll list` — see [cli/list §The install probe](/cli/list.md#the-install-probe-shared-toolinstalled).
- `toolVersion` also layers on `probeToolVersion` (mapping a non-nil error to `notInstalledLabel`, success to `normalizeVersion`).
- `probeToolInstalledVersion(ctx, t) (installed bool, version string)` (`src/cmd/shll/version.go:138`) is the update-surface counterpart, branching on `t.brewManaged()`: brew-managed tools take the brew `probeInstalledVersion(ctx, t.Formula)` (`brew.go`); delegated tools take `probeToolVersion`, the version being `normalizeVersion`'s render of the `Installed:` value (best-effort — suppressing only a digest entry, never the upgrade). See [cli/update §Detection](/cli/update.md#detection).

So there is **exactly one place** that defines "installed = runnable", shared by `version` (string label), `list` (bool), and `doctor` (three-way state via `probeVersion`, which delegates to `probeToolVersion` — 9bak) — and the probe is not PATH-only: a delegated tool's runnability is its Probe spec (t26g). This is the install-mechanism-agnostic notion — **NOT** the brew `isInstalled` probe (`src/cmd/shll/brew.go`) used by `install`/`update`.

### The legacy-name PATH-probe fallback

When the primary `<tool.Name> --version` fails with `proc.ErrNotFound` AND the tool declares `LegacyNames`, `probeToolVersion` retries each legacy binary name in order (`probeVersionByName(ctx, legacy)`), moving to the next name only while the previous probe returned `proc.ErrNotFound`. The first probe that is not `ErrNotFound` ends the chain and its output/error is returned; if every name is `ErrNotFound`, the result is `ErrNotFound`. For `hexokit` the chain is `hexokit` → `rk` → `run-kit`, so an install whose binary is on PATH only as `rk` or `run-kit` is reported **installed** by `list`/`version`/`doctor` rather than "not installed". The fallback lives in the brew-managed `--version` branch only — a delegated tool (rk-desktop) declares no `LegacyNames` and is probed exclusively through its `Probe` spec.

- **`ErrNotFound` only — never a non-zero exit or timeout.** A present-but-broken `hexokit` (e.g. exits non-zero, or hangs to the deadline) must NOT silently defer to `rk`; its own error is returned, so the surface still reports it via the primary probe. The same holds mid-chain: a broken `rk` stops the chain before `run-kit`. Missing-binary is the only state the fallback is for.
- **Display name is untouched.** The row/label stays `tool.Name` (`hexokit`) regardless of which probe name succeeded — the fallback affects *detection*, not display.
- **Scope: DISPLAY surfaces only.** This PATH probe is a pure display-surface fallback: an `rk`- or `run-kit`-only install is *shown* by list/version/doctor, but shll performs no brew-formula migration anywhere (see [cli/update §Retire the migration guard](/cli/update.md#retire-the-rkrun-kit-brew-formula-migration-guard)). Detection and migration are unrelated concerns.
- **A retained binary-alias/display surface.** `LegacyNames` is the field this fallback keys on — kept because the hexokit formula still installs `rk` as an interchangeable command alias and Homebrew keeps a `run-kit` compat link, so a machine may legitimately have only a legacy name on PATH. It is NOT tied to formula migration (see [cli/commands §legacy names](/cli/commands.md#legacy-names-rk-run-kit)).

Pinned by `version_test.go`: a hexokit visible only under the legacy `rk` binary (`hexokit --version` → `proc.ErrNotFound`, `rk --version` → a version) is reported installed with display name `hexokit`; the chain reaches `run-kit` when both `hexokit` and `rk` are missing; a present-but-broken `hexokit` or intermediate `rk` (non-`ErrNotFound` error) stops the chain.

## Ldflags injection (shll's own version)

The `shll` row's version comes from the package-level `version = "dev"` declared in `src/cmd/shll/main.go:19`, then passed through `normalizeVersion`. Build behavior:

- Default (uninjected): raw `dev` → normalized `dev`. Covers `go run` and unstamped local builds.
- `scripts/build.sh` stamps `main.version` through ldflags using `git describe --tags --match 'v*' --always --dirty` with `dev` as fallback. The glob selects shll's release tags and excludes telemetry module tags. On a release tag, `--dirty` marks a build with uncommitted changes to tracked files as a development build for telemetry. The display keeps `v0.0.1` as is and normalizes bare `0.0.1` to `v0.0.1`.

Tests override the variable directly (`TestVersion_LdflagsInjection`) — no special build hook needed for testing.

> **The shll-first row is the canonical instance of the shared display pattern.** `version` leads with a `shll` row (step 2 of the behavior contract), reading shll's version from the package `version` var via `normalizeVersion` — never a `shll --version` self-subprocess. `version.go` writes its own `shll\t…` row inline rather than consuming the shared `shllSelf` descriptor; its version source is the same package var `shllSelfVersion()` reads, so the two surfaces agree by construction (bb7r). See [cli/commands §the shared `shllSelf` descriptor](/cli/commands.md#the-shared-shllself-descriptor).

## Per-tool timeout

`versionTimeout = 2 * time.Second` (`src/cmd/shll/version.go:21`) — a named constant; magic numbers are forbidden by `code-quality.md`.

Properties (Design Decision #5):

- 2s is generous (typical `--version` runs in well under 100ms).
- Bounds worst-case `shll version` runtime to `len(Roster) * versionTimeout` ≈ 14 seconds even if every tool hangs.
- A timeout is treated as "not installed" — we don't differentiate hung-but-installed from missing in the output. The user gets a usable table either way.
- The deadline applies only to the per-tool probe invocation — the `--version` call for brew-managed tools, the Probe argv for the delegated rk-desktop entry. There is no separate install probe — installation is inferred from the same call's outcome.

`TestVersion_TimeoutHandling` simulates the timeout path by having the fake runner return `context.DeadlineExceeded` immediately for the targeted tool (no real wall-clock wait), then asserts the row reads `not installed` and that the test's elapsed time stays under `versionTimeout`.

## Spec-locked Design Decisions for this subcommand

### #4 Plain-text output, no `--json`

> *Why*: Primary use case is bug reports — pasting output into a Slack thread or GitHub issue. Plain text is universally legible.
> *Rejected*: `--json` flag for v0.1.0. Add later if a real script-consumer emerges; YAGNI for now.

### #5 Per-tool `--version` invocations have a 2-second timeout

> *Why*: Protects against deadlocked sub-tools. 2s is generous for `--version` (typical < 100ms) but bounded enough that worst-case `shll version` finishes in under 15 seconds even if every roster tool hangs.
> *Rejected*: no timeout (one bad tool blocks the whole command); 500ms (too aggressive — some tools may legitimately take longer on a cold start, especially on macOS first-run gatekeeper checks).

## Test seam

`version_test.go` installs a fake via `installFakeRunner(t, f)` and uses helper builders like `versionFake(installed map, versions map)` to canned-respond per-tool. `installKey(t)` keys the installed map on a tool's `Formula` (brew-managed) or `Name` (delegated); `versionFake` answers rk-desktop's delegated probe (`rk desktop status`) with an `Installed:` line driven by the same map — a version when installed, the spec's absent value otherwise.

Integration scenarios:

- `TestVersion_AllInstalled` — `1 + len(Roster)` rows in roster order, column-aligned, normalized values.
- `TestVersion_SomeMissing` — `idea` not installed → row reads `idea  not installed`.
- `TestVersion_LdflagsInjection` — overrides `version` package var → `shll` row reflects it (after normalization).
- `TestVersion_DefaultDev` — leaves `version` at `"dev"` → `shll` row reads `dev`.
- `TestVersion_TimeoutHandling` — fake returns `context.DeadlineExceeded` immediately for the targeted tool (no real wall-clock wait) → row reads `not installed`. The test also asserts elapsed time stays under `versionTimeout` to confirm the fake short-circuited rather than actually blocking.
- `TestVersion_NoANSI` — asserts no `\x1b[` escape in output.

Legacy-name fallback (9bak):

- `TestProbeToolVersion_LegacyNameFallbackOnErrNotFound` — hexokit's primary `hexokit --version` returns `proc.ErrNotFound`, the `rk --version` retry returns a version → reported installed (display name stays `hexokit`).
- `TestProbeToolVersion_NoFallbackOnNonErrNotFound` — a present-but-broken `hexokit` (non-`ErrNotFound` error) does NOT retry `rk`; the primary error is returned.
- `TestProbeToolVersion_LegacyChainReachesRunKit` — `hexokit` and `rk` both `ErrNotFound`, `run-kit --version` returns a version → reported installed.
- `TestProbeToolVersion_LegacyChainStopsAtBrokenIntermediate` — `hexokit` `ErrNotFound`, `rk` present-but-broken → `rk`'s error is returned and `run-kit` is never probed.

Delegated Probe-spec seam (t26g) — local fakes `rkDesktopTool` (the live rk-desktop roster entry) and `rkDesktopFake` (canned `rk desktop status` stdout + exit code); the same package also carries the shared `isRkDesktopProbe`/`rkDesktopStatusResult` helpers (`update_test.go`) that the update/doctor rk-desktop fakes build on:

- `TestProbeToolVersion_DelegatedInstalled` — `Installed: v1.2.3` → `toolInstalled` true, `toolVersion` `v1.2.3` (parsed from the `Installed:` line through `normalizeVersion`).
- `TestProbeToolVersion_DelegatedAbsent` — `Installed: not installed` → `toolInstalled` false, `toolVersion` `not installed`.
- `TestProbeToolVersion_DelegatedRefusalIsNotInstalled` — non-zero exit carrying `rk desktop`'s macOS-only refusal → not installed on the display surfaces, never a crash.
- `TestVersion_RkDesktopRow` — end-to-end through `runVersion`: the rk-desktop row reads the probe's version (`Installed: v3.1.4` → `v3.1.4`) in roster position.

Unit scenarios pinning the normalization contract (12 cases, all named `TestNormalizeVersion_*`):

- `_NamePrefixedBare` (`fab-kit version 1.9.4` → `v1.9.4`), `_NamePrefixedV` (`hop version v0.1.5` → `v0.1.5`, no doubling), `_Bare` (`0.4.10` → `v0.4.10`).
- `_BareDev` (`dev` → `dev`), `_NamePrefixedDev` (`shll version dev` → `dev` via prefix-strip), `_Unparseable` (raw passthrough).
- `_Empty` (`""` and whitespace-only → `""`), `_FirstLineOnly` (banner on line 1 wins; line 2 never searched), `_BlankLeadingLines` (leading blanks skipped to find the first non-empty line).
- `_PermissiveSemVer` (`1.2` and `1.2.3-rc1+build.42`), `_CaseInsensitiveVersionWord` (`MyTool Version 1.0` → `v1.0`), `_PrefixStripCase` (`shll Version dev` → `dev`).

## The root `--version` flag (producer side) — pinned by conformance test

`shll --version` (the cobra root flag) and `shll version` (the subcommand table above) are **two distinct surfaces**. The subcommand is shll's **consumer/composer** surface — it probes and normalizes every roster tool's `--version`. The root `--version` flag is shll's own **producer** surface: it is what the toolkit `version` standard binds `shll` to as one of the seven binaries (the standard holds shll to the shape it enforces — see [cli/standards-conformance §producer-surface standards](/cli/standards-conformance.md#the-three-producer-surface-standards-updateversionshell-init)).

Mechanism: `main.go` wires `rootCmd.Version = version` (the same ldflags-injected package var the shll row reads), enabling cobra's built-in root version flag. Cobra's default template renders exactly `shll version <Version>\n` to `OutOrStdout()` — the RECOMMENDED canonical `<tool> version vX.Y.Z` shape — with nothing on stderr and no banner above it.

`TestRootVersionFlag_VersionStandardConformance` (`version_test.go`) pins this producer contract, mapping one assertion per standard clause: `newRootCmd()` + `root.Version = "v1.2.3"` (the same seam `help_dump_test.go` uses), `SetArgs(["--version"])`, then asserts `Execute()` returns nil (exit 0 via `translateExit`), the first non-empty stdout line is exactly `shll version v1.2.3`, `normalizeVersion(output) == "v1.2.3"` (reusing the repo's own `versionTokenRE`/`versionPrefixRE` so shll provably parses its own output, not a hand-rolled regex), and stderr is empty. A `dev_default` subtest (`root.Version = "dev"` → first line `shll version dev`, `normalizeVersion` → `dev`) keeps unstamped builds parseable. Clauses 3–4 (respond within 2s, no network I/O) carry no in-process assertion — the path is a purely local read of the package var with no subprocess or I/O seam to fake; a test comment records that rationale.

## Cross-references

- Subprocess wrapper conventions: [internal/proc](/internal/proc.md) — including `proc.ErrNotFound` semantics.
- Roster definition: [cli/commands](/cli/commands.md#hardcoded-tool-roster).
- Brew detection (`isInstalled`) — used by `install` and `update` only, not here: [cli/update](/cli/update.md#detection).
- The shared `toolInstalled` helper's other consumer: [cli/list](/cli/list.md#the-install-probe-shared-toolinstalled) — `shll list` reuses the same `probeToolVersion` probe (as a bool) for its install-status column, inheriting both the legacy-name fallback and the delegated Probe-spec branch.
- Shared version probe: [cli/doctor](/cli/doctor.md) — `doctor`'s `probeVersion` **delegates to `probeToolVersion`** (change 9bak — inheriting the legacy-name fallback), adding only the three-way `versionState` classification that keeps the missing-vs-unreportable distinction `toolVersion` collapses; the two cannot drift.
- The shared `shllSelf` display descriptor + `shllSelfVersion()` (bb7r): [cli/commands §the shared `shllSelf` descriptor](/cli/commands.md#the-shared-shllself-descriptor). `version`'s shll-first row is the pattern the descriptor generalizes to `list`/`doctor`/`install`; `version.go` itself does not consume it.
