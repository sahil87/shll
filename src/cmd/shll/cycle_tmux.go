package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sahil87/shll/internal/changelog"
	"github.com/sahil87/shll/internal/proc"
	"github.com/sahil87/shll/internal/releases"
)

const (
	cycleTmuxCmdName      = "_cycle-tmux"
	allowMajorFlag        = "allow-major"
	allowMajorFlagUsage   = "confirm major HexoKit upgrades and cycling live < 3.8 tmux servers on this computer"
	rkDaemonServerName    = "rk-daemon"
	cycleTmuxDefaultDelay = 1 * time.Second
	cycleTmuxOpTimeout    = 15 * time.Second
	snapshotTimeout       = 5 * time.Second

	majorRefusalHexokitFmt = "shll update: HexoKit v%s is a major release requiring tmux >= 3.8 and will cycle all running tmux sessions on this computer. Run 'shll update --allow-major' (or confirm the major-update prompt in HexoKit) only when you are ready to cycle all sessions."
	majorRefusalTmuxFmt    = "shll update: installing managed tmux >= 3.8 will cycle running < 3.8 tmux sessions (%s) on this computer. Run 'shll update --allow-major' only when you are ready to cycle all sessions."
	majorDryRunNote        = "Note: --allow-major is required to apply this update (will cycle all running tmux sessions on this computer)."
	preCycleSnapshotNote   = "note: saved pre-cycle HexoKit mux snapshot"
	preCycleSnapshotWarn   = "shll update: pre-cycle mux snapshot failed (continuing): %s"
	detachedCycleNoteFmt   = "note: cycling < 3.8 tmux servers (%s) in background..."
)

var (
	probeLiveOldTmuxServersFn = probeLiveOldTmuxServers
	startDetachedFn           = proc.StartDetached
	sleepCtxFn                = defaultCycleSleep
	osGetuidFn                = os.Getuid
	osExecutableFn            = os.Executable
)

func defaultCycleSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// isMajorIncrease reports whether latest has a strictly greater numeric major
// version than installed. Empty or unparseable versions return false so fresh
// installs never trigger the major-upgrade guard.
func isMajorIncrease(installed, latest string) bool {
	oldNorm := changelog.NormalizeVer(installed)
	newNorm := changelog.NormalizeVer(latest)
	if oldNorm == "" || newNorm == "" {
		return false
	}
	oldMaj, ok1 := parseMajorComponent(oldNorm)
	newMaj, ok2 := parseMajorComponent(newNorm)
	return ok1 && ok2 && newMaj > oldMaj
}

func parseMajorComponent(norm string) (int, bool) {
	first, _, _ := strings.Cut(norm, ".")
	end := 0
	for end < len(first) && first[end] >= '0' && first[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(first[:end])
	if err != nil {
		return 0, false
	}
	return n, true
}

// probeLiveOldTmuxServers scans ${TMUX_TMPDIR:-/tmp}/tmux-<uid> for live tmux
// server sockets and returns the names of servers reporting a version < 3.8.
func probeLiveOldTmuxServers(ctx context.Context, env func(string) string) []string {
	tmpDir := "/tmp"
	if env != nil {
		if v := strings.TrimSpace(env("TMUX_TMPDIR")); v != "" {
			tmpDir = filepath.Clean(v)
		}
	}
	sockDir := filepath.Join(tmpDir, fmt.Sprintf("tmux-%d", osGetuidFn()))
	entries, err := os.ReadDir(sockDir)
	if err != nil {
		return nil
	}

	tmuxBin := proc.Path(releases.TmuxBinaryName)
	if tmuxBin == "" {
		tmuxBin = releases.TmuxBinaryName
	}

	var oldServers []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".lock") {
			continue
		}
		subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		stdout, _, code, runErr := proc.RunCaptured(subCtx, tmuxBin, "-L", name, "display-message", "-p", "#{version}")
		cancel()
		if runErr != nil || code != 0 {
			continue
		}
		if _, meets, parsed := releases.TmuxSocketVersionMeetsFloor(string(stdout)); parsed && !meets {
			oldServers = append(oldServers, name)
		}
	}
	return oldServers
}

func resolveHexokitBinary(home string) string {
	if home != "" {
		candidate := filepath.Join(releases.BinDir(home), hexokitToolName)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	if p := proc.Path(hexokitToolName); p != "" {
		return p
	}
	if p := proc.Path("xk"); p != "" {
		return p
	}
	return ""
}

// snapshotHexokitBeforeCycle runs a best-effort, bounded pre-cycle mux
// snapshot when hexokit is installed and its daemon is running. It never kills
// rk-daemon synchronously.
func snapshotHexokitBeforeCycle(ctx context.Context, home string, stdout, stderr io.Writer) {
	hkBin := resolveHexokitBinary(home)
	if hkBin == "" {
		return
	}
	statusCtx, statusCancel := context.WithTimeout(ctx, versionTimeout)
	_, _, statusCode, statusErr := proc.RunCaptured(statusCtx, hkBin, "daemon", "status")
	statusCancel()
	if statusErr != nil || statusCode != 0 {
		return
	}

	helpCtx, helpCancel := context.WithTimeout(ctx, versionTimeout)
	helpOut, _, helpCode, helpErr := proc.RunCaptured(helpCtx, hkBin, "mux", "snapshot", "--help")
	helpCancel()

	snapCtx, snapCancel := context.WithTimeout(ctx, snapshotTimeout)
	defer snapCancel()
	if helpErr == nil && helpCode == 0 && strings.Contains(string(helpOut), "save") {
		_, snapStderr, snapCode, snapErr := proc.RunCaptured(snapCtx, hkBin, "mux", "snapshot", "save")
		if snapErr == nil && snapCode == 0 {
			fmt.Fprintln(stdout, preCycleSnapshotNote)
			return
		}
		detail := string(firstLine(snapStderr))
		if detail == "" && snapErr != nil {
			detail = snapErr.Error()
		}
		if detail == "" {
			detail = fmt.Sprintf("exit code %d", snapCode)
		}
		fmt.Fprintf(stderr, preCycleSnapshotWarn+"\n", detail)
		return
	}

	_, _, _, _ = proc.RunCaptured(snapCtx, hkBin, "mux", "snapshot", "list")
}

type cycleTmuxOpts struct {
	home          string
	servers       []string
	restartDaemon bool
	hexokit       string
	runPostSwap   bool
	delay         time.Duration
}

func cycleTmuxArgs(opts cycleTmuxOpts) []string {
	return []string{
		cycleTmuxCmdName,
		"--home", opts.home,
		"--servers", strings.Join(opts.servers, ","),
		"--restart-daemon=" + strconv.FormatBool(opts.restartDaemon),
		"--hexokit", opts.hexokit,
		"--run-post-swap=" + strconv.FormatBool(opts.runPostSwap),
		"--delay", opts.delay.String(),
	}
}

func newCycleTmuxCmd() *cobra.Command {
	var (
		home          string
		serversRaw    string
		restartDaemon bool
		hexokitBin    string
		runPostSwap   bool
		delay         time.Duration
	)
	cmd := &cobra.Command{
		Use:           cycleTmuxCmdName,
		Short:         "internal detached helper to cycle < 3.8 tmux servers and restart the HexoKit daemon",
		Hidden:        true,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var servers []string
			for _, s := range strings.Split(serversRaw, ",") {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					servers = append(servers, trimmed)
				}
			}
			return runCycleTmux(cmd.Context(), cycleTmuxOpts{
				home:          home,
				servers:       servers,
				restartDaemon: restartDaemon,
				hexokit:       hexokitBin,
				runPostSwap:   runPostSwap,
				delay:         delay,
			})
		},
	}
	cmd.Flags().StringVar(&home, "home", "", "managed shll root directory")
	cmd.Flags().StringVar(&serversRaw, "servers", "", "comma-separated tmux server names to cycle")
	cmd.Flags().BoolVar(&restartDaemon, "restart-daemon", false, "stop and restart hexokit daemon")
	cmd.Flags().StringVar(&hexokitBin, "hexokit", "", "path to hexokit binary")
	cmd.Flags().BoolVar(&runPostSwap, "run-post-swap", false, "invoke hexokit update --post-swap after restarting daemon")
	cmd.Flags().DurationVar(&delay, "delay", cycleTmuxDefaultDelay, "delay before cycling servers")
	return cmd
}

func runCycleTmux(ctx context.Context, opts cycleTmuxOpts) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := sleepCtxFn(ctx, opts.delay); err != nil {
		return err
	}

	home := opts.home
	if home == "" {
		home, _ = releases.ManagedHome()
	}

	var nonDaemon []string
	hasRkDaemon := false
	for _, s := range opts.servers {
		if s == rkDaemonServerName {
			hasRkDaemon = true
		} else if s != "" {
			nonDaemon = append(nonDaemon, s)
		}
	}

	tmuxKillBin := proc.Path(releases.TmuxBinaryName)
	if tmuxKillBin == "" {
		tmuxKillBin = releases.TmuxBinaryName
	}

	// Kill non-rk-daemon < 3.8 servers first so a running HexoKit daemon can
	// tombstone their layout snapshots onto disk before stopping rk-daemon.
	for _, s := range nonDaemon {
		killCtx, cancel := context.WithTimeout(ctx, cycleTmuxOpTimeout)
		_, _, _, _ = proc.RunCaptured(killCtx, tmuxKillBin, "-L", s, "kill-server")
		cancel()
	}

	pathEnv := prependPathEnv(home)

	if opts.restartDaemon || hasRkDaemon {
		if opts.hexokit != "" {
			stopCtx, cancel := context.WithTimeout(ctx, cycleTmuxOpTimeout)
			_, _, _, _ = proc.RunCapturedEnv(stopCtx, pathEnv, opts.hexokit, "daemon", "stop")
			cancel()
		}
		if hasRkDaemon {
			killCtx, cancel := context.WithTimeout(ctx, cycleTmuxOpTimeout)
			_, _, _, _ = proc.RunCapturedEnv(killCtx, pathEnv, tmuxKillBin, "-L", rkDaemonServerName, "kill-server")
			cancel()
		}
	}

	if opts.restartDaemon && opts.hexokit != "" {
		startCtx, cancel := context.WithTimeout(ctx, cycleTmuxOpTimeout)
		_, _, _, _ = proc.RunCapturedEnv(startCtx, pathEnv, opts.hexokit, "daemon", "start", "--if-not-running")
		cancel()

		if opts.runPostSwap {
			helpCtx, helpCancel := context.WithTimeout(ctx, versionTimeout)
			helpOut, _, helpCode, helpErr := proc.RunCapturedEnv(helpCtx, pathEnv, opts.hexokit, "update", "--help")
			helpCancel()
			if helpErr == nil && helpCode == 0 && strings.Contains(string(helpOut), postSwapFlag) {
				postCtx, postCancel := context.WithTimeout(ctx, cycleTmuxOpTimeout)
				_, _, _, _ = proc.RunCapturedEnv(postCtx, pathEnv, opts.hexokit, "update", postSwapFlag)
				postCancel()
			}
		}
	}

	return nil
}

func prependPathEnv(home string) []string {
	if home == "" {
		return nil
	}
	binDir := releases.BinDir(home)
	cur := os.Getenv("PATH")
	if cur == "" {
		return []string{"PATH=" + binDir}
	}
	return []string{"PATH=" + binDir + string(os.PathListSeparator) + cur}
}
