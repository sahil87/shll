package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/shll/internal/proc"
	"github.com/sahil87/shll/internal/releases"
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
	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	installTmuxPathFake(t, "/usr/bin/tmux")

	prevSleep := sleepCtxFn
	t.Cleanup(func() { sleepCtxFn = prevSleep })
	sleepCtxFn = func(context.Context, time.Duration) error { return nil }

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
	})
	if err != nil {
		t.Fatalf("runCycleTmux err = %v", err)
	}

	calls := f.recordedCalls()
	var ops []string
	var startEnv, postSwapEnv []string
	for _, c := range calls {
		ops = append(ops, filepath.Base(c.Name)+" "+strings.Join(c.Args, " "))
		if c.Name == hkBin && len(c.Args) == 3 && c.Args[0] == "daemon" && c.Args[1] == "start" {
			startEnv = c.Env
		}
		if c.Name == hkBin && len(c.Args) == 2 && c.Args[0] == "update" && c.Args[1] == "--post-swap" {
			postSwapEnv = c.Env
		}
	}

	wantOrder := []string{
		"tmux -L alpha kill-server",
		"tmux -L beta kill-server",
		"hexokit daemon stop",
		"tmux -L rk-daemon kill-server",
		"hexokit daemon start --if-not-running",
		"hexokit update --help",
		"hexokit update --post-swap",
	}
	if !slices.Equal(ops, wantOrder) {
		t.Fatalf("ops order =\n%v\nwant\n%v", ops, wantOrder)
	}

	wantPrefix := "PATH=" + releases.BinDir(home)
	for label, env := range map[string][]string{"daemon start": startEnv, "post-swap": postSwapEnv} {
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
