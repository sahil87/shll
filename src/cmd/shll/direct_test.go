package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sahil87/shll/internal/proc"
	"github.com/sahil87/shll/internal/releases"
)

func TestManagedHomeFromEnv(t *testing.T) {
	got, err := managedHomeFromEnv(envFunc(map[string]string{
		releases.EnvShllHome: "/tmp/override-shll",
		"XDG_DATA_HOME":      "/tmp/xdg",
		"HOME":               "/tmp/home",
	}))
	if err != nil || got != "/tmp/override-shll" {
		t.Fatalf("managedHomeFromEnv = (%q, %v), want /tmp/override-shll", got, err)
	}

	got, err = managedHomeFromEnv(envFunc(map[string]string{
		"XDG_DATA_HOME": "/tmp/xdg",
		"HOME":          "/tmp/home",
	}))
	if err != nil || got != filepath.Join("/tmp/xdg", "shll") {
		t.Fatalf("managedHomeFromEnv XDG = (%q, %v)", got, err)
	}

	got, err = managedHomeFromEnv(envFunc(map[string]string{"HOME": "/tmp/home"}))
	if err != nil || got != filepath.Join("/tmp/home", ".local", "share", "shll") {
		t.Fatalf("managedHomeFromEnv HOME = (%q, %v)", got, err)
	}
}

func TestProbeTmuxStatus_SystemAndManaged(t *testing.T) {
	home := t.TempDir()

	prevPath := proc.Path
	t.Cleanup(func() { proc.Path = prevPath })

	// Case 1: system tmux 3.8a on PATH.
	proc.Path = func(name string) string {
		if name == "tmux" {
			return "/usr/bin/tmux"
		}
		return ""
	}
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	st := probeTmuxStatus(context.Background(), home)
	if !st.Installed || !st.MeetsFloor || st.Version != "3.8a" || st.Source != releases.TmuxSourceSystem {
		t.Fatalf("system tmux >= 3.8 status = %+v", st)
	}

	// Case 2: system tmux 3.3a (< 3.8) and no managed tmux.
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.3a\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	st = probeTmuxStatus(context.Background(), home)
	if !st.Installed || st.MeetsFloor || st.Version != "3.3a" || st.Source != releases.TmuxSourceSystem {
		t.Fatalf("system tmux < 3.8 status = %+v", st)
	}

	// Case 3: managed tmux 3.8a installed alongside old system tmux 3.3a.
	stage, err := releases.StagingDir(home, "tmux")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "tmux"), []byte("tmux"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := releases.AtomicSwap(home, "tmux", "3.8a", stage, releases.TmuxSpec().Symlinks); err != nil {
		t.Fatal(err)
	}
	managedBin := filepath.Join(releases.BinDir(home), "tmux")
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" {
			return proc.Result{Stdout: []byte("tmux 3.3a\n")}
		}
		if req.Name == managedBin {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	st = probeTmuxStatus(context.Background(), home)
	if !st.Installed || !st.MeetsFloor || st.Version != "3.8a" || st.Source != releases.TmuxSourceManaged {
		t.Fatalf("managed tmux status = %+v", st)
	}
}

func TestRunPostUpdateHook_PostSwapAndFallback(t *testing.T) {
	home := t.TempDir()
	binDir := releases.BinDir(home)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hkBin := filepath.Join(binDir, "hexokit")
	if err := os.WriteFile(hkBin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	hkTool, _ := rosterTool("hexokit")

	t.Run("advertises --post-swap", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == hkBin && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
				return proc.Result{Stdout: []byte("Flags:\n  --post-swap  run post-swap actions\n")}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostUpdateHook(context.Background(), home, &stdout, &stderr, "shll update", hkTool)
		if !invocationsContain(f.recordedCalls(), hkBin, "update", "--post-swap") {
			t.Errorf("expected `hexokit update --post-swap`, calls: %+v", f.recordedCalls())
		}
		if stderr.Len() != 0 {
			t.Errorf("unexpected stderr: %q", stderr.String())
		}
	})

	t.Run("fallback to daemon restart", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == hkBin && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
				return proc.Result{Stdout: []byte("Usage: hexokit update\n")}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostUpdateHook(context.Background(), home, &stdout, &stderr, "shll update", hkTool)
		if !invocationsContain(f.recordedCalls(), hkBin, "daemon", "restart", "--if-running") {
			t.Errorf("expected `hexokit daemon restart --if-running`, calls: %+v", f.recordedCalls())
		}
	})
}

func TestCleanupLegacyBrewFormulas(t *testing.T) {
	home := t.TempDir()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name != brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("Homebrew 4.4\n")}
		}
		if len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"wt" {
			return proc.Result{Stdout: []byte("wt 0.4.0\n")}
		}
		if len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"hop" {
			return proc.Result{ExitCode: 1, Err: os.ErrNotExist}
		}
		if len(req.Args) == 3 && req.Args[0] == "uninstall" && req.Args[1] == "--ignore-dependencies" {
			if req.Args[2] == formulaPrefix+"gig" {
				return proc.Result{ExitCode: 1}
			}
			return proc.Result{}
		}
		if len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"gig" {
			return proc.Result{Stdout: []byte("gig 0.1.0\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	cleanupLegacyBrewFormulas(context.Background(), home, &stdout, &stderr, "shll update", []string{
		formulaPrefix + "wt",
		formulaPrefix + "hop",
		formulaPrefix + "gig",
	})
	if !invocationsContain(f.recordedCalls(), brewBinary, "uninstall", "--ignore-dependencies", formulaPrefix+"wt") {
		t.Errorf("expected brew uninstall --ignore-dependencies sahil87/tap/wt")
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "uninstall", "--ignore-dependencies", formulaPrefix+"hop") {
		t.Errorf("hop was not brew-installed and should not be uninstalled")
	}
	if !strings.Contains(stdout.String(), "uninstalled legacy Homebrew formula sahil87/tap/wt") {
		t.Errorf("stdout missing migration note: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "warning: could not uninstall legacy Homebrew formula sahil87/tap/gig") {
		t.Errorf("stderr missing non-fatal warning for gig: %q", stderr.String())
	}
}
