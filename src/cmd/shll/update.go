package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

const updateStatusLine = "Checking installed shll tools…"

const skipBrewUpdateFlag = "--skip-brew-update"

const shllSelfLabel = "shll (self)"

const noToolsInstalledMsg = "No shll tools installed."

const updatePreviewSkillRefreshFmt = "Then: %s (" + agentRefreshPurpose + ")"

const (
	shllReexecEnv               = "SHLL_REEXEC"
	shllReexecVal               = "1"
	updateSelfReexecFmt         = "Updated shll %s -> %s — re-running with the new shll to finish updating..."
	updateSelfReexecInstallFmt  = "Installed shll %s — re-running with the new shll to finish updating..."
	updateSelfReexecFallbackMsg = "Action required: shll updated itself — re-run 'shll update' to complete the remaining updates."
	gigToolName                 = "gig"
	fabKitToolName              = "fab-kit"
)

var (
	reexecSelfFn = proc.ExecSelf
	osArgsFn     = func() []string { return os.Args }
	osEnvironFn  = os.Environ
)

const (
	updatePreviewShellSetupLine   = "Then: shll setup shell (persist shll/bin on PATH)"
	updateShellSetupAutoRunWarn   = "shll update: automatic shell setup failed (continuing)"
	updateShellSetupUnresolvedFmt = "shll update: cannot wire shell rc automatically ($SHELL=%q is unsupported; continuing)"
	updateShellSetupCorruptFmt    = "shll update: %s has a corrupted shll sentinel block (continuing)"
	updateExecShellReloadRcFmt    = "  %s exec $SHELL         # reload your shell so %s is on PATH (or: source %s)"
	updateExecShellReloadFmt      = "  %s exec $SHELL         # reload your shell so %s is on PATH"
	updateExportPathHintFmt       = "  %s export PATH=\"%s:$PATH\"   # add shll tools to PATH in your shell rc file, then: exec $SHELL"
	updateShellSetupCmdNudgeFmt   = "  %s %s setup shell      # wire %s into your rc file, then: exec $SHELL"
)

const updateYesUsage = "accepted for compatibility; has no effect (the end-of-run shll setup agent refresh always forwards --yes)"

const (
	setupFlag      = "setup"
	setupFlagUsage = "run full post-install shell and agent setup after updating (used by the curl|sh installer)"
)

const (
	dryRunFlag      = "dry-run"
	dryRunFlagUsage = "preview what would run, without making any changes"
)

type updateOptions struct {
	dryRun       bool
	setup        bool
	noShellSetup bool
	noAgentSetup bool
	allowMajor   bool
}

func newUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update [tool...]",
		Short: "Install missing roster tools and upgrade the toolkit",
		Long: `Install missing roster tools and upgrade the toolkit.

shll update resolves the latest GitHub Releases in parallel via GitHub
/releases/latest redirects (no API quota), verifies SHA256 digests against
checksums.txt (fail closed), and atomically swaps binaries under
` + "`${XDG_DATA_HOME:-$HOME/.local/share}/shll/`" + ` with zero Homebrew or sudo required.

With no arguments the command processes shll itself, the whole roster, and
installs or upgrades custom ` + "`shllai/tmux`" + ` alongside the roster. Pass one or more targets
to scope the run. Valid targets are ` + validTargets() + `.
The legacy names rk and run-kit resolve to hexokit. Unknown targets fail before
any work.

When updating HexoKit across a major version boundary or installing managed
tmux >= 3.8 while live < 3.8 tmux servers are running, shll refuses without
modifying any binary unless ` + "`--allow-major`" + ` is passed. With ` + "`--allow-major`" + `, shll
saves a best-effort mux snapshot, swaps binaries, and cycles < 3.8 tmux servers
detached so the daemon restarts cleanly on tmux >= 3.8.

After swapping hexokit, shll invokes its post-swap hook (` + "`hexokit update --post-swap`" + `
or ` + "`hexokit daemon restart --if-running`" + ` fallback). When legacy Homebrew tap
formulas (` + "`sahil87/tap/*`" + `) are present alongside direct installs, shll cleans them
up best-effort with ` + "`brew uninstall --ignore-dependencies`" + `, runs shell setup
automatically (unless ` + "`--no-shell-setup`" + ` is passed) so ` + "`shll/bin`" + ` is persisted
on ` + "`PATH`" + ` ahead of ` + "`eval \"$(shll shell-init ...)\"`" + `, and prints a shell-reload hint.

rk-desktop delegates to ` + "`rk desktop install`" + ` or ` + "`rk desktop update`" + ` and is skipped
cleanly with a note when unsupported or on headless Linux hosts.

When agent skills were previously placed, shll runs ` + "`shll setup agent --yes`" + ` at
the end to refresh them (or pass ` + "`--setup`" + ` to run full shell + agent setup).
Update runs unattended. The --yes and -y flags are accepted for compatibility.

  shll update
  shll update --allow-major
  shll update gig wt
  shll update shll
  shll update --dry-run`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
			setup, _ := cmd.Flags().GetBool(setupFlag)
			noShellSetup, _ := cmd.Flags().GetBool(noShellSetupFlag)
			noAgentSetup, _ := cmd.Flags().GetBool(noAgentSetupFlag)
			allowMajor, _ := cmd.Flags().GetBool(allowMajorFlag)
			return runUpdateWithOptions(cmd.Context(), os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr(), updateOptions{
				dryRun:       dryRun,
				setup:        setup,
				noShellSetup: noShellSetup,
				noAgentSetup: noAgentSetup,
				allowMajor:   allowMajor,
			}, args)
		},
	}
	cmd.Flags().Bool(dryRunFlag, false, dryRunFlagUsage)
	cmd.Flags().BoolP(yesFlag, yesFlagShorthand, false, updateYesUsage)
	cmd.Flags().Bool(setupFlag, false, setupFlagUsage)
	cmd.Flags().Bool(noShellSetupFlag, false, noShellSetupFlagUsage)
	cmd.Flags().Bool(noAgentSetupFlag, false, noAgentSetupFlagUsage)
	cmd.Flags().Bool(allowMajorFlag, false, allowMajorFlagUsage)
	return cmd
}

type updateDirectTarget struct {
	tool       Tool
	spec       releases.ToolSpec
	label      string
	formula    string
	beforeVer  string
	hasDirect  bool
	fromBrew   bool
	isSelf     bool
	isTmux     bool
	resolved   releases.ResolvedRelease
	resolveErr error
	needsSwap  bool
}

// runUpdate is the default-options implementation seam preserved for existing callers/tests.
func runUpdate(ctx context.Context, env func(string) string, stdout, stderr io.Writer, dryRun bool, args []string) error {
	return runUpdateWithOptions(ctx, env, stdout, stderr, updateOptions{dryRun: dryRun}, args)
}

func runUpdateWithOptions(ctx context.Context, env func(string) string, stdout, stderr io.Writer, opts updateOptions, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}

	selected, selfSelected, aliased, err := resolveTargets(args)
	if err != nil {
		fmt.Fprintf(stderr, "shll update: %v\n", err)
		return errSilent
	}

	home, err := releases.ManagedHomeWithEnv(env)
	if err != nil {
		fmt.Fprintf(stderr, "shll update: %v\n", err)
		return errSilent
	}

	reexeced := env(shllReexecEnv) == shllReexecVal

	printAliasNotices(stdout, aliased)
	fmt.Fprintln(stdout, updateStatusLine)

	wholeRoster := len(args) == 0
	if wholeRoster {
		selected = Roster
	}

	hasLegacyTap := hasLegacyBrewTap(ctx)
	var directCandidates []updateDirectTarget
	var delegatedTargets []Tool
	hexokitInDirect := false

	if wholeRoster || selfSelected {
		before, hasDirect, fromBrew := directOrLegacyBeforeVersion(ctx, home, hasLegacyTap, shllSelf, shllFormula, true)
		directCandidates = append(directCandidates, updateDirectTarget{
			tool:      shllSelf,
			spec:      shllSelf.releaseSpec(),
			label:     shllSelfLabel,
			formula:   shllFormula,
			beforeVer: before,
			hasDirect: hasDirect,
			fromBrew:  fromBrew,
			isSelf:    true,
		})
	}

	if wholeRoster {
		tmuxSt := probeTmuxStatus(ctx, home)
		directCandidates = append(directCandidates, updateDirectTarget{
			tool:      Tool{Name: releases.TmuxBinaryName, Repo: releases.TmuxRepo},
			spec:      releases.TmuxSpec(),
			label:     releases.TmuxBinaryName,
			beforeVer: tmuxSt.ManagedVersion,
			hasDirect: tmuxSt.Managed,
			isTmux:    true,
		})
	}

	for _, t := range selected {
		if t.directManaged() {
			if t.Name == hexokitToolName {
				hexokitInDirect = true
			}
			before, hasDirect, fromBrew := directOrLegacyBeforeVersion(ctx, home, hasLegacyTap, t, t.Formula, false)
			directCandidates = append(directCandidates, updateDirectTarget{
				tool:      t,
				spec:      t.releaseSpec(),
				label:     t.Name,
				formula:   t.Formula,
				beforeVer: before,
				hasDirect: hasDirect,
				fromBrew:  fromBrew,
			})
		} else {
			delegatedTargets = append(delegatedTargets, t)
		}
	}

	resolveSpecs := make([]releases.ToolSpec, len(directCandidates))
	for i, c := range directCandidates {
		resolveSpecs[i] = c.spec
	}
	resolvedList := releases.ResolveAll(ctx, resolveSpecs)

	var swaps []updateDirectTarget
	var resolveFailures []updateDirectTarget
	hexokitMajorCrossing := false
	hexokitLatestVer := ""
	hasTmuxCandidate := wholeRoster
	for i := range directCandidates {
		c := &directCandidates[i]
		c.resolved = resolvedList[i].Resolved
		c.resolveErr = resolvedList[i].Err
		if c.resolveErr != nil {
			resolveFailures = append(resolveFailures, *c)
			continue
		}
		if c.tool.Name == hexokitToolName && c.beforeVer != "" && isMajorIncrease(c.beforeVer, c.resolved.Version) {
			hexokitMajorCrossing = true
			hexokitLatestVer = c.resolved.Version
		}
		if c.isTmux {
			if !c.hasDirect || releases.CompareTmuxVersion(c.resolved.Version, c.beforeVer) > 0 {
				c.needsSwap = true
				swaps = append(swaps, *c)
			}
		} else if !c.hasDirect || changelog.CompareVer(c.resolved.Version, c.beforeVer) > 0 {
			c.needsSwap = true
			swaps = append(swaps, *c)
		}
	}

	// When shll itself needs updating and this invocation has not already
	// re-exec'd, swap only shll first and replace the running process with the
	// new binary before evaluating --allow-major or touching any other target.
	if !opts.dryRun && !reexeced {
		if selfSwap, ok := findSelfSwap(swaps); ok {
			return swapSelfAndReexec(ctx, home, selfSwap, stdout, stderr)
		}
	}

	// Targeted `shll update hexokit` crossing a major boundary also ensures
	// managed shllai/tmux is installed and up to date.
	if hexokitMajorCrossing && !hasTmuxCandidate {
		tmuxSt := probeTmuxStatus(ctx, home)
		tmuxCand := updateDirectTarget{
			tool:      Tool{Name: releases.TmuxBinaryName, Repo: releases.TmuxRepo},
			spec:      releases.TmuxSpec(),
			label:     releases.TmuxBinaryName,
			beforeVer: tmuxSt.ManagedVersion,
			hasDirect: tmuxSt.Managed,
			isTmux:    true,
		}
		rel, relErr := releases.ResolveRelease(ctx, tmuxCand.spec)
		if relErr != nil {
			tmuxCand.resolveErr = relErr
			resolveFailures = append(resolveFailures, tmuxCand)
			directCandidates = append(directCandidates, tmuxCand)
		} else {
			tmuxCand.resolved = rel
			if !tmuxCand.hasDirect || releases.CompareTmuxVersion(rel.Version, tmuxCand.beforeVer) > 0 {
				tmuxCand.needsSwap = true
				swaps = append(swaps, tmuxCand)
			}
			directCandidates = append(directCandidates, tmuxCand)
		}
	}

	tmuxInSwaps := false
	for _, sw := range swaps {
		if sw.isTmux {
			tmuxInSwaps = true
			break
		}
	}
	var oldTmuxServers []string
	if hexokitMajorCrossing || tmuxInSwaps {
		oldTmuxServers = probeLiveOldTmuxServersFn(ctx, env)
	}
	majorGuardTriggered := hexokitMajorCrossing || (tmuxInSwaps && len(oldTmuxServers) > 0)

	var actionableDelegated []Tool
	var skipNotes []string
	for _, t := range delegatedTargets {
		probe := delegatedInstallStateForHome(ctx, home, t)
		switch probe.state {
		case installAbsent, installPresent:
			actionableDelegated = append(actionableDelegated, t)
		case installUnprobed:
			if hexokitInDirect {
				actionableDelegated = append(actionableDelegated, t)
			} else {
				skipNotes = append(skipNotes, probe.note)
			}
		case installRefused:
			skipNotes = append(skipNotes, probe.note)
		}
	}

	for _, note := range skipNotes {
		fmt.Fprintln(stdout, note)
	}

	var legacyCleanups []string
	if hasLegacyTap {
		for _, c := range directCandidates {
			if c.formula == "" || (!c.hasDirect && !c.needsSwap) {
				continue
			}
			if installed, _ := probeInstalledVersion(ctx, c.formula); installed {
				legacyCleanups = append(legacyCleanups, c.formula)
			}
		}
	}

	if opts.dryRun {
		previewDirectUpdate(ctx, env, stdout, stderr, swaps, resolveFailures, actionableDelegated, legacyCleanups, home, opts)
		if majorGuardTriggered && !opts.allowMajor {
			fmt.Fprintln(stdout, majorDryRunNote)
		}
		if len(resolveFailures) > 0 {
			return errSilent
		}
		return nil
	}

	if majorGuardTriggered && !opts.allowMajor {
		if hexokitMajorCrossing {
			fmt.Fprintf(stderr, majorRefusalHexokitFmt+"\n", changelog.NormalizeVer(hexokitLatestVer))
		} else {
			fmt.Fprintf(stderr, majorRefusalTmuxFmt+"\n", strings.Join(oldTmuxServers, ", "))
		}
		return errSilent
	}

	total := len(resolveFailures) + len(swaps) + len(actionableDelegated)
	if total == 0 && len(legacyCleanups) == 0 {
		color := colorEnabled(stdout)
		if opts.setup {
			runPostInstallSetup(ctx, env, stdout, stderr, color, opts.noShellSetup, opts.noAgentSetup)
		} else {
			nextSteps := ensureUpdateShellWiring(env, home, stdout, stderr, color, opts, false, reexeced)
			if reexeced {
				refreshPlacedAgentSkills(ctx, env, stdout, stderr)
			}
			printUpdateNextSteps(stdout, nextSteps)
		}
		return nil
	}

	if majorGuardTriggered && opts.allowMajor && len(oldTmuxServers) > 0 {
		snapshotHexokitBeforeCycle(ctx, home, stdout, stderr)
	}

	start := nowFunc()
	progress := newProgressReporter(stderr, env)
	defer progress.remove()
	progress.indeterminate()

	color := colorEnabled(stdout)
	succeeded := 0
	anyFailed := false
	pos := 0

	for _, rf := range resolveFailures {
		pos++
		if pos > 1 {
			fmt.Fprintln(stdout)
		}
		printToolHeader(stdout, rf.label, pos, total, color)
		fmt.Fprintf(stderr, "shll update: %s: %v\n", rf.label, rf.resolveErr)
		anyFailed = true
		progress.errorState(pos * 100 / max(total, 1))
	}

	var changes []versionChange
	hexokitSwapped := false
	tmuxSwapFailed := false
	swappedFromBrew := false
	selfFirstDirect := false
	agentToolSwapped := reexeced
	deferCycleHook := len(oldTmuxServers) > 0 && opts.allowMajor
	if len(swaps) > 0 {
		reqs := make([]releases.InstallRequest, len(swaps))
		for i, sw := range swaps {
			reqs[i] = releases.InstallRequest{Spec: sw.spec, Resolved: sw.resolved}
		}

		completed := len(resolveFailures)
		var progMu sync.Mutex
		results := releases.InstallAll(ctx, home, reqs, func(ev releases.InstallEvent) {
			if ev.Stage != "installed" && ev.Stage != "failed" {
				return
			}
			progMu.Lock()
			completed++
			pct := completed * 100 / max(total, 1)
			if ev.Stage == "failed" {
				progress.errorState(pct)
			} else {
				progress.set(pct)
			}
			progMu.Unlock()
		})

		for i, res := range results {
			sw := swaps[i]
			pos++
			if pos > 1 {
				fmt.Fprintln(stdout)
			}
			printToolHeader(stdout, sw.label, pos, total, color)
			if res.Err != nil {
				anyFailed = true
				if sw.isTmux {
					tmuxSwapFailed = true
				}
				fmt.Fprintf(stderr, "shll update: %s: %v\n", sw.label, res.Err)
				continue
			}
			succeeded++
			action := "updated"
			if sw.beforeVer == "" {
				action = "installed"
			}
			fmt.Fprintf(stdout, "%s %s %s\n", action, sw.label, res.Version)

			if !sw.isTmux {
				if bump, changed := makeBump(sw.tool.Name, sw.tool.Repo, sw.beforeVer, res.Version); changed {
					changes = append(changes, bump)
				} else if sw.beforeVer == "" {
					if v := changelog.NormalizeVer(res.Version); v != "" {
						changes = append(changes, versionChange{tool: sw.tool.Name, new: v})
					}
				}
			}

			if sw.fromBrew {
				swappedFromBrew = true
			}
			if sw.isSelf && !sw.hasDirect {
				selfFirstDirect = true
			}
			if sw.tool.Name == hexokitToolName {
				hexokitSwapped = true
			}
			if isAgentRelevantTool(sw.tool.Name) {
				agentToolSwapped = true
			}
			if len(sw.tool.PostUpdate) > 0 && !(deferCycleHook && sw.tool.Name == hexokitToolName) {
				runPostUpdateHook(ctx, home, stdout, stderr, "shll update", sw.tool)
			}
		}
	}

	// Best-effort legacy Homebrew cleanup for every target now verified under <home>/libexec/.
	var uninstalledLegacy []string
	if hasLegacyTap {
		var verifiedFormulas []string
		for _, c := range directCandidates {
			if c.formula == "" {
				continue
			}
			if _, ok := releases.InstalledVersion(home, c.tool.Name, c.tool.primaryBinary()); ok {
				verifiedFormulas = append(verifiedFormulas, c.formula)
			}
		}
		uninstalledLegacy = cleanupLegacyBrewFormulas(ctx, home, stdout, stderr, "shll update", verifiedFormulas)
	}
	migratedFromBrew := swappedFromBrew || len(uninstalledLegacy) > 0

	for _, t := range actionableDelegated {
		probe := delegatedInstallStateForHome(ctx, home, t)
		if probe.state == installRefused || probe.state == installUnprobed {
			if pos > 0 {
				fmt.Fprintln(stdout)
			}
			fmt.Fprintln(stdout, probe.note)
			total--
			continue
		}
		pos++
		if pos > 1 {
			fmt.Fprintln(stdout)
		}
		printToolHeader(stdout, t.Name, pos, total, color)
		progress.set((pos - 1) * 100 / max(total, 1))

		var argv []string
		if probe.state == installAbsent {
			argv = resolveDelegatedArgv(home, t.Install)
		} else {
			argv = resolveDelegatedArgv(home, t.Update)
		}
		code, runErr := runStreamedChild(ctx, stdout, stderr, argv...)
		if runErr != nil {
			fmt.Fprintf(stderr, "shll update: %s: %v\n", t.Name, runErr)
		}
		if runErr != nil || code != 0 {
			anyFailed = true
			progress.errorState(pos * 100 / max(total, 1))
			continue
		}
		succeeded++

		afterVer := delegatedAfterVersion(ctx, home, t)
		if probe.state == installAbsent {
			if v := changelog.NormalizeVer(afterVer); v != "" {
				changes = append(changes, versionChange{tool: t.Name, new: v})
			}
		} else if bump, changed := makeBump(t.Name, t.Repo, probe.version, afterVer); changed {
			changes = append(changes, bump)
		}
	}

	if total > 0 {
		if anyFailed {
			progress.errorState(100)
		} else {
			progress.set(100)
		}
	}

	var nextSteps []string
	if opts.setup {
		wBefore := resolveWiringFact(env)
		runPostInstallSetup(ctx, env, stdout, stderr, color, opts.noShellSetup, opts.noAgentSetup)
		if wBefore.wired && (migratedFromBrew || selfFirstDirect || reexeced) && !pathContainsDir(env("PATH"), releases.BinDir(home)) {
			nextSteps = append(nextSteps, updateReloadStep(color, releases.BinDir(home), wBefore))
		}
	} else {
		nextSteps = ensureUpdateShellWiring(env, home, stdout, stderr, color, opts, migratedFromBrew, selfFirstDirect || reexeced)
		if agentToolSwapped || migratedFromBrew {
			refreshPlacedAgentSkills(ctx, env, stdout, stderr)
		}
	}

	if total > 0 {
		fmt.Fprintln(stdout)
		printSummaryTail(stdout, succeeded, total, nowFunc().Sub(start), color)
	}
	printUpdateDigest(ctx, stdout, changes, color)
	printUpdateNextSteps(stdout, nextSteps)

	if deferCycleHook && !tmuxSwapFailed {
		spawnDetachedTmuxCycle(home, oldTmuxServers, hexokitSwapped, stdout, stderr)
	}

	if anyFailed {
		return errSilent
	}
	return nil
}

func spawnDetachedTmuxCycle(home string, servers []string, hexokitSwapped bool, stdout, stderr io.Writer) {
	if len(servers) == 0 {
		return
	}
	selfExe := ""
	if home != "" {
		candidate := filepath.Join(releases.BinDir(home), shllSelf.Name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			selfExe = candidate
		}
	}
	if selfExe == "" {
		if exe, err := osExecutableFn(); err == nil {
			selfExe = exe
		}
	}
	if selfExe == "" {
		selfExe = shllSelf.Name
	}

	hkBin := resolveHexokitBinary(home)
	args := cycleTmuxArgs(cycleTmuxOpts{
		home:          home,
		servers:       servers,
		restartDaemon: hkBin != "",
		hexokit:       hkBin,
		runPostSwap:   hexokitSwapped,
		delay:         cycleTmuxDefaultDelay,
	})
	if err := startDetachedFn(selfExe, args...); err != nil {
		fmt.Fprintf(stderr, "shll update: could not spawn detached tmux cycle helper: %v\n", err)
		return
	}
	fmt.Fprintf(stdout, detachedCycleNoteFmt+"\n", strings.Join(servers, ", "))
}

func directOrLegacyBeforeVersion(ctx context.Context, home string, hasLegacyTap bool, t Tool, formula string, isSelf bool) (before string, hasDirect, fromBrew bool) {
	if ver, ok := releases.InstalledVersion(home, t.Name, t.primaryBinary()); ok {
		return changelog.NormalizeVer(ver), true, false
	}
	if hasLegacyTap && formula != "" {
		if installed, ver := probeInstalledVersion(ctx, formula); installed {
			if ver != "" {
				return changelog.NormalizeVer(ver), false, true
			}
			fromBrew = true
		}
	}
	if isSelf {
		if v := shllSelfVersion(); v != "" && !strings.EqualFold(v, "dev") {
			return changelog.NormalizeVer(v), false, fromBrew
		}
		return "", false, fromBrew
	}
	if out, err := probeToolVersion(ctx, t); err == nil {
		if v := normalizeVersion(string(out)); v != "" {
			return changelog.NormalizeVer(v), false, fromBrew
		}
	}
	return "", false, fromBrew
}

// ensureUpdateShellWiring persists or upgrades shll's rc-file PATH + eval block
// during `shll update` (non-`--setup`) whenever a Homebrew migration occurred,
// shll itself was direct-installed for the first time, or an existing shll rc
// wiring is outdated (missing shllPathInitBlock() ahead of eval). Returns any
// `Next steps:` lines to print at the bottom of output (most importantly a
// shell-reload hint when rc wiring changed or `<home>/bin` is not yet on PATH).
func ensureUpdateShellWiring(env func(string) string, home string, stdout, stderr io.Writer, color bool, opts updateOptions, migratedFromBrew, selfFirstDirect bool) []string {
	binDir := releases.BinDir(home)
	onPath := pathContainsDir(env("PATH"), binDir)
	w := resolveWiringFact(env)
	glyph := arrow(color)

	shllCmd := shllTargetToken
	if !onPath {
		candidate := filepath.Join(binDir, shllTargetToken)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			shllCmd = candidate
		}
	}

	shouldWire := !w.wired && (migratedFromBrew || selfFirstDirect || w.outdatedWiring)
	if opts.noShellSetup {
		if (migratedFromBrew || selfFirstDirect) && !onPath {
			if !w.wired {
				return []string{fmt.Sprintf(updateShellSetupCmdNudgeFmt, glyph, shllCmd, binDir)}
			}
			return []string{updateReloadStep(color, binDir, w)}
		}
		return nil
	}

	if shouldWire {
		switch {
		case !w.shellResolved:
			fmt.Fprintf(stderr, updateShellSetupUnresolvedFmt+"\n", w.rawShell)
			return []string{fmt.Sprintf(updateExportPathHintFmt, glyph, binDir)}
		case w.corrupt:
			fmt.Fprintf(stderr, updateShellSetupCorruptFmt+"\n", w.rcPath)
			return []string{fmt.Sprintf(updateShellSetupCmdNudgeFmt, glyph, shllCmd, binDir)}
		default:
			if err := runShellSetupDefault(w.shell, w.rcPath, false, stdout, stderr); err != nil {
				var ec *errExitCode
				if errors.As(err, &ec) && ec.msg != "" {
					fmt.Fprintln(stderr, ec.msg)
				}
				fmt.Fprintln(stderr, updateShellSetupAutoRunWarn)
				return []string{
					fmt.Sprintf(updateShellSetupCmdNudgeFmt, glyph, shllCmd, binDir),
					fmt.Sprintf(updateExportPathHintFmt, glyph, binDir),
				}
			}
			return []string{updateReloadStep(color, binDir, w)}
		}
	}

	if (migratedFromBrew || selfFirstDirect) && !onPath {
		return []string{updateReloadStep(color, binDir, w)}
	}
	return nil
}

func updateReloadStep(color bool, binDir string, w wiringFact) string {
	glyph := arrow(color)
	if w.shellResolved && w.rcPath != "" {
		return fmt.Sprintf(updateExecShellReloadRcFmt, glyph, binDir, w.rcPath)
	}
	return fmt.Sprintf(updateExecShellReloadFmt, glyph, binDir)
}

func printUpdateNextSteps(stdout io.Writer, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, nextStepsHeader)
	for _, ln := range lines {
		fmt.Fprintln(stdout, ln)
	}
}

func delegatedAfterVersion(ctx context.Context, home string, t Tool) string {
	p := delegatedInstallStateForHome(ctx, home, t)
	if p.state == installPresent {
		return p.version
	}
	return ""
}

func previewDirectUpdate(ctx context.Context, env func(string) string, stdout, stderr io.Writer, swaps, resolveFailures []updateDirectTarget, delegated []Tool, legacyCleanups []string, home string, opts updateOptions) {
	for _, rf := range resolveFailures {
		fmt.Fprintf(stderr, "shll update: %s: %v\n", rf.label, rf.resolveErr)
	}

	var rows []previewRow
	installCount := 0
	updateCount := 0

	for _, sw := range swaps {
		if sw.beforeVer == "" {
			installCount++
			rows = append(rows, previewRow{
				label: sw.label,
				cmd:   fmt.Sprintf("download %s (%s)", sw.resolved.TarballName, sw.resolved.Version),
			})
		} else {
			updateCount++
			rows = append(rows, previewRow{
				label: sw.label,
				cmd:   fmt.Sprintf("download %s (%s -> %s)", sw.resolved.TarballName, sw.beforeVer, sw.resolved.Version),
			})
		}
		if len(sw.tool.PostUpdate) > 0 {
			rows = append(rows, previewRow{
				label: sw.label,
				cmd:   "post-swap: " + argvString(sw.tool.PostUpdate...),
			})
		}
	}

	for _, t := range delegated {
		probe := delegatedInstallStateForHome(ctx, home, t)
		if probe.state == installPresent {
			updateCount++
			rows = append(rows, previewRow{label: t.Name, cmd: argvString(t.Update...)})
		} else {
			installCount++
			rows = append(rows, previewRow{label: t.Name, cmd: argvString(t.Install...)})
		}
	}

	for _, formula := range legacyCleanups {
		rows = append(rows, previewRow{
			label: "cleanup",
			cmd:   argvString(brewBinary, "uninstall", "--ignore-dependencies", formula),
		})
	}

	if len(rows) > 0 {
		printUpdatePreview(stdout, rows, installCount, updateCount)
	}
	if opts.setup {
		fmt.Fprintf(stdout, "Then: shll setup shell + shll setup agent --yes\n")
	} else {
		if !opts.noShellSetup {
			selfFirst := false
			fromBrew := len(legacyCleanups) > 0
			for _, sw := range swaps {
				if sw.isSelf && !sw.hasDirect {
					selfFirst = true
				}
				if sw.fromBrew {
					fromBrew = true
				}
			}
			w := resolveWiringFact(env)
			if !w.wired && (fromBrew || selfFirst || w.outdatedWiring) {
				fmt.Fprintln(stdout, updatePreviewShellSetupLine)
			}
		}
		agentRelevant := len(legacyCleanups) > 0
		for _, sw := range swaps {
			if isAgentRelevantTool(sw.tool.Name) || sw.fromBrew {
				agentRelevant = true
				break
			}
		}
		if agentRelevant {
			if placed, _ := agentSkillPlacementState(env); placed {
				fmt.Fprintf(stdout, updatePreviewSkillRefreshFmt+"\n", argvString(refreshArgv()...))
			}
		}
	}
}

func findSelfSwap(swaps []updateDirectTarget) (updateDirectTarget, bool) {
	for _, sw := range swaps {
		if sw.isSelf {
			return sw, true
		}
	}
	return updateDirectTarget{}, false
}

// swapSelfAndReexec downloads, SHA256-verifies, and atomically swaps only
// shll (self), then hands off execution to the newly installed binary with
// SHLL_REEXEC=1 so newly shipped updater logic runs in the same invocation.
func swapSelfAndReexec(ctx context.Context, home string, selfSwap updateDirectTarget, stdout, stderr io.Writer) error {
	results := releases.InstallAll(ctx, home, []releases.InstallRequest{{
		Spec:     selfSwap.spec,
		Resolved: selfSwap.resolved,
	}}, nil)
	if len(results) == 0 || results[0].Err != nil {
		var installErr error
		if len(results) > 0 {
			installErr = results[0].Err
		} else {
			installErr = errors.New("no install result returned")
		}
		fmt.Fprintf(stderr, "shll update: %s: %v\n", selfSwap.label, installErr)
		return errSilent
	}

	afterVer := results[0].Version
	if selfSwap.beforeVer != "" {
		fmt.Fprintf(stdout, updateSelfReexecFmt+"\n", selfSwap.beforeVer, afterVer)
	} else {
		fmt.Fprintf(stdout, updateSelfReexecInstallFmt+"\n", afterVer)
	}

	newBin := filepath.Join(releases.BinDir(home), shllSelf.Name)
	envv := withEnvVar(osEnvironFn(), shllReexecEnv, shllReexecVal)
	err := reexecSelfFn(newBin, osArgsFn(), envv)
	if err == nil {
		return nil
	}
	if errors.Is(err, proc.ErrExecUnsupported) {
		fmt.Fprintln(stdout, updateSelfReexecFallbackMsg)
		return nil
	}
	fmt.Fprintf(stderr, "shll update: re-exec %s: %v\n", newBin, err)
	fmt.Fprintln(stdout, updateSelfReexecFallbackMsg)
	return errSilent
}

// withEnvVar returns a copy of env with any existing key= entries removed and
// key=val appended once.
func withEnvVar(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, prefix+val)
}

// isAgentRelevantTool reports whether swapping name can affect placed agent
// skills or HexoKit/gig agent hooks and therefore warrants running
// refreshPlacedAgentSkills on a non-`--setup` `shll update`.
func isAgentRelevantTool(name string) bool {
	switch name {
	case shllSelf.Name, hexokitToolName, gigToolName, fabKitToolName:
		return true
	default:
		return false
	}
}

type versionChange struct {
	tool string
	repo string
	old  string
	new  string
}

func makeBump(tool, repo, old, new string) (versionChange, bool) {
	old = changelog.NormalizeVer(old)
	new = changelog.NormalizeVer(new)
	if old == "" || new == "" || old == new {
		return versionChange{}, false
	}
	return versionChange{tool: tool, repo: repo, old: old, new: new}, true
}

// toolSupportsSkipFlag is retained as a helper for compatibility tests.
func toolSupportsSkipFlag(ctx context.Context, t Tool) bool {
	if len(t.Update) == 0 {
		return false
	}
	out, err := proc.Run(ctx, t.Update[0], appendArg(t.Update[1:], "--help")...)
	if err != nil {
		return false
	}
	return strings.Contains(string(out), skipBrewUpdateFlag)
}

func argvString(argv ...string) string {
	return strings.Join(argv, " ")
}

func appendArg(base []string, extra string) []string {
	out := make([]string, len(base), len(base)+1)
	copy(out, base)
	return append(out, extra)
}

const (
	digestHeader     = "What changed:"
	digestToolIndent = "  "
)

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
			fmt.Fprintln(w, bold(color, fmt.Sprintf("%s%s %s %s %s %s see %s",
				digestToolIndent, res.Tool, res.Old, arr, res.New, dash(color), changelog.CompareURL(res.Repo, res.Old, res.New))))
			continue
		}
		n := len(res.Releases)
		fmt.Fprintln(w, bold(color, fmt.Sprintf("%s%s %s %s %s (%d release%s)",
			digestToolIndent, res.Tool, res.Old, arr, res.New, n, plural(n))))
		renderReleases(w, res, color)
	}
}
