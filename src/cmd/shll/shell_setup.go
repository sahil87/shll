package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

// osGoos is the operating-system identifier used for cross-platform branching
// inside resolveRcFile. Defaults to runtime.GOOS; tests override it via a
// package-level swap (Constitution: Cross-Platform Behavior — the darwin-vs-other
// branch is isolated behind this small abstraction).
var osGoos = runtime.GOOS

// Sentinel and managed-line constants. The exact byte sequences are part of the
// user contract (block location + uninstall removal target both depend on
// matching these literally), so they are extracted as named constants per
// fab/project/code-quality.md (no magic strings).
//
// Shell wiring is split across two minimal 1-line sentinel blocks:
//   - `# >>> shll path >>>` / `# <<< shll path <<<` in ~/.zshenv (zsh) or
//     ~/.profile / ~/.bash_profile (bash): adds <shll-home>/bin to PATH for
//     login and non-interactive shells with zero subshells.
//   - `# >>> shll >>>` / `# <<< shll <<<` in ~/.zshrc / ~/.bashrc: holds only
//     `eval "$(shll shell-init <shell>)"` for interactive shells.
//
// The legacy `# >>> shll shell-init >>>` pair is recognized only for migration
// and uninstall of pre-existing blocks.
const (
	openSentinel  = "# >>> shll >>>"
	closeSentinel = "# <<< shll <<<"

	pathOpenSentinel  = "# >>> shll path >>>"
	pathCloseSentinel = "# <<< shll path <<<"

	// legacyOpenSentinel / legacyCloseSentinel are the pre-rename sentinels. The
	// install path migrates a legacy block in place (carrying its eval line
	// forward); uninstall removes a legacy block so users who never re-installed
	// can still uninstall.
	legacyOpenSentinel  = "# >>> shll shell-init >>>"
	legacyCloseSentinel = "# <<< shll shell-init <<<"

	// evalLineFmt expands to `eval "$(shll shell-init <shell>)"` when fed a
	// resolved shell name. The %s is the shell.
	evalLineFmt = `eval "$(shll shell-init %s)"`
)

// shellSetupSub is the hidden deprecated top-level spelling of the shell half —
// kept registered (Hidden, silent — no cobra Deprecated field) for one release
// cycle so old binaries' cross-release invocations keep working. Named per
// code-quality.md (no magic strings).
const shellSetupSub = "shell-setup"

// shellSetupCmdSpec carries the per-spelling surface differences between the new
// `shll setup shell` subcommand and the hidden deprecated `shll shell-setup`
// top-level command. Both spellings are built by buildShellSetupCmd from a spec,
// so their flag sets and behavior share construction and cannot drift.
type shellSetupCmdSpec struct {
	use     string
	aliases []string
	short   string
	long    string
	hidden  bool
}

// newShellSetupCmd builds the hidden deprecated `shll shell-setup` top-level
// command (with its `shell-install` alias). Its Short/Long carry only the rename
// pointer — the full help moved to `shll setup shell` (setupShellLong).
func newShellSetupCmd() *cobra.Command {
	return buildShellSetupCmd(shellSetupCmdSpec{
		use:     shellSetupSub + " [shell]",
		aliases: []string{"shell-install"},
		short:   "renamed to `shll setup shell` (hidden; kept for one release cycle)",
		long: "Renamed to `shll setup shell`. This old spelling still works — hidden and\n" +
			"silent — for one release cycle, then it will be removed. See `shll setup shell --help`.",
		hidden: true,
	})
}

// buildShellSetupCmd is the shared parameterized builder for both shell-half
// spellings (new `setup shell` subcommand and hidden `shell-setup` top-level).
func buildShellSetupCmd(spec shellSetupCmdSpec) *cobra.Command {
	var (
		printMode     bool
		uninstallMode bool
		rcFileFlag    string
	)
	cmd := &cobra.Command{
		Use:           spec.use,
		Aliases:       spec.aliases,
		Short:         spec.short,
		Long:          spec.long,
		Hidden:        spec.hidden,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runShellSetup(cmd.Context(), args, rcFileFlag, printMode, uninstallMode, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().BoolVar(&printMode, "print", false, "print the block to stdout, do not modify any file")
	cmd.Flags().BoolVar(&uninstallMode, "uninstall", false, "remove the shll-managed block from the rc file")
	cmd.Flags().StringVar(&rcFileFlag, "rc-file", "", "override the rc file path (escape hatch for non-standard layouts)")
	return cmd
}

// resolveShell determines the shell to install for. A positional argument wins;
// otherwise the shell is inferred from $SHELL (basename). Returns an
// errExitCode{code:2} on unsupported shells, with distinct messages for the
// two failure paths so users get actionable feedback.
//
// env is supplied for testability — production callers pass os.Getenv.
func resolveShell(args []string, env func(string) string) (string, error) {
	if len(args) >= 1 {
		shell := args[0]
		if !isSupportedShell(shell) {
			return "", &errExitCode{code: 2, msg: fmt.Sprintf("shll setup shell: unsupported shell %q. Supported: zsh, bash", shell)}
		}
		return shell, nil
	}
	raw := env("SHELL")
	inferred := filepath.Base(raw)
	if !isSupportedShell(inferred) {
		return "", &errExitCode{code: 2, msg: fmt.Sprintf("shll setup shell: cannot infer shell from $SHELL=%s. Pass shell explicitly: shll setup shell zsh", raw)}
	}
	return inferred, nil
}

// resolveRcFile derives the rc-file path from the resolved shell and the host
// operating system. Spec table:
//
//	zsh  | any         | ${ZDOTDIR:-$HOME}/.zshrc
//	bash | darwin      | $HOME/.bash_profile
//	bash | other       | $HOME/.bashrc
//
// The darwin-vs-other branch is the only platform-specific code path in this
// command (Constitution: Cross-Platform Behavior). osGoos is overridable by
// tests so darwin and linux defaults are both reachable from the same host.
//
// env is supplied for testability — production callers pass os.Getenv.
func resolveRcFile(shell string, env func(string) string) string {
	switch shell {
	case "zsh":
		dir := env("ZDOTDIR")
		if dir == "" {
			dir = env("HOME")
		}
		return filepath.Join(dir, ".zshrc")
	case "bash":
		home := env("HOME")
		if osGoos == "darwin" {
			return filepath.Join(home, ".bash_profile")
		}
		return filepath.Join(home, ".bashrc")
	}
	// Unreachable — resolveShell guarantees the shell is supported before this
	// function is called. Returning empty here would surface as a stat error
	// downstream rather than a misleading derived path.
	return ""
}

// resolvePathFileFromDir derives the login/env PATH file for shell inside dir
// (which is ${ZDOTDIR:-$HOME} for zsh and $HOME for bash):
//
//   - zsh:  <dir>/.zshenv
//   - bash: <dir>/.bash_profile if it exists and does NOT source .profile;
//           otherwise <dir>/.profile
//
// Deriving from filepath.Dir(rcPath) keeps call sites (install, update)
// signature-stable and keeps map-backed env tests hermetic inside t.TempDir().
func resolvePathFileFromDir(shell, dir string) string {
	switch shell {
	case "zsh":
		return filepath.Join(dir, ".zshenv")
	case "bash":
		bashProfile := filepath.Join(dir, ".bash_profile")
		if content, err := os.ReadFile(bashProfile); err == nil && !sourcesDotProfile(content) {
			return bashProfile
		}
		return filepath.Join(dir, ".profile")
	}
	return ""
}

// sourcesDotProfile reports whether a bash profile file sources .profile on any
// non-commented line (e.g. `. "$HOME/.profile"`, `source ~/.profile`).
func sourcesDotProfile(content []byte) bool {
	for _, rawLine := range strings.Split(string(content), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		if !strings.Contains(line, ".profile") {
			continue
		}
		fields := strings.Fields(line)
		for i, f := range fields {
			if (f == "source" || f == ".") && i+1 < len(fields) {
				target := strings.Trim(fields[i+1], `"'`)
				if strings.HasSuffix(target, "/.profile") || target == ".profile" {
					return true
				}
			}
		}
	}
	return false
}

// bashPathCandidateFiles returns every bash profile file that may hold a
// `# >>> shll path >>>` block so `--uninstall` cleans up cleanly even if
// ~/.bash_profile was added or edited after install.
func bashPathCandidateFiles(dir string) []string {
	return []string{
		filepath.Join(dir, ".profile"),
		filepath.Join(dir, ".bash_profile"),
	}
}

// evalLine returns the eval body line for the resolved shell:
// `eval "$(shll shell-init <shell>)"`.
func evalLine(shell string) string {
	return fmt.Sprintf(evalLineFmt, shell)
}

// buildBlockWith wraps an ordered set of managed lines in the given sentinel
// pair, terminated by a single trailing \n.
func buildBlockWith(open, close string, lines []string) []byte {
	out := open + "\n"
	for _, ln := range lines {
		out += ln + "\n"
	}
	out += close + "\n"
	return []byte(out)
}

// buildBlockBody wraps an ordered set of managed lines in the interactive
// `# >>> shll >>>` sentinel pair, terminated by a single trailing \n.
//
// This is the single source of truth for the interactive rc block; install,
// --print, and the migration rewrite all derive from the same constants.
func buildBlockBody(lines []string) []byte {
	return buildBlockWith(openSentinel, closeSentinel, lines)
}

// buildPathBlock returns the 1-line `# >>> shll path >>>` block written to
// ~/.zshenv (zsh) or ~/.profile / ~/.bash_profile (bash).
func buildPathBlock() []byte {
	return buildBlockWith(pathOpenSentinel, pathCloseSentinel, []string{shllPathLine})
}

// wantLines computes the canonical set of managed lines for the interactive rc
// `# >>> shll >>>` block: literally the single eval line. Any older verbose
// lines (e.g. `_shll_bin` + `_rk_shims` PATH surgery, or a former
// `export HOMEBREW_REQUIRE_TAP_TRUST=1`) are dropped when the block is
// rewritten in place.
func wantLines(_ blockMatch, shell string) []string {
	return []string{evalLine(shell)}
}

// buildBlock returns the 1-line managed eval block under `# >>> shll >>>` for
// the given shell. Used by --print (--rc-file) and as the fresh-install body.
func buildBlock(shell string) []byte {
	return buildBlockBody(wantLines(blockMatch{}, shell))
}

// blockMatch describes a located shll-managed block: its inclusive byte range
// (content[start:end] covers the open sentinel through the trailing \n after the
// close sentinel) and the managed-line predicates extracted from its body.
type blockMatch struct {
	start, end int
	// hasEval reports whether the existing block carries an eval line.
	hasEval bool
	// exactEval reports whether the existing block's non-empty body consists of
	// strictly one eval line (no leftover multi-line `_shll_bin` / `_rk_shims`
	// or stale export lines).
	exactEval bool
	// hasPathLine reports whether the existing block's trimmed body matches the
	// canonical 1-line shllPathLine (used for `# >>> shll path >>>` blocks).
	hasPathLine bool
}

// findBlockWith locates the inclusive byte range of a sentinel block delimited by
// the given open/close sentinels, and parses its managed-line predicates.
//
// Returns ok=false when the open sentinel is absent. Returns partial=true when
// the open sentinel is present but the matching close sentinel is not — an
// unclosed/corrupted block that the caller MUST refuse to auto-repair (guessing
// its bounds risks corrupting the file).
func findBlockWith(content []byte, open, close string) (m blockMatch, ok, partial bool) {
	openBytes := []byte(open)
	closeBytes := []byte(close)
	s := bytes.Index(content, openBytes)
	if s < 0 {
		return blockMatch{}, false, false
	}
	rel := bytes.Index(content[s+len(openBytes):], closeBytes)
	if rel < 0 {
		// Open without close — corrupted/partial. Signal partial so the caller
		// can refuse with a diagnostic rather than guess the bounds.
		return blockMatch{}, false, true
	}
	bodyStart := s + len(openBytes)
	bodyEnd := s + len(openBytes) + rel
	e := bodyEnd + len(closeBytes)
	if e < len(content) && content[e] == '\n' {
		e++
	}
	body := content[bodyStart:bodyEnd]
	m = blockMatch{start: s, end: e}
	var nonEmpty []string
	for _, ln := range bytes.Split(body, []byte("\n")) {
		trimmed := string(bytes.TrimSpace(ln))
		if trimmed == "" {
			continue
		}
		nonEmpty = append(nonEmpty, trimmed)
		if strings.HasPrefix(trimmed, evalLinePrefix) {
			m.hasEval = true
		}
	}
	if len(nonEmpty) == 1 && m.hasEval {
		m.exactEval = true
	}
	if len(nonEmpty) == 1 && nonEmpty[0] == shllPathLine {
		m.hasPathLine = true
	}
	return m, true, false
}

// findBareEvalLine locates the first top-level (non-indented, non-commented)
// unmanaged `eval "$(shll shell-init ...)"` line in content. Used to adopt a
// hand-written eval line in place so prepending shll/bin to PATH happens before
// that eval executes (eliminating the chicken-and-egg `shll: command not found`
// failure after migrating off Homebrew). Indented lines (e.g. inside an `if`
// block) and compound lines with chained commands are intentionally left alone.
func findBareEvalLine(content []byte) (start, end int, ok bool) {
	offset := 0
	for offset < len(content) {
		nl := bytes.IndexByte(content[offset:], '\n')
		lineEnd := len(content)
		rawEnd := len(content)
		if nl >= 0 {
			rawEnd = offset + nl
			lineEnd = rawEnd + 1
		}
		line := string(content[offset:rawEnd])
		if isBareEvalLine(line) {
			return offset, lineEnd, true
		}
		offset = lineEnd
	}
	return 0, 0, false
}

// isBareEvalLine reports whether line is a standalone, top-level (no leading
// indentation or comment) `eval "$(shll shell-init <shell>)"` invocation,
// allowing optional trailing whitespace and an optional `# ...` comment.
func isBareEvalLine(line string) bool {
	if !strings.HasPrefix(line, evalLinePrefix) {
		return false
	}
	rest := line[len(evalLinePrefix):]
	closeIdx := strings.Index(rest, `)"`)
	if closeIdx < 0 {
		return false
	}
	trailing := strings.TrimSpace(rest[closeIdx+2:])
	return trailing == "" || strings.HasPrefix(trailing, "#")
}

// evalLinePrefix is the shell-agnostic prefix shared by every eval body line
// (`eval "$(shll shell-init zsh)"`, `... bash)"`). Used to recognize an existing
// eval line during a merge regardless of which shell it was installed for.
const evalLinePrefix = `eval "$(shll shell-init`

// runShellSetup is the implementation seam invoked by the cobra factory's
// RunE. Extracted so tests can drive it directly with bytes.Buffer writers and
// controlled environment. Pure file I/O — this file imports no subprocess-
// execution package (Constitution I scope is subprocess execution; shell-setup
// invokes none). The TestNoProcImports guard pins that invariant by scanning the
// source bytes.
func runShellSetup(ctx context.Context, args []string, rcFileFlag string, printMode, uninstallMode bool, stdout, stderr io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_ = ctx // retained for signature stability; shell-setup performs no ctx-scoped work.
	if printMode && uninstallMode {
		return &errExitCode{code: 2, msg: "shll setup shell: --print and --uninstall are mutually exclusive"}
	}
	shell, err := resolveShell(args, os.Getenv)
	if err != nil {
		return err
	}
	rcPath := rcFileFlag
	if rcPath == "" {
		rcPath = resolveRcFile(shell, os.Getenv)
	}
	userProvided := rcFileFlag != ""
	switch {
	case printMode:
		return runShellSetupPrint(shell, rcPath, userProvided, stdout, stderr)
	case uninstallMode:
		return runShellSetupUninstall(shell, rcPath, userProvided, stdout, stderr)
	default:
		return runShellSetupDefault(shell, rcPath, userProvided, stdout, stderr)
	}
}

// locateBlock finds the shll-managed block in content, recognizing BOTH the new
// `# >>> shll >>>` sentinel and the legacy `# >>> shll shell-init >>>` sentinel.
// It is the single block-location entry point for install/migration.
//
// Returns:
//   - newM/newOK: the new-sentinel block (if present).
//   - legacyM/legacyOK: the legacy-sentinel block (if present).
//   - partial: true when EITHER sentinel is open without its matching close
//     (corrupted) — the caller MUST refuse to modify the file (exit 2) rather
//     than guess the block bounds.
func locateBlock(content []byte) (newM blockMatch, newOK bool, legacyM blockMatch, legacyOK bool, partial bool) {
	var np, lp bool
	newM, newOK, np = findBlockWith(content, openSentinel, closeSentinel)
	legacyM, legacyOK, lp = findBlockWith(content, legacyOpenSentinel, legacyCloseSentinel)
	return newM, newOK, legacyM, legacyOK, np || lp
}

// runShellSetupDefault implements the default install path as a rewrite into the
// single shll-managed block (new `# >>> shll >>>` sentinel). The flow:
//
//	stat (no O_CREATE) → read → locate block (new + legacy) → refuse on partial →
//	compute desired lines (eval-only) → no-op if the block is already
//	byte-identical → otherwise rewrite in place (in-block / migration /
//	both-sentinels-present) or append a fresh block.
//
// Two write strategies preserve the symlink invariant: a fresh append uses plain
// O_APPEND (follows the symlink, atomic for a sub-PIPE_BUF block); an in-place
// rewrite (existing block present, or migration) is read-modify-write and so
// resolves the symlink chain before an O_TRUNC write to the real file.
//
// A pre-existing block carrying a stale `export HOMEBREW_REQUIRE_TAP_TRUST=1`
// line (a former --trust-tap install) is rewritten to the eval-only block on this
// path: findBlockWith doesn't recognize the export line, and rewriteBlocks splices
// out the whole old block range and inserts the freshly-built eval-only block, so
// the stale line is dropped (active cleanup).
//
// userProvidedPath controls the missing-file error wording: with --rc-file the
// user named the path explicitly, so the "shll won't create rc files" hint is
// dropped.
func runShellSetupDefault(shell, rcPath string, userProvidedPath bool, stdout, stderr io.Writer) error {
	if _, err := os.Stat(rcPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if userProvidedPath {
				return &errExitCode{code: 2, msg: fmt.Sprintf("shll setup shell: %s does not exist.", rcPath)}
			}
			return &errExitCode{code: 2, msg: fmt.Sprintf("shll setup shell: %s does not exist. shll won't create rc files. Create it first, or pass --rc-file <path>.", rcPath)}
		}
		fmt.Fprintf(stderr, "shll setup shell: stat %s: %v\n", rcPath, err)
		return errSilent
	}
	content, err := os.ReadFile(rcPath)
	if err != nil {
		fmt.Fprintf(stderr, "shll setup shell: read %s: %v\n", rcPath, err)
		return errSilent
	}

	newM, newOK, legacyM, legacyOK, partial := locateBlock(content)
	if partial {
		// Open-without-close sentinel — corrupted/partial. Guessing the bounds
		// risks corrupting the user's rc file, so refuse and direct manual cleanup.
		return &errExitCode{code: 2, msg: fmt.Sprintf("shll setup shell: %s has an shll block with an opening sentinel but no matching closing sentinel. Refusing to modify a corrupted block — fix or remove it manually, then re-run.", rcPath)}
	}

	// Pre-validate the companion PATH file (when --rc-file was not passed)
	// BEFORE modifying either file so a corrupt sentinel fails closed cleanly.
	var pathFile string
	if !userProvidedPath {
		pathFile = resolvePathFileFromDir(shell, filepath.Dir(rcPath))
		if pathContent, readErr := os.ReadFile(pathFile); readErr == nil {
			if _, _, pathPartial := findBlockWith(pathContent, pathOpenSentinel, pathCloseSentinel); pathPartial {
				return &errExitCode{code: 2, msg: fmt.Sprintf("shll setup shell: %s has an shll path block with an opening sentinel but no matching closing sentinel. Refusing to modify a corrupted block — fix or remove it manually, then re-run.", pathFile)}
			}
		} else if !errors.Is(readErr, os.ErrNotExist) {
			fmt.Fprintf(stderr, "shll setup shell: read %s: %v\n", pathFile, readErr)
			return errSilent
		}
	}

	pathChanged := false
	if pathFile != "" {
		changed, err := ensurePathBlock(pathFile, stderr)
		if err != nil {
			return err
		}
		pathChanged = changed
		if pathChanged && pathFile != rcPath {
			fmt.Fprintf(stdout, "Installed shll PATH wiring to %s.\n", pathFile)
		}
		// If pathFile and rcPath are the same file (e.g. darwin ~/.bash_profile),
		// re-read rcPath so the eval-block update operates on the latest bytes.
		if pathChanged && pathFile == rcPath {
			content, err = os.ReadFile(rcPath)
			if err != nil {
				fmt.Fprintf(stderr, "shll setup shell: read %s: %v\n", rcPath, err)
				return errSilent
			}
			newM, newOK, legacyM, legacyOK, _ = locateBlock(content)
		}
	}

	desired := buildBlockBody(wantLines(blockMatch{}, shell))

	switch {
	case !newOK && !legacyOK:
		// If the user hand-wrote a bare top-level `eval "$(shll shell-init ...)"`
		// line, adopt it in place so only one eval line exists in the rc file.
		if bareStart, bareEnd, hasBare := findBareEvalLine(content); hasBare {
			return replaceBareEvalLine(rcPath, content, desired, bareStart, bareEnd, stdout, stderr)
		}
		// No existing block — append a fresh one (plain O_APPEND, symlink-safe).
		return appendBlock(rcPath, content, desired, stdout, stderr)
	default:
		// One or both blocks exist — rewrite in place. Splice out every existing
		// shll block and insert the canonical 1-line eval block at the earliest
		// block position. Any stale lines (e.g. verbose _shll_bin/_rk_shims or a
		// former export line) in the removed range are dropped.
		return rewriteBlocks(rcPath, content, desired, newM, newOK, legacyM, legacyOK, pathChanged, stdout, stderr)
	}
}

// ensurePathBlock creates or updates the `# >>> shll path >>>` block in
// pathFile (e.g. ~/.zshenv or ~/.profile). Creates pathFile at mode 0644 when
// absent (fresh accounts rarely pre-create ~/.zshenv); uses symlink-preserving
// O_APPEND / EvalSymlinks→O_TRUNC when present. Returns changed=true iff bytes
// were written.
func ensurePathBlock(pathFile string, stderr io.Writer) (changed bool, err error) {
	desired := buildPathBlock()
	content, readErr := os.ReadFile(pathFile)
	if readErr != nil {
		if !errors.Is(readErr, os.ErrNotExist) {
			fmt.Fprintf(stderr, "shll setup shell: read %s: %v\n", pathFile, readErr)
			return false, errSilent
		}
		if err := os.WriteFile(pathFile, desired, 0o644); err != nil {
			fmt.Fprintf(stderr, "shll setup shell: write %s: %v\n", pathFile, err)
			return false, errSilent
		}
		return true, nil
	}

	m, ok, _ := findBlockWith(content, pathOpenSentinel, pathCloseSentinel)
	if !ok {
		block := desired
		if len(content) > 0 && content[len(content)-1] != '\n' {
			block = append([]byte("\n"), block...)
		}
		f, err := os.OpenFile(pathFile, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			fmt.Fprintf(stderr, "shll setup shell: open %s: %v\n", pathFile, err)
			return false, errSilent
		}
		if _, werr := f.Write(block); werr != nil {
			_ = f.Close()
			fmt.Fprintf(stderr, "shll setup shell: write %s: %v\n", pathFile, werr)
			return false, errSilent
		}
		if cerr := f.Close(); cerr != nil {
			fmt.Fprintf(stderr, "shll setup shell: close %s: %v\n", pathFile, cerr)
			return false, errSilent
		}
		return true, nil
	}

	merged := make([]byte, 0, len(content)-(m.end-m.start)+len(desired))
	merged = append(merged, content[:m.start]...)
	merged = append(merged, desired...)
	merged = append(merged, content[m.end:]...)
	if bytes.Equal(merged, content) {
		return false, nil
	}
	if err := writeFilePreservingSymlink(pathFile, merged, stderr); err != nil {
		return false, err
	}
	return true, nil
}

// replaceBareEvalLine replaces a hand-written top-level `eval "$(shll shell-init ...)"`
// line in place with the canonical sentinel-wrapped PATH + eval block using the
// symlink-preserving EvalSymlinks → O_TRUNC write strategy.
func replaceBareEvalLine(rcPath string, content, block []byte, start, end int, stdout, stderr io.Writer) error {
	merged := make([]byte, 0, len(content)-(end-start)+len(block))
	merged = append(merged, content[:start]...)
	merged = append(merged, block...)
	merged = append(merged, content[end:]...)
	if err := writeFilePreservingSymlink(rcPath, merged, stderr); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Installed shll shell integration to %s. Restart your shell or run: source %s\n", rcPath, rcPath)
	return nil
}

// writeFilePreservingSymlink resolves any symlink chain at rcPath and writes
// data via O_TRUNC to the underlying real file so dotfile-manager symlinks stay
// intact.
func writeFilePreservingSymlink(rcPath string, data []byte, stderr io.Writer) error {
	resolved, err := filepath.EvalSymlinks(rcPath)
	if err != nil {
		fmt.Fprintf(stderr, "shll setup shell: resolve symlink %s: %v\n", rcPath, err)
		return errSilent
	}
	f, err := os.OpenFile(resolved, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		fmt.Fprintf(stderr, "shll setup shell: open %s: %v\n", resolved, err)
		return errSilent
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		fmt.Fprintf(stderr, "shll setup shell: write %s: %v\n", resolved, werr)
		return errSilent
	}
	if cerr := f.Close(); cerr != nil {
		fmt.Fprintf(stderr, "shll setup shell: close %s: %v\n", resolved, cerr)
		return errSilent
	}
	return nil
}

// appendBlock writes a fresh block to the end of the rc file using plain O_APPEND
// (symlink-preserving). The trailing-newline guard prepends \n only when the file
// is non-empty AND does not already end in \n (empty files get no leading blank
// line).
func appendBlock(rcPath string, content, block []byte, stdout, stderr io.Writer) error {
	if len(content) > 0 && content[len(content)-1] != '\n' {
		block = append([]byte("\n"), block...)
	}
	f, err := os.OpenFile(rcPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		fmt.Fprintf(stderr, "shll setup shell: open %s: %v\n", rcPath, err)
		return errSilent
	}
	if _, werr := f.Write(block); werr != nil {
		_ = f.Close()
		fmt.Fprintf(stderr, "shll setup shell: write %s: %v\n", rcPath, werr)
		return errSilent
	}
	if cerr := f.Close(); cerr != nil {
		fmt.Fprintf(stderr, "shll setup shell: close %s: %v\n", rcPath, cerr)
		return errSilent
	}
	fmt.Fprintf(stdout, "Installed shll shell integration to %s. Restart your shell or run: source %s\n", rcPath, rcPath)
	return nil
}

// rewriteBlocks performs an in-place rewrite: it splices out every existing shll
// block (new and/or legacy) and inserts the merged block at the position of the
// earliest removed block. This is read-modify-write, so the symlink chain is
// resolved before an O_TRUNC write to the real file (EvalSymlinks→O_TRUNC) — the
// same strategy uninstall uses. When the resulting content is byte-identical to
// the original (the desired eval-only block already the sole new-sentinel block),
// the file is left untouched and a no-op message is emitted (idempotency).
func rewriteBlocks(rcPath string, content, block []byte, newM blockMatch, newOK bool, legacyM blockMatch, legacyOK bool, pathChanged bool, stdout, stderr io.Writer) error {
	// Determine the insertion anchor (earliest existing block start) and splice out
	// all existing block ranges. Ranges never overlap (distinct sentinels), so we
	// remove from the later range first to keep indices valid.
	insertAt := -1
	type rng struct{ start, end int }
	var ranges []rng
	if newOK {
		ranges = append(ranges, rng{newM.start, newM.end})
	}
	if legacyOK {
		ranges = append(ranges, rng{legacyM.start, legacyM.end})
	}
	for _, r := range ranges {
		if insertAt == -1 || r.start < insertAt {
			insertAt = r.start
		}
	}
	// Remove ranges in descending start order so earlier indices stay valid.
	if len(ranges) == 2 && ranges[0].start > ranges[1].start {
		ranges[0], ranges[1] = ranges[1], ranges[0]
	}
	work := content
	for i := len(ranges) - 1; i >= 0; i-- {
		r := ranges[i]
		spliced := make([]byte, 0, len(work)-(r.end-r.start))
		spliced = append(spliced, work[:r.start]...)
		spliced = append(spliced, work[r.end:]...)
		work = spliced
	}
	// insertAt now indexes into `work` (removals at >= insertAt shift only content
	// after the anchor, so the anchor index itself is unchanged).
	merged := make([]byte, 0, len(work)+len(block))
	merged = append(merged, work[:insertAt]...)
	merged = append(merged, block...)
	merged = append(merged, work[insertAt:]...)

	if bytes.Equal(merged, content) {
		if !pathChanged {
			fmt.Fprintf(stderr, "shll setup shell: already installed in %s (no changes).\n", rcPath)
		} else {
			fmt.Fprintf(stdout, "Installed shll shell integration to %s. Restart your shell or run: source %s\n", rcPath, rcPath)
		}
		return nil
	}

	if err := writeFilePreservingSymlink(rcPath, merged, stderr); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Installed shll shell integration to %s. Restart your shell or run: source %s\n", rcPath, rcPath)
	return nil
}

// runShellSetupPrint implements --print mode. Resolves shell + rc file the
// same way as default, still errors on missing rc file (the user may be
// debugging exactly that), then prints the exact managed block(s) to stdout
// with no surrounding messages. It modifies NO file.
//
// With --rc-file, prints only the 1-line `# >>> shll >>>` eval block that would
// be written to that file; without --rc-file, prints both the `# >>> shll path >>>`
// block and the `# >>> shll >>>` eval block.
func runShellSetupPrint(shell, rcPath string, userProvidedPath bool, stdout, stderr io.Writer) error {
	if _, err := os.Stat(rcPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &errExitCode{code: 2, msg: fmt.Sprintf("shll setup shell: %s does not exist.", rcPath)}
		}
		fmt.Fprintf(stderr, "shll setup shell: stat %s: %v\n", rcPath, err)
		return errSilent
	}
	if !userProvidedPath {
		if _, err := stdout.Write(buildPathBlock()); err != nil {
			fmt.Fprintf(stderr, "shll setup shell: write stdout: %v\n", err)
			return errSilent
		}
	}
	if _, err := stdout.Write(buildBlock(shell)); err != nil {
		fmt.Fprintf(stderr, "shll setup shell: write stdout: %v\n", err)
		return errSilent
	}
	return nil
}

// runShellSetupUninstall implements --uninstall mode. Removes every shll-managed
// block (`# >>> shll >>>`, legacy `# >>> shll shell-init >>>`, and
// `# >>> shll path >>>`). Without --rc-file, cleans both the interactive rc
// file and the login PATH file(s) (~/.zshenv for zsh; ~/.profile and
// ~/.bash_profile for bash). With --rc-file, touches only the named file.
//
// Missing files or absent blocks are benign no-ops (exit 0). Symlinks are
// preserved via EvalSymlinks → O_TRUNC.
func runShellSetupUninstall(shell, rcPath string, userProvidedPath bool, stdout, stderr io.Writer) error {
	targets := []string{rcPath}
	if !userProvidedPath {
		dir := filepath.Dir(rcPath)
		var extra []string
		switch shell {
		case "zsh":
			extra = []string{filepath.Join(dir, ".zshenv")}
		case "bash":
			extra = bashPathCandidateFiles(dir)
		}
		for _, p := range extra {
			if filepath.Clean(p) != filepath.Clean(rcPath) {
				targets = append(targets, p)
			}
		}
	}

	anyRemoved := false
	anyExisted := false
	for _, target := range targets {
		existed, removed, err := uninstallBlocksFromFile(target, stdout, stderr)
		if err != nil {
			return err
		}
		if existed {
			anyExisted = true
		}
		if removed {
			anyRemoved = true
		}
	}

	if !anyRemoved {
		if !anyExisted {
			fmt.Fprintf(stderr, "shll setup shell: %s does not exist (nothing to uninstall).\n", rcPath)
		} else {
			fmt.Fprintf(stderr, "shll setup shell: not installed in %s (nothing to uninstall).\n", rcPath)
		}
	}
	return nil
}

// uninstallBlocksFromFile removes any `# >>> shll >>>`, legacy
// `# >>> shll shell-init >>>`, and `# >>> shll path >>>` blocks from target.
func uninstallBlocksFromFile(target string, stdout, stderr io.Writer) (existed, removed bool, err error) {
	if _, statErr := os.Stat(target); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return false, false, nil
		}
		fmt.Fprintf(stderr, "shll setup shell: stat %s: %v\n", target, statErr)
		return false, false, errSilent
	}
	content, readErr := os.ReadFile(target)
	if readErr != nil {
		fmt.Fprintf(stderr, "shll setup shell: read %s: %v\n", target, readErr)
		return true, false, errSilent
	}

	type rng struct{ start, end int }
	var ranges []rng
	if m, ok, _ := findBlockWith(content, openSentinel, closeSentinel); ok {
		ranges = append(ranges, rng{m.start, m.end})
	}
	if m, ok, _ := findBlockWith(content, legacyOpenSentinel, legacyCloseSentinel); ok {
		ranges = append(ranges, rng{m.start, m.end})
	}
	if m, ok, _ := findBlockWith(content, pathOpenSentinel, pathCloseSentinel); ok {
		ranges = append(ranges, rng{m.start, m.end})
	}
	if len(ranges) == 0 {
		return true, false, nil
	}

	// Sort ascending by start so reverse-order splicing keeps earlier indices valid.
	for i := 1; i < len(ranges); i++ {
		for j := i; j > 0 && ranges[j-1].start > ranges[j].start; j-- {
			ranges[j-1], ranges[j] = ranges[j], ranges[j-1]
		}
	}
	modified := content
	for i := len(ranges) - 1; i >= 0; i-- {
		r := ranges[i]
		spliced := make([]byte, 0, len(modified)-(r.end-r.start))
		spliced = append(spliced, modified[:r.start]...)
		spliced = append(spliced, modified[r.end:]...)
		modified = spliced
	}
	if writeErr := writeFilePreservingSymlink(target, modified, stderr); writeErr != nil {
		return true, false, writeErr
	}
	fmt.Fprintf(stdout, "Removed shll shell integration from %s.\n", target)
	return true, true, nil
}
