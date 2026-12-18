package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
)

func TestBrewTrustAvailable_True(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "trust" && req.Args[1] == "--help" {
			return proc.Result{Stdout: []byte("Usage: brew trust --formula <formula>\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)
	if !brewTrustAvailable(context.Background()) {
		t.Fatal("brewTrustAvailable = false, want true when `brew trust --help` is recognized")
	}
}

func TestBrewTrustAvailable_UnrecognizedSubcommand(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: errors.New("Error: Unknown command: trust")}
	}}
	installFakeRunner(t, f)
	if brewTrustAvailable(context.Background()) {
		t.Fatal("brewTrustAvailable = true, want false when `trust` is unrecognized")
	}
}

func TestBrewTrustAvailable_BrewMissing(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)
	if brewTrustAvailable(context.Background()) {
		t.Fatal("brewTrustAvailable = true, want false when brew is absent (ErrNotFound)")
	}
}

func TestBrewTrustList_ParsesTapsAndFormulae(t *testing.T) {
	jsonOut := `{
  "taps": ["sahil87/tap"],
  "formulae": ["sahil87/tap/hop", "sahil87/tap/wt"],
  "casks": [],
  "commands": []
}`
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "trust" && req.Args[1] == "--json=v1" {
			return proc.Result{Stdout: []byte(jsonOut)}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)
	state, ok := brewTrustList(context.Background())
	if !ok {
		t.Fatal("ok = false, want true on a clean JSON response")
	}
	if !slices.Equal(state.Taps, []string{tapName}) {
		t.Errorf("taps = %v, want [%s]", state.Taps, tapName)
	}
	want := []string{formulaPrefix + "hop", formulaPrefix + "wt"}
	if !slices.Equal(state.Formulae, want) {
		t.Errorf("formulae = %v, want %v", state.Formulae, want)
	}
}

func TestBrewTrustList_DegradesOnError(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: errors.New("Error: Unknown command: trust")}
	}}
	installFakeRunner(t, f)
	if _, ok := brewTrustList(context.Background()); ok {
		t.Fatal("ok = true, want false when `brew trust --json=v1` errors")
	}
}

func TestBrewTrustList_DegradesOnBrewMissing(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)
	if _, ok := brewTrustList(context.Background()); ok {
		t.Fatal("ok = true, want false when brew is absent")
	}
}

func TestBrewTrustList_DegradesOnGarbageJSON(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "trust" && req.Args[1] == "--json=v1" {
			return proc.Result{Stdout: []byte("not json at all")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)
	if _, ok := brewTrustList(context.Background()); ok {
		t.Fatal("ok = true, want false when the JSON cannot be decoded")
	}
}

func TestProbeInstalledVersion_ReturnsInstallFactAndVersion(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"hexokit" {
			return proc.Result{Stdout: []byte("hexokit 3.0.0\n")}
		}
		return proc.Result{Err: errors.New("not installed")}
	}}
	installFakeRunner(t, f)

	installed, version := probeInstalledVersion(context.Background(), formulaPrefix+"hexokit")
	if !installed {
		t.Fatal("installed = false, want true (brew list exited 0)")
	}
	if version != "3.0.0" {
		t.Errorf("version = %q, want 3.0.0", version)
	}

	installed, version = probeInstalledVersion(context.Background(), formulaPrefix+"wt")
	if installed || version != "" {
		t.Errorf("not-installed probe = (%v, %q), want (false, \"\")", installed, version)
	}
}

func TestTapName_NoTrailingSlash(t *testing.T) {
	if tapName != "sahil87/tap" {
		t.Fatalf("tapName = %q, want \"sahil87/tap\" (no trailing slash)", tapName)
	}
	if strings.HasSuffix(tapName, "/") {
		t.Fatalf("tapName = %q must not carry a trailing slash (that is formulaPrefix's job)", tapName)
	}
}

func TestBrewTrustAvailable_CapturesOlderBrewUsage(t *testing.T) {
	for _, tt := range []struct {
		name string
		res  proc.Result
		want bool
	}{
		{name: "older brew", res: proc.Result{ExitCode: 1, Stdout: []byte("Example usage:\n  brew search TEXT\n"), Stderr: []byte("Error: Unknown command: brew trust\n")}, want: false},
		{name: "brew with trust", res: proc.Result{Stdout: []byte("Usage: brew trust [options] [target ...]\n")}, want: true},
		{name: "brew missing", res: proc.Result{Err: proc.ErrNotFound}, want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRunner{respond: func(proc.Request) proc.Result { return tt.res }}
			installFakeRunner(t, f)
			if got := brewTrustAvailable(context.Background()); got != tt.want {
				t.Errorf("brewTrustAvailable() = %v, want %v", got, tt.want)
			}
			calls := f.recordedCalls()
			if len(calls) != 1 || calls[0].Transport != proc.TransportCaptureAll {
				t.Errorf("calls = %+v, want one probe capturing both streams", calls)
			}
		})
	}
}

func assertBrewQuietEnv(t *testing.T, req proc.Request) {
	t.Helper()
	if !slices.Contains(req.Env, "HOMEBREW_NO_AUTO_UPDATE=1") {
		t.Errorf("brew call %v env = %v, want HOMEBREW_NO_AUTO_UPDATE=1", req.Args, req.Env)
	}
	if slices.Contains(req.Env, "HOMEBREW_NO_INSTALL_FROM_API=1") {
		t.Errorf("brew call %v env = %v, must NOT set HOMEBREW_NO_INSTALL_FROM_API=1 (triggers 1.5GB homebrew/core clone)", req.Args, req.Env)
	}
}

func TestCheckLegacyBrewTap(t *testing.T) {
	for _, tt := range []struct {
		name    string
		res     proc.Result
		want    bool
		wantErr bool
	}{
		{
			name: "tap present among others",
			res:  proc.Result{Stdout: []byte("homebrew/cask\n  sahil87/tap \n")},
			want: true,
		},
		{
			name: "tap absent empty output",
			res:  proc.Result{Stdout: []byte("")},
			want: false,
		},
		{
			name: "unrelated taps and prefix-only match",
			res:  proc.Result{Stdout: []byte("homebrew/cask\nsahil87/tap-extra\n")},
			want: false,
		},
		{
			name: "brew missing returns false nil",
			res:  proc.Result{ExitCode: -1, Err: proc.ErrNotFound},
			want: false,
		},
		{
			name:    "brew tap non-zero exit returns error",
			res:     proc.Result{ExitCode: 2, Stderr: []byte("Error: Cellar unreadable\n")},
			want:    false,
			wantErr: true,
		},
		{
			name:    "brew tap transport error returns error",
			res:     proc.Result{ExitCode: -1, Err: errors.New("signal: killed")},
			want:    false,
			wantErr: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				if req.Name != brewBinary || !slices.Equal(req.Args, []string{"tap"}) {
					t.Errorf("unexpected call: %s %v", req.Name, req.Args)
				}
				return tt.res
			}}
			installFakeRunner(t, f)

			got, err := checkLegacyBrewTap(context.Background())
			if got != tt.want {
				t.Errorf("checkLegacyBrewTap() tapped = %v, want %v", got, tt.want)
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("checkLegacyBrewTap() err = %v, wantErr = %v", err, tt.wantErr)
			}
			calls := f.recordedCalls()
			if len(calls) != 1 || calls[0].Transport != proc.TransportCaptureAll {
				t.Fatalf("calls = %+v, want one TransportCaptureAll call", calls)
			}
			assertBrewQuietEnv(t, calls[0])

			// hasLegacyBrewTap must degrade errors to false without extra behavior surprises.
			wantBool := tt.want && !tt.wantErr
			if gotBool := hasLegacyBrewTap(context.Background()); gotBool != wantBool {
				t.Errorf("hasLegacyBrewTap() = %v, want %v", gotBool, wantBool)
			}
		})
	}
}

func TestNewLegacyBrewTapChecker_RunsOnce(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Stdout: []byte("homebrew/cask\n")}
	}}
	installFakeRunner(t, f)

	checker := newLegacyBrewTapChecker(context.Background())
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if checker() {
				t.Error("checker() = true, want false")
			}
		}()
	}
	wg.Wait()

	if calls := f.recordedCalls(); len(calls) != 1 {
		t.Fatalf("brew tap called %d times across concurrent callers, want 1", len(calls))
	}
}

func TestProbeInstalledVersion_CapturesStderrAndSetsQuietEnv(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{
			ExitCode: 1,
			Stderr:   []byte("Error: No available formula with the name \"sahil87/tap/wt\".\n"),
		}
	}}
	installFakeRunner(t, f)

	installed, ver := probeInstalledVersion(context.Background(), formulaPrefix+"wt")
	if installed || ver != "" {
		t.Fatalf("probeInstalledVersion() = (%v, %q), want (false, \"\")", installed, ver)
	}
	calls := f.recordedCalls()
	if len(calls) != 1 || calls[0].Transport != proc.TransportCaptureAll {
		t.Fatalf("calls = %+v, want one TransportCaptureAll call", calls)
	}
	assertBrewQuietEnv(t, calls[0])
}

func TestInstalledTapFormulae_NoTapSkipsFormulaProbes(t *testing.T) {
	t.Run("tap absent skips all per-formula probes", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == brewBinary && slices.Equal(req.Args, []string{"tap"}) {
				return proc.Result{Stdout: []byte("homebrew/cask\n")}
			}
			t.Errorf("unexpected brew call when sahil87/tap is absent: %s %v", req.Name, req.Args)
			return proc.Result{ExitCode: 1}
		}}
		installFakeRunner(t, f)

		inv, err := installedTapFormulae(context.Background(), suiteFormulae())
		if err != nil {
			t.Fatalf("installedTapFormulae() err = %v", err)
		}
		if len(inv) != 0 {
			t.Fatalf("inv = %v, want empty map", inv)
		}
		if calls := f.recordedCalls(); len(calls) != 1 {
			t.Fatalf("brew calls = %d, want 1 (brew tap only)", len(calls))
		}
	})

	t.Run("brew tap error fails closed", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			return proc.Result{ExitCode: 2, Stderr: []byte("Error: Cellar unreadable\n")}
		}}
		installFakeRunner(t, f)

		if _, err := installedTapFormulae(context.Background(), suiteFormulae()); err == nil {
			t.Fatal("installedTapFormulae() err = nil, want fail-closed error when brew tap exits 2")
		}
	})
}
