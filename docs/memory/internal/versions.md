---
type: memory
description: "`internal/versions` — shll's \"latest version per tool\" resolver seam behind `shll check-updates` (both backends) and `shll changelog`'s GitHub anchor: owns the versions-manifest fetch against `https://shll.ai/versions.json` (schema-1 decode, typed `ErrUnavailable`), the notify-threshold `Notable` policy mapping, redirect-based `LatestGitHubTag` delegation to `internal/releases.LatestTag`, and `LatestGitHub` delegation to `internal/changelog.LatestTag`; package-level URL-list/client test seams + `SetTransportForTest`."
---
# internal/versions

The "latest version per tool" resolver seam — the single surface behind `shll check-updates` (both backends) and the GitHub anchor of `shll changelog`'s no-range resolution. It owns the versions-manifest fetch (`https://shll.ai/versions.json`) and the notify-threshold (`notable`) computation, delegates `shll check-updates --source github` to [internal/releases](/internal/releases.md)'s redirect-only `LatestTag` (zero GitHub API quota), and delegates `shll changelog`'s release-list fetch to [internal/changelog](/internal/changelog.md)'s `LatestTag` — no duplicated GitHub code.

Together with `internal/changelog` it keeps `net/http` isolated in internal packages (Constitution I spirit): command code in `src/cmd/shll` never talks to `net/http` directly. It holds no state (Constitution II): every call re-fetches. **Future `versions.json` schema evolution is absorbed here**, so consumers (HexoKit's daemon — the run-kit repo's `internal/updatecheck` — exec'ing `shll check-updates --json`, and `shll changelog`) never compile in manifest or version-comparison policy.

Source: `src/internal/versions/versions.go`, tests in `src/internal/versions/versions_test.go`. (puxw, qtdv)

## Overview

The package (a) GETs the versions manifest at `https://shll.ai/versions.json` and decodes schema 1, degrading failure to a typed `ErrUnavailable`; (b) maps a tool's notify policy over a pending version bump to decide whether it is `notable`; (c) delegates `check-updates --source github` tag lookups to `internal/releases.LatestTag` via `LatestGitHubTag`; and (d) delegates `shll changelog`'s release-list fetch to `internal/changelog.LatestTag` via `LatestGitHub`, preserving that package's single-fetch contract.

## Constants and the test seams

Every magic value is a named constant (code-quality.md):

| Constant | Value | Role |
|----------|-------|------|
| `manifestURLDefault` | `https://shll.ai/versions.json` | production manifest URL — the roster + policy authority for `--released`; sole production entry of the `manifestURLs` seam |
| `manifestSchema` | `1` | the `versions.json` schema this binary understands; any other value is treated as unavailable |
| `requestTimeout` | `10 * time.Second` | per-request `context.WithTimeout` bound (mirrors `internal/changelog`'s per-request timeout) |
| `NotifyNever` / `NotifyPatch` / `NotifyMinor` | `never` / `patch` / `minor` | the manifest's per-tool `notify` policy values (exported — consumed by `Notable`) |

**Test seams — package-level vars, mirroring `internal/changelog` and `proc.Runner`.** `var manifestURLs = []string{manifestURLDefault}` (the ordered URL list `FetchManifest` walks) and `var httpClient = &http.Client{}` (the client; requests carry their own context timeout, so the client needs no `Timeout` field) are the injection points. The exported `SetTransportForTest(url string, client *http.Client) (restore func())` points the list at the single test URL, swaps the client, and returns a restore closure — the one cross-package entry (used by `cmd/shll`'s `check_updates_test.go`), driving the **real** `net/http` code paths against an `httptest.Server` without network. Multi-URL fallback ordering in the loop seam is exercised by this package's own tests, which assign a two-server list to `manifestURLs` directly (`manifestServers` helper). Not for production use.

## API surface

| Symbol | Contract |
|--------|----------|
| `ManifestTool{Latest, Notify, Formula}` | one tool's manifest entry (only the fields shll consumes decoded) |
| `Manifest{Schema, GeneratedAt, Tools}` | the decoded `versions.json`; `Tools` is keyed by tool **name** (carries shll itself plus every roster tool; `versions-policy.json` publishes both `hexokit` and legacy `run-kit` keys, which `check-updates` reaches through its [legacy-name fallback](/cli/check-updates.md#manifest-lookup-falls-back-to-legacy-names)) |
| `FetchManifest(ctx) (Manifest, error)` | walks `manifestURLs` in order — one bounded GET + decode per URL (`fetchManifestFrom`, one GET to `https://shll.ai/versions.json` in production) — returning the first intact manifest; wraps `ErrUnavailable` when every URL fails (see § Degradation) |
| `Notable(notify, installed, latest) bool` | the notify-threshold policy mapping (see § Notify threshold) |
| `LatestGitHubTag(ctx, repo) (tag string, err error)` | thin delegation to `releases.LatestTag` (`/releases/latest` redirect, zero API quota — consumed by `shll check-updates --source github`) |
| `LatestGitHub(ctx, repo) (latest string, rels []changelog.Release, err error)` | thin delegation to `changelog.LatestTag` (API release list — consumed by `shll changelog`) |
| `ErrUnavailable` | sentinel wrapped by every manifest-fetch failure |

## Requirements

### Requirement: Manifest fetch + degradation (Constitution II, V)
`FetchManifest` SHALL try each entry of `manifestURLs` in order (`[]string{manifestURLDefault}` pointing at `https://shll.ai/versions.json` in production), performing one HTTP GET per URL with its own `requestTimeout`-bounded context, and MUST NOT cache. An attempt fails on a transport error, timeout, non-200 status, body-read error, JSON decode failure, or a `Schema` other than `manifestSchema`; a failed attempt moves to the next URL, and the first intact manifest is returned immediately. When every URL fails, the last attempt's error MUST wrap `ErrUnavailable`. On a non-200 the body is intentionally not read — the status code alone is the degradation signal (the deferred `Body.Close()` still releases the connection). There are no retries within a URL.

For the `--released` backend there is exactly one manifest fetch (one GET in production), so unavailability fails the whole check (unlike the per-tool GitHub degradation) — the caller writes a diagnostic and exits 1.

#### Scenario: schema-1 manifest decodes
- **GIVEN** an httptest server serving a schema-1 manifest
- **WHEN** `versions.FetchManifest(ctx)` runs against the swapped seam
- **THEN** it returns the decoded `Manifest` with its `Tools` map populated

#### Scenario: primary failure falls through to the fallback
- **GIVEN** the primary URL answers a non-200, malformed JSON, `schema != 1`, or refuses the connection, and the fallback URL serves a schema-1 manifest
- **WHEN** `FetchManifest` runs
- **THEN** it returns the fallback's `Manifest` with no error

#### Scenario: a reachable primary never contacts the fallback
- **GIVEN** the primary URL serves a schema-1 manifest
- **WHEN** `FetchManifest` runs
- **THEN** the fallback server receives zero requests

#### Scenario: unavailable causes wrap the sentinel
- **GIVEN** every URL returns a non-200 status, malformed JSON, or `schema != 1`
- **WHEN** `FetchManifest` runs
- **THEN** it returns an error satisfying `errors.Is(err, ErrUnavailable)`

### Requirement: Notify threshold (`Notable`)
`Notable(notify, installed, latest)` SHALL report whether the pending installed→latest bump crosses the tool's notify threshold. It MUST return `false` when no update is pending (`installed >= latest` by `changelog.CompareVer`, or either side empty). Otherwise: `NotifyNever` → false; `NotifyPatch` → true; `NotifyMinor` → true iff a minor-or-higher component increases (a patch-only bump is not notable); a major bump crosses every non-`never` threshold. Any other `notify` value (unknown/future, empty) MUST be treated as `NotifyMinor`. Bump classification delegates to `changelog.FirstDiffComponent` (index 0 = major, 1 = minor, ≥2 = patch), so the `minor`/unknown branch is `idx >= 0 && idx <= 1`.

#### Scenario: minor policy ignores a patch bump
- **GIVEN** `notify: minor` and a 3.8.1 → 3.8.2 bump
- **WHEN** `Notable("minor", "3.8.1", "3.8.2")` runs
- **THEN** it returns `false` (patch-only bump does not cross the minor threshold)
- **AND** `Notable("patch", "3.8.1", "3.8.2")` returns `true`

### Requirement: GitHub delegation preserves redirect-only tag lookups and changelog's single-fetch contract
`LatestGitHubTag(ctx, repo)` SHALL be a thin delegation to `releases.LatestTag` so `shll check-updates --source github` resolves latest tags via GitHub `/releases/latest` redirects with zero GitHub REST API quota; failures wrap `releases.ErrReleaseUnavailable` and degrade per-tool (row omitted, exit 0). `LatestGitHub(ctx, repo)` SHALL be a thin delegation to `changelog.LatestTag`, returning the fetched release list too so the no-range `shll changelog` anchor never fetches twice. Failures degrade to `changelog.ErrUnavailable` per that package's contract.

#### Scenario: no second fetch for the changelog anchor
- **GIVEN** `shll changelog`'s no-range resolution consuming `LatestGitHub`
- **WHEN** a tool resolves installed → latest
- **THEN** exactly one GitHub GET occurs per repo (`TestChangelog_NoRangeSingleFetchPerRepo` stays green)

## Design Decisions

### Single production manifest URL (`shll.ai`) while keeping the `manifestURLs` slice seam
**Decision**: Set `manifestURLDefault = "https://shll.ai/versions.json"` and `manifestURLs = []string{manifestURLDefault}`, while retaining `FetchManifest`'s slice loop and `SetTransportForTest`.
**Why**: `shllai/shll-cli` publishes `https://shll.ai/versions.json` directly from GitHub Pages ([`ci/pages-plumbing`](/ci/pages-plumbing.md)), so a single production URL makes 1 HTTPS GET per `check-updates` run while keeping `SetTransportForTest` and the ordered-URL fallback loop seam intact for tests or future host transitions.
**Rejected**: Collapsing `manifestURLs` to a scalar string (adds test churn and removes the reusable multi-URL seam); probing `hexokit.com/versions.json` first (incurs a wasted 404 round-trip on every invocation).
*Introduced by*: `261217-qtdv-shll-ai-primary-drop-tap-ci`.

### Version parsing stays in `internal/changelog`; `versions` owns only policy
**Decision**: `Notable` maps policy over `changelog.CompareVer` + `changelog.FirstDiffComponent` rather than re-implementing version-component parsing; `LatestGitHub` delegates to `changelog.LatestTag` rather than fetching GitHub itself.
**Why**: version-component parsing (`verComponent`, the normalize rules) and the GitHub fetch already live in `internal/changelog`; duplicating either in `versions` is a code-quality anti-pattern and a drift risk. `versions` owns only the manifest fetch, the schema contract, and the notify-policy mapping.
**Rejected**: re-implementing component parsing in `versions` (drift risk); exporting the raw `verComponent` (weaker — the caller would have to split/normalize itself). `FirstDiffComponent` is the right-altitude export.
*Introduced by*: 260720-puxw-check-updates-command

### Unsupported schema fails loudly, not best-effort
**Decision**: a `Schema != manifestSchema` manifest wraps `ErrUnavailable` rather than best-effort decoding the tools it recognizes.
**Why**: shll is the single surface that absorbs schema evolution, so failing loudly on an unknown schema beats silently misreading policy; run-kit's skip-on-nonzero contract tolerates the failure. A schema bump ships with a shll release that raises the constant.
**Rejected**: best-effort partial decode — risks silently applying the wrong notify policy under a changed schema.
*Introduced by*: 260720-puxw-check-updates-command

## Cross-references

- The GitHub-releases fetch layer this package delegates to, and the `FirstDiffComponent` / `CompareVer` / `NormalizeVer` / `LatestTag` primitives it consumes: [internal/changelog](/internal/changelog.md).
- The command surface consuming this resolver (both backends + the `--json` contract): [cli/check-updates](/cli/check-updates.md).
- The changelog command whose no-range anchor also consumes `LatestGitHub`: [cli/changelog](/cli/changelog.md#the-bare-sweep-no-args).
- Subprocess-isolation sibling (the pattern this mirrors): [internal/proc](/internal/proc.md).
- Constitution I (net/http isolated in an internal package), II (stateless — every call re-fetches), V (fetch failure degrades — per-tool for `--github`, whole-check for `--released`).
