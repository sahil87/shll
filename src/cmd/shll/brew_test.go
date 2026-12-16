package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sahil87/shll/internal/proc"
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
