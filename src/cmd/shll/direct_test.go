package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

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
	if !st.Installed || !st.MeetsFloor || st.Managed || st.Version != "3.8a" || st.Source != releases.TmuxSourceSystem || len(st.HexokitFeatures) != 0 {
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
	if !st.Installed || st.MeetsFloor || st.Managed || st.Version != "3.3a" || st.Source != releases.TmuxSourceSystem {
		t.Fatalf("system tmux < 3.8 status = %+v", st)
	}

	// Case 3: managed tmux 3.8a-hk1 installed alongside stock system tmux 3.8a -> managed preferred.
	stage, err := releases.StagingDir(home, "tmux")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "tmux"), []byte("tmux"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := releases.AtomicSwap(home, "tmux", "3.8a-hk1", stage, releases.TmuxSpec().Symlinks); err != nil {
		t.Fatal(err)
	}
	managedBin := filepath.Join(releases.BinDir(home), "tmux")
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		if req.Name == managedBin && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a-hk1\n")}
		}
		if req.Name == managedBin && len(req.Args) >= 2 && req.Args[0] == "-S" {
			return proc.Result{Stdout: []byte("option-notify,no-target,no-pty\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	st = probeTmuxStatus(context.Background(), home)
	wantFeatures := []string{"option-notify", "no-target", "no-pty"}
	if !st.Installed || !st.MeetsFloor || !st.Managed || st.Version != "3.8a-hk1" || st.ManagedVersion != "3.8a-hk1" || st.Source != releases.TmuxSourceManaged || !slices.Equal(st.HexokitFeatures, wantFeatures) {
		t.Fatalf("managed tmux status = %+v", st)
	}
}

func TestProbeTmuxFeatures(t *testing.T) {
	t.Run("parses features and cleans temp socket dir", func(t *testing.T) {
		var capturedSockDir string
		var capturedReq proc.Request
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			capturedReq = req
			if len(req.Args) >= 2 && req.Args[0] == "-S" {
				capturedSockDir = filepath.Dir(req.Args[1])
				if _, err := os.Stat(capturedSockDir); err != nil {
					t.Errorf("temp socket dir %q must exist during probe: %v", capturedSockDir, err)
				}
			}
			return proc.Result{Stdout: []byte("option-notify,no-target,no-pty\n")}
		}}
		installFakeRunner(t, f)

		got := probeTmuxFeatures(context.Background(), "/shll/bin/tmux")
		want := []string{"option-notify", "no-target", "no-pty"}
		if !slices.Equal(got, want) {
			t.Fatalf("probeTmuxFeatures = %v, want %v", got, want)
		}
		if capturedSockDir == "" {
			t.Fatal("expected -S <tmpDir>/probe.sock argument")
		}
		if _, err := os.Stat(capturedSockDir); !os.IsNotExist(err) {
			t.Errorf("temp socket dir %q was not cleaned up", capturedSockDir)
		}
		if !slices.Contains(capturedReq.Env, "TMUX=") || !slices.Contains(capturedReq.Env, "TMUX_PANE=") {
			t.Errorf("expected TMUX= and TMUX_PANE= in env, got %v", capturedReq.Env)
		}
		wantTail := []string{"-f", "/dev/null", "start-server", ";", "display-message", "-p", "#{hexokit_features}", ";", "kill-server"}
		if len(capturedReq.Args) < 2 || !slices.Equal(capturedReq.Args[2:], wantTail) {
			t.Errorf("args = %v, want suffix %v", capturedReq.Args, wantTail)
		}
	})

	t.Run("stock tmux empty output returns nil", func(t *testing.T) {
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Stdout: []byte("\n")}
		}})
		if got := probeTmuxFeatures(context.Background(), "/usr/bin/tmux"); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
	})

	t.Run("non-zero exit or error returns nil", func(t *testing.T) {
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{ExitCode: 1}
		}})
		if got := probeTmuxFeatures(context.Background(), "/usr/bin/tmux"); got != nil {
			t.Fatalf("got %v, want nil on non-zero exit", got)
		}

		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})
		if got := probeTmuxFeatures(context.Background(), "/usr/bin/tmux"); got != nil {
			t.Fatalf("got %v, want nil on error", got)
		}
	})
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
		assertCallHasPathPrefix(t, f.recordedCalls(), hkBin, []string{"update", "--post-swap"}, releases.BinDir(home))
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
		assertCallHasPathPrefix(t, f.recordedCalls(), hkBin, []string{"daemon", "restart", "--if-running"}, releases.BinDir(home))
	})
}

func assertCallHasPathPrefix(t *testing.T, calls []proc.Request, name string, wantArgs []string, wantDir string) {
	t.Helper()
	for _, c := range calls {
		if c.Name == name && slices.Equal(c.Args, wantArgs) {
			for _, kv := range c.Env {
				if strings.HasPrefix(kv, "PATH="+wantDir) {
					return
				}
			}
			t.Fatalf("%s %v env %v missing PATH=%s prefix", name, wantArgs, c.Env, wantDir)
		}
	}
	t.Fatalf("missing call %s %v", name, wantArgs)
}

func TestCleanupLegacyBrewFormulas(t *testing.T) {
	home := t.TempDir()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name != brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if len(req.Args) == 1 && req.Args[0] == "tap" {
			return proc.Result{Stdout: []byte(tapName + "\n")}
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
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			assertBrewQuietEnv(t, c)
		}
	}
}

func TestCleanupLegacyBrewFormulas_NoTapFastPath(t *testing.T) {
	home := t.TempDir()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && slices.Equal(req.Args, []string{"tap"}) {
			return proc.Result{Stdout: []byte("homebrew/cask\n")}
		}
		t.Errorf("unexpected call when sahil87/tap is absent: %s %v", req.Name, req.Args)
		return proc.Result{ExitCode: 1}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	got := cleanupLegacyBrewFormulas(context.Background(), home, &stdout, &stderr, "shll update", []string{
		formulaPrefix + "wt",
		formulaPrefix + "hop",
	})
	if len(got) != 0 {
		t.Fatalf("uninstalled = %v, want empty", got)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("expected silent fast-path, got stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	calls := f.recordedCalls()
	if len(calls) != 1 || calls[0].Name != brewBinary || !slices.Equal(calls[0].Args, []string{"tap"}) || calls[0].Transport != proc.TransportCaptureAll {
		t.Fatalf("calls = %+v, want single quiet brew tap probe", calls)
	}
	assertBrewQuietEnv(t, calls[0])
}
