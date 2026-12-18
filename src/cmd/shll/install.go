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

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

const installToolNamesRejected = "shll install: tool names are no longer accepted — the toolkit installs as a whole; run 'shll install'"

const tmuxPreviewRepo = "shllai/" + releases.TmuxRepo

const tmuxPreviewVersionPlaceholder = "<latest>"

func newInstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install",
		Short: "install every shll tool that isn't already installed",
		Long: `Install every roster tool that isn't already installed.

shll install iterates the roster (` + "`hexokit`, `rk-desktop`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`" + `),
and installs custom ` + "`shllai/tmux`" + ` unconditionally into ` + "`libexec/tmux/<ver>/`" + ` + ` + "`bin/tmux`" + `
(so HexoKit's ` + "`hexokit_features`" + ` extensions are active even when stock system ` + "`tmux >= 3.8`" + ` is
already on PATH). Direct CLI tools are downloaded in parallel from GitHub Releases,
SHA256-verified (fail closed), and atomically swapped into ` + "`${XDG_DATA_HOME:-$HOME/.local/share}/shll/`" + `
with zero Homebrew or sudo required.

rk-desktop delegates to ` + "`rk desktop install`" + ` and is skipped cleanly with a note on
unsupported platforms or headless Linux hosts (no DISPLAY / WAYLAND_DISPLAY).

Tools that are already installed are skipped silently — the command is idempotent
and safe to re-run.

After the install outcome, shll install also wires the machine automatically:
` + "`shll setup shell`" + ` (rc-file integration) and ` + "`shll setup agent --yes`" + `.
Opt out with ` + "`--no-shell-setup`" + ` and/or ` + "`--no-agent-setup`" + `. Neither step runs under
` + "`--dry-run`" + `. After a fresh wire, restart your shell or run: exec $SHELL.

shll install does NOT upgrade already-installed tools. Use ` + "`shll update`" + `
for that.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
			noTrust, _ := cmd.Flags().GetBool(noTrustFlag)
			noShellSetup, _ := cmd.Flags().GetBool(noShellSetupFlag)
			noAgentSetup, _ := cmd.Flags().GetBool(noAgentSetupFlag)
			return runInstall(cmd.Context(), os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr(), dryRun, noTrust, noShellSetup, noAgentSetup, args)
		},
	}
	cmd.Flags().Bool(dryRunFlag, false, dryRunFlagUsage)
	cmd.Flags().Bool(noTrustFlag, false, noTrustFlagUsage)
	cmd.Flags().Bool(noShellSetupFlag, false, noShellSetupFlagUsage)
	cmd.Flags().Bool(noAgentSetupFlag, false, noAgentSetupFlagUsage)
	return cmd
}

// noTrustFlag is retained as a compatibility no-op (direct downloads verify
// SHA256 digests instead of running Homebrew trust).
const noTrustFlag = "no-trust"

// noTrustFlagUsage is the cobra usage string for --no-trust.
const noTrustFlagUsage = "accepted for compatibility; has no effect (direct downloads verify SHA256 digests)"

// noShellSetupFlag is the bool flag on `shll install` that opts out of the automatic
// shell-setup step at the end of install.
const noShellSetupFlag = "no-shell-setup"

// noShellSetupFlagUsage is the cobra usage string for --no-shell-setup.
const noShellSetupFlagUsage = "skip the automatic shell-setup step at the end of install (wire your rc file yourself)"

// noAgentSetupFlag is the bool flag on `shll install` that opts out of the automatic
// agent-setup step at the end of install.
const noAgentSetupFlag = "no-agent-setup"

// noAgentSetupFlagUsage is the cobra usage string for --no-agent-setup.
const noAgentSetupFlagUsage = "skip the automatic agent-setup step at the end of install (wire agent harnesses yourself)"

// runInstall is the implementation seam for `shll install`.
func runInstall(ctx context.Context, env func(string) string, stdout, stderr io.Writer, dryRun, noTrust, noShellSetup, noAgentSetup bool, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_ = noTrust // accepted compatibility no-op

	if len(args) > 0 {
		fmt.Fprintln(stderr, installToolNamesRejected)
		return errSilent
	}

	home, err := releases.ManagedHomeWithEnv(env)
	if err != nil {
		fmt.Fprintf(stderr, "shll install: %v\n", err)
		return errSilent
	}

	fmt.Fprintln(stdout, shllSelfInstallNote)

	tmuxSt := probeTmuxStatus(ctx, home)
	needsTmux := !tmuxSt.Managed

	var directMissing []Tool
	var delegatedMissing []Tool
	var skipNotes []string
	hexokitMissing := false

	for _, t := range Roster {
		if t.directManaged() {
			if !isDirectToolInstalled(ctx, home, t) {
				directMissing = append(directMissing, t)
				if t.Name == hexokitToolName {
					hexokitMissing = true
				}
			}
			continue
		}
		probe := delegatedInstallStateForHome(ctx, home, t)
		switch probe.state {
		case installAbsent:
			delegatedMissing = append(delegatedMissing, t)
		case installUnprobed:
			if hexokitMissing {
				// hexokit will be installed in the direct phase; re-probe after it lands.
				delegatedMissing = append(delegatedMissing, t)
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

	directCount := len(directMissing)
	if needsTmux {
		directCount++
	}
	if directCount == 0 && len(delegatedMissing) == 0 {
		fmt.Fprintln(stdout, allInstalledMsg)
		if !dryRun {
			runPostInstallSetup(ctx, env, stdout, stderr, colorEnabled(stdout), noShellSetup, noAgentSetup)
		}
		return nil
	}

	if dryRun {
		rows := installDirectPreviewRows(needsTmux, directMissing, delegatedMissing)
		printInstallPreview(stdout, rows)
		return nil
	}

	color := colorEnabled(stdout)
	start := nowFunc()

	progress := newProgressReporter(stderr, env)
	defer progress.remove()

	var reqs []releases.InstallRequest
	if needsTmux {
		reqs = append(reqs, releases.InstallRequest{Spec: releases.TmuxSpec()})
	}
	for _, t := range directMissing {
		reqs = append(reqs, releases.InstallRequest{Spec: t.releaseSpec()})
	}

	total := len(reqs) + len(delegatedMissing)
	succeeded := 0
	anyFailed := false
	completed := 0
	var progMu sync.Mutex

	if len(reqs) > 0 {
		progress.set(0)
		results := releases.InstallAll(ctx, home, reqs, func(ev releases.InstallEvent) {
			if ev.Stage != "installed" && ev.Stage != "failed" {
				return
			}
			progMu.Lock()
			completed++
			pct := completed * 100 / total
			if ev.Stage == "failed" {
				progress.errorState(pct)
			} else {
				progress.set(pct)
			}
			progMu.Unlock()
		})

		for i, res := range results {
			pos := i + 1
			if pos > 1 {
				fmt.Fprintln(stdout)
			}
			printToolHeader(stdout, res.Name, pos, total, color)
			if res.Err != nil {
				anyFailed = true
				fmt.Fprintf(stderr, "shll install: %s: %v\n", res.Name, res.Err)
				continue
			}
			succeeded++
			fmt.Fprintf(stdout, "installed %s %s\n", res.Name, res.Version)
		}
	}

	pos := len(reqs)
	for _, t := range delegatedMissing {
		probe := delegatedInstallStateForHome(ctx, home, t)
		if probe.state != installAbsent {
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
		argv := resolveDelegatedArgv(home, t.Install)
		code, runErr := runStreamedChild(ctx, stdout, stderr, argv...)
		if runErr != nil {
			fmt.Fprintf(stderr, "shll install: %s: %v\n", t.Name, runErr)
		}
		if runErr != nil || code != 0 {
			anyFailed = true
			progress.errorState(pos * 100 / max(total, 1))
			continue
		}
		succeeded++
	}

	if total > 0 {
		if anyFailed {
			progress.errorState(100)
		} else {
			progress.set(100)
		}
		fmt.Fprintln(stdout)
		printSummaryTail(stdout, succeeded, total, nowFunc().Sub(start), color)
	}

	runPostInstallSetup(ctx, env, stdout, stderr, color, noShellSetup, noAgentSetup)

	if anyFailed {
		return errSilent
	}
	return nil
}

func installDirectPreviewRows(needsTmux bool, directMissing, delegatedMissing []Tool) []previewRow {
	var rows []previewRow
	if needsTmux {
		rows = append(rows, previewRow{
			label: releases.TmuxBinaryName,
			cmd:   fmt.Sprintf("download %s (%s)", releases.PlatformVersionTarball(releases.TmuxTarballPattern, tmuxPreviewVersionPlaceholder), tmuxPreviewRepo),
		})
	}
	for _, t := range directMissing {
		rows = append(rows, previewRow{
			label: t.Name,
			cmd:   "download " + releases.PlatformTarball(t.Tarball),
		})
	}
	for _, t := range delegatedMissing {
		rows = append(rows, previewRow{
			label: t.Name,
			cmd:   argvString(t.Install...),
		})
	}
	return rows
}

// resolveDelegatedArgv prefers <home>/bin/<argv[0]> when that binary exists on
// disk (e.g. just installed in the direct phase when PATH hasn't been updated).
func resolveDelegatedArgv(home string, argv []string) []string {
	if len(argv) == 0 {
		return nil
	}
	out := append([]string(nil), argv...)
	if home != "" {
		candidate := filepath.Join(releases.BinDir(home), out[0])
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			out[0] = candidate
		}
	}
	return out
}

func delegatedInstallStateForHome(ctx context.Context, home string, t Tool) installProbe {
	argv := resolveDelegatedArgv(home, t.Probe.Argv)
	stdout, stderr, code, err := proc.RunCaptured(ctx, argv[0], argv[1:]...)
	if err != nil {
		return installProbe{state: installUnprobed, note: fmt.Sprintf(delegatedSkipPrereqFmt, t.Name, err)}
	}
	if code != 0 {
		detail := string(firstLine(stderr, stdout))
		if isRkDesktopRefusal(stderr) || isRkDesktopRefusal(stdout) {
			return installProbe{state: installRefused, note: fmt.Sprintf(delegatedSkipRefusalFmt, t.Name, detail)}
		}
		return installProbe{state: installUnprobed, note: fmt.Sprintf(delegatedSkipPrereqFmt, t.Name, detail)}
	}
	if version, installed := parseProbeStatusLine(string(stdout), t.Probe); installed {
		return installProbe{state: installPresent, version: normalizeVersion(version)}
	}
	return installProbe{state: installAbsent}
}

type installState int

const (
	installAbsent installState = iota
	installPresent
	installRefused
	installUnprobed
)

type installProbe struct {
	state   installState
	version string
	note    string
}

func installArgv(t Tool) []string {
	if t.brewManaged() {
		return []string{brewBinary, "install", t.Formula}
	}
	return t.Install
}

// firstLine returns the first non-empty line of the first non-empty byte slice.
func firstLine(blobs ...[]byte) []byte {
	for _, b := range blobs {
		for _, line := range strings.Split(string(b), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				return []byte(trimmed)
			}
		}
	}
	return nil
}

const delegatedSkipRefusalFmt = "note: %s skipped — %s"
const delegatedSkipPrereqFmt = "note: %s skipped — prerequisite unavailable (%s)"
const allInstalledMsg = "All shll tools already installed."
const shllSelfInstallNote = "shll — already present / self-managed"

const (
	nextStepsHeader      = "Next steps:"
	shellSetupNudgeFmt   = "  %s shll setup shell    # wire shell integration into your rc file, then: exec $SHELL"
	agentSetupNudgeFmt   = "  %s shll setup agent    # optional, once per machine — wire agent harnesses (toolkit context + HexoKit dashboard hooks)"
	execShellReminderFmt = "  %s exec $SHELL         # load the just-wired shll integration into your current shell (or open a new terminal)"
)

const (
	shellSetupAutoRunWarn = "shll install: automatic shell setup failed (continuing)"
	agentSetupAutoRunWarn = "shll install: automatic agent setup failed (continuing)"
)

func runPostInstallSetup(ctx context.Context, env func(string) string, stdout, stderr io.Writer, color, noShellSetup, noAgentSetup bool) {
	glyph := arrow(color)
	var lines []string

	// Step 1: shell wiring.
	w := resolveWiringFact(env)
	shellGateOpen := w.shellResolved && !w.corrupt && !w.wired
	switch {
	case noShellSetup:
		if shellGateOpen {
			lines = append(lines, fmt.Sprintf(shellSetupNudgeFmt, glyph))
		}
	case !shellGateOpen:
	default:
		shell, err := resolveShell(nil, env)
		if err == nil {
			err = runShellSetupDefault(shell, resolveRcFile(shell, env), false, stdout, stderr)
		}
		if err != nil {
			var ec *errExitCode
			if errors.As(err, &ec) && ec.msg != "" {
				fmt.Fprintln(stderr, ec.msg)
			}
			fmt.Fprintln(stderr, shellSetupAutoRunWarn)
			lines = append(lines, fmt.Sprintf(shellSetupNudgeFmt, glyph))
		} else {
			lines = append(lines, fmt.Sprintf(execShellReminderFmt, glyph))
		}
	}

	// Step 2: agent wiring.
	switch {
	case noAgentSetup:
		lines = append(lines, fmt.Sprintf(agentSetupNudgeFmt, glyph))
	default:
		if err := runAgentSetup(ctx, env, stdout, stderr, false, false, true); err != nil {
			fmt.Fprintln(stderr, agentSetupAutoRunWarn)
			lines = append(lines, fmt.Sprintf(agentSetupNudgeFmt, glyph))
		}
	}

	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, nextStepsHeader)
	for _, ln := range lines {
		fmt.Fprintln(stdout, ln)
	}
}
