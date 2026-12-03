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

const shllDependencyTrustWarning = "shll update: could not trust shll's formula dependencies (continuing)"
const shllDependencyTrustPreviewNote = "Note: shll's formula dependencies could not be read. Dependency trust will be resolved at run time."

// noToolsInstalledMsg is the nothing-to-do message for `shll update` (no roster tool
// installed AND shll itself not brew-installed). Shared by the normal short-circuit and
// the dry-run empty case so both read identically. Named per code-quality.md.
const noToolsInstalledMsg = "No shll tools installed."

// updatePreviewSkillRefreshFmt is the dry-run preview line for the conditional
// end-of-run agent-skill refresh (printed only when a placement exists, mirroring
// the live run's guard). The %s carries the exact refresh argv from refreshArgv
// (`shll setup agent --yes`), so the preview can never drift from the live run
// (an inaccurate preview is worse than none). Named per code-quality.md.
const updatePreviewSkillRefreshFmt = "Then: %s (refresh placed agent skills)"

// updateYesUsage is the cobra usage string for --yes/-y on `shll update`. The flag
// is registered but never read: the end-of-run `shll setup agent` refresh always
// forwards --yes, and nothing else about an update prompts. It stays accepted so
// callers that pass it (HexoKit's dashboard update button) keep working.
const updateYesUsage = "accepted for compatibility; has no effect (the end-of-run shll setup agent refresh always forwards --yes)"

func newUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update [tool...]",
		Short: "brew update + per-tool update for shll and every installed shll tool",
		Long: `Update shll itself and every installed shll tool.

shll update runs ` + "`brew update --quiet`" + ` once. When upgrading a brew-managed
shll, it establishes trust for shll before reading its refreshed formula. It then
records any missing trust for its tap dependencies before running ` + "`brew upgrade sahil87/tap/shll`" + `.
It then delegates to each installed roster
tool's own ` + "`update`" + ` subcommand (with ` + "`--skip-brew-update`" + ` when the tool
advertises it) so each tool's post-upgrade side effects (e.g. rk's daemon restart)
are preserved. rk-desktop is not a brew formula — it delegates to ` + "`rk desktop update`" + `
(and is skipped when ` + "`rk`" + ` is absent or the platform is unsupported). A
brew-managed roster tool that exposes no ` + "`update`" + ` is upgraded via
` + "`brew upgrade sahil87/tap/<formula>`" + ` instead. Uninstalled tools (including shll
itself, e.g. on a ` + "`go install`" + ` dev build) are skipped silently. Brew and per-tool
progress output streams directly to your terminal. If a step goes quiet for 30s
(typically a slow or stalled download inside brew), shll prints a still-waiting
line to stderr and keeps waiting, backing off between repeats; it never imposes
a deadline on brew.

When agent skills were previously placed via ` + "`shll setup agent`" + `, the run ends by
re-running ` + "`shll setup agent --yes`" + ` so the placed skills track the freshly upgraded
binaries (best-effort; skipped entirely when no placement exists). ` + "`--yes`" + ` is always
forwarded through that refresh into the hexokit delegation, so its confirmation
prompt never fires — nothing about an update prompts. ` + "`--yes`" + ` (or ` + "`-y`" + `) on
` + "`shll update`" + ` itself is still accepted for compatibility and has no effect.

With no arguments, shll update processes the whole roster as above. Pass one or
more tool names to update only that subset (valid targets: shll, hexokit,
rk-desktop, fab-kit, gig, wt, idea, tu, hop; the legacy aliases ` + "`rk`" + ` and ` + "`run-kit`" + ` resolve to
hexokit) — e.g. ` + "`shll update shll`" + ` to bump only shll itself, or
` + "`shll update hop wt`" + ` for a pair. The subset is always processed in roster order
regardless of the order given. An unknown name, or a named tool that is not
installed, is a hard error (a named tool, unlike the whole-roster sweep, is not
silently skipped).`,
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

// probeResult is the per-roster-tool outcome of the read-only capability probes.
// Indexed by roster position so results stay in roster order regardless of the
// order the concurrent probes complete in.
type probeResult struct {
	// installed reports whether the tool's formula is brew-installed.
	installed bool
	// supportsSkipFlag reports whether the tool's `update --help` advertises
	// the `--skip-brew-update` flag. Only meaningful when installed and the tool
	// has a non-empty Update argv.
	supportsSkipFlag bool
	// beforeVersion is the tool's installed version, captured from the SAME
	// `brew list --formula --versions` read the install probe runs (never from
	// streamed foreground output — code-quality.md). "" when not installed or the
	// version could not be parsed. Feeds the post-upgrade "What changed:" digest.
	beforeVersion string
}

// runUpdate is the implementation seam for `shll update`. Extracted from the
// cobra factory so update_test.go can drive it directly with bytes.Buffer
// writers and a fake proc.Runner. When dryRun is set, the read-only probes still
// run and the planned commands are previewed without refreshing metadata,
// writing trust, or upgrading tools.
//
// args are the positional tool-name targets. Empty args = the whole-roster run
// (unchanged behavior). One or more args restrict the run to that validated
// subset (valid targets: the Roster names plus shll itself). An unknown name is a
// hard error reported before any work; a named-but-not-installed target is an
// error too (distinct from the whole-roster graceful skip — explicitly naming a
// tool means the user expects it present).
//
// env resolves $HOME for the agent-skill placement probe (the conditional
// end-of-run refresh) — injected so tests never touch the real ~. Production
// passes os.Getenv.
//
// Nothing here prompts: the per-tool delegated updates and the shll self-upgrade
// are prompt-free by the update standard, and the end-of-run refresh always runs
// `shll setup agent --yes`. `shll update --yes` is therefore accepted but inert,
// and this seam takes no yes parameter.
func runUpdate(ctx context.Context, env func(string) string, stdout, stderr io.Writer, dryRun bool, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}

	// Resolve the subset UP FRONT — before hasBrew, the status line, and any
	// probe — so an unknown target fails loudly with no brew/network side effect.
	// shll itself is a valid `update` target (the motivating
	// `shll update shll` case). Empty args yields an empty selection and the
	// subset==false path below keeps the whole-roster behavior.
	subset := len(args) > 0
	selected, selfSelected, aliased, err := resolveTargets(args)
	if err != nil {
		fmt.Fprintf(stderr, "shll update: %v\n", err)
		return errSilent
	}

	if !hasBrew(ctx) {
		fmt.Fprintln(stderr, brewMissingHint)
		return errSilent
	}

	// Legacy-alias notice: when the user named a retired token (e.g. `rk`), tell
	// them its canonical name once. Printed to stdout (not stderr) — it is a
	// friendly note, not an error — before the status line so it leads the output.
	printAliasNotices(stdout, aliased)

	// Instant first byte: tell the user we're working before the probe phase.
	// Printed unconditionally — before the nothing-to-do short-circuit — so the
	// empty case reads "Checking…\nNo shll tools installed.".
	fmt.Fprintln(stdout, updateStatusLine)

	// Concurrent read-only capability probes across the roster. These take no
	// brew write lock, so they are safe to run in parallel — the explicit
	// carve-out to the "sequential, not parallel" decision, which governs
	// upgrades only. Their stdout is captured by proc.Run (not foregrounded);
	// proc.Run's TransportCapture still streams stderr to the terminal, but the
	// probes run here (`brew list --versions` and `<tool> update --help`, only
	// for installed tools that have an Update argv) write their meaningful output
	// to stdout and are silent on stderr in the normal case, so concurrent stderr
	// interleaving is a rare, cosmetic edge rather than a correctness concern.
	// Results are indexed by roster position so they stay in roster order
	// regardless of completion order (the upgrade loop below relies on roster
	// ordering). Concurrency lives here in the caller; every subprocess call still
	// routes through internal/proc (Constitution I).
	probes := probeRoster(ctx)

	// Self-upgrade only when shll was installed via brew. A `go install` or
	// local-build shll is not brew-managed and brew upgrade would error. For a
	// subset run, shll is acted on only when it was explicitly named. ONE
	// probeInstalledVersion read yields both the install fact AND shll's
	// pre-upgrade formula version (beforeShll) — the same single-read pattern
	// probeTool uses for roster tools, collapsing the former isInstalled +
	// separate installedVersion pair into one brew call.
	shllInstalled, beforeShll := probeInstalledVersion(ctx, shllFormula)
	shllSelfInstalled := shllInstalled
	if subset {
		shllSelfInstalled = selfSelected && shllInstalled
	}

	// Apply the subset to the probe results: a subset run acts on the named tools
	// only. First enforce the named-but-not-installed error, THEN mark every
	// non-selected roster tool as not-installed so the existing
	// total/upgrade-loop/dry-run/tail code paths operate on the subset with no
	// structural change (they all key off probes[i].installed). The whole-roster
	// run leaves probes untouched.
	if subset {
		want := make(map[string]bool, len(selected))
		for _, t := range selected {
			want[t.Name] = true
		}

		// Named-but-not-installed is an error (distinct from the whole-roster
		// graceful skip): explicitly naming a tool means the user expects it
		// present, so its absence is surfaced rather than silently skipped. Probe
		// results for selected tools still carry their true install status (only
		// non-selected tools get zeroed, below). Check every selected target (incl.
		// shll-self) before any brew write, and report all missing targets at once
		// in roster order for a better one-shot fix.
		var missingNamed []string
		if selfSelected && !shllInstalled {
			missingNamed = append(missingNamed, shllTargetToken)
		}
		for i, t := range Roster {
			if want[t.Name] && !probes[i].installed {
				missingNamed = append(missingNamed, t.Name)
			}
		}
		if len(missingNamed) > 0 {
			for _, name := range missingNamed {
				fmt.Fprintf(stderr, "shll update: %s: not installed\n", name)
			}
			return errSilent
		}

		for i := range Roster {
			if !want[Roster[i].Name] {
				probes[i].installed = false
			}
		}
	}

	// Count the selected, installed tools once for both preview and progress.
	total := 0
	if shllSelfInstalled {
		total++
	}
	for _, p := range probes {
		if p.installed {
			total++
		}
	}

	if total == 0 {
		fmt.Fprintln(stdout, noToolsInstalledMsg)
		return nil
	}

	// Dry-run: probes have run (they are reads); now preview the exact commands
	// the real run WOULD execute and exit 0 with NO write. The preview lists only
	// actionable tools — shll (self) first when brew-installed, then each installed
	// roster tool in roster order — using the same argv upgradeTool would build.
	// Critically, NO `brew update --quiet`, NO `brew upgrade`, NO `<tool> update`
	// is invoked below this point in dry-run.
	if dryRun {
		var rows []previewRow
		depsAvailable := true
		if shllSelfInstalled {
			rows, depsAvailable = previewShllFormulaTrust(ctx)
			rows = append(rows, previewRow{label: shllSelfLabel, cmd: argvString(brewBinary, "upgrade", shllFormula)})
		}
		for i, t := range Roster {
			if !probes[i].installed {
				continue
			}
			rows = append(rows, previewRow{label: t.Name, cmd: argvString(upgradeArgv(t, probes[i].supportsSkipFlag)...)})
		}
		printUpdatePreview(stdout, rows, total)
		if !depsAvailable {
			fmt.Fprintln(stdout, shllDependencyTrustPreviewNote)
		}
		// The real run ends with the conditional agent-skill refresh; preview it
		// under the same placement guard so the dry-run mirrors the live path
		// (principle №5 — an inaccurate preview is worse than none). Kept out of
		// the tool rows: the header counts tools, and the refresh is not one.
		if placed, _ := agentSkillPlacementState(env); placed {
			fmt.Fprintf(stdout, updatePreviewSkillRefreshFmt+"\n", argvString(refreshArgv()...))
		}
		return nil
	}

	// Wall-clock start for the run-duration suffix in the summary tail. Captured
	// from the injectable nowFunc seam (clock.go) so tests pin it deterministically.
	// Taken after the short-circuit/dry-run returns so it measures only the
	// write-phase the tail summarizes.
	start := nowFunc()

	// OSC 9;4 terminal progress (progress.go), on stderr so the invisible control
	// channel never lands in piped stdout. Constructed only once the write phase
	// begins — the dry-run/short-circuit/pre-write error paths above emit nothing —
	// and removed via defer so EVERY post-construction exit (the brew-update
	// failure return, success, a panic) clears the terminal's progress state.
	// Indeterminate covers the run-wide brew refresh; the per-tool loop below
	// switches to determinate roster-position progress.
	progress := newProgressReporter(stderr, env)
	defer progress.remove()
	progress.indeterminate()

	// runChild runs one write-phase child (brew update/upgrade, delegated
	// <tool> update) via the shared streamed-tail helper (null stdin, live
	// tee — see runStreamedChild). The end-of-run agent-skill refresh is not
	// one of these: it stays on RunForeground (inherited stdio). It always
	// runs with --yes, so it never asks for confirmation either.
	runChild := func(argv ...string) (int, error) {
		return runStreamedChild(ctx, stdout, stderr, argv...)
	}

	// Refresh brew metadata once. Streamed live so users see progress. Because
	// each delegated `<tool> update --skip-brew-update` skips its own internal
	// brew update, this run-wide refresh happens exactly once.
	// RunStreamedTail returns (code, nil) when the subprocess exits non-zero
	// (it only sets err when exec itself fails before/after spawn), so we must
	// check both code != 0 and err != nil to treat any non-success as failure.
	if code, err := runChild(brewBinary, "update", "--quiet"); err != nil || code != 0 {
		if err != nil {
			fmt.Fprintf(stderr, "shll update: brew update failed: %v\n", err)
		} else {
			fmt.Fprintf(stderr, "shll update: brew update failed: exit code %d\n", code)
		}
		return errSilent
	}

	// Best-effort: failures are recorded and reflected in the exit code, but
	// never abort the loop — same policy for shll-self and every roster tool.
	anyFailed := false

	// Per-tool boundary framing. The color decision is computed once against the
	// stdout writer (a TTY+NO_COLOR check) and reused for every header and the
	// tail, so headers and tail stay on the same stream the foregrounded sub-tool
	// output is written to (stdout) and never to stderr. succeeded feeds the
	// summary tail; it counts by exit code only, mirroring the anyFailed facts.
	//
	// pos is the running 1-based position. shll (self) is the first header.
	color := colorEnabled(stdout)
	succeeded := 0
	pos := 0

	// updateHeader emits the per-tool header with a blank line before every header
	// EXCEPT the first (section spacing — make tool boundaries obvious).
	updateHeader := func(name string) {
		pos++
		if pos > 1 {
			fmt.Fprintln(stdout)
		}
		printToolHeader(stdout, name, pos, total, color)
		// Determinate progress: completed-so-far at each tool boundary. A failure
		// pulse (errorState at pos*100/total) lands on the same value this set
		// resumes at for the next tool, so the bar stays monotonic.
		progress.set((pos - 1) * 100 / total)
	}

	// bumps records the version transitions of tools that ACTUALLY changed
	// (before != after, both known) after a successful upgrade — the input to the
	// "What changed:" digest tail. Collected in roster order (shll first) so the
	// digest renders deterministically. Presentation-only: it never touches
	// anyFailed or the exit code.
	var bumps []versionBump

	// Self-upgrade shll first so subsequent operations in this run benefit from
	// the updated binary on disk (the running process keeps its mapped image,
	// but a follow-up invocation picks up the new binary). shll has no `update`
	// subcommand to call on itself, so this stays a direct brew upgrade.
	if shllSelfInstalled {
		updateHeader(shllSelfLabel)
		if !trustShllFormulaDependencies(ctx, stdout, stderr) {
			fmt.Fprintln(stderr, shllDependencyTrustWarning)
		}
		// shll's pre-upgrade formula version (beforeShll) was captured above by the
		// single probeInstalledVersion read — a captured brew read, not the running
		// process's ldflags version, so the digest reports the brew-formula
		// transition the upgrade performed.
		// The run already refreshed the tap (`brew update --quiet` above) and
		// trusted the dependencies of exactly that formula, so the upgrade must
		// not auto-update again and pick up a newer formula with untrusted
		// dependencies (brewNoAutoUpdateEnv).
		code, err := runStreamedChildEnv(ctx, stdout, stderr, []string{brewNoAutoUpdateEnv}, brewBinary, "upgrade", shllFormula)
		if err != nil {
			fmt.Fprintf(stderr, "shll update: shll: %v\n", err)
			anyFailed = true
			progress.errorState(pos * 100 / total)
		} else if code != 0 {
			anyFailed = true
			progress.errorState(pos * 100 / total)
		} else {
			succeeded++
			// Re-query the after-version and record a bump when it changed.
			if b, ok := makeBump(shllTargetToken, shllSelf.Repo, beforeShll, installedVersion(ctx, shllFormula)); ok {
				bumps = append(bumps, b)
			}
		}
	}

	// Sequentially upgrade each installed roster tool in roster order (Design
	// Decision #3 — brew lock + interleaved foreground output mean upgrades stay
	// serial). Per-tool dispatch (upgradeTool):
	//   - has Update argv + supports the flag → `<tool> update --skip-brew-update`
	//   - has Update argv but no flag (version skew) → `<tool> update` (no flag)
	//   - no Update argv (hypothetical future tool) → `brew upgrade <formula>`
	// A failure in one tool is surfaced but does not abort the run — best-effort
	// across the roster (Constitution V — Graceful Degradation). The overall exit
	// code reflects whether any failed.
	for i, t := range Roster {
		if !probes[i].installed {
			continue
		}
		updateHeader(t.Name)
		code, err := upgradeTool(ctx, stdout, stderr, t, probes[i])
		if err != nil {
			fmt.Fprintf(stderr, "shll update: %s: %v\n", t.Name, err)
			anyFailed = true
			progress.errorState(pos * 100 / total)
			continue
		}
		if code != 0 {
			anyFailed = true
			progress.errorState(pos * 100 / total)
			continue
		}
		succeeded++
		// Re-query the new version (a cheap captured read) and record a bump when
		// it actually changed from the pre-upgrade probe value. probeToolInstalledVersion
		// takes the brew read for brew-managed tools and the delegated Probe spec
		// otherwise, so rk-desktop's after-version comes from `rk desktop status`.
		if b, ok := makeBump(t.Name, t.Repo, probes[i].beforeVersion, toolAfterVersion(ctx, t)); ok {
			bumps = append(bumps, b)
		}
	}

	// Progress tail: the bar reads complete — error-colored when any tool failed —
	// while the refresh and digest below run; the deferred remove clears it at exit.
	if anyFailed {
		progress.errorState(100)
	} else {
		progress.set(100)
	}

	// End-of-run agent-skill refresh: when a prior `shll setup agent` placement
	// exists, re-run it as a subprocess so the placed skills track the freshly
	// upgraded binaries (the running process still holds the OLD embedded skill
	// content after a self-upgrade — only the new binary on PATH has the new
	// bytes). Runs AFTER the roster loop so the hexokit hook delegation inside
	// the refresh uses the just-upgraded hexokit. Placement-gated (no unsolicited
	// writes), best-effort (never changes the exit code), and idempotent — a
	// no-change run reports each path as "unchanged". Always `--yes`, so the
	// hexokit delegation inside it never stops the run on a confirmation.
	refreshPlacedAgentSkills(ctx, env, stdout, stderr)

	// Summary tail: one line by exit-code counts (Done — N of M / X succeeded,
	// Y failed) plus the wall-clock run duration. A blank line precedes it so the
	// final tool's streamed output is separated from the tail (same section-spacing
	// rule as the per-tool headers). Printed only after the per-tool loop ran (the
	// empty-case short-circuit returned earlier with no header and no tail).
	// Presentation only — it does not influence the exit code below.
	fmt.Fprintln(stdout)
	printSummaryTail(stdout, succeeded, total, nowFunc().Sub(start), color)

	// "What changed:" digest tail: for every tool whose version actually changed,
	// fetch its release range and print a bold per-tool transition line followed
	// by its full release notes inline (shared `shll changelog` format). When no tool bumped
	// (all up-to-date or all failed), NOTHING prints — the output is byte-identical
	// to before this change. The color decision computed once above is threaded in
	// so the digest ASCII-degrades its `→`/`—` glyphs on a non-TTY/NO_COLOR stream
	// (per-tool-output-separation spec). Presentation-only: it never influences
	// anyFailed or the exit code below.
	printUpdateDigest(ctx, stdout, bumps, color)

	if anyFailed {
		return errSilent
	}
	return nil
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

// versionBump is one tool whose version changed during a `shll update` run — the
// digest tail's unit. Repo is the GitHub slug (not always the tool name — rk's is
// run-kit) so the digest can fetch releases and build the compare URL.
type versionBump struct {
	tool string
	repo string
	old  string
	new  string
}

// makeBump builds a versionBump when both versions are known AND they differ.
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
func makeBump(tool, repo, old, new string) (versionBump, bool) {
	old = changelog.NormalizeVer(old)
	new = changelog.NormalizeVer(new)
	if old == "" || new == "" || old == new {
		return versionBump{}, false
	}
	return versionBump{tool: tool, repo: repo, old: old, new: new}, true
}

// probeRoster runs the read-only capability probes for every roster tool
// concurrently and returns the results indexed by roster position. Each probe
// determines whether the tool's formula is installed and, for installed tools
// that expose an `update` subcommand, whether that subcommand advertises
// `--skip-brew-update`. All subprocess calls route through internal/proc; only
// the dispatch is concurrent.
func probeRoster(ctx context.Context) []probeResult {
	results := make([]probeResult, len(Roster))
	var wg sync.WaitGroup
	for i, t := range Roster {
		wg.Add(1)
		go func(i int, t Tool) {
			defer wg.Done()
			results[i] = probeTool(ctx, t)
		}(i, t)
	}
	wg.Wait()
	return results
}

// probeTool performs the read-only capability probes for a single tool: install
// status, plus `--skip-brew-update` support for installed BREW-MANAGED tools
// that have an Update argv. The help probe is skipped for uninstalled tools,
// tools with no Update argv, and delegated (non-brew) tools — the flag exists
// to skip a tool's internal brew refresh, which a non-brew tool never runs.
func probeTool(ctx context.Context, t Tool) probeResult {
	// One probe read yields the install fact and the before-version (brew
	// `brew list --versions` for brew-managed tools, the delegated Probe spec
	// otherwise). The before-version is best-effort: "" means "unknown" and
	// suppresses only this tool's digest entry, never its upgrade.
	installed, before := probeToolInstalledVersion(ctx, t)
	if !installed {
		return probeResult{}
	}
	res := probeResult{installed: true, beforeVersion: before}
	if t.brewManaged() && len(t.Update) > 0 {
		res.supportsSkipFlag = toolSupportsSkipFlag(ctx, t)
	}
	return res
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
	// whole argv — supportsSkipFlag is never probed for it (probeTool), so the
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

// printUpdateDigest prints the "What changed:" tail after the summary line, one
// block per tool that ACTUALLY bumped (bumps already excludes no-change/unknown
// tools, so an empty slice prints nothing — preserving the pre-change output
// byte-for-byte). For each bumped tool it fetches the release range (concurrently)
// and prints an indented per-tool transition line followed by the tool's full
// release notes inline:
//
//	What changed:
//	  tu 0.6.2 → 0.6.4 (2 releases)
//
//	v0.6.4  fix: opencode session parsing
//	## What's Changed
//	* fix: parse sessions with missing usage blocks
//
//	v0.6.3  feat: daily usage rollups
//	...
//
// The release bodies are rendered IN-PROCESS from the data changelog.FetchAll
// already returns (never a subprocess to `shll changelog`) via the shared
// renderReleases helper, so the digest and `shll changelog` render releases in
// one format — including the changelogCapPerTool cap with its compare-URL cap
// notice on overflow — and cannot drift. The tool-name-bearing transition line is a
// navigational ANCHOR, so it is bold when color is enabled (bold, NOT bold-cyan
// — bold-cyan is reserved for the per-tool header). Displayed versions are the
// normalized (v-stripped) forms carried on the bump. On a non-color stream the
// `→`/`—`/`…` glyphs ASCII-degrade to `->`/`--`/`...` and no ANSI is emitted
// (color threaded in from runUpdate; per-tool-output-separation spec).
//
// A tool whose fetch is unavailable (or whose range holds zero matching releases)
// degrades to `{tool} {old} → {new} — see {compareURL}` (Constitution V; no
// bodies exist to inline). The digest is presentation-only — it NEVER changes the
// process exit code, and a fetch failure here is silent beyond the fallback line.
func printUpdateDigest(ctx context.Context, w io.Writer, bumps []versionBump, color bool) {
	if len(bumps) == 0 {
		return
	}

	reqs := make([]changelog.RangeReq, len(bumps))
	for i, b := range bumps {
		reqs[i] = changelog.RangeReq{Tool: b.tool, Repo: b.repo, Old: b.old, New: b.new}
	}
	results := changelog.FetchAll(ctx, reqs)

	arr := arrow(color)

	fmt.Fprintln(w)
	fmt.Fprintln(w, digestHeader)

	for i, res := range results {
		// Blank line between tool blocks (mirroring runChangelog's per-tool
		// separation) so tools are never separated more weakly than the releases
		// within one tool.
		if i > 0 {
			fmt.Fprintln(w)
		}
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
