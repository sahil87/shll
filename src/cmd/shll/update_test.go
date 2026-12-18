package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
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
		version: testTmuxVersion,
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
		if strings.Contains(r.URL.Path, "/repos/shllai/hop/releases") {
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
	if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, nil); err != nil {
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
	if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != testTmuxVersion {
		t.Errorf("tmux InstalledVersion = (%q, %v), want %s", ver, ok, testTmuxVersion)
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
	if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"wt", "rk", "shll"}); err != nil {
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
			case len(req.Args) == 1 && req.Args[0] == "tap":
				return proc.Result{Stdout: []byte(tapName + "\n")}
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
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			assertBrewQuietEnv(t, c)
		}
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

	t.Run("manual update skips agent skill refresh when nothing agent-relevant changed", func(t *testing.T) {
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
		if invocationsContain(f.recordedCalls(), "shll", "setup", "agent", "--yes") {
			t.Errorf("unexpected `shll setup agent --yes` when nothing changed, calls: %+v", f.recordedCalls())
		}
		if strings.Contains(stdout.String(), agentSkillRefreshHeader) {
			t.Errorf("stdout should not include agent skill refresh header:\n%s", stdout.String())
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
		version: testTmuxVersion,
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
		version: testTmuxVersion,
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
		version: testTmuxVersion,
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
		version: testTmuxVersion,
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
	// Managed tmux 3.8a-hk1 + hexokit 4.0.0 swapped.
	if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != testTmuxVersion {
		t.Errorf("tmux InstalledVersion = (%q, %v), want %s", ver, ok, testTmuxVersion)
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
		version: testTmuxVersion,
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
		!strings.Contains(out, "tmux-3.8a-hk1-linux-amd64.tar.gz") ||
		!strings.Contains(out, majorDryRunNote) {
		t.Errorf("dry-run output unexpected:\n%s", out)
	}
	if ver, ok := releases.InstalledVersion(home, "hexokit", "hexokit"); !ok || ver != "3.44.0" {
		t.Errorf("dry-run must not mutate hexokit")
	}
}

func TestUpdate_ShllBrewMigrationPersistsPathAndReloadHint(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	clSrv := httptest.NewServer(http.NotFoundHandler())
	defer clSrv.Close()
	restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
	defer restoreCL()

	brewShllFake := func() *fakeRunner {
		return &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == brewBinary {
				switch {
				case len(req.Args) == 1 && req.Args[0] == "tap":
					return proc.Result{Stdout: []byte(tapName + "\n")}
				case len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == shllFormula:
					return proc.Result{Stdout: []byte("shll 0.3.9\n")}
				case len(req.Args) == 3 && req.Args[0] == "uninstall" && req.Args[1] == "--ignore-dependencies" && req.Args[2] == shllFormula:
					return proc.Result{}
				}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
	}

	t.Run("upgrades pre-migration eval-only block and prints reload hint", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.10", files: map[string]string{"shll": "shll-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		preMigration := "export FOO=bar\n# >>> shll >>>\neval \"$(shll shell-init zsh)\"\n# <<< shll <<<\n"
		env, dir := installEnvDir(t, "/bin/zsh", preMigration)
		home := filepath.Join(dir, "shll-home")
		installFakeRunner(t, brewShllFake())

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"shll"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		wantRC := "export FOO=bar\n" + tNewBlockZsh
		if string(rc) != wantRC {
			t.Fatalf("expected upgraded rc file:\ngot:\n%q\nwant:\n%q", string(rc), wantRC)
		}
		out := stdout.String()
		if !strings.Contains(out, "exec $SHELL") || !strings.Contains(out, releases.BinDir(home)) || !strings.Contains(out, filepath.Join(dir, ".zshrc")) {
			t.Fatalf("expected clear shell-reload hint naming exec $SHELL, binDir, and rcPath:\n%s", out)
		}
	})

	t.Run("appends block when rc file has no shll wiring during brew migration", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.10", files: map[string]string{"shll": "shll-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		installFakeRunner(t, brewShllFake())

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"shll"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		wantRC := "export FOO=bar\n" + tNewBlockZsh
		if string(rc) != wantRC {
			t.Fatalf("expected PATH+eval block appended:\ngot:\n%q\nwant:\n%q", string(rc), wantRC)
		}
		if !strings.Contains(stdout.String(), "exec $SHELL") {
			t.Fatalf("expected exec $SHELL reload hint:\n%s", stdout.String())
		}
	})

	t.Run("adopts bare unmanaged eval line in place during brew migration", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.10", files: map[string]string{"shll": "shll-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installEnvDir(t, "/bin/zsh", "export A=1\neval \"$(shll shell-init zsh)\"\nexport B=2\n")
		installFakeRunner(t, brewShllFake())

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"shll"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		wantRC := "export A=1\n" + tNewBlockZsh + "export B=2\n"
		if string(rc) != wantRC {
			t.Fatalf("expected bare eval line replaced in place:\ngot:\n%q\nwant:\n%q", string(rc), wantRC)
		}
	})

	t.Run("no-shell-setup skips rc edit but still prints actionable PATH hint", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.10", files: map[string]string{"shll": "shll-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		home := filepath.Join(dir, "shll-home")
		installFakeRunner(t, brewShllFake())

		var stdout, stderr bytes.Buffer
		err := runUpdateWithOptions(context.Background(), withReexecEnv(env), &stdout, &stderr, updateOptions{noShellSetup: true}, []string{"shll"})
		if err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if string(rc) != "export FOO=bar\n" {
			t.Fatalf("--no-shell-setup must not edit rc file: %q", string(rc))
		}
		out := stdout.String()
		if !strings.Contains(out, filepath.Join(releases.BinDir(home), "shll")+" setup shell") || !strings.Contains(out, "exec $SHELL") {
			t.Fatalf("expected actionable setup shell + exec $SHELL hint:\n%s", out)
		}
	})

	t.Run("heals outdated eval-only rc block even when already up to date", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.10", files: map[string]string{"shll": "shll-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		preMigration := "export FOO=bar\n# >>> shll >>>\neval \"$(shll shell-init zsh)\"\n# <<< shll <<<\n"
		env, dir := installEnvDir(t, "/bin/zsh", preMigration)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.10", map[string]string{"shll": "shll-direct"}, shllSelf.releaseSpec().Symlinks)

		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"shll"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if string(rc) != "export FOO=bar\n"+tNewBlockZsh {
			t.Fatalf("expected outdated block healed even when up to date:\ngot:\n%q", string(rc))
		}
		if !strings.Contains(stdout.String(), "exec $SHELL") {
			t.Fatalf("expected reload hint after healing rc block:\n%s", stdout.String())
		}
	})

	t.Run("refreshes placed agent skills via direct shll binary after brew uninstall", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.10", files: map[string]string{"shll": "shll-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		skillPath := filepath.Join(dir, ".agents", "skills", skillDirName, skillFileName)
		if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(skillPath, []byte("# stale skill\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		f := brewShllFake()
		base := f.respond
		directShll := filepath.Join(releases.BinDir(home), "shll")
		f.respond = func(req proc.Request) proc.Result {
			if req.Name == directShll {
				return proc.Result{}
			}
			return base(req)
		}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"shll"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if !invocationsContain(f.recordedCalls(), directShll, "setup", "agent", "--yes") {
			t.Errorf("expected skill refresh via %s, calls: %+v", directShll, f.recordedCalls())
		}
	})

	t.Run("dry-run previews shell setup during brew migration without writing rc", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.10", files: map[string]string{"shll": "shll-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		installFakeRunner(t, brewShllFake())

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, true, []string{"shll"}); err != nil {
			t.Fatalf("dry-run err = %v, stderr: %s", err, stderr.String())
		}
		if !strings.Contains(stdout.String(), updatePreviewShellSetupLine) {
			t.Errorf("dry-run missing shell setup preview:\n%s", stdout.String())
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if string(rc) != "export FOO=bar\n" {
			t.Errorf("dry-run must not modify rc file: %q", string(rc))
		}
	})
}

func TestUpdate_MigratedRcEvalResolvesShllAndXkInRealShell(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "shll-home")
	binDir := releases.BinDir(home)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeShll := filepath.Join(binDir, "shll")
	fakeShllBody := "#!/bin/sh\nif [ \"$1\" = \"shell-init\" ]; then\n  printf '# fake shell-init\\n'\n  exit 0\nfi\nprintf 'shll 0.3.10\\n'\n"
	if err := os.WriteFile(fakeShll, []byte(fakeShllBody), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeXk := filepath.Join(binDir, "xk")
	if err := os.WriteFile(fakeXk, []byte("#!/bin/sh\nprintf 'xk 3.44.0\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, shell := range []string{"bash", "zsh"} {
		shellBin, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		t.Run(shell, func(t *testing.T) {
			rcPath := filepath.Join(dir, "."+shell+"rc")
			preMigration := "# >>> shll >>>\neval \"$(shll shell-init " + shell + ")\"\n# <<< shll <<<\n"
			if err := os.WriteFile(rcPath, []byte(preMigration), 0o644); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if err := runShellSetupDefault(shell, rcPath, false, &stdout, &stderr); err != nil {
				t.Fatalf("runShellSetupDefault(%s) err = %v, stderr=%q", shell, err, stderr.String())
			}

			script := ". " + rcPath + " && command -v shll && command -v xk"
			args := []string{"-c", script}
			if shell == "bash" {
				// Login bash reads ~/.profile before ~/.bashrc; zsh always reads ~/.zshenv.
				args = []string{"-l", "-c", script}
			}
			cmd := exec.Command(shellBin, args...)
			cmd.Env = []string{
				"HOME=" + dir,
				"SHLL_HOME=" + home,
				"PATH=/usr/bin:/bin",
			}
			var shOut, shErr bytes.Buffer
			cmd.Stdout = &shOut
			cmd.Stderr = &shErr
			if err := cmd.Run(); err != nil {
				t.Fatalf("%s eval failed: %v\nstdout:\n%s\nstderr:\n%s", shell, err, shOut.String(), shErr.String())
			}
			if shErr.Len() != 0 {
				t.Fatalf("%s stderr not empty (chicken-and-egg failure?): %q", shell, shErr.String())
			}
			lines := strings.Split(strings.TrimSpace(shOut.String()), "\n")
			if len(lines) != 2 || lines[0] != fakeShll || lines[1] != fakeXk {
				t.Fatalf("%s resolved binaries = %q, want [%q, %q]", shell, lines, fakeShll, fakeXk)
			}
		})
	}
}

func TestUpdate_ManagedTmuxUnconditionalOverSystem38(t *testing.T) {
	assets := defaultDirectAssets()
	assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-new"}}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a-hk1",
		files:   map[string]string{"tmux": "tmux-hk1"},
	}, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	prevProbe := probeLiveOldTmuxServersFn
	t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
	probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return nil }

	clSrv := httptest.NewServer(http.NotFoundHandler())
	defer clSrv.Close()
	restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
	defer restoreCL()

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	// Pre-seed all roster tools + shll at latest so only managed tmux needs installation.
	seedDirectInstall(t, home, "shll", "0.9.0", map[string]string{"shll": "shll-new"}, shllSelf.releaseSpec().Symlinks)
	for _, tool := range Roster {
		if !tool.directManaged() {
			continue
		}
		spec := assets[tool.Repo]
		seedDirectInstall(t, home, tool.Name, spec.version, spec.files, tool.releaseSpec().Symlinks)
	}

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "update" {
			return proc.Result{}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: false}, nil); err != nil {
		t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
	}
	if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != "3.8a-hk1" {
		t.Fatalf("tmux InstalledVersion = (%q, %v), want 3.8a-hk1", ver, ok)
	}
	if !strings.Contains(stdout.String(), "installed tmux 3.8a-hk1") {
		t.Errorf("expected 'installed tmux 3.8a-hk1' in stdout:\n%s", stdout.String())
	}
}

func TestUpdate_ManagedTmuxUpgradesAndSkipsWhenLatest(t *testing.T) {
	setupRosterAtLatest := func(t *testing.T, home string, assets map[string]fakeAssetSpec) {
		t.Helper()
		seedDirectInstall(t, home, "shll", "0.9.0", map[string]string{"shll": "shll-new"}, shllSelf.releaseSpec().Symlinks)
		for _, tool := range Roster {
			if !tool.directManaged() {
				continue
			}
			spec := assets[tool.Repo]
			seedDirectInstall(t, home, tool.Name, spec.version, spec.files, tool.releaseSpec().Symlinks)
		}
	}

	cases := []struct {
		name          string
		beforeVer     string
		latestVer     string
		wantAfterVer  string
		wantSwapped   bool
		wantActionMsg string
	}{
		{
			name:          "upgrades 3.8a to 3.8a-hk1",
			beforeVer:     "3.8a",
			latestVer:     "3.8a-hk1",
			wantAfterVer:  "3.8a-hk1",
			wantSwapped:   true,
			wantActionMsg: "updated tmux 3.8a-hk1",
		},
		{
			name:          "upgrades 3.8a-hk1 to 3.8a-hk2 and prunes old",
			beforeVer:     "3.8a-hk1",
			latestVer:     "3.8a-hk2",
			wantAfterVer:  "3.8a-hk2",
			wantSwapped:   true,
			wantActionMsg: "updated tmux 3.8a-hk2",
		},
		{
			name:         "skips swap when already at latest 3.8a-hk1",
			beforeVer:    "3.8a-hk1",
			latestVer:    "3.8a-hk1",
			wantAfterVer: "3.8a-hk1",
			wantSwapped:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assets := defaultDirectAssets()
			assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-new"}}
			startReleaseServer(t, assets, &fakeAssetSpec{
				version: tc.latestVer,
				files:   map[string]string{"tmux": "tmux-new-" + tc.latestVer},
			}, "")
			installTmuxPathFake(t, "")

			clSrv := httptest.NewServer(http.NotFoundHandler())
			defer clSrv.Close()
			restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
			defer restoreCL()

			env, dir := installWiredEnvDir(t)
			home := filepath.Join(dir, "shll-home")
			setupRosterAtLatest(t, home, assets)
			seedDirectInstall(t, home, "tmux", tc.beforeVer, map[string]string{"tmux": "tmux-old"}, releases.TmuxSpec().Symlinks)

			managedBin := filepath.Join(releases.BinDir(home), "tmux")
			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				if req.Name == managedBin && len(req.Args) == 1 && req.Args[0] == "-V" {
					return proc.Result{Stdout: []byte("tmux " + tc.beforeVer + "\n")}
				}
				if isRkDesktopProbe(req) {
					return rkDesktopStatusResult(true)
				}
				if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "update" {
					return proc.Result{}
				}
				return proc.Result{Err: proc.ErrNotFound}
			}}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
				t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
			}

			if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != tc.wantAfterVer {
				t.Fatalf("tmux InstalledVersion = (%q, %v), want %s", ver, ok, tc.wantAfterVer)
			}
			gotBytes, err := os.ReadFile(managedBin)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantSwapped {
				if string(gotBytes) != "tmux-new-"+tc.latestVer {
					t.Errorf("binary = %q, want %q", string(gotBytes), "tmux-new-"+tc.latestVer)
				}
				if !strings.Contains(stdout.String(), tc.wantActionMsg) {
					t.Errorf("stdout missing %q:\n%s", tc.wantActionMsg, stdout.String())
				}
				if _, err := os.Stat(filepath.Join(releases.ToolLibexecDir(home, "tmux"), tc.beforeVer)); !os.IsNotExist(err) {
					t.Errorf("old tmux version dir %s should have been pruned", tc.beforeVer)
				}
			} else {
				if string(gotBytes) != "tmux-old" {
					t.Errorf("up-to-date tmux should not be swapped, got %q", string(gotBytes))
				}
			}
		})
	}
}

func TestUpdate_BrewWithoutTapSkipsLegacyProbes(t *testing.T) {
	assets := defaultDirectAssets()
	assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-v9"}}
	startReleaseServer(t, assets, &fakeAssetSpec{
		version: "3.8a-hk1",
		files:   map[string]string{"tmux": "tmux-v38"},
	}, "")
	installTmuxPathFake(t, "")
	clSrv := httptest.NewServer(http.NotFoundHandler())
	defer clSrv.Close()
	restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
	defer restoreCL()

	for _, tc := range []struct {
		name         string
		seedExisting bool
	}{
		{name: "fresh host with brew but no sahil87/tap", seedExisting: false},
		{name: "direct-installed host with brew but no sahil87/tap", seedExisting: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, dir := installWiredEnvDir(t)
			home := filepath.Join(dir, "shll-home")
			if tc.seedExisting {
				seedDirectInstall(t, home, "shll", "0.8.0", map[string]string{"shll": "shll-v8"}, shllSelf.releaseSpec().Symlinks)
				seedDirectInstall(t, home, "tmux", "3.8a-hk1", map[string]string{"tmux": "tmux-v38"}, releases.TmuxSpec().Symlinks)
				for _, tool := range Roster {
					if !tool.directManaged() {
						continue
					}
					spec := tool.releaseSpec()
					seedVer := "0.1.0"
					if tool.Name == hexokitToolName {
						seedVer = "3.9.0"
					}
					seedDirectInstall(t, home, tool.Name, seedVer, assets[tool.Name].files, spec.Symlinks)
				}
			}

			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				if req.Name == brewBinary {
					if slices.Equal(req.Args, []string{"tap"}) {
						return proc.Result{Stdout: []byte("homebrew/cask\n")}
					}
					t.Errorf("unexpected brew call when sahil87/tap is absent: brew %v", req.Args)
					return proc.Result{ExitCode: 1, Stderr: []byte("Error: No available formula\n")}
				}
				if filepath.Base(req.Name) == hexokitToolName && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
					return proc.Result{Stdout: []byte("  --post-swap\n")}
				}
				if filepath.Base(req.Name) == hexokitToolName && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--post-swap" {
					return proc.Result{}
				}
				if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
					return proc.Result{ExitCode: 1, Stderr: []byte("Error: xk desktop requires a graphical display on Linux\n")}
				}
				return proc.Result{Err: proc.ErrNotFound}
			}}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, nil); err != nil {
				t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("expected empty stderr when sahil87/tap is absent, got:\n%s", stderr.String())
			}

			var brewCalls []proc.Request
			for _, c := range f.recordedCalls() {
				if c.Name == brewBinary {
					brewCalls = append(brewCalls, c)
				}
			}
			if len(brewCalls) != 1 || !slices.Equal(brewCalls[0].Args, []string{"tap"}) || brewCalls[0].Transport != proc.TransportCaptureAll {
				t.Fatalf("brew calls = %+v, want exactly 1 quiet brew tap call", brewCalls)
			}
			assertBrewQuietEnv(t, brewCalls[0])
		})
	}
}

func withReexecEnv(base func(string) string) func(string) string {
	return func(k string) string {
		if k == shllReexecEnv {
			return shllReexecVal
		}
		return base(k)
	}
}

type recordedReexec struct {
	argv0 string
	argv  []string
	envv  []string
}

func installFakeReexec(t *testing.T, args, environ []string, retErr error) *[]recordedReexec {
	t.Helper()
	prevReexec := reexecSelfFn
	prevArgs := osArgsFn
	prevEnv := osEnvironFn
	t.Cleanup(func() {
		reexecSelfFn = prevReexec
		osArgsFn = prevArgs
		osEnvironFn = prevEnv
	})
	var calls []recordedReexec
	reexecSelfFn = func(argv0 string, argv []string, envv []string) error {
		calls = append(calls, recordedReexec{
			argv0: argv0,
			argv:  append([]string(nil), argv...),
			envv:  append([]string(nil), envv...),
		})
		return retErr
	}
	osArgsFn = func() []string { return append([]string(nil), args...) }
	osEnvironFn = func() []string { return append([]string(nil), environ...) }
	return &calls
}

func seedPlacedSkill(t *testing.T, homeDir string) {
	t.Helper()
	skillPath := filepath.Join(homeDir, ".agents", "skills", skillDirName, skillFileName)
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillPath, []byte("# placed skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdate_SelfReexecHandoff(t *testing.T) {
	clSrv := httptest.NewServer(http.NotFoundHandler())
	defer clSrv.Close()
	restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
	defer restoreCL()

	noBrewFake := func() *fakeRunner {
		return &fakeRunner{respond: func(req proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}}
	}

	t.Run("swaps only shll first and execs new binary with original args and deduplicated SHLL_REEXEC=1", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}}
		assets["wt"] = fakeAssetSpec{version: "0.5.0", files: map[string]string{"wt": "wt-0.5.0"}}
		startReleaseServer(t, assets, nil, "")
		installTmuxPathFake(t, "/usr/bin/tmux")

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.11", map[string]string{"shll": "shll-0.3.11"}, shllSelf.releaseSpec().Symlinks)
		wtTool, _ := rosterTool("wt")
		seedDirectInstall(t, home, "wt", "0.4.0", map[string]string{"wt": "wt-0.4.0"}, wtTool.releaseSpec().Symlinks)

		installFakeRunner(t, noBrewFake())
		wantArgs := []string{"shll", "update", "--allow-major"}
		calls := installFakeReexec(t, wantArgs, []string{"HOME=" + dir, "SHLL_REEXEC=0", "PATH=/usr/bin"}, nil)

		var stdout, stderr bytes.Buffer
		err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: true}, nil)
		if err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}

		// Only shll was swapped; wt and tmux remained untouched.
		if ver, ok := releases.InstalledVersion(home, "shll", "shll"); !ok || ver != "0.3.16" {
			t.Fatalf("shll InstalledVersion = (%q, %v), want 0.3.16", ver, ok)
		}
		if ver, ok := releases.InstalledVersion(home, "wt", "wt"); !ok || ver != "0.4.0" {
			t.Fatalf("wt should not have been swapped before re-exec, got (%q, %v)", ver, ok)
		}
		if _, ok := releases.InstalledVersion(home, "tmux", "tmux"); ok {
			t.Fatalf("tmux should not have been installed before re-exec")
		}

		wantMsg := "Updated shll 0.3.11 -> 0.3.16 — re-running with the new shll to finish updating..."
		if !strings.Contains(stdout.String(), wantMsg) {
			t.Errorf("stdout missing handoff message %q:\n%s", wantMsg, stdout.String())
		}

		if len(*calls) != 1 {
			t.Fatalf("reexecSelfFn calls = %d, want 1", len(*calls))
		}
		got := (*calls)[0]
		wantBin := filepath.Join(releases.BinDir(home), "shll")
		if got.argv0 != wantBin {
			t.Errorf("reexec argv0 = %q, want %q", got.argv0, wantBin)
		}
		if !slices.Equal(got.argv, wantArgs) {
			t.Errorf("reexec argv = %v, want %v", got.argv, wantArgs)
		}
		reexecCount := 0
		for _, kv := range got.envv {
			if strings.HasPrefix(kv, shllReexecEnv+"=") {
				reexecCount++
				if kv != "SHLL_REEXEC=1" {
					t.Errorf("unexpected reexec env entry %q", kv)
				}
			}
		}
		if reexecCount != 1 {
			t.Errorf("SHLL_REEXEC count in envv = %d, want 1; envv=%v", reexecCount, got.envv)
		}
	})

	t.Run("first direct install prints Installed copy and preserves scoped args", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}},
			"wt":   {version: "0.5.0", files: map[string]string{"wt": "wt-0.5.0"}},
		}
		startReleaseServer(t, assets, nil, "")
		installTmuxPathFake(t, "/usr/bin/tmux")

		env, dir := installWiredEnvDir(t)
		installFakeRunner(t, noBrewFake())
		wantArgs := []string{"shll", "update", "shll", "wt"}
		calls := installFakeReexec(t, wantArgs, []string{"HOME=" + dir}, nil)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"shll", "wt"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		wantMsg := "Installed shll 0.3.16 — re-running with the new shll to finish updating..."
		if !strings.Contains(stdout.String(), wantMsg) {
			t.Errorf("stdout missing install handoff %q:\n%s", wantMsg, stdout.String())
		}
		if len(*calls) != 1 || !slices.Equal((*calls)[0].argv, wantArgs) {
			t.Fatalf("reexec calls = %+v, want argv %v", *calls, wantArgs)
		}
	})

	t.Run("re-execs before --allow-major refusal so new shll evaluates major guard", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}}
		assets["hexokit"] = fakeAssetSpec{version: "4.0.5", files: map[string]string{"hexokit": "hk-4.0.5"}}
		startReleaseServer(t, assets, nil, "")
		installTmuxPathFake(t, "/usr/bin/tmux")

		prevProbe := probeLiveOldTmuxServersFn
		t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
		probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return nil }

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.11", map[string]string{"shll": "shll-0.3.11"}, shllSelf.releaseSpec().Symlinks)
		hkTool, _ := rosterTool("hexokit")
		seedDirectInstall(t, home, "hexokit", "3.44.0", map[string]string{"hexokit": "hk-3.44.0"}, hkTool.releaseSpec().Symlinks)

		installFakeRunner(t, noBrewFake())
		calls := installFakeReexec(t, []string{"shll", "update"}, []string{"HOME=" + dir}, nil)

		var stdout, stderr bytes.Buffer
		if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: false}, nil); err != nil {
			t.Fatalf("pass 1 should self-reexec before --allow-major refusal, got err=%v stderr=%s", err, stderr.String())
		}
		if len(*calls) != 1 {
			t.Fatalf("expected 1 reexec call on pass 1, got %d", len(*calls))
		}
		if ver, _ := releases.InstalledVersion(home, "hexokit", "hexokit"); ver != "3.44.0" {
			t.Fatalf("hexokit should remain 3.44.0 on pass 1, got %q", ver)
		}

		// Pass 2 (with SHLL_REEXEC=1 and still without --allow-major) refuses cleanly.
		stdout.Reset()
		stderr.Reset()
		err := runUpdateWithOptions(context.Background(), withReexecEnv(env), &stdout, &stderr, updateOptions{allowMajor: false}, nil)
		if !errors.Is(err, errSilent) || !strings.Contains(stderr.String(), "--allow-major") {
			t.Fatalf("pass 2 expected --allow-major refusal, got err=%v stderr=%q", err, stderr.String())
		}
		if len(*calls) != 1 {
			t.Fatalf("pass 2 must not re-exec again, total calls = %d", len(*calls))
		}
	})

	t.Run("SHLL_REEXEC=1 disables re-exec and completes normally even when shll is in swaps", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}},
			"wt":   {version: "0.5.0", files: map[string]string{"wt": "wt-0.5.0"}},
		}
		startReleaseServer(t, assets, nil, "")
		installTmuxPathFake(t, "/usr/bin/tmux")

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.11", map[string]string{"shll": "shll-0.3.11"}, shllSelf.releaseSpec().Symlinks)
		wtTool, _ := rosterTool("wt")
		seedDirectInstall(t, home, "wt", "0.4.0", map[string]string{"wt": "wt-0.4.0"}, wtTool.releaseSpec().Symlinks)

		installFakeRunner(t, noBrewFake())
		calls := installFakeReexec(t, []string{"shll", "update", "shll", "wt"}, []string{"HOME=" + dir}, nil)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"shll", "wt"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if len(*calls) != 0 {
			t.Fatalf("expected 0 reexec calls when SHLL_REEXEC=1, got %d", len(*calls))
		}
		if ver, ok := releases.InstalledVersion(home, "shll", "shll"); !ok || ver != "0.3.16" {
			t.Errorf("shll InstalledVersion = (%q, %v), want 0.3.16", ver, ok)
		}
		if ver, ok := releases.InstalledVersion(home, "wt", "wt"); !ok || ver != "0.5.0" {
			t.Errorf("wt InstalledVersion = (%q, %v), want 0.5.0", ver, ok)
		}
	})

	t.Run("non-Unix ErrExecUnsupported prints action-required notice and exits 0", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.11", map[string]string{"shll": "shll-0.3.11"}, shllSelf.releaseSpec().Symlinks)

		installFakeRunner(t, noBrewFake())
		installFakeReexec(t, []string{"shll", "update", "shll"}, []string{"HOME=" + dir}, proc.ErrExecUnsupported)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"shll"}); err != nil {
			t.Fatalf("expected nil error on ErrExecUnsupported fallback, got %v (stderr=%s)", err, stderr.String())
		}
		if !strings.Contains(stdout.String(), updateSelfReexecFallbackMsg) {
			t.Errorf("stdout missing fallback notice %q:\n%s", updateSelfReexecFallbackMsg, stdout.String())
		}
	})

	t.Run("unexpected re-exec error logs stderr, prints fallback notice, and returns errSilent", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.11", map[string]string{"shll": "shll-0.3.11"}, shllSelf.releaseSpec().Symlinks)

		installFakeRunner(t, noBrewFake())
		installFakeReexec(t, []string{"shll", "update", "shll"}, []string{"HOME=" + dir}, errors.New("permission denied"))

		var stdout, stderr bytes.Buffer
		err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"shll"})
		if !errors.Is(err, errSilent) {
			t.Fatalf("expected errSilent on unexpected exec error, got %v", err)
		}
		if !strings.Contains(stderr.String(), "permission denied") {
			t.Errorf("stderr missing exec error: %q", stderr.String())
		}
		if !strings.Contains(stdout.String(), updateSelfReexecFallbackMsg) {
			t.Errorf("stdout missing fallback notice: %q", stdout.String())
		}
	})

	t.Run("dry-run neither swaps shll nor calls reexecSelfFn", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.11", map[string]string{"shll": "shll-0.3.11"}, shllSelf.releaseSpec().Symlinks)

		installFakeRunner(t, noBrewFake())
		calls := installFakeReexec(t, []string{"shll", "update", "--dry-run", "shll"}, []string{"HOME=" + dir}, nil)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, true, []string{"shll"}); err != nil {
			t.Fatalf("dry-run err = %v, stderr: %s", err, stderr.String())
		}
		if len(*calls) != 0 {
			t.Fatalf("dry-run must not call reexecSelfFn, got %d calls", len(*calls))
		}
		if ver, _ := releases.InstalledVersion(home, "shll", "shll"); ver != "0.3.11" {
			t.Fatalf("dry-run must not mutate shll, got %q", ver)
		}
	})

	t.Run("failed self-swap does not call reexecSelfFn and returns errSilent", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}},
		}
		startReleaseServer(t, assets, nil, "shll-linux-amd64.tar.gz")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.11", map[string]string{"shll": "shll-0.3.11"}, shllSelf.releaseSpec().Symlinks)

		installFakeRunner(t, noBrewFake())
		calls := installFakeReexec(t, []string{"shll", "update", "shll"}, []string{"HOME=" + dir}, nil)

		var stdout, stderr bytes.Buffer
		err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"shll"})
		if !errors.Is(err, errSilent) {
			t.Fatalf("expected errSilent on failed self-swap, got %v", err)
		}
		if len(*calls) != 0 {
			t.Fatalf("failed self-swap must not call reexecSelfFn, got %d calls", len(*calls))
		}
		if !strings.Contains(stderr.String(), shllSelfLabel) {
			t.Errorf("stderr missing %q: %q", shllSelfLabel, stderr.String())
		}
	})
}

func TestUpdate_ConditionalAgentSkillRefresh(t *testing.T) {
	clSrv := httptest.NewServer(http.NotFoundHandler())
	defer clSrv.Close()
	restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
	defer restoreCL()

	seedAllUpToDate := func(t *testing.T, home string, assets map[string]fakeAssetSpec) {
		t.Helper()
		seedDirectInstall(t, home, "shll", assets["shll"].version, assets["shll"].files, shllSelf.releaseSpec().Symlinks)
		for _, tool := range Roster {
			if !tool.directManaged() {
				continue
			}
			a := assets[tool.Name]
			seedDirectInstall(t, home, tool.Name, a.version, a.files, tool.releaseSpec().Symlinks)
		}
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux-old"}, releases.TmuxSpec().Symlinks)
	}

	makeFakeRunner := func() *fakeRunner {
		return &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == brewBinary {
				return proc.Result{Err: proc.ErrNotFound}
			}
			if filepath.Base(req.Name) == hexokitToolName && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
				return proc.Result{Stdout: []byte("  --post-swap\n")}
			}
			if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
				return proc.Result{ExitCode: 1, Stderr: []byte("Error: xk desktop requires a graphical display on Linux\n")}
			}
			return proc.Result{}
		}}
	}

	agentRefreshCalled := func(calls []proc.Request) bool {
		for _, c := range calls {
			if filepath.Base(c.Name) == shllTargetToken && slices.Equal(c.Args, []string{setupSub, setupAgentLeaf, "--" + yesFlag}) {
				return true
			}
		}
		return false
	}

	t.Run("skips refresh on tmux-only swap", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}}
		tmuxAsset := &fakeAssetSpec{version: "3.8a-hk3", files: map[string]string{"tmux": "tmux-hk3"}}
		startReleaseServer(t, assets, tmuxAsset, "")
		installTmuxPathFake(t, "/usr/bin/tmux")

		prevProbe := probeLiveOldTmuxServersFn
		t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
		probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return nil }

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedAllUpToDate(t, home, assets)
		seedPlacedSkill(t, dir)

		f := makeFakeRunner()
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if ver, _ := releases.InstalledVersion(home, "tmux", "tmux"); ver != "3.8a-hk3" {
			t.Fatalf("expected tmux to swap to 3.8a-hk3, got %q", ver)
		}
		if agentRefreshCalled(f.recordedCalls()) {
			t.Errorf("tmux-only swap must skip refreshPlacedAgentSkills, calls: %+v", f.recordedCalls())
		}
		if strings.Contains(stdout.String(), agentSkillRefreshHeader) {
			t.Errorf("stdout should not show refresh header:\n%s", stdout.String())
		}
	})

	for _, nonAgent := range []string{"wt", "tu", "hop"} {
		t.Run("skips refresh on non-agent tool swap "+nonAgent, func(t *testing.T) {
			assets := map[string]fakeAssetSpec{
				nonAgent: {version: "0.9.0", files: map[string]string{nonAgent: nonAgent + "-new"}},
			}
			startReleaseServer(t, assets, nil, "")
			env, dir := installWiredEnvDir(t)
			home := filepath.Join(dir, "shll-home")
			tool, _ := rosterTool(nonAgent)
			seedDirectInstall(t, home, nonAgent, "0.1.0", map[string]string{nonAgent: nonAgent + "-old"}, tool.releaseSpec().Symlinks)
			seedPlacedSkill(t, dir)

			f := makeFakeRunner()
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{nonAgent}); err != nil {
				t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
			}
			if agentRefreshCalled(f.recordedCalls()) {
				t.Errorf("%s swap must skip refreshPlacedAgentSkills, calls: %+v", nonAgent, f.recordedCalls())
			}
		})
	}

	for _, agentTool := range []string{"hexokit", "gig", "fab-kit"} {
		t.Run("runs refresh when agent-relevant tool swaps "+agentTool, func(t *testing.T) {
			tool, _ := rosterTool(agentTool)
			oldFiles := make(map[string]string, len(tool.Binaries))
			newFiles := make(map[string]string, len(tool.Binaries))
			for _, b := range tool.Binaries {
				oldFiles[b] = b + "-old"
				newFiles[b] = b + "-new"
			}
			oldVer, newVer := "0.1.0", "0.2.0"
			if agentTool == hexokitToolName {
				oldVer, newVer = "3.1.0", "3.2.0"
			}
			assets := map[string]fakeAssetSpec{
				agentTool: {version: newVer, files: newFiles},
			}
			startReleaseServer(t, assets, nil, "")
			env, dir := installWiredEnvDir(t)
			home := filepath.Join(dir, "shll-home")
			seedDirectInstall(t, home, agentTool, oldVer, oldFiles, tool.releaseSpec().Symlinks)
			seedPlacedSkill(t, dir)

			f := makeFakeRunner()
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{agentTool}); err != nil {
				t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
			}
			if !agentRefreshCalled(f.recordedCalls()) {
				t.Errorf("%s swap must run refreshPlacedAgentSkills, calls: %+v", agentTool, f.recordedCalls())
			}
		})
	}

	t.Run("runs refresh on pass 2 (SHLL_REEXEC=1) when shll was the only updated tool", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"shll": {version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "shll", "0.3.16", map[string]string{"shll": "shll-0.3.16"}, shllSelf.releaseSpec().Symlinks)
		seedPlacedSkill(t, dir)

		f := makeFakeRunner()
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"shll"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if !agentRefreshCalled(f.recordedCalls()) {
			t.Errorf("pass 2 after shll self-update must run refreshPlacedAgentSkills, calls: %+v", f.recordedCalls())
		}
	})

	t.Run("runs refresh on non-agent tool when migratedFromBrew is true", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"wt": {version: "0.5.0", files: map[string]string{"wt": "wt-direct"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		seedPlacedSkill(t, dir)

		wtTool, _ := rosterTool("wt")
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == brewBinary {
				switch {
				case len(req.Args) == 1 && req.Args[0] == "tap":
					return proc.Result{Stdout: []byte(tapName + "\n")}
				case len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == wtTool.Formula:
					return proc.Result{Stdout: []byte("wt 0.4.0\n")}
				case len(req.Args) == 3 && req.Args[0] == "uninstall" && req.Args[2] == wtTool.Formula:
					return proc.Result{}
				}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"wt"}); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if !agentRefreshCalled(f.recordedCalls()) {
			t.Errorf("migratedFromBrew must run refreshPlacedAgentSkills, calls: %+v", f.recordedCalls())
		}
	})

	t.Run("setup flag always runs full setup even on tmux-only swap", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.3.16", files: map[string]string{"shll": "shll-0.3.16"}}
		tmuxAsset := &fakeAssetSpec{version: "3.8a-hk3", files: map[string]string{"tmux": "tmux-hk3"}}
		startReleaseServer(t, assets, tmuxAsset, "")
		installTmuxPathFake(t, "/usr/bin/tmux")

		prevProbe := probeLiveOldTmuxServersFn
		t.Cleanup(func() { probeLiveOldTmuxServersFn = prevProbe })
		probeLiveOldTmuxServersFn = func(context.Context, func(string) string) []string { return nil }

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedAllUpToDate(t, home, assets)

		f := makeFakeRunner()
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{setup: true, noShellSetup: true}, nil)
		if err != nil {
			t.Fatalf("runUpdate --setup err = %v, stderr: %s", err, stderr.String())
		}
		if _, err := os.Stat(filepath.Join(dir, ".agents", "skills", skillDirName, skillFileName)); err != nil {
			t.Errorf("expected --setup to place agent skill even on tmux-only swap: %v", err)
		}
	})

	t.Run("dry-run preview mirrors agent-relevant gating", func(t *testing.T) {
		assets := map[string]fakeAssetSpec{
			"wt":  {version: "0.5.0", files: map[string]string{"wt": "wt-v5"}},
			"gig": {version: "0.2.0", files: map[string]string{"gig": "gig-v2"}},
		}
		startReleaseServer(t, assets, nil, "")
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		wtTool, _ := rosterTool("wt")
		gigTool, _ := rosterTool("gig")
		seedDirectInstall(t, home, "wt", "0.4.0", map[string]string{"wt": "wt-v4"}, wtTool.releaseSpec().Symlinks)
		seedDirectInstall(t, home, "gig", "0.1.0", map[string]string{"gig": "gig-v1"}, gigTool.releaseSpec().Symlinks)
		seedPlacedSkill(t, dir)
		installFakeRunner(t, makeFakeRunner())

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, true, []string{"wt"}); err != nil {
			t.Fatalf("dry-run wt err = %v", err)
		}
		if strings.Contains(stdout.String(), "shll setup agent --yes") {
			t.Errorf("dry-run wt-only should omit agent refresh preview:\n%s", stdout.String())
		}

		stdout.Reset()
		stderr.Reset()
		if err := runUpdate(context.Background(), env, &stdout, &stderr, true, []string{"gig"}); err != nil {
			t.Fatalf("dry-run gig err = %v", err)
		}
		if !strings.Contains(stdout.String(), "shll setup agent --yes") {
			t.Errorf("dry-run gig should include agent refresh preview:\n%s", stdout.String())
		}
	})
}
