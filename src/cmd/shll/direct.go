package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

const (
	postSwapFlag          = "--post-swap"
	brewCellarSegment     = "/Cellar/"
	legacyBrewCleanedFmt  = "note: uninstalled legacy Homebrew formula %s (now managed in %s)"
	legacyBrewCleanWarn   = "warning: could not uninstall legacy Homebrew formula %s (continuing)"
	postUpdateHookWarnFmt = "%s: post-update hook failed: %v (continuing)"
	postUpdateHookExitFmt = "%s: post-update hook exited %d (continuing)"

	tmuxProbeDirPattern = "shll-tmux-probe-*"
	tmuxProbeSockName   = "probe.sock"
	tmuxNullConfig      = "/dev/null"
	tmuxFeaturesFormat  = "#{hexokit_features}"
)

var tmuxProbeScrubEnv = []string{"TMUX=", "TMUX_PANE="}

// evalSymlinksFunc is a package-level seam for filepath.EvalSymlinks so tests
// can exercise Homebrew /Cellar/ path detection without creating /Cellar/ on disk.
var evalSymlinksFunc = filepath.EvalSymlinks

func isUnderDir(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	return cleanPath == cleanDir || strings.HasPrefix(cleanPath, cleanDir+string(filepath.Separator))
}

// tmuxStatus captures the detected tmux installation and whether it satisfies
// the >= 3.8 floor.
type tmuxStatus struct {
	Installed       bool
	Managed         bool   // true when <home>/libexec/tmux/current/tmux is installed
	Version         string // active tmux version (managed preferred over system)
	ManagedVersion  string // version from managed libexec/tmux/current when Managed == true
	MeetsFloor      bool
	Source          string // releases.TmuxSourceManaged | releases.TmuxSourceSystem | ""
	BinPath         string
	HexokitFeatures []string // parsed comma-separated #{hexokit_features} (nil on stock tmux)
}

// probeTmuxStatus inspects shll-managed tmux (under home) first and falls back
// to non-managed PATH tmux when no managed tmux is installed.
func probeTmuxStatus(ctx context.Context, home string) tmuxStatus {
	if ctx == nil {
		ctx = context.Background()
	}

	if managedVer, ok := releases.InstalledVersion(home, releases.TmuxBinaryName, releases.TmuxBinaryName); ok {
		managedBin := filepath.Join(releases.BinDir(home), releases.TmuxBinaryName)
		ver, meets := probeTmuxBinaryVersion(ctx, managedBin, managedVer)
		if ver != "" {
			return tmuxStatus{
				Installed:       true,
				Managed:         true,
				Version:         ver,
				ManagedVersion:  managedVer,
				MeetsFloor:      meets,
				Source:          releases.TmuxSourceManaged,
				BinPath:         managedBin,
				HexokitFeatures: probeTmuxFeatures(ctx, managedBin),
			}
		}
	}

	if sysPath := proc.Path(releases.TmuxBinaryName); sysPath != "" && !isUnderDir(sysPath, home) {
		subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		out, err := proc.Run(subCtx, sysPath, "-V")
		cancel()
		if err == nil {
			ver, meets := releases.TmuxVersionMeetsFloor(string(out))
			if ver != "" {
				return tmuxStatus{
					Installed:       true,
					Managed:         false,
					Version:         ver,
					MeetsFloor:      meets,
					Source:          releases.TmuxSourceSystem,
					BinPath:         sysPath,
					HexokitFeatures: probeTmuxFeatures(ctx, sysPath),
				}
			}
		}
	}

	return tmuxStatus{}
}

func probeTmuxBinaryVersion(ctx context.Context, binPath, fallbackVer string) (ver string, meets bool) {
	subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
	out, err := proc.Run(subCtx, binPath, "-V")
	cancel()
	if err == nil {
		ver, meets = releases.TmuxVersionMeetsFloor(string(out))
		if ver != "" {
			return ver, meets
		}
	} else if !errors.Is(err, proc.ErrNotFound) {
		return "", false
	}
	return releases.TmuxVersionMeetsFloor(releases.TmuxBinaryName + " " + fallbackVer)
}

// probeTmuxFeatures queries #{hexokit_features} on binPath using an isolated
// ephemeral socket inside a temporary directory so live tmux servers are never
// touched and no socket files remain in /tmp/tmux-<uid>/. Degrades to nil on
// error, timeout, or stock tmux (empty output).
func probeTmuxFeatures(ctx context.Context, binPath string) []string {
	if binPath == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tmpDir, err := os.MkdirTemp("", tmuxProbeDirPattern)
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmpDir)

	sockPath := filepath.Join(tmpDir, tmuxProbeSockName)
	subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()

	stdout, _, code, runErr := proc.RunCapturedEnv(
		subCtx,
		tmuxProbeScrubEnv,
		binPath,
		"-S", sockPath,
		"-f", tmuxNullConfig,
		"start-server", ";",
		"display-message", "-p", tmuxFeaturesFormat, ";",
		"kill-server",
	)
	if runErr != nil || code != 0 {
		return nil
	}
	return parseTmuxFeatures(string(stdout))
}

func parseTmuxFeatures(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var features []string
	for _, tok := range strings.Split(trimmed, ",") {
		if f := strings.TrimSpace(tok); f != "" {
			features = append(features, f)
		}
	}
	if len(features) == 0 {
		return nil
	}
	return features
}

// runPostUpdateHook executes a direct tool's PostUpdate hook after an atomic
// swap. For hexokit it probes `<shll-bin>/hexokit update --help` for
// `--post-swap`; when advertised it runs `hexokit update --post-swap`,
// otherwise it falls back to `hexokit daemon restart --if-running`.
func runPostUpdateHook(ctx context.Context, home string, stdout, stderr io.Writer, cmdPrefix string, t Tool) {
	if len(t.PostUpdate) == 0 {
		return
	}
	bin := t.PostUpdate[0]
	if home != "" {
		candidate := filepath.Join(releases.BinDir(home), bin)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			bin = candidate
		}
	}

	argv := append([]string{bin}, t.PostUpdate[1:]...)
	if t.Name == hexokitToolName {
		helpCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		out, err := proc.Run(helpCtx, bin, "update", "--help")
		cancel()
		if err == nil && strings.Contains(string(out), postSwapFlag) {
			argv = []string{bin, "update", postSwapFlag}
		} else {
			argv = []string{bin, "daemon", "restart", "--if-running"}
		}
	}

	code, err := runStreamedChildEnv(ctx, stdout, stderr, prependPathEnv(home), argv...)
	if err != nil {
		fmt.Fprintf(stderr, "%s: "+postUpdateHookWarnFmt+"\n", cmdPrefix, t.Name, err)
		return
	}
	if code != 0 {
		fmt.Fprintf(stderr, "%s: "+postUpdateHookExitFmt+"\n", cmdPrefix, t.Name, code)
	}
}

// cleanupLegacyBrewFormulas uninstalls any legacy Homebrew tap formulas for the
// given formula list when sahil87/tap is tapped. Best-effort: logs a migration
// note on success and warns on failure without failing the run. Returns the
// formulas that were successfully uninstalled.
func cleanupLegacyBrewFormulas(ctx context.Context, home string, stdout, stderr io.Writer, cmdPrefix string, formulas []string) []string {
	if len(formulas) == 0 || !hasLegacyBrewTap(ctx) {
		return nil
	}
	binDir := releases.BinDir(home)
	var uninstalled []string
	for _, formula := range formulas {
		if formula == "" {
			continue
		}
		installed, _ := probeInstalledVersion(ctx, formula)
		if !installed {
			continue
		}
		code, err := runStreamedChildEnv(ctx, stdout, stderr, brewQuietEnv, brewBinary, "uninstall", "--ignore-dependencies", formula)
		if err != nil || code != 0 {
			fmt.Fprintf(stderr, "%s: "+legacyBrewCleanWarn+"\n", cmdPrefix, formula)
			continue
		}
		fmt.Fprintf(stdout, legacyBrewCleanedFmt+"\n", formula, binDir)
		uninstalled = append(uninstalled, formula)
	}
	return uninstalled
}

// pathContainsDir reports whether dir appears as an entry in pathEnv (a
// filepath.ListSeparator-delimited PATH string).
func pathContainsDir(pathEnv, dir string) bool {
	if pathEnv == "" || dir == "" {
		return false
	}
	want := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry == "" {
			continue
		}
		if filepath.Clean(entry) == want {
			return true
		}
	}
	return false
}

// probeInstalledVersionAny resolves a tool's installed version across direct
// managed layout, PATH `--version` probe (or delegated Probe), and optional
// Homebrew fallback (only when sahil87/tap is tapped). If hasLegacyTap is nil,
// falls back to hasLegacyBrewTap(ctx). Used by Brew-free `check-updates` and
// `changelog`.
func probeInstalledVersionAny(ctx context.Context, home string, t Tool, hasLegacyTap func() bool) (installed bool, version string) {
	tapPresent := func() bool {
		if hasLegacyTap != nil {
			return hasLegacyTap()
		}
		return hasLegacyBrewTap(ctx)
	}
	if t.Probe != nil {
		return probeToolInstalledVersion(ctx, t)
	}
	if home != "" {
		if ver, ok := releases.InstalledVersion(home, t.Name, t.primaryBinary()); ok {
			return true, changelog.NormalizeVer(ver)
		}
	}
	if t.Name == shllTargetToken {
		if tapPresent() {
			if ok, ver := probeInstalledVersion(ctx, shllFormula); ok {
				return true, changelog.NormalizeVer(ver)
			}
		}
		if v := shllSelfVersion(); v != "" && !strings.EqualFold(v, "dev") {
			return true, changelog.NormalizeVer(v)
		}
		return false, ""
	}
	if out, err := probeToolVersion(ctx, t); err == nil {
		if v := normalizeVersion(string(out)); v != "" {
			return true, changelog.NormalizeVer(v)
		}
	}
	if t.brewManaged() && tapPresent() {
		if ok, ver := probeInstalledVersion(ctx, t.Formula); ok {
			return true, changelog.NormalizeVer(ver)
		}
	}
	return false, ""
}

// isDirectToolInstalled reports whether t is installed in <home>/libexec/ or
// runnable on PATH via `<tool> --version`.
func isDirectToolInstalled(ctx context.Context, home string, t Tool) bool {
	if home != "" {
		if _, ok := releases.InstalledVersion(home, t.Name, t.primaryBinary()); ok {
			return true
		}
	}
	return toolInstalled(ctx, t)
}

// isBrewCellarTool reports whether tool is NOT direct-managed under home and
// resolves on PATH to a Homebrew /Cellar/ path. Used by `shll doctor` to scope
// brew-trust warnings strictly to Homebrew-managed installs.
func isBrewCellarTool(home string, tool Tool) bool {
	if !tool.brewManaged() {
		return false
	}
	if home != "" {
		if _, ok := releases.InstalledVersion(home, tool.Name, tool.primaryBinary()); ok {
			return false
		}
	}
	for _, name := range append([]string{tool.Name}, tool.LegacyNames...) {
		p := proc.Path(name)
		if p == "" {
			continue
		}
		resolved, err := evalSymlinksFunc(p)
		if err != nil {
			resolved = p
		}
		if strings.Contains(filepath.ToSlash(resolved), brewCellarSegment) {
			return true
		}
	}
	return false
}
