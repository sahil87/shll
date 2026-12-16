package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/shll/internal/proc"
	"github.com/sahil87/shll/internal/releases"
	"github.com/sahil87/shll/internal/versions"
)

func installEnvDir(t *testing.T, shell, rcContent string) (func(string) string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte(rcContent), 0o644); err != nil {
		t.Fatalf("write rc: %v", err)
	}
	return envFunc(map[string]string{
		"SHELL":              shell,
		"ZDOTDIR":            dir,
		"HOME":               dir,
		"TMUX_TMPDIR":        dir,
		releases.EnvShllHome: filepath.Join(dir, "shll-home"),
	}), dir
}

func installWiredEnv(t *testing.T) func(string) string {
	t.Helper()
	env, _ := installEnvDir(t, "/bin/zsh", "export FOO=bar\n"+tNewBlockZsh)
	return env
}

func installWiredEnvDir(t *testing.T) (func(string) string, string) {
	t.Helper()
	return installEnvDir(t, "/bin/zsh", "export FOO=bar\n"+tNewBlockZsh)
}

func installUnwiredEnv(t *testing.T) func(string) string {
	t.Helper()
	env, _ := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
	return env
}

const agentSetupNudgeGolden = "  -> shll setup agent    # optional, once per machine — wire agent harnesses (toolkit context + HexoKit dashboard hooks)\n"
const nextStepsAgentOnly = "\n" + nextStepsHeader + "\n" + agentSetupNudgeGolden

// makeToolTarGz builds an in-memory .tar.gz containing binaries (and optional
// extra files) and returns (bytes, sha256hex).
func makeToolTarGz(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		mode := int64(0o755)
		if strings.Contains(name, ".") || strings.Contains(name, "/") {
			mode = 0o644
		}
		hdr := &tar.Header{
			Name: name,
			Mode: mode,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

type fakeAssetSpec struct {
	version string
	files   map[string]string
}

// startReleaseServer serves GitHub Releases API + asset downloads for the given
// repo -> fakeAssetSpec map (plus optional tmux release on repo "tmux").
func startReleaseServer(t *testing.T, assets map[string]fakeAssetSpec, tmuxAsset *fakeAssetSpec, failAsset string) *httptest.Server {
	t.Helper()
	tarCache := map[string][]byte{}
	digestCache := map[string]string{}

	register := func(tarName string, files map[string]string) {
		data, sum := makeToolTarGz(t, files)
		tarCache[tarName] = data
		digestCache[tarName] = sum
	}
	for _, tool := range Roster {
		if !tool.directManaged() {
			continue
		}
		if spec, ok := assets[tool.Repo]; ok {
			tarName := strings.NewReplacer("{os}", "linux", "{arch}", "amd64").Replace(tool.Tarball)
			register(tarName, spec.files)
		}
	}
	if spec, ok := assets["shll"]; ok {
		register("shll-linux-amd64.tar.gz", spec.files)
	}
	if tmuxAsset != nil {
		ver := strings.TrimPrefix(tmuxAsset.version, "v")
		tarName := "tmux-" + ver + "-linux-amd64.tar.gz"
		register(tarName, tmuxAsset.files)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			if len(parts) < 4 {
				http.NotFound(w, r)
				return
			}
			repo := parts[2]
			if repo == releases.TmuxRepo {
				if tmuxAsset == nil {
					http.NotFound(w, r)
					return
				}
				ver := strings.TrimPrefix(tmuxAsset.version, "v")
				tarName := "tmux-" + ver + "-linux-amd64.tar.gz"
				_ = json.NewEncoder(w).Encode(map[string]any{
					"tag_name": "v" + ver,
					"assets": []map[string]any{
						{
							"name":                 tarName,
							"browser_download_url": srv.URL + "/download/" + tarName,
							"digest":               "sha256:" + digestCache[tarName],
						},
					},
				})
				return
			}
			spec, ok := assets[repo]
			if !ok {
				http.NotFound(w, r)
				return
			}
			var tarName string
			if repo == "shll" {
				tarName = "shll-linux-amd64.tar.gz"
			} else {
				for _, tool := range Roster {
					if tool.Repo == repo && tool.directManaged() {
						tarName = strings.NewReplacer("{os}", "linux", "{arch}", "amd64").Replace(tool.Tarball)
						break
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v" + strings.TrimPrefix(spec.version, "v"),
				"assets": []map[string]any{
					{
						"name":                 tarName,
						"browser_download_url": srv.URL + "/download/" + tarName,
						"digest":               "sha256:" + digestCache[tarName],
					},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/download/"):
			name := strings.TrimPrefix(r.URL.Path, "/download/")
			if name == failAsset {
				http.NotFound(w, r)
				return
			}
			data, ok := tarCache[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	restore := releases.SetTransportForTest(srv.URL, srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }, func(context.Context) (versions.Manifest, error) {
		return versions.Manifest{}, errors.New("manifest unused")
	})
	t.Cleanup(restore)
	restorePlat := releases.SetPlatformForTest("linux", "amd64")
	t.Cleanup(restorePlat)
	return srv
}

func defaultDirectAssets() map[string]fakeAssetSpec {
	return map[string]fakeAssetSpec{
		"hexokit": {version: "3.10.0", files: map[string]string{"hexokit": "hk"}},
		"fab-kit": {version: "2.34.0", files: map[string]string{"fab": "f", "fab-kit": "fk"}},
		"gig":     {version: "0.4.0", files: map[string]string{"gig": "g"}},
		"wt":      {version: "0.5.0", files: map[string]string{"wt": "w"}},
		"idea":    {version: "0.3.0", files: map[string]string{"idea": "i"}},
		"tu":      {version: "0.8.0", files: map[string]string{"tu": "t", "vendor/helper.sh": "h", "tu.default.conf": "c"}},
		"hop":     {version: "0.2.0", files: map[string]string{"hop": "p"}},
	}
}

func installTmuxPathFake(t *testing.T, path string) {
	t.Helper()
	prev := proc.Path
	t.Cleanup(func() { proc.Path = prev })
	proc.Path = func(name string) string {
		if name == "tmux" {
			return path
		}
		return ""
	}
}

func TestInstall_DirectBrewFreeFreshInstall(t *testing.T) {
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: releases.TmuxReleaseVersion,
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "") // no system tmux

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		// No brew on PATH at all.
		if req.Name == brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(false)
		}
		if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "install" {
			return proc.Result{}
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound} // not yet installed on PATH
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, false, nil); err != nil {
		t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
	}

	// Verify zero brew invocations ever happened.
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			t.Fatalf("direct install must not call brew, got: %+v", c)
		}
	}

	// Verify all 7 direct tools + tmux + symlinks exist under SHLL_HOME.
	for _, name := range []string{"tmux", "hexokit", "xk", "rk", "run-kit", "fab", "fab-kit", "gig", "wt", "idea", "tu", "hop"} {
		if _, err := os.Lstat(filepath.Join(releases.BinDir(home), name)); err != nil {
			t.Errorf("missing bin/%s symlink: %v", name, err)
		}
	}
	// Verify tu multi-file bundle preserved.
	if _, err := os.Stat(filepath.Join(home, "libexec", "tu", "current", "vendor", "helper.sh")); err != nil {
		t.Errorf("tu vendor bundle missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "libexec", "tu", "current", "tu.default.conf")); err != nil {
		t.Errorf("tu.default.conf missing: %v", err)
	}
	// Verify delegated rk-desktop install ran using <shll-home>/bin/rk.
	rkBin := filepath.Join(releases.BinDir(home), "rk")
	if !invocationsContain(f.recordedCalls(), rkBin, "desktop", "install") {
		t.Errorf("expected `%s desktop install`, calls: %+v", rkBin, f.recordedCalls())
	}
	// Verify agent-setup ran.
	if !invocationsContain(f.recordedCalls(), hexokitToolName, "agent", "setup", "--yes") {
		t.Errorf("expected `hexokit agent setup --yes`")
	}
	if !strings.Contains(stdout.String(), "Done — 9 of 9 tools succeeded") {
		t.Errorf("stdout missing summary tail:\n%s", stdout.String())
	}
}

func TestInstall_InstallsManagedTmuxUnconditionallyOverSystem38(t *testing.T) {
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: releases.TmuxReleaseVersion,
		files:   map[string]string{"tmux": "tmux-hk1"},
	}, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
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
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
	}
	if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != releases.TmuxReleaseVersion {
		t.Fatalf("managed tmux InstalledVersion = (%q, %v), want %q", ver, ok, releases.TmuxReleaseVersion)
	}
	if _, err := os.Lstat(filepath.Join(releases.BinDir(home), "tmux")); err != nil {
		t.Fatalf("missing bin/tmux symlink: %v", err)
	}

	// Re-run with managed tmux now installed: idempotent, all roster tools present.
	f2 := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux " + releases.TmuxReleaseVersion + "\n")}
		}
		if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f2)
	stdout.Reset()
	stderr.Reset()
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("second runInstall err = %v", err)
	}
	if !strings.Contains(stdout.String(), allInstalledMsg) {
		t.Errorf("second runInstall should be idempotent (%q), got:\n%s", allInstalledMsg, stdout.String())
	}
}

func TestInstall_AllAlreadyInstalled(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	seedDirectInstall(t, home, "tmux", releases.TmuxReleaseVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux " + releases.TmuxReleaseVersion + "\n")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("runInstall err = %v, want nil", err)
	}
	if got, want := stdout.String(), shllSelfInstallNote+"\nAll shll tools already installed.\n"+nextStepsAgentOnly; got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

func TestInstall_OneDownloadFailsContinuesOthers(t *testing.T) {
	// Fail brew-linux-amd64.tar.gz specifically.
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: releases.TmuxReleaseVersion,
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "brew-linux-amd64.tar.gz")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(15*time.Second))

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		if filepath.Base(req.Name) == rkBinary && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(false)
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runInstall err = %v, want errSilent", err)
	}
	// fab-kit failed, the other 6 direct tools + tmux + rk-desktop succeeded.
	if _, err := os.Lstat(filepath.Join(releases.BinDir(home), "wt")); err != nil {
		t.Errorf("wt should be installed despite fab-kit failure: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(releases.BinDir(home), "fab-kit")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("fab-kit should not be linked after download failure")
	}
	if !strings.Contains(stdout.String(), "8 succeeded, 1 failed in 15s") {
		t.Errorf("stdout missing partial summary:\n%s", stdout.String())
	}
}

func TestInstall_DryRunPreviewAndNoWrites(t *testing.T) {
	installTmuxPathFake(t, "") // missing tmux
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(false)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)
	restorePlat := releases.SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
	home := filepath.Join(dir, "shll-home")

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, true, false, false, false, nil); err != nil {
		t.Fatalf("runInstall --dry-run err = %v", err)
	}
	out := stdout.String()
	for _, want := range []string{
		"Would install 9 tools:",
		"tmux-3.8a-hk1-linux-amd64.tar.gz (sahil87/tmux)",
		"hexokit-linux-amd64.tar.gz",
		"rk desktop install",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run preview missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry-run must not create %s", home)
	}
	assertDryRunNoSetupWrites(t, f, dir)
}

func TestInstall_RejectsPositionalArgs(t *testing.T) {
	for _, args := range [][]string{{"hop", "wt"}, {"shll"}, {"rk-desktop"}, {"unknown"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := &fakeRunner{}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			cmd := newRootCmd()
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(append([]string{"install"}, args...))
			if code := translateExit(cmd.Execute()); code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if !strings.Contains(stderr.String(), installToolNamesRejected) || stdout.Len() != 0 {
				t.Errorf("stdout = %q, stderr = %q", &stdout, &stderr)
			}
			if len(f.recordedCalls()) != 0 {
				t.Errorf("unexpected subprocess calls: %+v", f.recordedCalls())
			}
		})
	}
}

func TestInstall_RkDesktopRefusalsSkipWithNote(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	cases := []struct {
		name      string
		refusal   string
		wantToken string
	}{
		{"macOS-only", "Error: rk desktop is macOS-only (the shell is packaged as a macOS .app)\n", rkDesktopRefusalToken},
		{"headless-linux", "Error: xk desktop requires a graphical display on Linux (no DISPLAY or WAYLAND_DISPLAY set; pass --force to install anyway)\n", rkDesktopHeadlessLinuxToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, dir := installWiredEnvDir(t)
			seedDirectInstall(t, filepath.Join(dir, "shll-home"), "tmux", releases.TmuxReleaseVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)

			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				if filepath.Base(req.Name) == "tmux" {
					return proc.Result{Stdout: []byte("tmux " + releases.TmuxReleaseVersion + "\n")}
				}
				if isRkDesktopProbe(req) {
					return proc.Result{Stderr: []byte(tc.refusal), ExitCode: 1}
				}
				return proc.Result{}
			}}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			if err := runInstall(context.Background(), env, &stdout, &stderr, false, true /*noTrust*/, false, true, nil); err != nil {
				t.Fatalf("runInstall err = %v, want nil", err)
			}
			if !strings.Contains(stdout.String(), "rk-desktop") || !strings.Contains(stdout.String(), tc.wantToken) {
				t.Errorf("stdout missing refusal skip note (%s):\n%s", tc.wantToken, stdout.String())
			}
			if invocationsContain(f.recordedCalls(), rkBinary, "desktop", "install") {
				t.Fatal("`rk desktop install` must not run when refused")
			}
		})
	}
}

func TestInstall_NoTrustCompatibilityNoOp(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	env, dir := installWiredEnvDir(t)
	seedDirectInstall(t, filepath.Join(dir, "shll-home"), "tmux", releases.TmuxReleaseVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == "tmux" {
			return proc.Result{Stdout: []byte("tmux " + releases.TmuxReleaseVersion + "\n")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, true, false, true, nil); err != nil {
		t.Fatalf("runInstall --no-trust err = %v", err)
	}
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			t.Fatalf("--no-trust must make no brew calls, got %+v", c)
		}
	}
}

func TestInstall_ProgressEmissionOrder(t *testing.T) {
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: releases.TmuxReleaseVersion,
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "")
	forceProgressTTY(t)
	installFakeClock(t)

	env, _ := installWiredEnvDir(t)
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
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
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
	}
	got := stderr.String()
	if !strings.HasPrefix(got, "\x1b]9;4;1;0\x07") || !strings.HasSuffix(got, "\x1b]9;4;1;100\x07\x1b]9;4;0;0\x07") {
		t.Errorf("unexpected OSC 9;4 sequence: %q", got)
	}
}

// --- post-install setup & nudge tests -----------------------------------------

func allInstalledHexokitState(hexokitOnPath bool) *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		if (req.Name == "hexokit" || req.Name == "rk") && len(req.Args) == 1 && req.Args[0] == "--version" {
			if hexokitOnPath {
				return proc.Result{Stdout: []byte("hexokit 3.0.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
}

func assertDryRunNoSetupWrites(t *testing.T, f *fakeRunner, dir string) {
	t.Helper()
	rc, err := os.ReadFile(filepath.Join(dir, ".zshrc"))
	if err != nil {
		t.Fatalf("read rc: %v", err)
	}
	if got, want := string(rc), "export FOO=bar\n"; got != want {
		t.Fatalf("dry-run must not wire the rc file: got %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run must write no skill files under $HOME")
	}
	for _, c := range f.recordedCalls() {
		if c.Name == hexokitToolName && len(c.Args) > 0 && c.Args[0] == "agent" {
			t.Fatalf("dry-run must not invoke hexokit agent setup, got %+v", c)
		}
	}
}

func TestInstall_PostInstallSetupTests(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")

	t.Run("nudges shown when unwired and opted out", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		seedDirectInstall(t, filepath.Join(dir, "shll-home"), "tmux", releases.TmuxReleaseVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil); err != nil {
			t.Fatalf("runInstall err = %v", err)
		}
		out := stdout.String()
		if !strings.Contains(out, nextStepsHeader) || !strings.Contains(out, "shll setup shell") || !strings.Contains(out, "shll setup agent") {
			t.Fatalf("missing nudges: %q", out)
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if string(rc) != "export FOO=bar\n" {
			t.Fatalf("rc modified despite --no-shell-setup: %q", string(rc))
		}
	})

	t.Run("auto shell setup wires rc file", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		seedDirectInstall(t, filepath.Join(dir, "shll-home"), "tmux", releases.TmuxReleaseVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
			t.Fatalf("runInstall err = %v", err)
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if !strings.Contains(string(rc), openSentinel) || !strings.Contains(string(rc), `eval "$(shll shell-init zsh)"`) {
			t.Fatalf("rc not wired: %q", string(rc))
		}
		if !strings.Contains(stdout.String(), "exec $SHELL") {
			t.Fatalf("missing exec $SHELL reminder: %q", stdout.String())
		}
	})

	t.Run("auto agent setup places skills and delegates --yes", func(t *testing.T) {
		f := allInstalledHexokitState(true)
		installFakeRunner(t, f)
		forceClaudeGate(t, true)

		env, dir := installWiredEnvDir(t)
		seedDirectInstall(t, filepath.Join(dir, "shll-home"), "tmux", releases.TmuxReleaseVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, false, nil); err != nil {
			t.Fatalf("runInstall err = %v", err)
		}
		for _, rel := range []string{".agents/skills", ".claude/skills"} {
			p := filepath.Join(dir, rel, skillDirName, skillFileName)
			content, err := os.ReadFile(p)
			if err != nil || string(content) != agentSkillContent {
				t.Fatalf("skill at %s: err=%v", p, err)
			}
		}
		if !invocationsContain(f.recordedCalls(), hexokitToolName, "agent", "setup", "--yes") {
			t.Fatalf("expected `hexokit agent setup --yes`, calls: %+v", f.recordedCalls())
		}
	})

	t.Run("agent auto-run tears down before setup", func(t *testing.T) {
		f := teardownFake(hexokitHelpWithTeardown, 0, 0)
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostInstallSetup(context.Background(), installWiredEnv(t), &stdout, &stderr, false, false, false)
		want := []string{"agent --help", "agent teardown --yes", "agent setup --yes"}
		if got := hexokitCalls(f); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("hexokit calls = %q, want %q", got, want)
		}
	})

	t.Run("post-install setup upgrades pre-migration eval-only block", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		preMigration := "export FOO=bar\n# >>> shll >>>\neval \"$(shll shell-init zsh)\"\n# <<< shll <<<\n"
		env, dir := installEnvDir(t, "/bin/zsh", preMigration)

		var stdout, stderr bytes.Buffer
		runPostInstallSetup(context.Background(), env, &stdout, &stderr, false, false, true)
		rc, err := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if err != nil {
			t.Fatalf("read .zshrc: %v", err)
		}
		want := "export FOO=bar\n" + tNewBlockZsh
		if string(rc) != want {
			t.Fatalf("expected pre-migration block to be upgraded:\ngot:\n%q\nwant:\n%q", string(rc), want)
		}
		if !strings.Contains(stdout.String(), "exec $SHELL") {
			t.Fatalf("expected exec $SHELL reminder after upgrade:\n%s", stdout.String())
		}
	})
}
