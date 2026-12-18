package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
	"github.com/shllai/shll-cli/internal/versions"
)

// The backend selector flag for `shll check-updates`. One enum-valued flag —
// valid values are the envelope source constants (sourceReleased/sourceGithub)
// below, so flag name, flag value, and the --json envelope's `source` field
// share one vocabulary. The github backend is deliberately named github, NOT
// homebrew: its source is GitHub releases, not brew. Named constants per
// code-quality.md (no magic strings).
const (
	sourceFlag      = "source"
	sourceFlagUsage = "update-check backend: released (shll.ai versions manifest + notify policy; the default) or github (release tags, no notify policy)"
)

// checkUpdatesJSONFlagUsage is the --json usage string for `shll check-updates`
// (the flag NAME is the shared jsonFlag constant from list.go).
const checkUpdatesJSONFlagUsage = "emit the machine contract as JSON (for scripting; HexoKit's consumer surface)"

// checkUpdatesSchema is the version tag of the `--json` machine contract's
// envelope. Evolution is additive-only (consumers tolerate unknown fields), so
// this bumps only on a breaking shape change.
const checkUpdatesSchema = 1

// The `source` values emitted in the --json envelope, naming which backend
// produced the data — doubling as the --source flag's valid enum values (one
// vocabulary, zero new value constants). Named constants per code-quality.md.
const (
	sourceReleased = "released"
	sourceGithub   = "github"
)

// invalidSourceErrFmt is the usage-error diagnostic for an unknown --source
// value: names the offending value and the valid set. Exits usageExitCode (2)
// via errExitCode.
const invalidSourceErrFmt = "shll check-updates: invalid --source value %q (valid: %s, %s)"

// Human-output status labels (the third table column). notInstalledLabel
// (version.go) is reused for the not-installed rows. Named constants per
// code-quality.md.
const (
	checkStatusUpToDate      = "up to date"
	checkStatusUpdate        = "update available"
	checkStatusNotableSuffix = " (notable)"
	checkStatusUnavailable   = "unavailable"     // github backend: per-tool fetch failed
	checkStatusNotInManifest = "not in manifest" // released backend: name absent from the manifest

	// tmuxNoneInstalled is emitted as the installed version for the managed
	// tmux row when neither shll-managed tmux nor system tmux is present so
	// both human output and --json consumers see that managed tmux is missing
	// and update_available is true.
	tmuxNoneInstalled = "none"
)

// checkUpdateItem is one row of the `--json` machine contract. Field rules:
//
//   - A row is emitted only when BOTH installed and latest resolve (the
//     unresolvable-row rule): a tool that is not installed, missing from the
//     manifest (released backend), or whose fetch failed (github backend) is
//     omitted from tools[] — an absent row never matches for consumers. Human
//     output still reports those tools (Constitution V), so nothing is hidden
//     from humans.
//   - Notify/Notable are present on released rows (the manifest is the policy
//     authority) and omitted entirely on github rows (no policy source exists
//     there — honest omission over invented defaults). Notable is a *bool so
//     the released form emits an explicit "notable": false while the github
//     form omits the key — a plain bool with omitempty would wrongly drop the
//     false value everywhere. Notify stays string,omitempty BY DESIGN: in the
//     edge case of an empty manifest notify value the key is omitted from the
//     released row too (honest omission again — "" is not a policy) while
//     notable stays present, computed treating empty/unknown as minor
//     (versions.Notable). Consumers distinguish backends via the envelope's
//     source field, never by per-row key presence.
//   - Versions are the normalized forms (v prefix + brew _N revision stripped)
//     so both sides share one comparable shape.
//
// Evolution rule (external contract): consumers tolerate unknown fields, so
// additions are safe; nothing is removed or renamed under schema 1.
type checkUpdateItem struct {
	Name            string `json:"name"`
	Formula         string `json:"formula"`
	Installed       string `json:"installed"`
	Latest          string `json:"latest"`
	Notify          string `json:"notify,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	Notable         *bool  `json:"notable,omitempty"`
}

// checkUpdatesReport is the `--json` envelope: the contract schema tag, the
// backend that produced the data, and the resolved rows.
type checkUpdatesReport struct {
	Schema int               `json:"schema"`
	Source string            `json:"source"`
	Tools  []checkUpdateItem `json:"tools"`
}

// checkTarget is one tool the sweep covers: shll itself first (anchored on its
// brew formula, mirroring `shll changelog`'s bare-sweep precedent), then every
// Roster tool in roster order. formulaLeaf is the tap-relative formula
// name (`hexokit`, `shll`) emitted as the JSON `formula` field, matching the
// manifest's own formula values. A DELEGATED (non-brew) roster tool carries
// its Probe instead: brewFormula stays empty and its installed anchor comes
// from the probe spec (`rk desktop status`), never a brew read.
type checkTarget struct {
	name        string
	formulaLeaf string
	brewFormula string
	repo        string
	tool        Tool // the roster entry (zero for shll-self and managed tmux)
	isTmux      bool // true for the managed shllai/tmux target
}

// checkUpdateRow is one target's resolution outcome. installed/latest are
// normalized versions; "" means unresolved. inManifest and fetchFailed
// distinguish the two backend-specific unresolved causes for human rendering.
type checkUpdateRow struct {
	name        string
	formulaLeaf string
	installed   string // "" = not installed (or tmuxNoneInstalled for absent tmux)
	latest      string // "" = unresolved (not in manifest / fetch failed)
	notify      string // released backend only: the manifest's raw notify value
	inManifest  bool   // released backend: name present in the manifest
	fetchFailed bool   // per-tool releases fetch failed
	isTmux      bool   // true for the managed shllai/tmux row
	tmuxManaged bool   // true when shll-managed tmux is installed under home
}

func newCheckUpdatesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check-updates",
		Short: "check which shll tools have updates available (read-only, never updates)",
		Long: `Check for pending HexoKit toolkit updates — installed version vs latest available —
for shll itself plus every roster tool. Read-only: nothing is upgraded, installed,
or written. To apply updates, run ` + "`shll update`" + `.

One backend, selected by --source:

  --source released   latest versions + notify policy from https://shll.ai/versions.json
                      (the default when the flag is omitted)
  --source github     latest release tag per tool from GitHub /releases/latest redirects
                      (no API quota, no notify policy in this backend)

  shll check-updates                          human table: installed → latest per tool
  shll check-updates --json                   machine contract (what HexoKit's daemon runs)
  shll check-updates --source github          compare against GitHub release tags

Installed versions are read from the direct-install layout, PATH, or Homebrew when
present (no Homebrew required). Exit codes:
0 when the check ran (whether or not updates are pending — verdicts live in the
output), 1 when the check itself failed (manifest unreachable),
2 on a usage error. A github-backend per-tool fetch failure degrades that tool
only (omitted from --json, noted in the table) and the run still exits 0.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			source, _ := cmd.Flags().GetString(sourceFlag)
			jsonOut, _ := cmd.Flags().GetBool(jsonFlag)
			return runCheckUpdates(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), source, jsonOut)
		},
	}
	cmd.Flags().String(sourceFlag, sourceReleased, sourceFlagUsage)
	cmd.Flags().Bool(jsonFlag, false, checkUpdatesJSONFlagUsage)
	return cmd
}

// runCheckUpdates is the implementation seam for `shll check-updates`,
// extracted from the cobra factory so check_updates_test.go can drive it
// directly with bytes.Buffer writers, a fake proc.Runner, and the
// internal/versions + internal/changelog transport seams.
//
// Flow: validate the --source value (unknown → usage error, exit 2, before
// ANY network access), fetch the manifest once for the released backend (its
// failure fails the whole check: one fetch, exit 1), resolve every target
// concurrently (direct-layout / PATH / optional brew probe + per-tool GitHub
// fetch on the github backend, indexed by position so output stays shll-first
// roster order), then render the human table or the --json machine contract.
// github-backend per-tool fetch failures degrade per-tool and never change the
// exit code (Constitution V — the changelog degradation precedent).
func runCheckUpdates(ctx context.Context, stdout, stderr io.Writer, source string, jsonOut bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if source != sourceReleased && source != sourceGithub {
		return &errExitCode{code: usageExitCode, msg: fmt.Sprintf(invalidSourceErrFmt, source, sourceReleased, sourceGithub)}
	}

	home, _ := releases.ManagedHome()

	// Released backend: one manifest fetch per invocation (https://shll.ai/versions.json),
	// never cached (Constitution II). It is the single latest+policy source, so
	// failure fails the whole check (unlike the github backend's per-tool degradation).
	var manifest versions.Manifest
	if source == sourceReleased {
		m, err := versions.FetchManifest(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "shll check-updates: %v\n", err)
			return errSilent
		}
		manifest = m
	}

	rows := resolveCheckUpdates(ctx, home, checkUpdateTargets(), source, manifest)

	if jsonOut {
		return writeCheckUpdatesJSON(stdout, rows, source)
	}
	return writeCheckUpdatesTable(stdout, rows, source, colorEnabled(stdout))
}

// checkUpdateTargets returns the sweep set: shll itself FIRST (the unified
// shll-first ordering principle; installed anchor = its brew formula, never
// the running binary's ldflags version — the changelog bare-sweep precedent),
// then every Roster tool in roster order. shll is NOT added to Roster
// (Constitution III). A delegated (non-brew) roster tool carries no
// brewFormula/formulaLeaf — its installed anchor resolves through its Probe
// spec (resolveOneTarget) and the JSON `formula` field falls back to its name.
func checkUpdateTargets() []checkTarget {
	targets := make([]checkTarget, 0, len(Roster)+2)
	targets = append(targets, checkTarget{
		name:        shllSelf.Name,
		formulaLeaf: strings.TrimPrefix(shllFormula, formulaPrefix),
		brewFormula: shllFormula,
		repo:        shllSelf.Repo,
	})
	for _, t := range Roster {
		tgt := checkTarget{name: t.Name, repo: t.Repo, tool: t}
		if t.brewManaged() {
			tgt.formulaLeaf = strings.TrimPrefix(t.Formula, formulaPrefix)
			tgt.brewFormula = t.Formula
		} else {
			// No formula to name — the name is the identifier (never a bare
			// `brew install rk-desktop` hint; it is not a formula).
			tgt.formulaLeaf = t.Name
		}
		targets = append(targets, tgt)
	}
	targets = append(targets, checkTarget{
		name:        releases.TmuxBinaryName,
		formulaLeaf: releases.TmuxBinaryName,
		repo:        releases.TmuxRepo,
		isTmux:      true,
	})
	return targets
}

// resolveCheckUpdates resolves every target CONCURRENTLY (one goroutine per
// target, results indexed by position so output order stays shll-first roster
// order — the resolveChangelog/probeInstalled pattern). Each goroutine makes
// one brew read (the installed anchor) plus, on the github backend, one
// GitHub releases fetch; the released backend looks its target up in the
// already-fetched manifest with no further network access.
func resolveCheckUpdates(ctx context.Context, home string, targets []checkTarget, source string, manifest versions.Manifest) []checkUpdateRow {
	rows := make([]checkUpdateRow, len(targets))
	hasLegacyTap := newLegacyBrewTapChecker(ctx)
	var wg sync.WaitGroup
	for i, tgt := range targets {
		wg.Add(1)
		go func(i int, tgt checkTarget) {
			defer wg.Done()
			rows[i] = resolveOneTarget(ctx, home, tgt, source, manifest, hasLegacyTap)
		}(i, tgt)
	}
	wg.Wait()
	return rows
}

func resolveOneTarget(ctx context.Context, home string, tgt checkTarget, source string, manifest versions.Manifest, hasLegacyTap func() bool) checkUpdateRow {
	if tgt.isTmux {
		return resolveTmuxTarget(ctx, home, tgt, source, manifest)
	}
	row := checkUpdateRow{name: tgt.name, formulaLeaf: tgt.formulaLeaf}
	if tgt.name == shllSelf.Name {
		_, row.installed = probeInstalledVersionAny(ctx, home, shllSelf, hasLegacyTap)
	} else {
		_, row.installed = probeInstalledVersionAny(ctx, home, tgt.tool, hasLegacyTap)
	}

	switch source {
	case sourceReleased:
		mt, ok := manifestEntry(manifest, tgt)
		row.inManifest = ok
		if ok {
			row.latest = changelog.NormalizeVer(mt.Latest)
			row.notify = mt.Notify
		}
	case sourceGithub:
		latest, err := versions.LatestGitHubTag(ctx, tgt.repo)
		if err != nil {
			row.fetchFailed = true
			break
		}
		row.latest = changelog.NormalizeVer(latest)
	}
	return row
}

// resolveTmuxTarget resolves the managed shllai/tmux check-updates row without
// spawning an ephemeral tmux server (unlike doctor's #{hexokit_features} probe).
// Managed tmux version takes precedence; when absent, reports the system
// `tmux -V` version or "none" with tmuxManaged=false so update_available is true.
func resolveTmuxTarget(ctx context.Context, home string, tgt checkTarget, source string, manifest versions.Manifest) checkUpdateRow {
	row := checkUpdateRow{
		name:        tgt.name,
		formulaLeaf: tgt.formulaLeaf,
		isTmux:      true,
	}
	row.installed, row.tmuxManaged = probeTmuxCheckInstalled(ctx, home)

	switch source {
	case sourceReleased:
		if mt, ok := manifestEntry(manifest, tgt); ok {
			row.inManifest = true
			row.latest = normalizeTmuxTag(mt.Latest)
			row.notify = mt.Notify
			if row.notify == "" {
				row.notify = versions.NotifyMinor
			}
			break
		}
		// Fallback for older deployed versions.json manifests that do not yet
		// publish a "tmux" row: resolve via the zero-quota /releases/latest
		// redirect so check-updates surfaces managed tmux immediately.
		latest, err := versions.LatestGitHubTag(ctx, tgt.repo)
		if err != nil {
			row.fetchFailed = true
			break
		}
		row.inManifest = true
		row.latest = normalizeTmuxTag(latest)
		row.notify = versions.NotifyMinor
	case sourceGithub:
		latest, err := versions.LatestGitHubTag(ctx, tgt.repo)
		if err != nil {
			row.fetchFailed = true
			break
		}
		row.latest = normalizeTmuxTag(latest)
	}
	return row
}

func probeTmuxCheckInstalled(ctx context.Context, home string) (installed string, managed bool) {
	if home != "" {
		if managedVer, ok := releases.InstalledVersion(home, releases.TmuxBinaryName, releases.TmuxBinaryName); ok {
			return normalizeTmuxTag(managedVer), true
		}
	}
	if sysPath := proc.Path(releases.TmuxBinaryName); sysPath != "" && !isUnderDir(sysPath, home) {
		subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		out, err := proc.Run(subCtx, sysPath, "-V")
		cancel()
		if err == nil {
			if ver, _, _, ok := releases.ParseTmuxVersion(string(out)); ok && ver != "" {
				return normalizeTmuxTag(ver), false
			}
		}
	}
	return tmuxNoneInstalled, false
}

func normalizeTmuxTag(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "v")
}

// manifestEntry looks a target's row up in the versions manifest by its roster
// name first, then by each of the tool's LegacyNames in order. The manifest is
// published by the site on its own schedule, so across a rename it may still key
// the tool under a prior name (hexokit's row was `run-kit`); the current name wins
// when both are present. shll-self carries no LegacyNames (zero Tool), so its
// lookup is by name only.
func manifestEntry(m versions.Manifest, tgt checkTarget) (versions.ManifestTool, bool) {
	for _, key := range append([]string{tgt.name}, tgt.tool.LegacyNames...) {
		if mt, ok := m.Tools[key]; ok {
			return mt, true
		}
	}
	return versions.ManifestTool{}, false
}

// rowResolved reports whether both sides of a row resolved — the JSON
// unresolvable-row rule's emit condition.
func rowResolved(r checkUpdateRow) bool {
	return r.installed != "" && r.latest != ""
}

// rowUpdateAvailable reports whether a resolved row has a pending update. For
// managed tmux, absence of managed tmux (!r.tmuxManaged) is always an available
// update even when stock system tmux is present; when managed tmux IS present,
// comparison uses releases.CompareTmuxVersion (not changelog.CompareVer, which
// ignores letter and -hk<N> suffixes). For all other targets, delegates to
// changelog.CompareVer. False for unresolved rows.
func rowUpdateAvailable(r checkUpdateRow) bool {
	if !rowResolved(r) {
		return false
	}
	if r.isTmux {
		if !r.tmuxManaged {
			return true
		}
		return releases.CompareTmuxVersion(r.latest, r.installed) > 0
	}
	return changelog.CompareVer(r.latest, r.installed) > 0
}

// rowNotable reports whether a pending bump on the released backend crosses the
// tool's notify threshold. For managed tmux, any available update is notable
// unless notify is explicitly "never" (versions.Notable relies on numeric-only
// semver comparison and cannot evaluate letter/-hk<N> tmux versions).
func rowNotable(r checkUpdateRow) bool {
	if r.isTmux {
		return rowUpdateAvailable(r) && r.notify != versions.NotifyNever
	}
	return versions.Notable(r.notify, r.installed, r.latest)
}

// writeCheckUpdatesJSON emits the machine contract: the envelope with the
// contract schema, the producing backend, and one row per RESOLVED tool (the
// unresolvable-row rule — see checkUpdateItem). Encoding follows the
// list/doctor precedent: json.Encoder with SetEscapeHTML(false), 2-space
// indent, trailing newline. An empty resolved set emits "tools": [] — never
// null — so consumers can index unconditionally.
func writeCheckUpdatesJSON(w io.Writer, rows []checkUpdateRow, source string) error {
	items := make([]checkUpdateItem, 0, len(rows))
	for _, r := range rows {
		if !rowResolved(r) {
			continue
		}
		item := checkUpdateItem{
			Name:            r.name,
			Formula:         r.formulaLeaf,
			Installed:       r.installed,
			Latest:          r.latest,
			UpdateAvailable: rowUpdateAvailable(r),
		}
		if source == sourceReleased {
			// The manifest is the policy authority: echo its raw notify value and
			// emit an EXPLICIT notable (including false). github rows carry
			// neither key — no policy source exists in that backend.
			item.Notify = r.notify
			notable := rowNotable(r)
			item.Notable = &notable
		}
		items = append(items, item)
	}
	report := checkUpdatesReport{Schema: checkUpdatesSchema, Source: source, Tools: items}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return fmt.Errorf("shll check-updates: encode: %w", err)
	}
	return nil
}

// writeCheckUpdatesTable renders the human output: a column-aligned,
// self-labeling table in the `shll version` style (same tabwriter config) —
// name, version transition, status. Deliberately NO ▸/==> per-tool headers and
// NO summary tail: the per-tool-output-separation spec scopes those to
// commands that stream sub-tool output, and check-updates is a read-only
// self-labeling aggregation (the version precedent). The transition arrow
// ASCII-degrades on a non-TTY/NO_COLOR stream via the shared arrow helper.
// Unresolved rows still render (Constitution V — nothing hidden from humans):
// not installed, unavailable (github-backend fetch failure), not in manifest
// (released backend).
func writeCheckUpdatesTable(w io.Writer, rows []checkUpdateRow, source string, color bool) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		version, status := checkUpdateCells(r, source, color)
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.name, version, status)
	}
	return tw.Flush()
}

// checkUpdateCells derives one row's version and status cells. An
// update-available row shows the `installed → latest` transition (arrow
// degrades to `->` off-TTY) with the notable suffix when the pending bump
// crosses the tool's notify threshold (released backend only — github has no
// policy). Unresolved rows show what IS known: `not installed` in the version
// column (per the intake sketch), or the installed version with an
// unavailable / not-in-manifest note.
func checkUpdateCells(r checkUpdateRow, source string, color bool) (version, status string) {
	if r.installed == "" {
		return notInstalledLabel, ""
	}
	if r.latest == "" {
		if r.fetchFailed {
			return r.installed, checkStatusUnavailable
		}
		if source == sourceReleased && !r.inManifest {
			return r.installed, checkStatusNotInManifest
		}
		return r.installed, checkStatusUnavailable
	}
	if !rowUpdateAvailable(r) {
		return r.installed, checkStatusUpToDate
	}
	status = checkStatusUpdate
	if source == sourceReleased && rowNotable(r) {
		status += checkStatusNotableSuffix
	}
	return fmt.Sprintf("%s %s %s", r.installed, arrow(color), r.latest), status
}
