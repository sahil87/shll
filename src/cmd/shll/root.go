package main

import (
	"github.com/spf13/cobra"
)

const rootLong = `shll — meta-CLI for the HexoKit toolkit.

shll composes operations that span every per-tool CLI (hop, wt, fab-kit, hexokit, tu, idea)
so you have one entry point for cross-toolkit concerns.

Subcommands:
  shll doctor                 verify every shll tool and tmux >= 3.8 are installed, runnable, and wired (read-only)
  shll install                install every shll tool that isn't already installed (direct GitHub Releases, plus managed sahil87/tmux)
  shll update                 install missing tools and upgrade shll + the toolkit from GitHub Releases
  shll check-updates          check which shll tools have updates available (read-only)
  shll uninstall              remove the managed toolkit (and any legacy Homebrew formulas), including shll
  shll changelog              show release notes for shll tools (what an update would bring)
  shll shell-init <shell>     emit a single eval-safe shell-init blob for all installed tools
  shll setup [shell|agent]    wire this machine: rc-file shell integration + agent-harness skills (idempotent)
  shll version                print versions of shll and every installed shll tool
  shll list                   list the managed shll tools with install status and repo links
  shll standards [name]       read the toolkit's binding standards (list them, or print one)
  shll skill [tool] [topic]   read a tool's agent skill bundle or one of its topic pages (or list installed tools)
  shll telemetry <verb>       show or change anonymous usage telemetry for every tool (status, enable, disable)

Per-tool CLIs continue to work standalone — shll wraps them, it does not replace them.`

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "shll",
		Short:         "meta-CLI for the HexoKit toolkit",
		Long:          rootLong,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// Route flag-parse errors (unknown flag, bad flag value) to the toolkit
	// usage-error exit code (2) by wrapping them in the errExitCode sentinel
	// translateExit already understands. Set on the root so every subcommand
	// inherits it (cobra's FlagErrorFunc walks up to the root when a command
	// sets none — see cobra command.go FlagErrorFunc). This is the clean hook
	// for flag errors; the arg/command usage errors cobra raises outside flag
	// parsing carry no such hook and are classified by prefix in translateExit.
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &errExitCode{code: usageExitCode, msg: err.Error()}
	})
	cmd.AddCommand(
		newDoctorCmd(),
		newInstallCmd(),
		newUpdateCmd(),
		newCheckUpdatesCmd(),
		newUninstallCmd(),
		newChangelogCmd(),
		newShellInitCmd(),
		newSetupCmd(),
		newVersionCmd(),
		newListCmd(),
		newStandardsCmd(),
		newSkillCmd(),
		newTelemetryCmd(),
		// Hidden deprecated pre-consolidation spellings, kept registered (silent —
		// no cobra Deprecated field) for one release cycle: an OLD binary's
		// `shll update` self-refresh executes `shll agent-setup --yes` against the
		// NEW binary across the release boundary. They share construction with the
		// new `setup` subcommands (buildShellSetupCmd / buildAgentSetupCmd).
		newShellSetupCmd(),
		newAgentSetupCmd(),
		newCycleTmuxCmd(),
		newHelpDumpCmd(),
	)
	return cmd
}
