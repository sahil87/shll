package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

// agent_setup.go implements the agent half of `shll setup` (`shll setup agent`;
// hidden compat spelling `shll agent-setup`) — mechanically place ONE thin Agent
// Skill (the toolkit bootstrap) into the harnesses' global skills directories, then
// delegate HexoKit's dashboard-hook wiring to `hexokit agent teardown` (when the
// installed hexokit has it) followed by `hexokit agent setup` (Constitution III/IV —
// compose, don't absorb). It graduates the cross-toolkit harness wiring from
// hexokit (a leaf tool) to shll (the manager).
//
// Placement is two-tiered (the skill standard's Placement-directories rule): the
// open-standard ~/.agents/skills/ write is unconditional; the brand-surface
// ~/.claude/skills/ write is GATED on the `claude` CLI being on PATH (a pure
// proc.LookPath probe — no subprocess). The gate never deletes: --uninstall and
// the staleness probe cover BOTH paths regardless of gate state.
//
// The skill directories are shll-OWNED, so there is no merge, no sentinel, no
// diff-and-confirm: install = write, re-run/upgrade = overwrite (idempotent by
// construction), --uninstall = delete. This file performs plain file I/O plus the
// hexokit delegation subprocesses via internal/proc (Constitution I): on install, a
// captured `hexokit agent --help` capability probe, `hexokit agent teardown` when the
// probe lists it, then `hexokit agent setup`; on --uninstall, `hexokit agent setup
// --uninstall` alone.

// agentSetupErrPrefix is the diagnostic prefix stamped on this command's stderr.
const agentSetupErrPrefix = "shll setup agent"

// skillDirName is the Agent-Skill directory (and `name:` frontmatter value) placed at
// each target. It satisfies the agentskills.io portable-name rule
// (^[a-z0-9]+(-[a-z0-9]+)*$) and MUST equal the frontmatter `name:` — the same string
// is used for both so they cannot drift. Named per code-quality.md (no magic strings).
const skillDirName = "shll-toolkit"

// skillFileName is the SKILL.md filename the Agent Skills open standard requires
// inside each skill directory (<dir>/<name>/SKILL.md).
const skillFileName = "SKILL.md"

// agentSkillDescriptionMaxLen is the agentskills.io cap on the `description`
// frontmatter field (the skill standard's placed-skill conformance rule),
// deliberately enforced as a BYTE budget: len() over the UTF-8 string, stricter
// than the spec's character count (multi-byte runes like em-dashes spend extra
// budget), so a pass holds under any reading of the spec. The roster-generated
// description must stay under it — the description is activation vocabulary;
// operational prose belongs in the skill BODY, which is read at activation
// (compress + relocate, q8i5). Enforced by
// TestAgentSetup_DescriptionWithinAgentSkillsCap.
const agentSkillDescriptionMaxLen = 1024

// agentSkillContent is the canonical bytes of the placed SKILL.md — the toolkit
// bootstrap skill. Portable frontmatter carries `name` + `description` ONLY (the
// OpenCode-recognized common subset, valid on all four harnesses); `name` equals
// skillDirName. The description front-loads trigger vocabulary — the tool names AND
// each tool's task-domain phrase (Roster.SkillHint) — for implicit activation: the
// description is the only text in an agent's context BEFORE the skill is invoked, so
// task-shaped requests ("create a worktree") must match there, not just tool names.
// The body stays thin — it teaches the runtime two-step plus one `shll standards`
// pointer, deferring the live tool list to `shll skill` (re-derived at request time,
// Constitution II). This is an agent-setup artifact (neither a published standard nor
// a `<tool> skill` bundle), so it is built here from the Roster (Constitution III —
// one source of truth), not maintained as a docs-site file.
var agentSkillContent = `---
name: ` + skillDirName + `
description: ` + agentSkillDescription() + `
---
# HexoKit toolkit

This machine has the HexoKit toolkit installed. Before driving one of its tools:

1. ` + "`shll skill`" + ` — the installed tools, one line each
2. ` + "`shll skill <tool>`" + ` — that tool's full agent skill bundle (when to use it,
   composition patterns, output and exit-code contracts, gotchas). A large-scope tool's
   core bundle lists topic pages; ` + "`shll skill <tool> <topic>`" + ` serves one on demand.

HexoKit also has agent-proactive capabilities — visual display in a browser window (HTML, diagrams, reports, a local dev server), push notifications, and running VS Code palette commands inside the user's code editor (` + "`rk code exec`" + ` — refresh a PR list, open a diff, focus a view); see ` + "`shll skill hexokit`" + ` (and ` + "`shll skill hexokit code`" + ` for the editor bridge). The user may be viewing the session remotely through HexoKit's web dashboard, where ` + "`open`" + `/` + "`xdg-open`" + ` and localhost URLs never reach them and publishing to a hosted artifact page (e.g. claude.ai) forces them off the dashboard — ` + "`shll skill hexokit`" + ` carries the proxied-iframe recipe for both cases. When the user asks for a tutorial, tour, or onboarding of HexoKit or its web dashboard, read ` + "`shll skill hexokit tutorial`" + ` and follow it.

For toolkit-repo development, ` + "`shll standards`" + ` enumerates the binding CLI standards.
`

// agentSkillDescription builds the frontmatter description line from the Roster, one
// `task-domain phrase (tool)` clause per tool, so both the tool names and the task
// vocabulary act as activation triggers. A tool with LegacyNames renders every token
// (`hexokit/rk/run-kit`) — the aliases are trigger vocabulary too. Each non-empty
// ProactiveHint is then appended verbatim (Roster order) as an additional sentence
// AFTER the tool clauses and BEFORE the closing two-step pointer — the extra per-tool
// trigger vocabulary (today only hexokit carries one). Single-sourced with the Roster
// so the description cannot drift from the managed set; the output MUST stay a single
// line (YAML frontmatter value — asserted by TestAgentSetup_DescriptionSingleLine).
func agentSkillDescription() string {
	clauses := make([]string, 0, len(Roster))
	var proactive []string
	for _, t := range Roster {
		name := strings.Join(append([]string{t.Name}, t.LegacyNames...), "/")
		clauses = append(clauses, fmt.Sprintf("%s (%s)", t.SkillHint, name))
		if t.ProactiveHint != "" {
			proactive = append(proactive, t.ProactiveHint)
		}
	}
	desc := "Use when driving any HexoKit toolkit CLI or shll — " +
		strings.Join(clauses, ", ") + "."
	if len(proactive) > 0 {
		desc += " " + strings.Join(proactive, " ")
	}
	return desc +
		" Run `shll skill` to list the tools; read `shll skill <tool>` before using one."
}

// claudeToolName is the Claude Code CLI binary name — the PATH probe
// (proc.LookPath) that gates the claudeSkillRelDir write. Named per
// code-quality.md (no magic strings).
const claudeToolName = "claude"

// claudeSkillRelDir is the gated-tier entry of skillTargetRelDirs: deployed only
// when claudeToolName resolves on PATH ("if you run Claude Code, claude is on
// PATH"). Named per code-quality.md (no magic strings).
const claudeSkillRelDir = ".claude/skills"

// agentFallbackSystemBinDirs lists the standard system/Homebrew bin directories
// appended to PATH (when existing and not already present) by buildAgentSetupPath
// after $HOME/.local/bin. Daemon-triggered updates (UpdateChip / systemd / launchd)
// often inherit a minimal PATH (/usr/bin:/bin); without these fallback dirs,
// `hexokit agent teardown` wipes hooks while LookPath("claude") and `hexokit agent
// setup` silently miss installed agent CLIs.
//
// Declared as a package-level var (mirroring osGoos in shell_setup.go) so unit
// tests can substitute temp directories cleanly with t.Cleanup. These locate
// third-party agent CLIs rather than shll's own install prefix (shll lives under
// shll/bin, so os.Executable() cannot derive them).
var agentFallbackSystemBinDirs = []string{
	"/opt/homebrew/bin",
	"/usr/local/bin",
	"/home/linuxbrew/.linuxbrew/bin",
}

// isExistingDir reports whether dir is a non-empty path to an existing directory.
func isExistingDir(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// agentRkShimsDir returns ${XDG_DATA_HOME:-$HOME/.local/share}/rk/shims from env,
// or "" when neither XDG_DATA_HOME nor HOME is set. Matches shell_init.go's _rk_shims.
func agentRkShimsDir(env func(string) string) string {
	if xdg := strings.TrimSpace(env("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(filepath.Clean(xdg), "rk", "shims")
	}
	if home := strings.TrimSpace(env("HOME")); home != "" {
		return filepath.Join(filepath.Clean(home), ".local", "share", "rk", "shims")
	}
	return ""
}

// agentShllBinDir returns <shll-home>/bin derived strictly from env (without
// falling back to os.UserHomeDir when env carries none of SHLL_HOME,
// XDG_DATA_HOME, or HOME).
func agentShllBinDir(env func(string) string) string {
	if strings.TrimSpace(env(releases.EnvShllHome)) == "" &&
		strings.TrimSpace(env("XDG_DATA_HOME")) == "" &&
		strings.TrimSpace(env("HOME")) == "" {
		return ""
	}
	home, err := releases.ManagedHomeWithEnv(env)
	if err != nil {
		return ""
	}
	return releases.BinDir(home)
}

// indexInPath returns the first index of dir in entries (compared via
// filepath.Clean) and true when found, or (-1, false) otherwise.
func indexInPath(entries []string, dir string) (int, bool) {
	if dir == "" {
		return -1, false
	}
	want := filepath.Clean(dir)
	for i, e := range entries {
		if filepath.Clean(e) == want {
			return i, true
		}
	}
	return -1, false
}

// insertAt returns a slice with val inserted at index idx without modifying the
// relative order of existing elements.
func insertAt(entries []string, idx int, val string) []string {
	out := make([]string, 0, len(entries)+1)
	out = append(out, entries[:idx]...)
	out = append(out, val)
	out = append(out, entries[idx:]...)
	return out
}

// buildAgentSetupPath constructs an augmented PATH from env that ensures agent
// setup and skill refresh can locate shll/hexokit/gig and third-party agent CLIs
// even under a minimal daemon PATH (systemd / launchd):
//
//  1. Existing PATH entries keep their exact original order (never reordered).
//  2. Managed toolkit dirs (rk/shims and shll/bin), when existing on disk and
//     absent from PATH, are placed ahead while keeping rk/shims ahead of shll/bin
//     without reordering existing entries.
//  3. Existing standard user/Homebrew fallback dirs ($HOME/.local/bin,
//     /opt/homebrew/bin, /usr/local/bin, /home/linuxbrew/.linuxbrew/bin) are
//     appended at the end when not already present (preserving user PATH precedence).
func buildAgentSetupPath(env func(string) string) string {
	if env == nil {
		env = os.Getenv
	}
	var entries []string
	for _, raw := range filepath.SplitList(env("PATH")) {
		if raw != "" {
			entries = append(entries, raw)
		}
	}

	rkShims := agentRkShimsDir(env)
	shllBin := agentShllBinDir(env)
	rkIdx, hasRk := indexInPath(entries, rkShims)
	shllIdx, hasShll := indexInPath(entries, shllBin)
	addRk := !hasRk && isExistingDir(rkShims)
	addShll := !hasShll && isExistingDir(shllBin)
	if addRk && addShll && filepath.Clean(rkShims) == filepath.Clean(shllBin) {
		addShll = false
	}

	switch {
	case addRk && addShll:
		entries = append([]string{rkShims, shllBin}, entries...)
	case addShll:
		if hasRk {
			entries = insertAt(entries, rkIdx+1, shllBin)
		} else {
			entries = insertAt(entries, 0, shllBin)
		}
	case addRk:
		if hasShll {
			entries = insertAt(entries, shllIdx, rkShims)
		} else {
			entries = insertAt(entries, 0, rkShims)
		}
	}

	fallbacks := make([]string, 0, 1+len(agentFallbackSystemBinDirs))
	if home := strings.TrimSpace(env("HOME")); home != "" {
		fallbacks = append(fallbacks, filepath.Join(filepath.Clean(home), ".local", "bin"))
	}
	fallbacks = append(fallbacks, agentFallbackSystemBinDirs...)
	for _, dir := range fallbacks {
		if !isExistingDir(dir) {
			continue
		}
		if _, exists := indexInPath(entries, dir); exists {
			continue
		}
		entries = append(entries, dir)
	}

	return strings.Join(entries, string(os.PathListSeparator))
}

// applyAgentSetupPath temporarily sets the process PATH to pathVal so
// proc.LookPath and exec.CommandContext resolve CLIs in the augmented PATH,
// returning a defer-safe cleanup that restores the prior PATH (or unsets it if
// it was originally unset).
func applyAgentSetupPath(pathVal string) func() {
	orig, hadOrig := os.LookupEnv("PATH")
	if pathVal == "" || (hadOrig && pathVal == orig) {
		return func() {}
	}
	_ = os.Setenv("PATH", pathVal)
	return func() {
		if hadOrig {
			_ = os.Setenv("PATH", orig)
		} else {
			_ = os.Unsetenv("PATH")
		}
	}
}

// agentPathEnv returns the single-entry Request.Env override for pathVal, or
// nil when pathVal is empty.
func agentPathEnv(pathVal string) []string {
	if pathVal == "" {
		return nil
	}
	return []string{"PATH=" + pathVal}
}

// skillTargetRelDirs are ALL the global skill-DIRECTORY paths (relative to $HOME)
// at which the toolkit bootstrap skill can be placed — the minimal covering set
// for all four harnesses (verified 2026-07-18):
//
//   - .agents/skills — the agentskills.io open-standard path: read natively by Codex
//     (USER scope) and compat-read by Cursor and OpenCode. UNCONDITIONAL tier:
//     always written.
//   - .claude/skills — Claude Code, which does NOT read ~/.agents/. GATED tier:
//     written only when the `claude` CLI is on PATH (skillInstallRelDirs), so a
//     machine without Claude Code gets no ~/.claude/ tree.
//
// This is the full CANDIDATE set: --uninstall and the staleness probe
// (agentSkillPlacementState) cover ALL of it regardless of the gate, so an
// existing ~/.claude placement still reports staleness and removes cleanly on a
// machine where `claude` has since disappeared. The gate suppresses ALL writes
// to the gated surface while it is closed — a gate-closed install or refresh
// leaves a pre-existing ~/.claude copy byte-untouched (never deleted, never
// rewritten); it converges on the first refresh after `claude` returns to PATH
// (the post-hoc pickup property, refreshPlacedAgentSkills). Any future harness
// adopting the open standard picks up ~/.agents/skills automatically.
var skillTargetRelDirs = []string{
	".agents/skills",
	claudeSkillRelDir,
}

// skillInstallRelDirs returns the subset of skillTargetRelDirs an install writes
// NOW: the unconditional open-standard dir plus each gated brand dir whose brand
// CLI is on PATH (today: claudeSkillRelDir gated on claudeToolName). The lookup is
// a pure PATH probe (proc.LookPath — no subprocess); tests swap that package-level
// seam to force the gate without touching the real PATH.
func skillInstallRelDirs() []string {
	dirs := make([]string, 0, len(skillTargetRelDirs))
	for _, rel := range skillTargetRelDirs {
		if rel == claudeSkillRelDir && !proc.LookPath(claudeToolName) {
			continue
		}
		dirs = append(dirs, rel)
	}
	return dirs
}

// agentSetupSub is the hidden deprecated top-level spelling of shll's OWN agent
// half — the cobra `Use:` token of the old `shll agent-setup` command, kept
// registered (Hidden, silent) for one release cycle because an OLD binary's
// `shll update` self-refresh executes `shll agent-setup --yes` against the NEW
// binary across the release boundary. The new binary's own refreshArgv emits the
// new spelling (`shll setup agent`, built from setupSub/setupAgentLeaf in
// setup.go). The hexokit delegation never shared this token — run-kit renamed
// its command family to the two-token `agent setup` (hexokitAgentSetupArgs).
// Named per code-quality.md (no magic strings).
const agentSetupSub = "agent-setup"

// hexokitAgentSetupArgs is the HexoKit hook-wiring command family in its post-rename
// two-token spelling `hexokit agent setup` (run-kit PR #620; first shipped in
// v3.16.23). The prior `agent-setup` spelling is deprecated upstream and
// prints a deprecation warning on every delegation. Deliberately no version probe and
// no old-spelling fallback: the delegation is a best-effort adjunct (warn-and-continue
// below), and `shll update`'s refresh runs after the roster loop has just upgraded
// hexokit, so the new family exists by construction there.
var hexokitAgentSetupArgs = []string{"agent", "setup"}

// hexokitAgentTeardownArgs is HexoKit's hook-removal command `hexokit agent
// teardown` (hexokit PR #1321, "Hooks through gig events"; first expected in
// v3.34.2). It removes every hook hexokit installed — the gig-routed ones and the
// legacy run-kit-marked ones older hexokits wrote. The install path runs it right
// before `hexokit agent setup`, so each run moves a machine off the legacy hooks and
// reinstalls hexokit's current ones (idempotent; it rewrites agent config each run).
var hexokitAgentTeardownArgs = []string{"agent", "teardown"}

// hexokitAgentHelpArgs is the teardown capability probe: the PARENT `hexokit agent
// --help` listing, which names every `agent` subcommand. Deliberately NOT
// `hexokit agent teardown --help` — on a hexokit without teardown, cobra falls back to
// the parent help and exits 0, so that probe cannot tell the two apart.
var hexokitAgentHelpArgs = []string{"agent", "--help"}

// hexokitAgentTeardownToken is the subcommand name the probe looks for, as a literal
// substring of the captured parent help (code-quality.md: no regex on tool output).
// Help from a hexokit without teardown never mentions the word.
const hexokitAgentTeardownToken = "teardown"

// hexokitAgentProbeTimeout bounds the captured `hexokit agent --help` probe, so a
// hung hexokit cannot stall an install or update (Constitution I). Matches the 2s
// convention of the other capability probes (versionTimeout, skillProbeTimeout).
const hexokitAgentProbeTimeout = 2 * time.Second

// hooksRemovedWarnFmt is the warning printed when `hexokit agent teardown` exited 0
// and the `hexokit agent setup` that follows then failed: the old hooks are gone and
// no new ones are installed, which is worse than before the run. The first %s is the
// diagnostic prefix; the second describes the setup failure ("exited 1" or the error).
const hooksRemovedWarnFmt = "%s: hexokit agent setup %s after hexokit agent teardown removed the agent hooks — the hooks are NOT installed; restore them with `shll setup agent`\n"

// hexokitToolName is the HexoKit binary name (its roster Name) — the subprocess
// target for delegateHexokitAgentSetup's `hexokit agent setup` delegation
// (Constitution III/IV — compose, don't absorb), and matched against Roster entry
// names by uninstall.go's daemon-stop hint. Named per code-quality.md (no magic
// strings).
const hexokitToolName = "hexokit"

// agentSetupYesUsage is the cobra usage string for --yes/-y on the agent-setup
// surface (`shll setup agent`, the hidden `shll agent-setup`, and bare
// `shll setup`, whose --yes forwards to the same place).
// Distinct from uninstall.go's yesFlagUsage because the prompt being skipped is not
// shll's own (the skill placement is promptless by construction) — it belongs to the
// delegated `hexokit agent setup`, whose hook-wiring confirmation would otherwise hang
// an unattended run (a pane TTY with nobody attached is structurally undetectable, so
// the consent must be explicit, never TTY-derived).
const agentSetupYesUsage = "pass --yes to the hexokit agent setup delegation (assume yes — for unattended runs)"

// agentSetupCmdSpec carries the per-spelling surface differences between the new
// `shll setup agent` subcommand and the hidden deprecated `shll agent-setup`
// top-level command. Both spellings are built by buildAgentSetupCmd from a spec,
// so their flag sets and behavior share construction and cannot drift.
type agentSetupCmdSpec struct {
	use    string
	short  string
	long   string
	hidden bool
}

// newAgentSetupCmd builds the hidden deprecated `shll agent-setup` top-level
// command. Its Short/Long carry only the rename pointer — the full help moved to
// `shll setup agent` (setupAgentLong).
func newAgentSetupCmd() *cobra.Command {
	return buildAgentSetupCmd(agentSetupCmdSpec{
		use:   agentSetupSub,
		short: "renamed to `shll setup agent` (hidden; kept for one release cycle)",
		long: "Renamed to `shll setup agent`. This old spelling still works — hidden and\n" +
			"silent — for one release cycle, then it will be removed. See `shll setup agent --help`.",
		hidden: true,
	})
}

// buildAgentSetupCmd is the shared parameterized builder for both agent-half
// spellings (new `setup agent` subcommand and hidden `agent-setup` top-level).
func buildAgentSetupCmd(spec agentSetupCmdSpec) *cobra.Command {
	var (
		printMode     bool
		uninstallMode bool
		yesMode       bool
	)
	cmd := &cobra.Command{
		Use:           spec.use,
		Short:         spec.short,
		Long:          spec.long,
		Hidden:        spec.hidden,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAgentSetup(cmd.Context(), os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr(), printMode, uninstallMode, yesMode)
		},
	}
	cmd.Flags().BoolVar(&printMode, "print", false, "print the SKILL.md content and target paths, do not write any file")
	cmd.Flags().BoolVar(&uninstallMode, "uninstall", false, "remove both placed shll-toolkit skill directories")
	cmd.Flags().BoolVarP(&yesMode, yesFlag, yesFlagShorthand, false, agentSetupYesUsage)
	return cmd
}

// resolveSkillTargets returns the absolute SKILL.md paths (one per skillTargetRelDirs
// entry) under $HOME — the ALL-CANDIDATES view used by --uninstall and the
// staleness probe, both of which keep covering both paths regardless of the gate.
// An empty $HOME yields no targets (nothing to place).
func resolveSkillTargets(env func(string) string) []string {
	return skillTargetsUnder(env, skillTargetRelDirs)
}

// resolveInstallTargets returns the absolute SKILL.md paths an install (or
// --print) would write NOW — the GATED subset (skillInstallRelDirs) under $HOME.
// An empty $HOME yields no targets (nothing to place).
func resolveInstallTargets(env func(string) string) []string {
	return skillTargetsUnder(env, skillInstallRelDirs())
}

// skillTargetsUnder maps relative skill directories to absolute SKILL.md paths under
// $HOME — the single derivation both target views share.
func skillTargetsUnder(env func(string) string, relDirs []string) []string {
	home := env("HOME")
	if home == "" {
		return nil
	}
	out := make([]string, 0, len(relDirs))
	for _, rel := range relDirs {
		out = append(out, filepath.Join(home, rel, skillDirName, skillFileName))
	}
	return out
}

// runAgentSetup is the implementation seam, extracted from the cobra factory so
// agent_setup_test.go can drive it with bytes.Buffer writers, a controlled env
// (HOME → t.TempDir()), and a fake proc.Runner.
//
//	env           resolves $HOME for skill-path derivation.
//	printMode     print the content + paths, touch nothing, no delegation.
//	uninstallMode delete both skill directories, then delegate hexokit's uninstall.
//	yes           forward --yes to the hexokit delegation (skips its confirmation
//	              prompt for unattended runs). A no-op under printMode, which never
//	              delegates — deliberately NOT a usage error, unlike --print+--uninstall,
//	              because the combination is harmless rather than contradictory.
func runAgentSetup(ctx context.Context, env func(string) string, stdout, stderr io.Writer, printMode, uninstallMode, yes bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if printMode && uninstallMode {
		return &errExitCode{code: usageExitCode, msg: agentSetupErrPrefix + ": --print and --uninstall are mutually exclusive"}
	}

	// Augment PATH before LookPath("claude") and any hexokit delegation so
	// daemon-triggered runs (systemd/launchd minimal PATH) still discover
	// installed agent CLIs and gig, preserving user PATH precedence and keeping
	// rk/shims + shll/bin ahead. Restored on return so no caller state leaks.
	agentPath := buildAgentSetupPath(env)
	restorePath := applyAgentSetupPath(agentPath)
	defer restorePath()
	childEnv := agentPathEnv(agentPath)

	// --print: emit the content + the target paths a real install would write NOW
	// (the gate-reflecting set), touch nothing (no delegation).
	if printMode {
		return runAgentPrint(resolveInstallTargets(env), stdout, stderr)
	}
	if uninstallMode {
		// Uninstall covers ALL candidates regardless of the gate, so a pre-existing
		// ~/.claude placement removes cleanly even where `claude` has disappeared.
		return runAgentUninstall(ctx, resolveSkillTargets(env), yes, childEnv, stdout, stderr)
	}
	return runAgentInstall(ctx, resolveInstallTargets(env), yes, childEnv, stdout, stderr)
}

// runAgentPrint writes the canonical SKILL.md content followed by the target paths
// it WOULD be written to — the gate-reflecting install set resolved by the caller,
// so on a no-`claude` machine only the ~/.agents/skills/ path is listed — and
// modifies nothing. It does not delegate to hexokit.
func runAgentPrint(targets []string, stdout, stderr io.Writer) error {
	if _, err := io.WriteString(stdout, agentSkillContent); err != nil {
		fmt.Fprintf(stderr, "%s: write stdout: %v\n", agentSetupErrPrefix, err)
		return errSilent
	}
	fmt.Fprintln(stdout, "\nTarget paths:")
	for _, p := range targets {
		fmt.Fprintf(stdout, "  %s\n", p)
	}
	return nil
}

// runAgentInstall writes the canonical SKILL.md to every given target path (the
// gate-reflecting install set resolved by the caller — on a no-`claude` machine the
// ~/.claude/skills/ target is absent, so no ~/.claude/ tree is created; the gate
// never deletes a pre-existing one), creating the skill directory as needed (shll
// owns it), printing a per-path written/updated/unchanged summary, then delegates
// hexokit's harness hooks.
func runAgentInstall(ctx context.Context, targets []string, yes bool, childEnv []string, stdout, stderr io.Writer) error {
	content := []byte(agentSkillContent)
	anyFailed := false
	for _, path := range targets {
		if err := placeSkill(path, content, stdout, stderr); err != nil {
			anyFailed = true
		}
	}

	// Delegate hexokit's harness hooks (Constitution III/IV): tear down the hooks
	// hexokit installed (when the installed hexokit has teardown), then set them up
	// again. Setup runs whatever teardown did. Skip silently when hexokit is absent
	// (Constitution V).
	tornDown := delegateHexokitAgentTeardown(ctx, yes, childEnv, stderr)
	delegateHexokitAgentSetup(ctx, false, yes, tornDown, childEnv, stderr)

	if anyFailed {
		return errSilent
	}
	return nil
}

// placeSkill writes content to a single target SKILL.md path, creating its parent
// skill directory when absent. It reports one of three states per path:
//
//   - "wrote"     — the file did not exist (first placement).
//   - "unchanged" — the file existed and already held the canonical bytes (idempotent
//     re-run — no write is performed).
//   - "updated"   — the file existed with different bytes and was overwritten.
func placeSkill(path string, content []byte, stdout, stderr io.Writer) error {
	existing, err := os.ReadFile(path)
	switch {
	case err == nil:
		// File exists — compare before writing so a no-op re-run is reported as such.
		if bytes.Equal(existing, content) {
			fmt.Fprintf(stdout, "unchanged  %s\n", path)
			return nil
		}
		if werr := os.WriteFile(path, content, 0o644); werr != nil {
			fmt.Fprintf(stderr, "%s: write %s: %v\n", agentSetupErrPrefix, path, werr)
			return errSilent
		}
		fmt.Fprintf(stdout, "updated    %s\n", path)
		return nil
	case errors.Is(err, os.ErrNotExist):
		// New placement — create the skill directory (shll owns it), then write.
		if derr := os.MkdirAll(filepath.Dir(path), 0o755); derr != nil {
			fmt.Fprintf(stderr, "%s: create %s: %v\n", agentSetupErrPrefix, filepath.Dir(path), derr)
			return errSilent
		}
		if werr := os.WriteFile(path, content, 0o644); werr != nil {
			fmt.Fprintf(stderr, "%s: write %s: %v\n", agentSetupErrPrefix, path, werr)
			return errSilent
		}
		fmt.Fprintf(stdout, "wrote      %s\n", path)
		return nil
	default:
		// A non-not-exist read error (permission, etc.) — surface and skip this path.
		fmt.Fprintf(stderr, "%s: read %s: %v\n", agentSetupErrPrefix, path, err)
		return errSilent
	}
}

// runAgentUninstall removes each placed skill DIRECTORY (the shll-toolkit dir under
// each target, not just the SKILL.md file), then delegates `hexokit agent setup
// --uninstall`. The caller passes the ALL-CANDIDATES set (both paths regardless of
// the placement gate), so a pre-existing ~/.claude placement removes cleanly on a
// machine where `claude` has since disappeared. Removing an shll-owned directory is
// safe and needs no confirmation.
func runAgentUninstall(ctx context.Context, targets []string, yes bool, childEnv []string, stdout, stderr io.Writer) error {
	anyFailed := false
	for _, path := range targets {
		dir := filepath.Dir(path) // .../shll-toolkit
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stdout, "absent     %s\n", dir)
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(stderr, "%s: remove %s: %v\n", agentSetupErrPrefix, dir, err)
			anyFailed = true
			continue
		}
		fmt.Fprintf(stdout, "removed    %s\n", dir)
	}

	// Delegate hexokit's own uninstall (hexokit removes its hooks through its own
	// teardown path, so no separate teardown call here).
	delegateHexokitAgentSetup(ctx, true, yes, false, childEnv, stderr)

	if anyFailed {
		return errSilent
	}
	return nil
}

// hexokitSupportsAgentTeardown reports whether the installed hexokit has the
// `agent teardown` subcommand, by looking for hexokitAgentTeardownToken in the captured
// parent listing `hexokit agent --help` (mirrors update.go's toolSupportsSkipFlag).
// Any probe failure — hexokit absent, a non-zero exit, the timeout — reads as
// "unsupported", so the caller skips teardown silently and setup runs as it always did.
func hexokitSupportsAgentTeardown(ctx context.Context, childEnv []string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, hexokitAgentProbeTimeout)
	defer cancel()
	out, err := proc.RunEnv(probeCtx, childEnv, hexokitToolName, hexokitAgentHelpArgs...)
	if err != nil {
		return false
	}
	return strings.Contains(string(out), hexokitAgentTeardownToken)
}

// delegateHexokitAgentTeardown runs `hexokit agent teardown [--yes]` as a foreground
// subprocess (via internal/proc — Constitution I) when the probe says the installed
// hexokit has it, and reports whether it ran and exited 0. The caller passes that to
// delegateHexokitAgentSetup so a setup failure right after a successful teardown can
// say the hooks are gone. yes is forwarded exactly as it is to setup, so a consented
// run never prompts and an unconsented one leaves both confirmations to hexokit.
//
// Unsupported (older hexokit) or absent hexokit: skipped silently (Constitution V). A
// failed teardown warns and continues: the setup that follows still runs, and neither
// changes the command's exit code — hexokit hooks are agent-setup's optional adjunct.
func delegateHexokitAgentTeardown(ctx context.Context, yes bool, childEnv []string, stderr io.Writer) bool {
	if !hexokitSupportsAgentTeardown(ctx, childEnv) {
		return false
	}
	args := append([]string{}, hexokitAgentTeardownArgs...)
	if yes {
		args = append(args, "--"+yesFlag)
	}
	code, err := proc.RunForegroundEnv(ctx, childEnv, hexokitToolName, args...)
	if errors.Is(err, proc.ErrNotFound) {
		return false // hexokit vanished after the probe — skip silently.
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: hexokit agent teardown: %v (continuing)\n", agentSetupErrPrefix, err)
		return false
	}
	if code != 0 {
		fmt.Fprintf(stderr, "%s: hexokit agent teardown exited %d (continuing)\n", agentSetupErrPrefix, code)
		return false
	}
	return true
}

// delegateHexokitAgentSetup invokes `hexokit agent setup [--uninstall] [--yes]` as a
// foreground subprocess (via internal/proc — Constitution I) for hexokit's dashboard
// hooks. When hexokit is not on PATH (proc.ErrNotFound) the delegation is skipped
// silently (Constitution V — graceful degradation); its stdio is inherited
// (proc.RunForegroundEnv always wires the real os.Stdout/os.Stderr) so the user sees
// hexokit's own output — this helper only writes its own diagnostics to stderr, so it
// takes no stdout writer. yes forwards --yes so hexokit's hook-wiring confirmation is
// skipped (unattended runs) — appended on both the install and uninstall paths, the
// delegation being the same helper either way. Only the default (install) and
// --uninstall paths call this; --print never does. An installed hexokit older than
// v3.16.23 lacks the `agent` family and exits non-zero — that lands on the same
// warn-and-continue path as any other delegation failure (see hexokitAgentSetupArgs).
//
// tornDown is true when `hexokit agent teardown` just ran and exited 0. A setup
// failure then prints hooksRemovedWarnFmt instead of the plain `(continuing)` line,
// because the machine is left with no hooks at all.
func delegateHexokitAgentSetup(ctx context.Context, uninstall, yes, tornDown bool, childEnv []string, stderr io.Writer) {
	args := append([]string{}, hexokitAgentSetupArgs...)
	if uninstall {
		args = append(args, "--uninstall")
	}
	if yes {
		args = append(args, "--"+yesFlag)
	}
	code, err := proc.RunForegroundEnv(ctx, childEnv, hexokitToolName, args...)
	if errors.Is(err, proc.ErrNotFound) && !tornDown {
		return // hexokit absent — skip silently.
	}
	if err != nil {
		// A real delegation error (not "absent") is worth surfacing, but it does not
		// fail the skill placement shll already did — placement is agent-setup's core
		// work; hexokit hooks are the optional adjunct.
		if tornDown {
			fmt.Fprintf(stderr, hooksRemovedWarnFmt, agentSetupErrPrefix, fmt.Sprintf("failed: %v", err))
			return
		}
		fmt.Fprintf(stderr, "%s: hexokit agent setup: %v (continuing)\n", agentSetupErrPrefix, err)
		return
	}
	if code != 0 {
		// RunForeground returns err == nil when the child starts and exits non-zero
		// (the code carries the outcome). Same adjunct rule: warn, never fail the
		// placement (mirrors install's delegated-trust-step precedent).
		if tornDown {
			fmt.Fprintf(stderr, hooksRemovedWarnFmt, agentSetupErrPrefix, fmt.Sprintf("exited %d", code))
			return
		}
		fmt.Fprintf(stderr, "%s: hexokit agent setup exited %d (continuing)\n", agentSetupErrPrefix, code)
	}
}

// agentSkillPlacementState reports the on-disk state of the placed skills, read-only:
// placed is true when ANY skill target file exists (the user opted in via a prior
// `shll setup agent`); stale is true when any EXISTING target's bytes differ from the
// running binary's canonical content. It checks BOTH candidate paths regardless of the
// placement gate, so a pre-existing ~/.claude placement still reports staleness
// on a machine where `claude` has disappeared — the probe is read-only; the
// refresh that would converge it writes only the gated install set, so it lands
// once the gate reopens (`claude` back on PATH). An existing-but-unreadable
// target counts as placed with staleness unknown (never reported stale — Constitution
// V: don't warn on a state we can't determine). Consumed by `shll update`'s
// conditional refresh (placed only — satisfied by the always-present ~/.agents copy,
// which is also what lets a post-hoc Claude Code install pick up ~/.claude/skills/ on
// the next `shll update`) and `shll doctor`'s shll-row staleness check (both facts).
func agentSkillPlacementState(env func(string) string) (placed, stale bool) {
	for _, path := range resolveSkillTargets(env) {
		data, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				placed = true
			}
			continue
		}
		placed = true
		if !bytes.Equal(data, []byte(agentSkillContent)) {
			stale = true
		}
	}
	return placed, stale
}

// agentRefreshPurpose says what `shll update`'s end-of-run `shll setup agent` step
// does. It is the one source for both the live header (agentSkillRefreshHeader) and
// the dry-run preview line (update.go's updatePreviewSkillRefreshFmt), so the two
// cannot describe the step differently.
const agentRefreshPurpose = "refresh agent skills and re-wire agent hooks"

// agentSkillRefreshHeader is the section line `shll update` prints before the
// self-refresh subprocess output. Named per code-quality.md (no magic strings).
const agentSkillRefreshHeader = "Running shll setup agent to " + agentRefreshPurpose + "…"

// refreshPlacedAgentSkills re-places the agent skills at the end of a `shll update`
// run, but ONLY when a prior placement exists — a user who never
// opted in gets no unsolicited writes. It invokes `shll setup agent` as a SUBPROCESS
// (resolved from PATH, via internal/proc — Constitution I) rather than calling
// runAgentSetup in-process: after a brew self-upgrade the RUNNING binary still holds
// the OLD embedded skill content, and only the freshly installed binary on PATH can
// place the new bytes. The subprocess also re-runs the hexokit hook delegation
// (`hexokit agent teardown` when supported, then `hexokit agent setup`), so a hexokit
// upgrade's hook changes land too — which is why the caller runs this AFTER the
// roster loop, once every tool (gig included) has updated.
//
// Best-effort adjunct, mirroring delegateHexokitAgentSetup: an `shll` binary missing
// from PATH (a non-brew dev build) is a silent skip (Constitution V — `shll doctor`
// still surfaces staleness), and any other failure warns and continues without
// affecting the update's exit code — the tool upgrades are the run's core work.
//
// The subprocess always carries --yes (see refreshArgv), which `shll setup agent`
// forwards to the hexokit delegation — so hexokit's hook-wiring prompt never fires
// and an update runs to completion without asking anything. The placement gate
// above is the consent: the user already opted in to agent wiring on this machine.
func refreshPlacedAgentSkills(ctx context.Context, env func(string) string, stdout, stderr io.Writer) {
	if placed, _ := agentSkillPlacementState(env); !placed {
		return
	}
	fmt.Fprintf(stdout, "\n%s\n", agentSkillRefreshHeader)
	agentPath := buildAgentSetupPath(env)
	restorePath := applyAgentSetupPath(agentPath)
	defer restorePath()

	argv := refreshArgv()
	if home, err := releases.ManagedHomeWithEnv(env); err == nil {
		argv = resolveDelegatedArgv(home, argv)
	}
	code, err := proc.RunForegroundEnv(ctx, agentPathEnv(agentPath), argv[0], argv[1:]...)
	if errors.Is(err, proc.ErrNotFound) {
		return // shll not on PATH (dev build) — skip silently.
	}
	if err != nil {
		fmt.Fprintf(stderr, "shll update: agent skill refresh: %v (continuing)\n", err)
		return
	}
	if code != 0 {
		fmt.Fprintf(stderr, "shll update: agent skill refresh exited %d (continuing)\n", code)
	}
}

// refreshArgv is the exact argv the end-of-run agent-skill refresh runs
// (`shll setup agent --yes`) — the single source of truth shared by the live
// subprocess above and `shll update`'s dry-run preview line, so the preview can
// never drift from what the run would do (mirrors update.go's upgradeArgv pattern).
//
// --yes is unconditional: an update must run to completion without a prompt
// (docs/site/standards/update.md § Prompt-free, unconditionally), so the refresh
// never leaves hexokit's hook-wiring confirmation to an attended terminal.
//
// Compat note: this spelling flip is exactly why the hidden `shll agent-setup`
// top-level command must survive one release cycle — an OLD running binary's
// refreshArgv composes `shll agent-setup [--yes]` and executes it against the
// NEW binary on PATH after the brew self-upgrade.
func refreshArgv() []string {
	return []string{shllTargetToken, setupSub, setupAgentLeaf, "--" + yesFlag}
}
