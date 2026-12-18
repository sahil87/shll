package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

func TestIsMajorIncrease(t *testing.T) {
	cases := []struct {
		installed string
		latest    string
		want      bool
	}{
		{"3.44.0", "4.0.0", true},
		{"v3.44.0", "v4.1.2", true},
		{"3.43.4", "3.44.0", false},
		{"4.0.0", "4.1.0", false},
		{"4.0.0", "3.9.0", false},
		{"", "4.0.0", false},
		{"dev", "4.0.0", false},
	}
	for _, tc := range cases {
		if got := isMajorIncrease(tc.installed, tc.latest); got != tc.want {
			t.Errorf("isMajorIncrease(%q, %q) = %v, want %v", tc.installed, tc.latest, got, tc.want)
		}
	}
}

func TestProbeLiveOldTmuxServers(t *testing.T) {
	tmpRoot := t.TempDir()
	sockDir := filepath.Join(tmpRoot, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.MkdirAll(sockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"rk-daemon", "work", "modern", "rk-daemon.lock", ".hidden"} {
		if err := os.WriteFile(filepath.Join(sockDir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(sockDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	installTmuxPathFake(t, "/usr/bin/tmux")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 5 && req.Args[0] == "-L" && req.Args[2] == "display-message" {
			switch req.Args[1] {
			case "rk-daemon":
				return proc.Result{Stdout: []byte("3.5a\n")}
			case "work":
				return proc.Result{Stdout: []byte("3.3a\n")}
			case "modern":
				return proc.Result{Stdout: []byte("3.8a\n")}
			}
		}
		return proc.Result{ExitCode: 1}
	}}
	installFakeRunner(t, f)

	got := probeLiveOldTmuxServers(context.Background(), envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}))
	want := []string{"rk-daemon", "work"}
	if !slices.Equal(got, want) {
		t.Fatalf("probeLiveOldTmuxServers = %v, want %v", got, want)
	}
}

func TestRunCycleTmux_OrderingAndPathEnv(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	tmpRoot := t.TempDir()
	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	installTmuxPathFake(t, "/usr/bin/tmux")

	prevSleep := sleepCtxFn
	t.Cleanup(func() { sleepCtxFn = prevSleep })
	var sleepDurations []time.Duration
	sleepCtxFn = func(_ context.Context, d time.Duration) error {
		sleepDurations = append(sleepDurations, d)
		return nil
	}

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == hkBin && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
			return proc.Result{Stdout: []byte("  --post-swap  run post-swap actions\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	err := runCycleTmux(context.Background(), cycleTmuxOpts{
		home:          home,
		servers:       []string{"alpha", "rk-daemon", "beta"},
		restartDaemon: true,
		hexokit:       hkBin,
		runPostSwap:   true,
		env:           envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}),
	})
	if err != nil {
		t.Fatalf("runCycleTmux err = %v", err)
	}

	calls := f.recordedCalls()
	var ops []string
	envByLabel := make(map[string][]string)
	for _, c := range calls {
		ops = append(ops, filepath.Base(c.Name)+" "+strings.Join(c.Args, " "))
		if c.Name == hkBin && len(c.Args) == 2 && c.Args[0] == "daemon" && c.Args[1] == "stop" {
			envByLabel["daemon stop"] = c.Env
		}
		if c.Name == hkBin && len(c.Args) == 3 && c.Args[0] == "daemon" && c.Args[1] == "start" {
			envByLabel["daemon start"] = c.Env
		}
		if c.Name == hkBin && len(c.Args) == 2 && c.Args[0] == "update" && c.Args[1] == "--post-swap" {
			envByLabel["post-swap"] = c.Env
		}
		if c.Name == hkBin && len(c.Args) == 5 && c.Args[0] == "mux" && c.Args[1] == "snapshot" && c.Args[2] == "restore" {
			envByLabel["restore "+c.Args[3]] = c.Env
		}
	}

	wantOrder := []string{
		"hexokit daemon stop",
		"tmux -L alpha kill-server",
		"tmux -L beta kill-server",
		"tmux -L rk-daemon kill-server",
		"hexokit daemon start --if-not-running",
		"hexokit update --help",
		"hexokit update --post-swap",
		"hexokit mux snapshot restore alpha --resume",
		"hexokit mux snapshot restore beta --resume",
	}
	if !slices.Equal(ops, wantOrder) {
		t.Fatalf("ops order =\n%v\nwant\n%v", ops, wantOrder)
	}

	// Only the initial opts.delay (0) sleep should occur when no sockets exist on disk.
	if len(sleepDurations) != 1 || sleepDurations[0] != 0 {
		t.Errorf("sleepDurations = %v, want [0s] (zero socket-poll sleeps)", sleepDurations)
	}

	wantPrefix := "PATH=" + releases.BinDir(home)
	for _, label := range []string{"daemon stop", "daemon start", "post-swap", "restore alpha", "restore beta"} {
		env := envByLabel[label]
		found := false
		for _, kv := range env {
			if strings.HasPrefix(kv, wantPrefix) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s env %v missing %q prefix", label, env, wantPrefix)
		}
	}
}

func TestRunCycleTmux_RestoreFailureContinuesRemainingServers(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	tmpRoot := t.TempDir()
	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	installTmuxPathFake(t, "/usr/bin/tmux")

	prevSleep := sleepCtxFn
	t.Cleanup(func() { sleepCtxFn = prevSleep })
	sleepCtxFn = func(context.Context, time.Duration) error { return nil }

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == hkBin && len(req.Args) == 5 && req.Args[0] == "mux" && req.Args[1] == "snapshot" && req.Args[2] == "restore" && req.Args[3] == "alpha" {
			return proc.Result{ExitCode: 1, Err: errors.New("restore failed")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	err := runCycleTmux(context.Background(), cycleTmuxOpts{
		home:          home,
		servers:       []string{"alpha", "rk-daemon", "beta"},
		restartDaemon: true,
		hexokit:       hkBin,
		env:           envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}),
	})
	if err != nil {
		t.Fatalf("runCycleTmux err = %v, want nil on non-fatal restore error", err)
	}

	var restored []string
	wantPrefix := "PATH=" + releases.BinDir(home)
	for _, c := range f.recordedCalls() {
		if c.Name == hkBin && len(c.Args) == 5 && c.Args[0] == "mux" && c.Args[1] == "snapshot" && c.Args[2] == "restore" && c.Args[4] == "--resume" {
			restored = append(restored, c.Args[3])
			hasPath := false
			for _, kv := range c.Env {
				if strings.HasPrefix(kv, wantPrefix) {
					hasPath = true
				}
			}
			if !hasPath {
				t.Errorf("restore %s env %v missing %q prefix", c.Args[3], c.Env, wantPrefix)
			}
		}
	}
	wantRestored := []string{"alpha", "beta"}
	if !slices.Equal(restored, wantRestored) {
		t.Fatalf("restored servers = %v, want %v", restored, wantRestored)
	}
}

func TestRunCycleTmux_OnlyRkDaemonSkipsRestore(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	tmpRoot := t.TempDir()
	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	installTmuxPathFake(t, "/usr/bin/tmux")

	prevSleep := sleepCtxFn
	t.Cleanup(func() { sleepCtxFn = prevSleep })
	sleepCtxFn = func(context.Context, time.Duration) error { return nil }

	f := &fakeRunner{}
	installFakeRunner(t, f)

	err := runCycleTmux(context.Background(), cycleTmuxOpts{
		home:          home,
		servers:       []string{"rk-daemon"},
		restartDaemon: true,
		hexokit:       hkBin,
		env:           envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}),
	})
	if err != nil {
		t.Fatalf("runCycleTmux err = %v", err)
	}

	var ops []string
	for _, c := range f.recordedCalls() {
		ops = append(ops, filepath.Base(c.Name)+" "+strings.Join(c.Args, " "))
	}
	wantOps := []string{
		"hexokit daemon stop",
		"tmux -L rk-daemon kill-server",
		"hexokit daemon start --if-not-running",
	}
	if !slices.Equal(ops, wantOps) {
		t.Fatalf("ops = %v, want %v", ops, wantOps)
	}
}

func TestCycleTmuxCopyInvariants(t *testing.T) {
	hkMsg := fmt.Sprintf(majorRefusalHexokitFmt, "4.0.5")
	for _, want := range []string{"--allow-major", "cycle all running tmux sessions", "snapshotted and restored automatically"} {
		if !strings.Contains(hkMsg, want) {
			t.Errorf("majorRefusalHexokitFmt = %q, missing %q", hkMsg, want)
		}
	}
	if strings.Contains(hkMsg, "major-update prompt in HexoKit") {
		t.Errorf("majorRefusalHexokitFmt = %q, must not promise HexoKit UI major-update prompt", hkMsg)
	}

	tmuxMsg := fmt.Sprintf(majorRefusalTmuxFmt, "work, rk-daemon")
	for _, want := range []string{"--allow-major", "work, rk-daemon", "snapshotted and restored automatically"} {
		if !strings.Contains(tmuxMsg, want) {
			t.Errorf("majorRefusalTmuxFmt = %q, missing %q", tmuxMsg, want)
		}
	}

	note := fmt.Sprintf(detachedCycleNoteFmt, "work, rk-daemon")
	wantNote := "note: cycling & restoring < 3.8 tmux servers (work, rk-daemon) in background..."
	if note != wantNote {
		t.Errorf("detachedCycleNoteFmt = %q, want %q", note, wantNote)
	}
}

func TestRunCycleTmux_SkipsDaemonStopWhenNotApplicable(t *testing.T) {
	cases := []struct {
		name          string
		servers       []string
		restartDaemon bool
		hexokit       string
		wantOps       []string
	}{
		{
			name:          "empty hexokit with restartDaemon and rk-daemon",
			servers:       []string{"alpha", "rk-daemon"},
			restartDaemon: true,
			hexokit:       "",
			wantOps: []string{
				"tmux -L alpha kill-server",
				"tmux -L rk-daemon kill-server",
			},
		},
		{
			name:          "restartDaemon false without rk-daemon",
			servers:       []string{"alpha", "beta"},
			restartDaemon: false,
			hexokit:       "/fake/bin/hexokit",
			wantOps: []string{
				"tmux -L alpha kill-server",
				"tmux -L beta kill-server",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "shll-home")
			tmpRoot := t.TempDir()
			installTmuxPathFake(t, "/usr/bin/tmux")

			prevSleep := sleepCtxFn
			t.Cleanup(func() { sleepCtxFn = prevSleep })
			sleepCtxFn = func(context.Context, time.Duration) error { return nil }

			f := &fakeRunner{}
			installFakeRunner(t, f)

			err := runCycleTmux(context.Background(), cycleTmuxOpts{
				home:          home,
				servers:       tc.servers,
				restartDaemon: tc.restartDaemon,
				hexokit:       tc.hexokit,
				env:           envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}),
			})
			if err != nil {
				t.Fatalf("runCycleTmux err = %v", err)
			}

			var ops []string
			for _, c := range f.recordedCalls() {
				ops = append(ops, filepath.Base(c.Name)+" "+strings.Join(c.Args, " "))
			}
			if !slices.Equal(ops, tc.wantOps) {
				t.Fatalf("ops = %v, want %v", ops, tc.wantOps)
			}
		})
	}
}

func TestRunCycleTmux_WaitForSocketsExit_DisappearsMidPoll(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	tmpRoot := t.TempDir()
	sockDir := filepath.Join(tmpRoot, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.MkdirAll(sockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alpha", "rk-daemon"} {
		if err := os.WriteFile(filepath.Join(sockDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	installTmuxPathFake(t, "/usr/bin/tmux")

	prevSleep := sleepCtxFn
	t.Cleanup(func() { sleepCtxFn = prevSleep })
	pollCalls := 0
	sleepCtxFn = func(_ context.Context, d time.Duration) error {
		if d == 0 {
			return nil
		}
		pollCalls++
		if d != cycleTmuxSocketPollInterval {
			t.Errorf("poll interval = %v, want %v", d, cycleTmuxSocketPollInterval)
		}
		switch pollCalls {
		case 1:
			_ = os.Remove(filepath.Join(sockDir, "alpha"))
		case 2:
			_ = os.Remove(filepath.Join(sockDir, "rk-daemon"))
		}
		return nil
	}

	socketsPresentAtStart := false
	daemonStarted := false
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == hkBin && len(req.Args) >= 2 && req.Args[0] == "daemon" && req.Args[1] == "start" {
			daemonStarted = true
			socketsPresentAtStart = anySocketPresent(sockDir, []string{"alpha", "rk-daemon"})
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	err := runCycleTmux(context.Background(), cycleTmuxOpts{
		home:          home,
		servers:       []string{"alpha", "rk-daemon"},
		restartDaemon: true,
		hexokit:       hkBin,
		env:           envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}),
	})
	if err != nil {
		t.Fatalf("runCycleTmux err = %v", err)
	}
	if pollCalls != 2 {
		t.Errorf("pollCalls = %d, want 2", pollCalls)
	}
	if !daemonStarted {
		t.Fatal("expected hexokit daemon start to run")
	}
	if socketsPresentAtStart {
		t.Error("sockets were still present when hexokit daemon start ran")
	}
}

func TestRunCycleTmux_WaitForSocketsExit_TimeoutProceedsToRestart(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	tmpRoot := t.TempDir()
	sockDir := filepath.Join(tmpRoot, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.MkdirAll(sockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sockDir, "stubborn"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	installTmuxPathFake(t, "/usr/bin/tmux")

	prevSleep := sleepCtxFn
	t.Cleanup(func() { sleepCtxFn = prevSleep })
	pollCalls := 0
	sleepCtxFn = func(_ context.Context, d time.Duration) error {
		if d > 0 {
			pollCalls++
		}
		return nil
	}

	daemonStarted := false
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == hkBin && len(req.Args) >= 2 && req.Args[0] == "daemon" && req.Args[1] == "start" {
			daemonStarted = true
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	err := runCycleTmux(context.Background(), cycleTmuxOpts{
		home:          home,
		servers:       []string{"stubborn"},
		restartDaemon: true,
		hexokit:       hkBin,
		env:           envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}),
	})
	if err != nil {
		t.Fatalf("runCycleTmux err = %v", err)
	}

	wantPolls := int(cycleTmuxSocketWaitTimeout / cycleTmuxSocketPollInterval)
	if pollCalls != wantPolls {
		t.Errorf("pollCalls = %d, want %d", pollCalls, wantPolls)
	}
	if !daemonStarted {
		t.Error("expected hexokit daemon start to proceed after socket wait timeout")
	}
}

func TestRunCycleTmux_WaitForSocketsExit_ContextCanceledSkipsRestart(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	tmpRoot := t.TempDir()
	sockDir := filepath.Join(tmpRoot, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.MkdirAll(sockDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sockDir, "alpha"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	installTmuxPathFake(t, "/usr/bin/tmux")

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	prevSleep := sleepCtxFn
	t.Cleanup(func() { sleepCtxFn = prevSleep })
	sleepCtxFn = func(_ context.Context, d time.Duration) error {
		if d == 0 {
			return nil
		}
		cancel()
		return ctx.Err()
	}

	daemonStarted := false
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == hkBin && len(req.Args) >= 2 && req.Args[0] == "daemon" && req.Args[1] == "start" {
			daemonStarted = true
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	err := runCycleTmux(ctx, cycleTmuxOpts{
		home:          home,
		servers:       []string{"alpha"},
		restartDaemon: true,
		hexokit:       hkBin,
		env:           envFunc(map[string]string{"TMUX_TMPDIR": tmpRoot}),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runCycleTmux err = %v, want context.Canceled", err)
	}
	if daemonStarted {
		t.Error("hexokit daemon start must not run after context cancellation")
	}
}

func TestCycleTmuxCmd_HiddenFromHelpAndHelpDump(t *testing.T) {
	root := newRootCmd()
	var helpBuf bytes.Buffer
	root.SetOut(&helpBuf)
	if err := root.Help(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(helpBuf.String(), cycleTmuxCmdName) {
		t.Errorf("root --help must hide %s", cycleTmuxCmdName)
	}
	_, doc := dump(t, newRootCmd())
	if _, ok := childByName(doc.Root, cycleTmuxCmdName); ok {
		t.Errorf("help-dump must exclude hidden %s", cycleTmuxCmdName)
	}
}
