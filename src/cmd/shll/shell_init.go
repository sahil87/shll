package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/shllai/shll-cli/internal/proc"
)

// shllPathLine is the single-line, zero-subshell, eval-safe POSIX shell guard
// that idempotently prepends <shll-home>/bin to PATH when absent. Used by
// `shll setup shell` for `# >>> shll path >>>` in ~/.zshenv / ~/.profile.
const shllPathLine = `case ":$PATH:" in *":${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:"*) ;; *) export PATH="${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin:$PATH" ;; esac`

// shllPathReassertBlock is the eval-safe, idempotent POSIX shell snippet
// emitted by `shll shell-init` to re-assert <shll-home>/bin at the front of
// PATH after ~/.zprofile / brew shellenv / dotfiles PATH prepends have run.
// Keeping shll/bin ahead of Homebrew ensures shll-managed binaries (especially
// shllai/tmux with its built-in kill-server guard) are not shadowed by older
// Homebrew installs.
const shllPathReassertBlock = `_shll_bin="${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/bin"
case ":${PATH}:" in
  ":${_shll_bin}:"*) ;;
  *)
    _shll_p=":${PATH}:"
    while :; do
      case "$_shll_p" in
        *":${_shll_bin}:"*) _shll_p="${_shll_p%%:${_shll_bin}:*}:${_shll_p#*:${_shll_bin}:}" ;;
        *) break ;;
      esac
    done
    _shll_p="${_shll_p#:}"
    _shll_p="${_shll_p%:}"
    export PATH="${_shll_bin}${_shll_p:+:${_shll_p}}"
    unset _shll_p
    ;;
esac
unset _shll_bin
`

func shllPathInitBlock() string {
	return shllPathReassertBlock
}

// supportedShells lists the shells `shll shell-init` accepts. Matches hop's
// supported set (Constitution: graceful degradation; spec: zsh and bash only).
var supportedShells = []string{"zsh", "bash"}

func newShellInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:           "shell-init <shell>",
		Short:         "emit composed shell-init for all installed shll tools",
		SilenceUsage:  true,
		SilenceErrors: true,
		Long: `Emit a single concatenated shell-init blob for every installed shll tool
that exposes shell integration.

Today, hexokit, wt, tu, and hop are the roster tools with shell integration.
The output is eval-safe: missing tools produce no output, errors go to stderr,
and stdout is shell code only.

Use:  eval "$(shll shell-init zsh)"   # in your ~/.zshrc
      eval "$(shll shell-init bash)"  # in your ~/.bashrc`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return &errExitCode{code: 2, msg: "shll shell-init: missing shell. Supported: zsh, bash"}
			}
			shell := args[0]
			if !isSupportedShell(shell) {
				return &errExitCode{code: 2, msg: fmt.Sprintf("shll shell-init: unsupported shell %q. Supported: zsh, bash", shell)}
			}
			return runShellInit(cmd.Context(), shell, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

// isSupportedShell returns whether the named shell is one of the supported
// shells (zsh or bash). Defined as a function rather than a map so the supported
// list stays inline at the call site (no closure capture in tests).
func isSupportedShell(shell string) bool {
	for _, s := range supportedShells {
		if s == shell {
			return true
		}
	}
	return false
}

// runShellInit composes shell-init output from every installed roster tool
// with a non-empty ShellInit argv. Per spec:
//   - stdout is eval-safe even when sub-tools are missing (missing → no output).
//   - shll writes a single diagnostic line per sub-tool that fails to its own
//     stderr. Sub-tool stderr is *also* passed through to the parent stderr
//     by proc.Run (TransportCapture), so the user sees both shll's note and
//     any sub-tool error output. Eval-safety only applies to stdout.
//   - exit code is non-zero if any sub-tool's shell-init failed.
//
// "Installed" here means "runnable on PATH" — we attempt the sub-tool's
// shell-init and treat proc.ErrNotFound (binary missing) as graceful skip
// per Constitution V. This is independent of the install mechanism (brew,
// from-source, etc.), so source-built tools are not silently dropped.
//
// Order is roster order (deterministic — spec requirement).
func runShellInit(ctx context.Context, shell string, stdout, stderr io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, werr := fmt.Fprintln(stdout, toolComment(shllSelf.Name)); werr != nil {
		return fmt.Errorf("shll shell-init: write: %w", werr)
	}
	if _, werr := io.WriteString(stdout, shllPathInitBlock()); werr != nil {
		return fmt.Errorf("shll shell-init: write: %w", werr)
	}
	anyFailed := false
	for _, tool := range Roster {
		if len(tool.ShellInit) == 0 {
			continue
		}
		argv := substituteShell(tool.ShellInit, shell)
		out, err := proc.Run(ctx, argv[0], argv[1:]...)
		if err != nil {
			if errors.Is(err, proc.ErrNotFound) {
				// Graceful degradation — binary not on PATH means no output, no error.
				continue
			}
			fmt.Fprintf(stderr, "shll shell-init: %s: %v\n", tool.Name, err)
			anyFailed = true
			continue
		}
		// Emit the shell-comment separator only on the success-write path —
		// installed (binary on PATH) AND its shell-init did not error. Skipped
		// (ErrNotFound) and errored tools never reach here, so they get no
		// separator, preserving the eval-safety invariant that stdout holds only
		// bytes from successful sub-tools plus shll's own comment separators. The
		// separator is plain ASCII shell-comment text with no color and no
		// TTY-gating (Constitution V — eval-safety); it is a shell no-op when the
		// output is eval'd.
		if _, werr := fmt.Fprintln(stdout, toolComment(tool.Name)); werr != nil {
			return fmt.Errorf("shll shell-init: write: %w", werr)
		}
		if _, werr := stdout.Write(out); werr != nil {
			return fmt.Errorf("shll shell-init: write: %w", werr)
		}
	}
	if anyFailed {
		return errSilent
	}
	return nil
}

// substituteShell returns a copy of argv with every shellPlaceholder token
// replaced by shell. Argv elements that do not match shellPlaceholder come
// through unchanged.
func substituteShell(argv []string, shell string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		if a == shellPlaceholder {
			out[i] = shell
		} else {
			out[i] = a
		}
	}
	return out
}
