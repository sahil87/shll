package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sahil87/shll/internal/changelog"
	"github.com/sahil87/shll/internal/proc"
	"github.com/sahil87/shll/internal/releases"
)

const (
	postSwapFlag          = "--post-swap"
	brewCellarSegment     = "/Cellar/"
	legacyBrewCleanedFmt  = "note: uninstalled legacy Homebrew formula %s (now managed in %s)"
	legacyBrewCleanWarn   = "warning: could not uninstall legacy Homebrew formula %s (continuing)"
	postUpdateHookWarnFmt = "%s: post-update hook failed: %v (continuing)"
	postUpdateHookExitFmt = "%s: post-update hook exited %d (continuing)"
)

// evalSymlinksFunc is a package-level seam for filepath.EvalSymlinks so tests
// can exercise Homebrew /Cellar/ path detection without creating /Cellar/ on disk.
var evalSymlinksFunc = filepath.EvalSymlinks

// managedHomeFromEnv resolves the managed shll root using env (falling back
// to releases.ManagedHome when env is nil or returns empty for all keys).
func managedHomeFromEnv(env func(string) string) (string, error) {
	if env != nil {
		if v := strings.TrimSpace(env(releases.EnvShllHome)); v != "" {
			return filepath.Clean(v), nil
		}
		if xdg := strings.TrimSpace(env("XDG_DATA_HOME")); xdg != "" {
			return filepath.Join(filepath.Clean(xdg), "shll"), nil
		}
		if h := strings.TrimSpace(env("HOME")); h != "" {
			return filepath.Join(filepath.Clean(h), ".local", "share", "shll"), nil
		}
	}
	return releases.ManagedHome()
}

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
	Installed  bool
	Version    string
	MeetsFloor bool
	Source     string // releases.TmuxSourceSystem | releases.TmuxSourceManaged | ""
	BinPath    string
}

// probeTmuxStatus inspects system PATH tmux and shll-managed tmux (under home).
// If a non-managed tmux on PATH already satisfies >= 3.8, it is preferred as
// "system". Otherwise an already-installed managed tmux >= 3.8 is reported as
// "shll-managed". If only a < 3.8 system tmux exists, it is reported with
// MeetsFloor=false so callers install managed tmux 3.8a.
func probeTmuxStatus(ctx context.Context, home string) tmuxStatus {
	var belowFloorSys tmuxStatus

	if sysPath := proc.Path(releases.TmuxBinaryName); sysPath != "" && !isUnderDir(sysPath, home) {
		subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		out, err := proc.Run(subCtx, sysPath, "-V")
		cancel()
		if err == nil {
			ver, meets := releases.TmuxVersionMeetsFloor(string(out))
			if ver != "" {
				st := tmuxStatus{
					Installed:  true,
					Version:    ver,
					MeetsFloor: meets,
					Source:     releases.TmuxSourceSystem,
					BinPath:    sysPath,
				}
				if meets {
					return st
				}
				belowFloorSys = st
			}
		}
	}

	if managedVer, ok := releases.InstalledVersion(home, releases.TmuxBinaryName, releases.TmuxBinaryName); ok {
		managedBin := filepath.Join(releases.BinDir(home), releases.TmuxBinaryName)
		subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		out, err := proc.Run(subCtx, managedBin, "-V")
		cancel()
		if err == nil {
			ver, meets := releases.TmuxVersionMeetsFloor(string(out))
			if ver == "" {
				ver, meets = releases.TmuxVersionMeetsFloor(releases.TmuxBinaryName + " " + managedVer)
			}
			if ver != "" {
				return tmuxStatus{
					Installed:  true,
					Version:    ver,
					MeetsFloor: meets,
					Source:     releases.TmuxSourceManaged,
					BinPath:    managedBin,
				}
			}
		} else if errors.Is(err, proc.ErrNotFound) {
			// Managed binary exists on disk (InstalledVersion verified it) even if
			// a fake proc.Runner in unit tests only knows bare commands.
			ver, meets := releases.TmuxVersionMeetsFloor(releases.TmuxBinaryName + " " + managedVer)
			if ver != "" {
				return tmuxStatus{
					Installed:  true,
					Version:    ver,
					MeetsFloor: meets,
					Source:     releases.TmuxSourceManaged,
					BinPath:    managedBin,
				}
			}
		}
	}

	if belowFloorSys.Installed {
		return belowFloorSys
	}
	return tmuxStatus{}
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

	code, err := runStreamedChild(ctx, stdout, stderr, argv...)
	if err != nil {
		fmt.Fprintf(stderr, "%s: "+postUpdateHookWarnFmt+"\n", cmdPrefix, t.Name, err)
		return
	}
	if code != 0 {
		fmt.Fprintf(stderr, "%s: "+postUpdateHookExitFmt+"\n", cmdPrefix, t.Name, code)
	}
}

// cleanupLegacyBrewFormulas uninstalls any legacy Homebrew tap formulas for the
// given formula list when `brew` is on PATH. Best-effort: logs a migration note
// on success and warns on failure without failing the run.
func cleanupLegacyBrewFormulas(ctx context.Context, home string, stdout, stderr io.Writer, cmdPrefix string, formulas []string) {
	if len(formulas) == 0 || !hasBrew(ctx) {
		return
	}
	binDir := releases.BinDir(home)
	for _, formula := range formulas {
		if formula == "" {
			continue
		}
		installed, _ := probeInstalledVersion(ctx, formula)
		if !installed {
			continue
		}
		code, err := runStreamedChild(ctx, stdout, stderr, brewBinary, "uninstall", "--ignore-dependencies", formula)
		if err != nil || code != 0 {
			fmt.Fprintf(stderr, "%s: "+legacyBrewCleanWarn+"\n", cmdPrefix, formula)
			continue
		}
		fmt.Fprintf(stdout, legacyBrewCleanedFmt+"\n", formula, binDir)
	}
}

// probeInstalledVersionAny resolves a tool's installed version across direct
// managed layout, PATH `--version` probe (or delegated Probe), and optional
// Homebrew fallback (only when brew is present). Used by Brew-free
// `check-updates` and `changelog`.
func probeInstalledVersionAny(ctx context.Context, home string, t Tool) (installed bool, version string) {
	if t.Probe != nil {
		return probeToolInstalledVersion(ctx, t)
	}
	if home != "" {
		if ver, ok := releases.InstalledVersion(home, t.Name, t.primaryBinary()); ok {
			return true, changelog.NormalizeVer(ver)
		}
	}
	if t.Name == shllTargetToken {
		if hasBrew(ctx) {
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
	if t.brewManaged() && hasBrew(ctx) {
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
