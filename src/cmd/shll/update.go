package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/sahil87/shll/internal/changelog"
	"github.com/sahil87/shll/internal/proc"
)

// updateStatusLine is the instant-feedback line `shll update` writes to stdout
// before any probing, so the user sees output immediately rather than staring at
// a blank terminal during the (now concurrent) probe phase. Named constant per
// code-quality.md (no magic strings); the exact wording is asserted by a spec
// scenario.
const updateStatusLine = "Checking installed shll tools…"

// skipBrewUpdateFlag is the toolkit-wide flag that makes a tool's own `update`
// skip its internal `brew update --quiet` step. `shll update` hoists that refresh
// into a single run-wide `brew update` (see runUpdate), then appends this flag to
// each delegated `<tool> update` that advertises support for it. Detection is a
// literal-substring presence check on `<tool> update --help` output — never a
// regex (code-quality.md anti-pattern).
const skipBrewUpdateFlag = "--skip-brew-update"

// shllSelfLabel is the per-tool header / preview label for shll's own self-upgrade
// step. shll is not in Roster, so its label is a named constant rather than a
// Tool.Name. Named per code-quality.md (no magic strings).
const shllSelfLabel = "shll (self)"

var shllUpgradeArgv = []string{brewBinary, "upgrade", shllFormula}

const shllDependencyTrustWarning = "shll update: could not trust shll's formula dependencies (continuing)"
const shllDependencyTrustPreviewNote = "Note: shll's formula dependencies could not be read. Dependency trust will be resolved at run time."

// noToolsInstalledMsg is the empty-roster message for `shll changelog`.
const noToolsInstalledMsg = "No shll tools installed."

// updatePreviewSkillRefreshFmt is the dry-run preview line for the conditional
// end-of-run agent-skill refresh (printed only when a placement exists, mirroring
// the live run's guard). The %s carries the exact refresh argv from refreshArgv
// (`shll setup agent --yes`), so the preview can never drift from the live run
// (an inaccurate preview is worse than none); the purpose phrase is the same
// agentRefreshPurpose the live header uses. Named per code-quality.md.
const updatePreviewSkillRefreshFmt = "Then: %s (" + agentRefreshPurpose + ")"

// updateYesUsage is the cobra usage string for --yes/-y on `shll update`. The flag
// is registered but never read: the end-of-run `shll setup agent` refresh always
// forwards --yes, and nothing else about an update prompts. It stays accepted so
// callers that pass it (HexoKit's dashboard update button) keep working.
const updateYesUsage = "accepted for compatibility; has no effect (the end-of-run shll setup agent refresh always forwards --yes)"

func newUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update [tool...]",
		Short: "Install missing roster tools and upgrade the toolkit",
		Long: `Install missing roster tools and upgrade the toolkit.

shll update runs brew update --quiet once. When upgrading a brew-managed shll,
it records trust for shll and its tap dependencies before running
brew upgrade sahil87/tap/shll. It then rechecks missing tools and installs those
still absent, recording per-formula trust when Homebrew supports it.

Tools present at the start of the run delegate to their own update subcommands
to preserve post-upgrade steps such as HexoKit's daemon restart. shll passes
--skip-brew-update when a tool advertises it and uses brew upgrade for a
brew-managed tool with no update subcommand. rk-desktop uses rk desktop install
or rk desktop update and is skipped with a note when the platform or prerequisite
is unavailable.

With no arguments the command processes the whole roster. Pass one or more
targets to scope the run. Valid targets are ` + validTargets() + `.
The legacy names rk and run-kit resolve to hexokit. Unknown targets fail before
any work. Explicitly targeting shll requires a Homebrew installation of shll.

Progress streams to the terminal. After 30 seconds of silence shll prints a
still-waiting line and backs off between repeats. When agent skills were
previously placed, shll runs shll setup agent --yes at the end to refresh them.
Update runs unattended. The --yes and -y flags are accepted for compatibility.

  shll update
  shll update gig wt
  shll update shll
  shll update --dry-run`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
			return runUpdate(cmd.Context(), os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr(), dryRun, args)
		},
	}
	cmd.Flags().Bool(dryRunFlag, false, dryRunFlagUsage)
	// --yes/-y is registered so it still parses, but RunE never reads it: the
	// end-of-run refresh is unconditionally --yes (see updateYesUsage).
	cmd.Flags().BoolP(yesFlag, yesFlagShorthand, false, updateYesUsage)
	return cmd
}

// dryRunFlag is the bool flag (on both `update` and `install`) that previews the plan
// and exits without any side effect. Named constant per code-quality.md.
const dryRunFlag = "dry-run"

// dryRunFlagUsage is the shared cobra usage string for the --dry-run flag.
const dryRunFlagUsage = "preview what would run, without making any changes"

// probeResult is the pre-run state of a selected roster tool.
type probeResult struct {
	tool Tool
	installProbe
	supportsSkipFlag bool
}

const updateDependencyInstalledNote = "note: %s was installed with shll as a formula dependency"
const updateAlreadyInstalledNote = "note: %s is already installed"

// runUpdate snapshots the selected tools, refreshes Homebrew and upgrades shll
// when selected, then installs missing tools before upgrading the original
// installed set. Dry-run renders the snapshot without starting the write phase.
func runUpdate(ctx context.Context, env func(string) string, stdout, stderr io.Writer, dryRun bool, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}

	selected, selfSelected, aliased, err := resolveTargets(args)
	if err != nil {
		fmt.Fprintf(stderr, "shll update: %v\n", err)
		return errSilent
	}
	if !hasBrew(ctx) {
		fmt.Fprintln(stderr, brewMissingHint)
		return errSilent
	}

	printAliasNotices(stdout, aliased)
	fmt.Fprintln(stdout, updateStatusLine)
	wholeRoster := len(args) == 0
	if wholeRoster {
		selected = Roster
	}
	var selfInstalled bool
	var beforeShll string
	if wholeRoster || selfSelected {
		selfInstalled, beforeShll = probeInstalledVersion(ctx, shllFormula)
		if selfSelected && !selfInstalled {
			fmt.Fprintf(stderr, "shll update: %s: not installed\n", shllTargetToken)
			return errSilent
		}
	}

	var installs installPlan
	var upgrades []probeResult
	for _, p := range probeRoster(ctx, selected) {
		installs.add(p.tool, p.installProbe)
		if p.state == installPresent {
			upgrades = append(upgrades, p)
		}
	}
	for _, note := range installs.skipNotes {
		fmt.Fprintln(stdout, note)
	}

	missing := installs.tools()
	updateCount := len(upgrades)
	if selfInstalled {
		updateCount++
	}
	total := len(missing) + updateCount
	if total == 0 {
		return nil
	}
	if dryRun {
		previewUpdate(ctx, env, stdout, selfInstalled, missing, upgrades, updateCount)
		return nil
	}

	start := nowFunc()
	progress := newProgressReporter(stderr, env)
	defer progress.remove()
	progress.indeterminate()
	if err := refreshUpdateMetadata(ctx, stdout, stderr); err != nil {
		return err
	}

	color := colorEnabled(stdout)
	pos, succeeded := 0, 0
	anyFailed := false
	updateHeader := func(name string) {
		pos++
		if pos > 1 {
			fmt.Fprintln(stdout)
		}
		printToolHeader(stdout, name, pos, total, color)
		progress.set((pos - 1) * 100 / total)
	}
	finishStep := func(ok bool) {
		if ok {
			succeeded++
		} else {
			anyFailed = true
			progress.errorState(pos * 100 / total)
		}
	}

	var changes []versionChange
	selfUpgraded := false
	if selfInstalled {
		updateHeader(shllSelfLabel)
		selfUpgraded = upgradeShll(ctx, stdout, stderr)
		finishStep(selfUpgraded)
		if selfUpgraded {
			if bump, changed := makeBump(shllTargetToken, shllSelf.Repo, beforeShll, installedVersion(ctx, shllFormula)); changed {
				changes = append(changes, bump)
			}
		}
	}

	// Recheck only the original install candidates. A self-upgrade may have
	// installed some as formula dependencies without changing the action count.
	current := make([]installProbe, len(missing))
	needsBrewInstall := false
	for i, t := range missing {
		current[i] = probeUpdateInstallState(ctx, t)
		needsBrewInstall = needsBrewInstall || (t.brewManaged() && current[i].state == installAbsent)
	}
	trustEnabled := needsBrewInstall && brewTrustAvailable(ctx)
	for i, t := range missing {
		updateHeader(t.Name)
		version, ok := installUpdateTool(ctx, stdout, stderr, t, current[i], selfUpgraded, trustEnabled)
		finishStep(ok)
		if version = changelog.NormalizeVer(version); version != "" {
			changes = append(changes, versionChange{tool: t.Name, new: version})
		}
	}

	for _, p := range upgrades {
		t := p.tool
		updateHeader(t.Name)
		code, err := upgradeTool(ctx, stdout, stderr, t, p)
		if err != nil {
			fmt.Fprintf(stderr, "shll update: %s: %v\n", t.Name, err)
		}
		ok := err == nil && code == 0
		finishStep(ok)
		if !ok {
			continue
		}
		if bump, changed := makeBump(t.Name, t.Repo, p.version, toolAfterVersion(ctx, t)); changed {
			changes = append(changes, bump)
		}
	}

	if anyFailed {
		progress.errorState(100)
	} else {
		progress.set(100)
	}

	refreshPlacedAgentSkills(ctx, env, stdout, stderr)
	fmt.Fprintln(stdout)
	printSummaryTail(stdout, succeeded, total, nowFunc().Sub(start), color)
	printUpdateDigest(ctx, stdout, changes, color)

	if anyFailed {
		return errSilent
	}
	return nil
}

func previewUpdate(ctx context.Context, env func(string) string, stdout io.Writer, selfInstalled bool, missing []Tool, upgrades []probeResult, updateCount int) {
	var rows []previewRow
	depsAvailable := true
	if selfInstalled {
		rows, depsAvailable = previewShllFormulaTrust(ctx)
		rows = append(rows, previewRow{label: shllSelfLabel, cmd: argvString(shllUpgradeArgv...)})
	}
	rows = append(rows, installPreviewRows(missing)...)
	for _, p := range upgrades {
		rows = append(rows, previewRow{label: p.tool.Name, cmd: argvString(upgradeArgv(p.tool, p.supportsSkipFlag)...)})
	}
	printUpdatePreview(stdout, rows, len(missing), updateCount)
	if !depsAvailable {
		fmt.Fprintln(stdout, shllDependencyTrustPreviewNote)
	}
	if placed, _ := agentSkillPlacementState(env); placed {
		fmt.Fprintf(stdout, updatePreviewSkillRefreshFmt+"\n", argvString(refreshArgv()...))
	}
}

func refreshUpdateMetadata(ctx context.Context, stdout, stderr io.Writer) error {
	code, err := runStreamedChild(ctx, stdout, stderr, brewBinary, "update", "--quiet")
	if err != nil {
		fmt.Fprintf(stderr, "shll update: brew update failed: %v\n", err)
		return errSilent
	}
	if code != 0 {
		fmt.Fprintf(stderr, "shll update: brew update failed: exit code %d\n", code)
		return errSilent
	}
	return nil
}

func upgradeShll(ctx context.Context, stdout, stderr io.Writer) bool {
	if !trustShllFormulaDependencies(ctx, stdout, stderr) {
		fmt.Fprintln(stderr, shllDependencyTrustWarning)
	}
	// Pin the metadata used to determine the dependencies we just trusted.
	code, err := runStreamedChildEnv(ctx, stdout, stderr, []string{brewNoAutoUpdateEnv}, shllUpgradeArgv...)
	if err != nil {
		fmt.Fprintf(stderr, "shll update: %s: %v\n", shllTargetToken, err)
	}
	return err == nil && code == 0
}

func installUpdateTool(ctx context.Context, stdout, stderr io.Writer, t Tool, current installProbe, selfUpgraded bool, trustEnabled bool) (string, bool) {
	// Recheck a delegated prerequisite immediately before installing, after
	// the brew-managed install phase has finished.
	if !t.brewManaged() && current.state != installPresent {
		current = probeUpdateInstallState(ctx, t)
	}
	switch current.state {
	case installPresent:
		note := updateAlreadyInstalledNote
		if t.brewManaged() && selfUpgraded {
			note = updateDependencyInstalledNote
		}
		fmt.Fprintf(stdout, note+"\n", t.Name)
		return current.version, true
	case installRefused, installUnprobed:
		// The slot was actionable before the run. Complete it as a skip so
		// the summary does not turn an unavailable prerequisite into a failure.
		fmt.Fprintln(stdout, current.note)
		return "", true
	}
	if !installTool(ctx, stdout, stderr, "update", t, trustEnabled) {
		return "", false
	}
	return toolAfterVersion(ctx, t), true
}

// trustShllFormulaDependencies establishes trust for shll before asking
// Homebrew to load its formula. A trusted shll formula can report dependencies
// even when the dependencies themselves still need trust.
func trustShllFormulaDependencies(ctx context.Context, stdout, stderr io.Writer) bool {
	if !brewTrustAvailable(ctx) {
		return true
	}
	state, _ := brewTrustList(ctx)
	if !trustUntrustedFormulae(ctx, stdout, stderr, state, []string{shllFormula}) {
		return false
	}
	deps, ok := shllTapDependencies(ctx)
	return ok && trustUntrustedFormulae(ctx, stdout, stderr, state, deps)
}

// previewShllFormulaTrust shows the self-trust write even if Homebrew cannot
// load the formula without it. The second result reports discovery availability.
func previewShllFormulaTrust(ctx context.Context) ([]previewRow, bool) {
	if !brewTrustAvailable(ctx) {
		return nil, true
	}
	state, _ := brewTrustList(ctx)
	deps, ok := shllTapDependencies(ctx)
	var rows []previewRow
	for _, name := range state.untrustedFormulae(append([]string{shllFormula}, deps...)) {
		rows = append(rows, previewRow{label: shllSelfLabel, cmd: argvString(brewTrustArgv(name)...)})
	}
	return rows, ok
}

// toolAfterVersion returns just the post-upgrade version for a tool ("" when
// unknown) — the digest re-query. Thin wrapper over probeToolInstalledVersion
// so brew-managed tools re-read the brew keg version and delegated tools re-run
// their Probe spec (never a brew read for a formula-less tool).
func toolAfterVersion(ctx context.Context, t Tool) string {
	_, v := probeToolInstalledVersion(ctx, t)
	return v
}

// versionChange is an installed version or a transition between two versions.
// A fresh install has no old version or release range.
type versionChange struct {
	tool string
	repo string
	old  string
	new  string
}

// makeBump builds a versionChange when both versions are known AND they differ.
// Returns ok=false (and no bump) when either version is empty (unknown) or they
// are equal (nothing changed) — the guard that keeps a no-op run's output
// byte-identical to before this change.
//
// Both versions are normalized via changelog.NormalizeVer (strip a leading `v`
// and a brew `_N` revision suffix) BEFORE the equality guard, for two reasons:
// (1) brew can report revision-suffixed versions like `0.6.4_1`, and passing the
// raw form through would print a non-normalized transition and build a compare
// URL like `.../compare/v0.6.4_1...` that has no matching Git tag — normalizing
// here keeps the digest transition and changelog.CompareURL on the same footing
// as the toolkit's tags; (2) a revision-only change (`0.6.4` → `0.6.4_1`) is not
// a real version bump and normalizing before the equality check correctly
// suppresses it from the digest (no release notes exist for a revision bump).
func makeBump(tool, repo, old, new string) (versionChange, bool) {
	old = changelog.NormalizeVer(old)
	new = changelog.NormalizeVer(new)
	if old == "" || new == "" || old == new {
		return versionChange{}, false
	}
	return versionChange{tool: tool, repo: repo, old: old, new: new}, true
}

// probeRoster runs the selected tools' read-only probes concurrently and keeps
// results in roster order. The skip-flag probe only runs for pre-existing tools.
func probeRoster(ctx context.Context, selected []Tool) []probeResult {
	results := make([]probeResult, len(selected))
	var wg sync.WaitGroup
	for i, t := range selected {
		wg.Add(1)
		go func(i int, t Tool) {
			defer wg.Done()
			p := probeResult{tool: t, installProbe: probeUpdateInstallState(ctx, t)}
			if p.state == installPresent && t.brewManaged() && len(t.Update) > 0 {
				p.supportsSkipFlag = toolSupportsSkipFlag(ctx, t)
			}
			results[i] = p
		}(i, t)
	}
	wg.Wait()
	return results
}

func probeUpdateInstallState(ctx context.Context, t Tool) installProbe {
	if !t.brewManaged() {
		// Bound the delegated status read as on the version surface.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, versionTimeout)
		defer cancel()
	}
	return probeInstallState(ctx, t)
}

// toolSupportsSkipFlag reports whether `<tool> update --help` advertises the
// `--skip-brew-update` flag. It is a literal-substring presence check on the
// captured help output — never a regex (code-quality.md anti-pattern). A probe
// transport error (e.g. the binary missing despite being brew-installed) is
// treated as "not supported"; shll then degrades to a plain `<tool> update`.
func toolSupportsSkipFlag(ctx context.Context, t Tool) bool {
	out, err := proc.Run(ctx, t.Update[0], appendArg(t.Update[1:], "--help")...)
	if err != nil {
		return false
	}
	return strings.Contains(string(out), skipBrewUpdateFlag)
}

// relinkNoteFmt explains the delegation-path unlinked-keg self-heal: the probe
// said the formula IS brew-installed, yet delegating to the tool's own binary
// returned proc.ErrNotFound — the unlinked-keg pathology, e.g. a keg conflict
// that left the binaries unlinked (observed live 2026-07-19). Takes the tool
// name. Printed AFTER a successful `brew link`, BEFORE the retried delegation.
// Named per code-quality.md (no magic strings).
const relinkNoteFmt = "note: %[1]s is brew-installed but was not linked on PATH — ran 'brew link %[1]s', retrying"

// fallbackNoteFmt announces the delegation-failure brew fallback: the tool's own
// `update` failed (%s carries the exit code or error), so shll falls back to a
// direct `brew upgrade <formula>`. Printed to stdout BEFORE the fallback runs so
// the delegated failure stays visible even when the fallback rescues the tool.
// Named per code-quality.md (no magic strings).
const fallbackNoteFmt = "note: %s's own update failed (%s) — falling back to 'brew upgrade %s'"

// upgradeTool upgrades a single installed roster tool, streaming its output
// live to the run's writers. It
// delegates to the tool's own `update` subcommand when it has an Update argv
// (appending `--skip-brew-update` when supported), and falls back to
// `brew upgrade <formula>` for a tool with no Update argv. The exact argv is
// built by upgradeArgv so the dry-run preview renders the same command without
// running it (single source of truth for the per-tool dispatch). stdout/stderr
// are threaded in so the self-heal below can print its relink note.
//
// UNLINKED-KEG SELF-HEAL (delegation path only). When the delegated `<tool> update`
// itself returns proc.ErrNotFound, the probe and the delegation disagree: brew
// reports the formula installed (probeTool gated on that), yet the binary is off
// PATH — the unlinked-keg pathology (e.g. a keg conflict that left the binaries
// unlinked). Heal it: `brew link <tool.Name>`, then retry the delegation ONCE. The guard
// is errors.Is on the FIRST attempt only (no loop), and only on the delegation path
// (len(t.Update) > 0) — on the brew-fallback path argv[0] is brew itself, whose
// absence is a different failure hasBrew already vouched against, not a keg to link.
// A failed link is surfaced to stderr (graceful degradation — Constitution V);
// shll never uninstalls or removes kegs here.
//
// DELEGATION-FAILURE BREW FALLBACK (delegation path only). When the delegated
// `<tool> update` still fails after the relink heal has had its chance — any
// failure: non-zero exit or a transport error (a binary too broken to exec) —
// fall back ONCE to `brew upgrade <formula>`, announced via fallbackNoteFmt.
// The live case: idea ≤ 0.1.2 armed a 120s deadline around its own brew child
// and SIGKILLed it on slow-brew machines, so its own `update` could never
// complete — a self-update catch-22 only an outside upgrade breaks. shll's brew
// call carries NO deadline (the update standard's brew-safety clause), so it
// survives arbitrarily slow brew runs. A fallback upgrade skips the tool's own
// post-upgrade side effects for this one run — an accepted rescue-path
// trade-off; the next delegated run restores normal composition. The fallback
// never applies to the no-Update-argv path, whose primary command already IS
// `brew upgrade`.
func upgradeTool(ctx context.Context, stdout, stderr io.Writer, t Tool, p probeResult) (int, error) {
	// Same shared streamed-tail helper runUpdate uses: null stdin, live tee
	// (see runStreamedChild).
	runChild := func(argv ...string) (int, error) {
		return runStreamedChild(ctx, stdout, stderr, argv...)
	}
	argv := upgradeArgv(t, p.supportsSkipFlag)
	code, err := runChild(argv...)
	if errors.Is(err, proc.ErrNotFound) && len(t.Update) > 0 && t.brewManaged() {
		if lcode, lerr := runChild(brewBinary, "link", t.Name); lerr != nil {
			fmt.Fprintf(stderr, "shll update: %s: brew link failed: %v\n", t.Name, lerr)
		} else if lcode != 0 {
			fmt.Fprintf(stderr, "shll update: %s: brew link exited %d\n", t.Name, lcode)
		} else {
			fmt.Fprintf(stdout, relinkNoteFmt+"\n", t.Name)
			code, err = runChild(argv...)
		}
	}
	// ctx.Err() guard: a canceled/deadline-exceeded context reports the RUN's
	// failure, not the tool's — a fallback there would print a misleading note
	// and attempt a brew upgrade doomed by the same dead ctx. The fallback is
	// brew-managed-only: a delegated (non-brew) tool has no formula to upgrade,
	// so its delegation failure is surfaced as-is (no fallbackNote, no brew call).
	if (err != nil || code != 0) && len(t.Update) > 0 && t.brewManaged() && ctx.Err() == nil {
		detail := fmt.Sprintf("exit code %d", code)
		if err != nil {
			detail = err.Error()
		}
		fmt.Fprintf(stdout, fallbackNoteFmt+"\n", t.Name, detail, t.Formula)
		code, err = runChild(brewBinary, "upgrade", t.Formula)
	}
	return code, err
}

// upgradeArgv returns the exact argv `shll update` would run for an installed roster
// tool, per the same dispatch upgradeTool uses:
//   - delegated (non-brew) tool → its delegated Update argv verbatim
//     (e.g. `rk desktop update`) — no flag probe, no brew fallback
//   - has Update argv + supports the flag → `<tool> update --skip-brew-update`
//   - has Update argv, no flag (version skew) → `<tool> update`
//   - no Update argv (hypothetical future brew tool) → `brew upgrade <formula>`
//
// It is the single source of truth shared by the live upgrade (upgradeTool) and the
// dry-run preview, so the preview can never drift from what the run would do.
func upgradeArgv(t Tool, supportsSkipFlag bool) []string {
	if len(t.Update) == 0 {
		return []string{brewBinary, "upgrade", t.Formula}
	}
	// Copy the shared, read-only Update argv into a fresh slice before optionally
	// appending the flag — never mutate the roster's backing array (same
	// slice-aliasing guard as appendArg). For a delegated tool this copy IS the
	// whole argv — supportsSkipFlag is never probed for it (probeRoster), so the
	// flag is never appended to a non-brew update.
	argv := make([]string, len(t.Update))
	copy(argv, t.Update)
	if supportsSkipFlag {
		argv = appendArg(argv, skipBrewUpdateFlag)
	}
	return argv
}

// argvString joins a command argv into a single display string for the dry-run
// preview (e.g. {"wt","update","--skip-brew-update"} → "wt update --skip-brew-update").
// Presentation-only: the real run passes the argv slice to proc, never this string.
func argvString(argv ...string) string {
	return strings.Join(argv, " ")
}

// appendArg returns base with extra appended, without ever mutating base's
// backing array. The roster's Update argvs are shared, read-only slices; a naive
// append could write into the shared backing array when spare capacity exists, so
// we always allocate a fresh slice.
func appendArg(base []string, extra string) []string {
	out := make([]string, len(base), len(base)+1)
	copy(out, base)
	return append(out, extra)
}

// Digest tail literals — named per code-quality.md (no magic strings). The
// digest indent mirrors the tool nesting the user agreed to in the intake's
// sample output; release blocks render unindented via the shared renderReleases
// helper (the same format `shll changelog` uses).
const (
	digestHeader     = "What changed:"
	digestToolIndent = "  "
)

// printUpdateDigest renders install and upgrade entries in action order. Fetch
// release notes only for known version ranges and reuse the changelog renderer.
func printUpdateDigest(ctx context.Context, w io.Writer, changes []versionChange, color bool) {
	if len(changes) == 0 {
		return
	}

	var reqs []changelog.RangeReq
	for _, change := range changes {
		if change.old != "" {
			reqs = append(reqs, changelog.RangeReq{Tool: change.tool, Repo: change.repo, Old: change.old, New: change.new})
		}
	}
	results := changelog.FetchAll(ctx, reqs)

	arr := arrow(color)
	fmt.Fprintln(w)
	fmt.Fprintln(w, digestHeader)
	for i, change := range changes {
		if i > 0 {
			fmt.Fprintln(w)
		}
		if change.old == "" {
			fmt.Fprintln(w, bold(color, fmt.Sprintf("%s%s installed %s", digestToolIndent, change.tool, change.new)))
			continue
		}
		res := results[0]
		results = results[1:]
		if res.Unavailable || len(res.Releases) == 0 {
			// Degrade: a fetch failure OR a tag-scheme mismatch that left zero
			// matching releases → point at the compare URL, no body lines. The
			// whole transition-plus-fallback line is a bold anchor like the
			// available branch.
			fmt.Fprintln(w, bold(color, fmt.Sprintf("%s%s %s %s %s %s see %s",
				digestToolIndent, res.Tool, res.Old, arr, res.New, dash(color), changelog.CompareURL(res.Repo, res.Old, res.New))))
			continue
		}
		n := len(res.Releases)
		// The per-tool transition line CARRIES the tool name (unlike `shll
		// changelog`, whose tool name lives in the printToolHeader above the body).
		fmt.Fprintln(w, bold(color, fmt.Sprintf("%s%s %s %s %s (%d release%s)",
			digestToolIndent, res.Tool, res.Old, arr, res.New, n, plural(n))))
		// Full release notes inline, in the shared `shll changelog` format.
		renderReleases(w, res, color)
	}
}
