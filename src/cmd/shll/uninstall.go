package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sahil87/shll/internal/releases"
)

const yesFlag = "yes"
const yesFlagShorthand = "y"
const yesFlagUsage = "skip the confirmation prompt (assume yes — for scripting)"
const uninstallProceedPrompt = "Proceed? [y/N] "
const uninstallAbortedMsg = "Aborted — nothing was uninstalled."
const uninstallNoTTYHint = "shll uninstall: refusing to uninstall without confirmation on a non-interactive stdin — pass --yes to proceed"
const uninstallPlanHeader = "The following will be uninstalled:"
const uninstallNothingMsg = "Nothing to uninstall."
const desktopUninstallGuidance = "Quit the desktop app first. On Linux, run 'rk desktop uninstall' before removing the suite. On macOS, move HexoKit.app to the Trash."
const delegatedUninstallNote = "managed separately. " + desktopUninstallGuidance

const (
	uninstallToolNamesRejected = "shll uninstall: tool names are no longer accepted — the toolkit is removed as a whole; run 'shll uninstall'"
	uninstallFailedFmt         = "shll uninstall: brew uninstall failed: %v"
	uninstallDirectFailedFmt   = "shll uninstall: remove %s failed: %v"
	uninstallPreviewLabel      = "toolkit"
	retainedKegFmt             = "%s: an older version is still installed — run 'brew uninstall --force %s'"
	stillInstalledFmt          = "%s: still installed after brew uninstall failed"
	uninstallInventoryErrorFmt = "shll uninstall: could not read Homebrew inventory: %v"
	verifyUninstallFailedFmt   = "shll uninstall: could not verify removal: %v"
)

const (
	shllFarewellMsg       = "shll has been uninstalled. Reinstall the toolkit with: curl -fsSL https://hexokit.com/install | sh"
	hexokitDaemonStopHint = "Before removal, run 'hexokit daemon stop' if you want to stop the HexoKit daemon."
	shellUnwireHint       = "Before removal, run 'shll setup shell --uninstall' if you want to remove shell integration."
	shellManualUnwireFmt  = "To remove shell integration manually, delete the block from '%s' through '%s' (or the legacy block from '%s' through '%s') in your shell startup file."
)

type uninstallTarget struct {
	tool     Tool
	version  string
	symlinks []string
	isDirect bool
	isSelf   bool
	hasInit  bool
}

func newUninstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the HexoKit toolkit, including shll",
		Long: `Uninstall the HexoKit toolkit.

shll uninstall removes every direct-installed roster tool
(` + "`hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`" + `), managed ` + "`tmux`" + ` (when
installed under shll's managed root), and ` + "`shll`" + ` itself. When Homebrew is
present and legacy ` + "`sahil87/tap/*`" + ` formulas remain installed, those are
removed too. The desktop app is managed separately.
` + desktopUninstallGuidance + `

shll uninstall prints a removal plan and optional cleanup steps to run before
removal, then asks for confirmation (` + "`Proceed? [y/N]`" + `). Pass ` + "`--yes`" + ` (or ` + "`-y`" + `) to skip the prompt.
On a non-interactive stdin (a pipe / CI) without ` + "`--yes`" + `, shll uninstall
refuses rather than removing without consent. Pass ` + "`--dry-run`" + ` to preview what
would be removed without deleting anything.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
			yes, _ := cmd.Flags().GetBool(yesFlag)
			return runUninstall(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), dryRun, yes, args)
		},
	}
	cmd.Flags().Bool(dryRunFlag, false, dryRunFlagUsage)
	cmd.Flags().BoolP(yesFlag, yesFlagShorthand, false, yesFlagUsage)
	return cmd
}

func runUninstall(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, dryRun, yes bool, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}

	if len(args) > 0 {
		fmt.Fprintln(stderr, uninstallToolNamesRejected)
		return errSilent
	}

	home, err := releases.ManagedHome()
	if err != nil {
		fmt.Fprintf(stderr, "shll uninstall: %v\n", err)
		return errSilent
	}

	brewPresent := hasBrew(ctx)
	var brewInventory map[string]string
	if brewPresent {
		brewInventory, err = installedTapFormulae(ctx, suiteFormulae())
		if err != nil {
			fmt.Fprintf(stderr, uninstallInventoryErrorFmt+"\n", err)
			return errSilent
		}
	}

	directTargets := collectDirectUninstallTargets(home)
	brewTargets := collectBrewUninstallTargets(stdout, brewInventory, directTargets)

	if len(directTargets) == 0 && len(brewTargets) == 0 {
		fmt.Fprintln(stdout, uninstallNothingMsg)
		return nil
	}

	if dryRun {
		printMixedUninstallPreview(stdout, home, directTargets, brewTargets)
		return nil
	}

	allPlan := make([]uninstallTarget, 0, len(directTargets)+len(brewTargets))
	allPlan = append(allPlan, directTargets...)
	allPlan = append(allPlan, brewTargets...)
	printRemovalPlan(stdout, allPlan)

	if !yes {
		if !stdinIsTTY(stdin) {
			fmt.Fprintln(stderr, uninstallNoTTYHint)
			return errSilent
		}
		if !confirmProceed(stdin, stdout) {
			fmt.Fprintln(stdout, uninstallAbortedMsg)
			return nil
		}
	}

	start := nowFunc()
	total := len(directTargets) + len(brewTargets)
	removed := 0
	shllRemoved := false
	anyFailed := false

	for _, d := range directTargets {
		if err := removeDirectTarget(home, d); err != nil {
			fmt.Fprintf(stderr, uninstallDirectFailedFmt+"\n", d.tool.Name, err)
			anyFailed = true
			continue
		}
		removed++
		if d.isSelf {
			shllRemoved = true
		}
	}
	if len(directTargets) > 0 {
		releases.RemoveEmptyManagedDirs(home)
	}

	brewRanZero := len(brewTargets) == 0
	if len(brewTargets) > 0 {
		argv := brewUninstallArgv(brewTargets)
		code, err := runStreamedChild(ctx, stdout, stderr, argv...)
		if err != nil {
			fmt.Fprintf(stderr, uninstallFailedFmt+"\n", err)
			return errSilent
		}
		brewRanZero = code == 0
		removedFormulas := make([]string, 0, len(brewTargets))
		for _, target := range brewTargets {
			removedFormulas = append(removedFormulas, target.tool.Formula)
		}
		postInv, err := installedTapFormulae(ctx, removedFormulas)
		if err != nil {
			fmt.Fprintf(stderr, verifyUninstallFailedFmt+"\n", err)
			return errSilent
		}
		brewRemoved, brewShllRemoved := verifyUninstall(stderr, brewTargets, postInv, code == 0)
		removed += brewRemoved
		shllRemoved = shllRemoved || brewShllRemoved
		if code != 0 || brewRemoved != len(brewTargets) {
			anyFailed = true
		}
	}

	if brewRanZero {
		fmt.Fprintln(stdout)
		printSummaryTail(stdout, removed, total, nowFunc().Sub(start), colorEnabled(stdout))
	}
	if shllRemoved {
		fmt.Fprintln(stdout, shllFarewellMsg)
		fmt.Fprintf(stdout, shellManualUnwireFmt+"\n", openSentinel, closeSentinel, legacyOpenSentinel, legacyCloseSentinel)
	}
	if anyFailed {
		return errSilent
	}
	return nil
}

func collectDirectUninstallTargets(home string) []uninstallTarget {
	if home == "" {
		return nil
	}
	var targets []uninstallTarget
	for i := len(Roster) - 1; i >= 0; i-- {
		t := Roster[i]
		if !t.directManaged() {
			continue
		}
		if ver, ok := releases.InstalledVersion(home, t.Name, t.primaryBinary()); ok {
			targets = append(targets, uninstallTarget{
				tool:     t,
				version:  ver,
				symlinks: t.Symlinks,
				isDirect: true,
				hasInit:  len(t.ShellInit) > 0,
			})
		} else if _, err := os.Stat(releases.ToolLibexecDir(home, t.Name)); err == nil {
			targets = append(targets, uninstallTarget{
				tool:     t,
				symlinks: t.Symlinks,
				isDirect: true,
				hasInit:  len(t.ShellInit) > 0,
			})
		}
	}

	if ver, ok := releases.InstalledVersion(home, releases.TmuxBinaryName, releases.TmuxBinaryName); ok {
		targets = append(targets, uninstallTarget{
			tool:     Tool{Name: releases.TmuxBinaryName},
			version:  ver,
			symlinks: []string{releases.TmuxBinaryName},
			isDirect: true,
		})
	} else if _, err := os.Stat(releases.ToolLibexecDir(home, releases.TmuxBinaryName)); err == nil {
		targets = append(targets, uninstallTarget{
			tool:     Tool{Name: releases.TmuxBinaryName},
			symlinks: []string{releases.TmuxBinaryName},
			isDirect: true,
		})
	}

	if ver, ok := releases.InstalledVersion(home, shllSelf.Name, shllSelf.primaryBinary()); ok {
		targets = append(targets, uninstallTarget{
			tool:     shllSelf,
			version:  ver,
			symlinks: shllSelf.Symlinks,
			isDirect: true,
			isSelf:   true,
			hasInit:  true,
		})
	} else {
		_, libErr := os.Stat(releases.ToolLibexecDir(home, shllSelf.Name))
		_, binErr := os.Lstat(filepath.Join(releases.BinDir(home), shllSelf.Name))
		if libErr == nil || binErr == nil {
			targets = append(targets, uninstallTarget{
				tool:     shllSelf,
				symlinks: shllSelf.Symlinks,
				isDirect: true,
				isSelf:   true,
				hasInit:  true,
			})
		}
	}
	return targets
}

func collectBrewUninstallTargets(stdout io.Writer, inventory map[string]string, directTargets []uninstallTarget) []uninstallTarget {
	directSet := make(map[string]bool, len(directTargets))
	for _, d := range directTargets {
		directSet[d.tool.Name] = true
	}

	var targets []uninstallTarget
	for _, tool := range Roster {
		if !tool.brewManaged() {
			fmt.Fprintf(stdout, "%s: %s\n", tool.Name, delegatedUninstallNote)
			continue
		}
		if version, installed := inventory[tool.Formula]; installed {
			targets = append(targets, uninstallTarget{tool: tool, version: version, hasInit: len(tool.ShellInit) > 0})
		} else if !directSet[tool.Name] {
			fmt.Fprintf(stdout, "%s: %s\n", tool.Name, notInstalledLabel)
		}
	}
	slices.Reverse(targets)
	if version, installed := inventory[shllFormula]; installed {
		self := shllSelf
		self.Formula = shllFormula
		targets = append(targets, uninstallTarget{tool: self, version: version, isSelf: true, hasInit: true})
	}
	return targets
}

func removeDirectTarget(home string, target uninstallTarget) error {
	if err := releases.RemoveManagedTool(home, target.tool.Name, target.symlinks); err != nil {
		return err
	}
	if target.isSelf {
		binPath := filepath.Join(releases.BinDir(home), shllSelf.Name)
		if info, err := os.Lstat(binPath); err == nil && info.Mode()&os.ModeSymlink == 0 {
			if err := os.Remove(binPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func printMixedUninstallPreview(stdout io.Writer, home string, directTargets, brewTargets []uninstallTarget) {
	if len(directTargets) == 0 && len(brewTargets) > 0 {
		row := previewRow{label: uninstallPreviewLabel, cmd: argvString(brewUninstallArgv(brewTargets)...)}
		printUninstallPreview(stdout, row, len(brewTargets))
		return
	}
	total := len(directTargets) + len(brewTargets)
	fmt.Fprintf(stdout, uninstallPreviewHeaderFmt+"\n", total)
	var rows []previewRow
	for _, d := range directTargets {
		rows = append(rows, previewRow{
			label: d.tool.Name,
			cmd:   fmt.Sprintf("remove %s", releases.ToolLibexecDir(home, d.tool.Name)),
		})
	}
	if len(brewTargets) > 0 {
		rows = append(rows, previewRow{
			label: uninstallPreviewLabel,
			cmd:   argvString(brewUninstallArgv(brewTargets)...),
		})
	}
	printPreviewRows(stdout, rows)
}

func verifyUninstall(stderr io.Writer, targets []uninstallTarget, inventory map[string]string, brewSucceeded bool) (removed int, shllRemoved bool) {
	for _, target := range targets {
		formula := target.tool.Formula
		if _, installed := inventory[formula]; !installed {
			removed++
			shllRemoved = shllRemoved || formula == shllFormula
			continue
		}
		if brewSucceeded {
			fmt.Fprintf(stderr, retainedKegFmt+"\n", target.tool.Name, formula)
		} else {
			fmt.Fprintf(stderr, stillInstalledFmt+"\n", target.tool.Name)
		}
	}
	return removed, shllRemoved
}

func brewUninstallArgv(targets []uninstallTarget) []string {
	argv := make([]string, 0, 2+len(targets))
	argv = append(argv, brewBinary, "uninstall")
	for _, target := range targets {
		argv = append(argv, target.tool.Formula)
	}
	return argv
}

func printRemovalPlan(stdout io.Writer, actionable []uninstallTarget) {
	fmt.Fprintln(stdout, uninstallPlanHeader)
	width := 0
	for _, a := range actionable {
		if len(a.tool.Name) > width {
			width = len(a.tool.Name)
		}
	}
	showShellHint := false
	stopDaemon := false
	for _, a := range actionable {
		pad := strings.Repeat(" ", width-len(a.tool.Name))
		version := a.version
		if version == "" {
			version = "?"
		}
		targetLabel := a.tool.Formula
		if a.isDirect {
			targetLabel = "direct"
		}
		fmt.Fprintf(stdout, "%s%s%s%s%s  (%s)\n", previewIndent, a.tool.Name, pad, previewGap, targetLabel, version)
		showShellHint = showShellHint || a.isSelf || a.hasInit
		stopDaemon = stopDaemon || a.tool.Name == hexokitToolName
	}
	if stopDaemon {
		fmt.Fprintln(stdout, hexokitDaemonStopHint)
	}
	if showShellHint {
		fmt.Fprintln(stdout, shellUnwireHint)
	}
}

func confirmProceed(stdin io.Reader, stdout io.Writer) bool {
	fmt.Fprint(stdout, uninstallProceedPrompt)
	reader := bufio.NewReader(stdin)
	line, _ := reader.ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}
