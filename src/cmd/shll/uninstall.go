package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// yesFlag is the bool flag (short -y) on `shll uninstall` that bypasses the
// confirmation prompt (the scripting path). Named constant per
// code-quality.md (no magic strings).
const yesFlag = "yes"

// yesFlagShorthand is the single-letter shorthand for --yes.
const yesFlagShorthand = "y"

// yesFlagUsage is the cobra usage string for --yes/-y.
const yesFlagUsage = "skip the confirmation prompt (assume yes — for scripting)"

// uninstallProceedPrompt is the confirmation prompt printed after the removal plan
// when neither --yes nor --dry-run was given. Only an explicit affirmative proceeds.
const uninstallProceedPrompt = "Proceed? [y/N] "

// uninstallAbortedMsg is printed to stdout when the user declines the prompt (or
// supplies anything other than an affirmative). The run then exits 0 with no write.
const uninstallAbortedMsg = "Aborted — nothing was uninstalled."

// uninstallNoTTYHint is the stderr hint printed when stdin is not a TTY and --yes
// was not passed: shll cannot read an interactive answer, so it refuses rather than
// removing without consent (fail-safe for pipes/CI).
const uninstallNoTTYHint = "shll uninstall: refusing to uninstall without confirmation on a non-interactive stdin — pass --yes to proceed"

// uninstallPlanHeader precedes the removal plan (the per-tool name/formula/version
// rows) printed before the confirmation prompt.
const uninstallPlanHeader = "The following will be uninstalled:"

// uninstallNothingMsg is the nothing-to-do message for `shll uninstall` — printed when
// no brew-managed suite tool is installed.
// Named per code-quality.md (no magic strings), mirroring install.go's allInstalledMsg.
const uninstallNothingMsg = "Nothing to uninstall."

// delegatedUninstallNote is the skip-with-note line for a delegated (non-brew)
// roster tool (rk-desktop): there is no brew keg to remove, so `shll uninstall`
// never acts on it — removal belongs to the tool's own manager. Named per
// code-quality.md (no magic strings).
const desktopUninstallGuidance = "Quit the desktop app first. On Linux, run 'rk desktop uninstall' before removing the suite. On macOS, move HexoKit.app to the Trash."
const delegatedUninstallNote = "managed separately. " + desktopUninstallGuidance

const (
	uninstallToolNamesRejected = "shll uninstall: tool names are no longer accepted — the toolkit is removed as a whole; run 'shll uninstall'"
	uninstallFailedFmt         = "shll uninstall: brew uninstall failed: %v"
	uninstallPreviewLabel      = "toolkit"
	retainedKegFmt             = "%s: an older version is still installed — run 'brew uninstall --force %s'"
	stillInstalledFmt          = "%s: still installed after brew uninstall failed"
	uninstallInventoryErrorFmt = "shll uninstall: could not read Homebrew inventory for %[1]s — run 'brew list --formula --versions %[1]s' to diagnose"
	verifyUninstallFailedFmt   = "%s: could not verify removal with 'brew list --formula --versions %s'"
)

const (
	shllFarewellMsg       = "shll has been uninstalled. Reinstall the toolkit with: curl -fsSL https://hexokit.com/install | sh"
	hexokitDaemonStopHint = "Before removal, run 'hexokit daemon stop' if you want to stop the HexoKit daemon."
	shellUnwireHint       = "Before removal, run 'shll setup shell --uninstall' if you want to remove shell integration."
	shellManualUnwireFmt  = "To remove shell integration manually, delete the block from '%s' through '%s' (or the legacy block from '%s' through '%s') in your shell startup file."
)

// uninstallTarget pairs a formula with the version shown in the removal plan.
type uninstallTarget struct {
	tool    Tool
	version string
}

func newUninstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the Homebrew-managed toolkit, including shll",
		Long: `Uninstall the Homebrew-managed HexoKit toolkit.

shll uninstall removes every installed brew-managed roster tool
(` + "`hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`" + `) and shll itself when
installed via Homebrew, in one brew command. The desktop app is managed separately.
` + desktopUninstallGuidance + `

shll uninstall prints a removal plan and optional cleanup steps to run before
removal, then asks for confirmation (` + "`Proceed? [y/N]`" + `). Pass ` + "`--yes`" + ` (or ` + "`-y`" + `) to skip the prompt.
On a non-interactive stdin (a pipe / CI) without ` + "`--yes`" + `, shll uninstall
refuses rather than removing without consent. Pass ` + "`--dry-run`" + ` to preview the
exact brew command without removing anything.

shll checks Homebrew's inventory before removal and verifies removal afterward.
An unreadable inventory or a remaining formula causes exit 1.
Homebrew may remove individual formula trust records. Reinstall through the
toolkit bootstrap to establish trust again. Daemon and shell cleanup are optional
steps you can run separately.`,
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

// runUninstall removes the installed formulas together so Homebrew can resolve
// the removal order. Tests inject the prompt input, output writers and runner.
func runUninstall(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, dryRun, yes bool, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}

	if len(args) > 0 {
		fmt.Fprintln(stderr, uninstallToolNamesRejected)
		return errSilent
	}

	if !hasBrew(ctx) {
		fmt.Fprintln(stderr, uninstallBrewMissingHint)
		return errSilent
	}

	targets, err := uninstallTargets(ctx, stdout)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return errSilent
	}
	if len(targets) == 0 {
		fmt.Fprintln(stdout, uninstallNothingMsg)
		return nil
	}

	argv := brewUninstallArgv(targets)
	if dryRun {
		row := previewRow{label: uninstallPreviewLabel, cmd: argvString(argv...)}
		printUninstallPreview(stdout, row, len(targets))
		return nil
	}

	printRemovalPlan(stdout, targets)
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
	code, err := runStreamedChild(ctx, stdout, stderr, argv...)
	if err != nil {
		fmt.Fprintf(stderr, uninstallFailedFmt+"\n", err)
		return errSilent
	}
	removed, shllRemoved := verifyUninstall(ctx, stderr, targets, code == 0)
	if code == 0 {
		fmt.Fprintln(stdout)
		printSummaryTail(stdout, removed, len(targets), nowFunc().Sub(start), colorEnabled(stdout))
	}
	if shllRemoved {
		fmt.Fprintln(stdout, shllFarewellMsg)
		fmt.Fprintf(stdout, shellManualUnwireFmt+"\n", openSentinel, closeSentinel, legacyOpenSentinel, legacyCloseSentinel)
	}
	if code != 0 || removed != len(targets) {
		return errSilent
	}
	return nil
}

// verifyUninstall checks the targets again because Homebrew can leave older
// kegs behind when the uninstall exits successfully.
func verifyUninstall(ctx context.Context, stderr io.Writer, targets []uninstallTarget, brewSucceeded bool) (removed int, shllRemoved bool) {
	for _, target := range targets {
		formula := target.tool.Formula
		state, _ := probeFormulaInstallState(ctx, formula)
		switch state {
		case formulaAbsent:
			removed++
			shllRemoved = shllRemoved || formula == shllFormula
		case formulaInstalled:
			if brewSucceeded {
				fmt.Fprintf(stderr, retainedKegFmt+"\n", target.tool.Name, formula)
			} else {
				fmt.Fprintf(stderr, stillInstalledFmt+"\n", target.tool.Name)
			}
		default:
			fmt.Fprintf(stderr, verifyUninstallFailedFmt+"\n", target.tool.Name, formula)
		}
	}
	return removed, shllRemoved
}

// uninstallTargets reports skipped tools and collects installed formulas in
// reverse roster order, with brew-managed shll last. An unreadable inventory
// prevents building a complete removal plan.
func uninstallTargets(ctx context.Context, stdout io.Writer) ([]uninstallTarget, error) {
	var targets []uninstallTarget
	for _, tool := range Roster {
		if !tool.brewManaged() {
			fmt.Fprintf(stdout, "%s: %s\n", tool.Name, delegatedUninstallNote)
			continue
		}
		state, version := probeFormulaInstallState(ctx, tool.Formula)
		switch state {
		case formulaInstalled:
			targets = append(targets, uninstallTarget{tool: tool, version: version})
		case formulaAbsent:
			fmt.Fprintf(stdout, "%s: %s\n", tool.Name, notInstalledLabel)
		default:
			return nil, fmt.Errorf(uninstallInventoryErrorFmt, tool.Formula)
		}
	}
	slices.Reverse(targets)
	state, version := probeFormulaInstallState(ctx, shllFormula)
	switch state {
	case formulaInstalled:
		self := shllSelf
		self.Formula = shllFormula
		targets = append(targets, uninstallTarget{tool: self, version: version})
	case formulaUnknown:
		return nil, fmt.Errorf(uninstallInventoryErrorFmt, shllFormula)
	}
	return targets, nil
}

// brewUninstallArgv serves both the dry-run preview and the streamed brew call.
func brewUninstallArgv(targets []uninstallTarget) []string {
	argv := make([]string, 0, 2+len(targets))
	argv = append(argv, brewBinary, "uninstall")
	for _, target := range targets {
		argv = append(argv, target.tool.Formula)
	}
	return argv
}

// printRemovalPlan prints the removal plan shown before the confirmation prompt: a
// row per actionable tool and the optional cleanup commands to run first.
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
		fmt.Fprintf(stdout, "%s%s%s%s%s  (%s)\n", previewIndent, a.tool.Name, pad, previewGap, a.tool.Formula, version)
		showShellHint = showShellHint || a.tool.Formula == shllFormula || len(a.tool.ShellInit) > 0
		stopDaemon = stopDaemon || a.tool.Name == hexokitToolName
	}
	if stopDaemon {
		fmt.Fprintln(stdout, hexokitDaemonStopHint)
	}
	if showShellHint {
		fmt.Fprintln(stdout, shellUnwireHint)
	}
}

// confirmProceed prints the prompt and reads one line from stdin, returning true only
// on an explicit case-insensitive affirmative (`y` / `yes`). Anything else — a
// negative, whitespace, EOF, or a malformed answer — is treated as "no" (the fail-safe
// default matching the `[y/N]` capital-N convention). stdin is the injected reader
// (the TTY check is the caller's responsibility, done before this call).
func confirmProceed(stdin io.Reader, stdout io.Writer) bool {
	fmt.Fprint(stdout, uninstallProceedPrompt)
	reader := bufio.NewReader(stdin)
	line, _ := reader.ReadString('\n') // EOF with no newline still returns the read bytes.
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}
