package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sahil87/shll/internal/changelog"
	"github.com/sahil87/shll/internal/proc"
	"github.com/sahil87/shll/internal/releases"
)

type fakeRunner struct {
	mu      sync.Mutex
	calls   []proc.Request
	respond func(req proc.Request) proc.Result
}

func (f *fakeRunner) Runner(_ context.Context, req proc.Request) proc.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	if f.respond != nil {
		return f.respond(req)
	}
	return proc.Result{}
}

func (f *fakeRunner) recordedCalls() []proc.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]proc.Request, len(f.calls))
	copy(out, f.calls)
	return out
}

func installFakeRunner(t *testing.T, f *fakeRunner) {
	t.Helper()
	prev := proc.Runner
	t.Cleanup(func() { proc.Runner = prev })
	proc.Runner = f.Runner
}

func invocationsContain(calls []proc.Request, name string, args ...string) bool {
	for _, c := range calls {
		if c.Name != name {
			continue
		}
		if len(c.Args) != len(args) {
			continue
		}
		match := true
		for i := range args {
			if c.Args[i] != args[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func isRkDesktopProbe(req proc.Request) bool {
	return filepath.Base(req.Name) == rkBinary && len(req.Args) == 2 && req.Args[0] == "desktop" && req.Args[1] == "status"
}

func rkDesktopStatusResult(installed bool) proc.Result {
	if installed {
		return proc.Result{Stdout: []byte("Installed: v1.2.3\n")}
	}
	return proc.Result{Stdout: []byte("Installed: not installed\n")}
}

func assertNoLegacyFormulaReference(t *testing.T, calls []proc.Request) {
	t.Helper()
	for _, c := range calls {
		for _, a := range c.Args {
			if a == formulaPrefix+"rk" || a == formulaPrefix+"run-kit" {
				t.Errorf("unexpected legacy formula reference %q in %+v", a, c)
			}
		}
	}
}

func seedDirectInstall(t *testing.T, home, tool, version string, files map[string]string, symlinks []releases.SymlinkSpec) {
	t.Helper()
	stage, err := releases.StagingDir(home, tool)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := releases.AtomicSwap(home, tool, version, stage, symlinks); err != nil {
		t.Fatal(err)
	}
}

func TestUpdate_DirectWholeRosterBrewFreeAndSkipUpToDate(t *testing.T) {
	assets := defaultDirectAssets()
	assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-new"}}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a",
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "") // no system tmux

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	// Pre-seed wt at latest (0.5.0 -> should be skipped) and hop at 0.1.0 (outdated -> upgraded to 0.2.0).
	wtTool, _ := rosterTool("wt")
	hopTool, _ := rosterTool("hop")
	seedDirectInstall(t, home, "wt", "0.5.0", map[string]string{"wt": "wt-old"}, wtTool.releaseSpec().Symlinks)
	seedDirectInstall(t, home, "hop", "0.1.0", map[string]string{"hop": "hop-old"}, hopTool.releaseSpec().Symlinks)

	// Changelog server for digest on hop 0.1.0 -> 0.2.0.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/repos/sahil87/hop/releases") {
			_, _ = w.Write([]byte(`[{"tag_name":"v0.2.0","name":"hop 0.2.0","body":"* faster"}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	restoreCL := changelog.SetTransportForTest(srv.URL, srv.Client())
	defer restoreCL()

	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(20*time.Second))

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary {
			return proc.Result{Err: proc.ErrNotFound} // Brew-free machine!
		}
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
			return proc.Result{Stdout: []byte("  --post-swap  run post-swap hooks\n")}
		}
		if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(true)
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
	}

	// wt remained untouched (0.5.0).
	wtBytes, _ := os.ReadFile(filepath.Join(releases.BinDir(home), "wt"))
	if string(wtBytes) != "wt-old" {
		t.Errorf("up-to-date wt should not have been swapped, got %q", string(wtBytes))
	}
	// hop upgraded to 0.2.0.
	if ver, ok := releases.InstalledVersion(home, "hop", "hop"); !ok || ver != "0.2.0" {
		t.Errorf("hop InstalledVersion = (%q, %v), want 0.2.0", ver, ok)
	}
	// shll and tmux installed directly.
	if ver, ok := releases.InstalledVersion(home, "shll", "shll"); !ok || ver != "0.9.0" {
		t.Errorf("shll InstalledVersion = (%q, %v), want 0.9.0", ver, ok)
	}
	if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != "3.8a" {
		t.Errorf("tmux InstalledVersion = (%q, %v), want 3.8a", ver, ok)
	}
	// hexokit post-swap hook ran.
	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	if !invocationsContain(f.recordedCalls(), hkBin, "update", "--post-swap") {
		t.Errorf("expected `%s update --post-swap`, calls: %+v", hkBin, f.recordedCalls())
	}
	// rk-desktop update ran.
	rkBin := filepath.Join(releases.BinDir(home), "rk")
	if !invocationsContain(f.recordedCalls(), rkBin, "desktop", "update") {
		t.Errorf("expected `%s desktop update`", rkBin)
	}
	// Digest included hop 0.1.0 -> 0.2.0.
	if !strings.Contains(stdout.String(), "What changed:") || !strings.Contains(stdout.String(), "hop 0.1.0 -> 0.2.0") {
		t.Errorf("stdout missing digest:\n%s", stdout.String())
	}
}

func TestUpdate_SubsetAndAliasOrder(t *testing.T) {
	assets := defaultDirectAssets()
	assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-new"}}
	startReleaseServer(t, assets, nil, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
			return proc.Result{Stdout: []byte("no post-swap flag\n")} // exercises daemon restart fallback!
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"wt", "rk", "shll"}); err != nil {
		t.Fatalf("runUpdate subset err = %v, stderr: %s", err, stderr.String())
	}

	out := stdout.String()
	if !strings.Contains(out, "note: rk is now hexokit") {
		t.Errorf("missing alias notice: %q", out)
	}
	// Order: shll (self) -> hexokit -> wt.
	shllIdx := strings.Index(out, shllSelfLabel)
	hkIdx := strings.Index(out, "[2/3] hexokit")
	wtIdx := strings.Index(out, "[3/3] wt")
	if shllIdx < 0 || hkIdx < 0 || wtIdx < 0 || !(shllIdx < hkIdx && hkIdx < wtIdx) {
		t.Errorf("unexpected order in stdout:\n%s", out)
	}
	// Older hexokit without --post-swap falls back to daemon restart --if-running.
	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	if !invocationsContain(f.recordedCalls(), hkBin, "daemon", "restart", "--if-running") {
		t.Errorf("expected daemon restart fallback, calls: %+v", f.recordedCalls())
	}
}

func TestUpdate_LegacyHomebrewMigrationCleanup(t *testing.T) {
	assets := map[string]fakeAssetSpec{
		"wt": {version: "0.5.0", files: map[string]string{"wt": "wt-direct"}},
	}
	startReleaseServer(t, assets, nil, "")
	installTmuxPathFake(t, "/usr/bin/tmux")
	clSrv := httptest.NewServer(http.NotFoundHandler())
	defer clSrv.Close()
	restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
	defer restoreCL()

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary {
			switch {
			case len(req.Args) == 1 && req.Args[0] == "--version":
				return proc.Result{Stdout: []byte("Homebrew 4.4\n")}
			case len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"wt":
				return proc.Result{Stdout: []byte("wt 0.4.0\n")}
			case len(req.Args) == 3 && req.Args[0] == "uninstall" && req.Args[1] == "--ignore-dependencies" && req.Args[2] == formulaPrefix+"wt":
				return proc.Result{}
			}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"wt"}); err != nil {
		t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
	}
	if !invocationsContain(f.recordedCalls(), brewBinary, "uninstall", "--ignore-dependencies", formulaPrefix+"wt") {
		t.Errorf("expected legacy brew uninstall for wt, calls: %+v", f.recordedCalls())
	}
	if !strings.Contains(stdout.String(), "uninstalled legacy Homebrew formula sahil87/tap/wt") {
		t.Errorf("stdout missing migration note:\n%s", stdout.String())
	}
	if ver, ok := releases.InstalledVersion(home, "wt", "wt"); !ok || ver != "0.5.0" {
		t.Errorf("wt direct version = (%q, %v), want 0.5.0", ver, ok)
	}
}

func TestUpdate_SetupFlagVsManualSkillRefresh(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")

	t.Run("--setup runs full shell + agent setup even when tools already up-to-date", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"wt": {version: "0.5.0", files: map[string]string{"wt": "wt-v5"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		home := filepath.Join(dir, "shll-home")
		wtTool, _ := rosterTool("wt")
		seedDirectInstall(t, home, "wt", "0.5.0", map[string]string{"wt": "wt-v5"}, wtTool.releaseSpec().Symlinks)

		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == brewBinary {
				return proc.Result{Err: proc.ErrNotFound}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{
			setup:        true,
			noAgentSetup: false,
		}, []string{"wt"})
		if err != nil {
			t.Fatalf("runUpdate --setup err = %v", err)
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if !strings.Contains(string(rc), openSentinel) {
			t.Errorf("--setup must wire rc file: %q", string(rc))
		}
		if _, err := os.Stat(filepath.Join(dir, ".agents", "skills", skillDirName, skillFileName)); err != nil {
			t.Errorf("--setup must place agent skill: %v", err)
		}
	})

	t.Run("manual update without --setup does not place unopted agent skills", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"wt": {version: "0.5.0", files: map[string]string{"wt": "wt-v5"}},
		}
		startReleaseServer(t, assets, nil, "")
		clSrv := httptest.NewServer(http.NotFoundHandler())
		defer clSrv.Close()
		restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
		defer restoreCL()
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		home := filepath.Join(dir, "shll-home")
		wtTool, _ := rosterTool("wt")
		seedDirectInstall(t, home, "wt", "0.4.0", map[string]string{"wt": "wt-v4"}, wtTool.releaseSpec().Symlinks)

		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == brewBinary {
				return proc.Result{Err: proc.ErrNotFound}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"wt"}); err != nil {
			t.Fatalf("runUpdate err = %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, ".agents")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("manual update must not place skills when none were previously placed")
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if string(rc) != "export FOO=bar\n" {
			t.Errorf("manual update must not modify rc file")
		}
	})

	t.Run("manual update refreshes stale placed agent skills even when tools already up-to-date", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"wt": {version: "0.5.0", files: map[string]string{"wt": "wt-v5"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		wtTool, _ := rosterTool("wt")
		seedDirectInstall(t, home, "wt", "0.5.0", map[string]string{"wt": "wt-v5"}, wtTool.releaseSpec().Symlinks)

		skillPath := filepath.Join(dir, ".agents", "skills", skillDirName, skillFileName)
		if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(skillPath, []byte("# stale skill\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == brewBinary {
				return proc.Result{Err: proc.ErrNotFound}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"wt"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if !invocationsContain(f.recordedCalls(), "shll", "setup", "agent", "--yes") {
			t.Errorf("expected `shll setup agent --yes` when placed skills exist and total == 0, calls: %+v", f.recordedCalls())
		}
		if !strings.Contains(stdout.String(), agentSkillRefreshHeader) {
			t.Errorf("stdout missing agent skill refresh header:\n%s", stdout.String())
		}
	})
}

func TestUpdate_UnknownTargetsAndDryRun(t *testing.T) {
	f := &fakeRunner{}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), installWiredEnv(t), &stdout, &stderr, false, []string{"bogus"})
	if !errors.Is(err, errSilent) || !strings.Contains(stderr.String(), `unknown target "bogus"`) {
		t.Fatalf("expected unknown target error, got err=%v stderr=%q", err, stderr.String())
	}

	// Dry-run makes zero writes.
	assets := map[string]fakeAssetSpec{
		"wt": {version: "0.5.0", files: map[string]string{"wt": "wt-v5"}},
	}
	startReleaseServer(t, assets, nil, "")
	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	stdout.Reset()
	stderr.Reset()
	if err := runUpdate(context.Background(), env, &stdout, &stderr, true, []string{"wt"}); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, stderr=%q", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "download wt-linux-amd64.tar.gz (0.5.0)") {
		t.Errorf("dry-run preview missing wt download:\n%s", stdout.String())
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry-run must not create %s", home)
	}
}

func TestUpdate_RkDesktopHeadlessRefusalAndDelegation(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return proc.Result{
				Stderr:   []byte("Error: xk desktop requires a graphical display on Linux\n"),
				ExitCode: 1,
			}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), installWiredEnv(t), &stdout, &stderr, false, []string{"rk-desktop"}); err != nil {
		t.Fatalf("runUpdate rk-desktop headless err = %v", err)
	}
	if !strings.Contains(stdout.String(), rkDesktopHeadlessLinuxToken) {
		t.Errorf("stdout missing headless refusal skip note:\n%s", stdout.String())
	}
	if invocationsContain(f.recordedCalls(), rkBinary, "desktop", "install") ||
		invocationsContain(f.recordedCalls(), rkBinary, "desktop", "update") {
		t.Fatal("must not install/update rk-desktop when refused")
	}
}

func TestUpdate_MajorCrossingRefusedWithoutAllowMajor(t *testing.T) {
	assets := map[string]fakeAssetSpec{
		"hexokit": {version: "4.0.0", files: map[string]string{"hexokit": "hk-v4"}},
	}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a",
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	hkTool, _ := rosterTool("hexokit")
	seedDirectInstall(t, home, "hexokit", "3.44.0", map[string]string{"hexokit": "hk-v3"}, hkTool.releaseSpec().Symlinks)

	prevProbe := probeLiveOldTmuxServersFn
	t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
	probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return nil }

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.3a\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: false}, []string{"hexokit"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent (major crossing refused)", err)
	}
	if !strings.Contains(stderr.String(), "--allow-major") || !strings.Contains(stderr.String(), "cycle all running tmux sessions") {
		t.Errorf("stderr = %q, want --allow-major refusal message", stderr.String())
	}
	// Verify zero binary mutations occurred.
	if ver, ok := releases.InstalledVersion(home, "hexokit", "hexokit"); !ok || ver != "3.44.0" {
		t.Errorf("hexokit version mutated to (%q, %v), want 3.44.0 unchanged", ver, ok)
	}
	if _, ok := releases.InstalledVersion(home, "tmux", "tmux"); ok {
		t.Error("tmux must not have been installed on refusal")
	}
}

func TestUpdate_LiveOldTmuxRefusedWithoutAllowMajor(t *testing.T) {
	assets := map[string]fakeAssetSpec{
		"hexokit": {version: "3.44.1", files: map[string]string{"hexokit": "hk-v3441"}},
	}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a",
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	hkTool, _ := rosterTool("hexokit")
	seedDirectInstall(t, home, "hexokit", "3.44.0", map[string]string{"hexokit": "hk-v3440"}, hkTool.releaseSpec().Symlinks)

	prevProbe := probeLiveOldTmuxServersFn
	t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
	probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return []string{"work", "rk-daemon"} }

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.3a\n")}
		}
		if req.Name == brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	// Whole-roster run wants to install managed tmux 3.8a while live < 3.8 servers exist.
	var stdout, stderr bytes.Buffer
	err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: false}, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent", err)
	}
	if !strings.Contains(stderr.String(), "--allow-major") || !strings.Contains(stderr.String(), "work, rk-daemon") {
		t.Errorf("stderr = %q, want refusal naming --allow-major and live servers", stderr.String())
	}
	if _, ok := releases.InstalledVersion(home, "tmux", "tmux"); ok {
		t.Error("tmux must not be installed when refused")
	}
}

func TestUpdate_FreshMachineNoMajorRefusal(t *testing.T) {
	assets := map[string]fakeAssetSpec{
		"hexokit": {version: "4.0.0", files: map[string]string{"hexokit": "hk-v4"}},
	}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a",
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "")

	prevProbe := probeLiveOldTmuxServersFn
	t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
	probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return nil }

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
			return proc.Result{Stdout: []byte("  --post-swap\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: false}, []string{"hexokit"}); err != nil {
		t.Fatalf("fresh install of 4.0.0 must not trigger major refusal: err=%v stderr=%s", err, stderr.String())
	}
	if ver, ok := releases.InstalledVersion(home, "hexokit", "hexokit"); !ok || ver != "4.0.0" {
		t.Errorf("hexokit InstalledVersion = (%q, %v), want 4.0.0", ver, ok)
	}
}

func TestUpdate_AllowMajorSnapshotSwapAndDetachedCycle(t *testing.T) {
	assets := map[string]fakeAssetSpec{
		"hexokit": {version: "4.0.0", files: map[string]string{"hexokit": "hk-v4"}},
	}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a",
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	clSrv := httptest.NewServer(http.NotFoundHandler())
	defer clSrv.Close()
	restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
	defer restoreCL()

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	hkTool, _ := rosterTool("hexokit")
	seedDirectInstall(t, home, "hexokit", "3.44.0", map[string]string{"hexokit": "hk-v3"}, hkTool.releaseSpec().Symlinks)

	prevProbe := probeLiveOldTmuxServersFn
	prevDetached := startDetachedFn
	t.Cleanup(func() {
		probeLiveOldTmuxServersFn = prevProbe
		startDetachedFn = prevDetached
	})
	probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string {
		return []string{"work", "rk-daemon"}
	}
	var detachedName string
	var detachedArgs []string
	startDetachedFn = func(name string, args ...string) error {
		detachedName = name
		detachedArgs = append([]string(nil), args...)
		return nil
	}

	hkBin := filepath.Join(releases.BinDir(home), "hexokit")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.3a\n")}
		}
		if req.Name == hkBin && len(req.Args) == 2 && req.Args[0] == "daemon" && req.Args[1] == "status" {
			return proc.Result{ExitCode: 0}
		}
		if req.Name == hkBin && len(req.Args) == 3 && req.Args[0] == "mux" && req.Args[1] == "snapshot" && req.Args[2] == "--help" {
			return proc.Result{Stdout: []byte("Commands:\n  save\n  list\n")}
		}
		if req.Name == hkBin && len(req.Args) == 3 && req.Args[0] == "mux" && req.Args[1] == "snapshot" && req.Args[2] == "save" {
			return proc.Result{ExitCode: 0}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: true}, []string{"hexokit"})
	if err != nil {
		t.Fatalf("runUpdate --allow-major err = %v, stderr: %s", err, stderr.String())
	}

	// Pre-cycle snapshot ran before swaps.
	if !invocationsContain(f.recordedCalls(), hkBin, "mux", "snapshot", "save") {
		t.Errorf("expected pre-cycle `hexokit mux snapshot save`, calls: %+v", f.recordedCalls())
	}
	// Synchronous post-swap hook was skipped (deferred to detached helper).
	if invocationsContain(f.recordedCalls(), hkBin, "update", "--post-swap") {
		t.Errorf("synchronous post-swap hook must be deferred when cycling live servers")
	}
	// Managed tmux 3.8a + hexokit 4.0.0 swapped.
	if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != "3.8a" {
		t.Errorf("tmux InstalledVersion = (%q, %v), want 3.8a", ver, ok)
	}
	if ver, ok := releases.InstalledVersion(home, "hexokit", "hexokit"); !ok || ver != "4.0.0" {
		t.Errorf("hexokit InstalledVersion = (%q, %v), want 4.0.0", ver, ok)
	}
	// Detached _cycle-tmux spawned with expected args.
	if detachedName == "" || len(detachedArgs) == 0 || detachedArgs[0] != cycleTmuxCmdName {
		t.Fatalf("detached spawn = (%q, %v), want _cycle-tmux", detachedName, detachedArgs)
	}
	joined := strings.Join(detachedArgs, " ")
	for _, want := range []string{"--servers work,rk-daemon", "--restart-daemon=true", "--run-post-swap=true"} {
		if !strings.Contains(joined, want) {
			t.Errorf("detached args %q missing %q", joined, want)
		}
	}
}

func TestUpdate_DryRunMajorCrossingShowsNote(t *testing.T) {
	assets := map[string]fakeAssetSpec{
		"hexokit": {version: "4.0.0", files: map[string]string{"hexokit": "hk-v4"}},
	}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a",
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	hkTool, _ := rosterTool("hexokit")
	seedDirectInstall(t, home, "hexokit", "3.44.0", map[string]string{"hexokit": "hk-v3"}, hkTool.releaseSpec().Symlinks)

	prevProbe := probeLiveOldTmuxServersFn
	t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
	probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return nil }

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.3a\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{dryRun: true, allowMajor: false}, []string{"hexokit"}); err != nil {
		t.Fatalf("dry-run err = %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "hexokit-linux-amd64.tar.gz (3.44.0 -> 4.0.0)") ||
		!strings.Contains(out, "tmux-3.8a-linux-amd64.tar.gz") ||
		!strings.Contains(out, majorDryRunNote) {
		t.Errorf("dry-run output unexpected:\n%s", out)
	}
	if ver, ok := releases.InstalledVersion(home, "hexokit", "hexokit"); !ok || ver != "3.44.0" {
		t.Errorf("dry-run must not mutate hexokit")
	}
}
