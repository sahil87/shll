package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/sahil87/shll/internal/proc"
)

// --- brewTrustAvailable -------------------------------------------------------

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
	// Older brew: `trust` is unknown, so brew exits non-zero → captured error.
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

// --- brewTrustFormula ---------------------------------------------------------

func TestBrewTrustFormula_BuildsFormulaArg(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Transport != proc.TransportStreamTail {
			t.Errorf("transport = %v, want TransportStreamTail (null-stdin streamed)", req.Transport)
		}
		return proc.Result{ExitCode: 0}
	}}
	installFakeRunner(t, f)
	formula := formulaPrefix + "hop"
	var stdout, stderr bytes.Buffer
	code, err := brewTrustFormula(context.Background(), &stdout, &stderr, formula)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if code != 0 {
		t.Fatalf("code = %d, want 0", code)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, brewBinary, "trust", "--formula", formula) {
		t.Fatalf("calls = %+v, want `brew trust --formula %s`", calls, formula)
	}
	// Guard the per-formula-vs-tap distinction: the ceremony must use --formula
	// with a fully-qualified formula reference, NEVER --tap.
	for _, c := range calls {
		for _, a := range c.Args {
			if a == "--tap" || a == "--taps" {
				t.Fatalf("ceremony used a whole-tap flag %q; want per-formula --formula", a)
			}
		}
	}
}

func TestBrewTrustFormula_SurfacesNonZeroExit(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{ExitCode: 1}
	}}
	installFakeRunner(t, f)
	var stdout, stderr bytes.Buffer
	code, err := brewTrustFormula(context.Background(), &stdout, &stderr, formulaPrefix+"hop")
	if err != nil {
		t.Fatalf("err = %v, want nil (non-zero exit is reported via code)", err)
	}
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
}

func TestBrewTrustFormula_SurfacesError(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{ExitCode: -1, Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)
	var stdout, stderr bytes.Buffer
	code, err := brewTrustFormula(context.Background(), &stdout, &stderr, formulaPrefix+"hop")
	if err == nil {
		t.Fatal("err = nil, want non-nil for transport failure")
	}
	if code != -1 {
		t.Fatalf("code = %d, want -1 on transport error", code)
	}
}

// --- brewTrustList ------------------------------------------------------------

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
	// brew present but `trust --json=v1` errors (e.g. unrecognized) → ok=false.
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

func TestShllTapDependencies(t *testing.T) {
	tests := []struct {
		name string
		info proc.Result
		want []string
		ok   bool
	}{
		{
			name: "same tap in formula order",
			info: proc.Result{Stdout: []byte(`{"formulae":[{"dependencies":["gcc","sahil87/tap/gig","other/tap/example","glibc","sahil87/tap/future"]},{"dependencies":["sahil87/tap/hop"]}]}`)},
			want: []string{formulaPrefix + "gig", formulaPrefix + "future"},
			ok:   true,
		},
		{name: "no dependencies", info: proc.Result{Stdout: []byte(`{"formulae":[{}]}`)}, ok: true},
		{name: "no formula", info: proc.Result{Stdout: []byte(`{"formulae":[]}`)}},
		{name: "malformed JSON", info: proc.Result{Stdout: []byte(`bad json`)}},
		{name: "nonzero exit", info: proc.Result{Stdout: []byte(`{"formulae":[{}]}`), ExitCode: 1}},
		{name: "transport failure", info: proc.Result{Err: proc.ErrNotFound}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRunner{respond: func(req proc.Request) proc.Result { return tt.info }}
			installFakeRunner(t, f)
			got, ok := shllTapDependencies(context.Background())
			if ok != tt.ok || !slices.Equal(got, tt.want) {
				t.Errorf("shllTapDependencies = (%v, %t), want (%v, %t)", got, ok, tt.want, tt.ok)
			}
			calls := f.recordedCalls()
			if len(calls) != 1 || !invocationsContain(calls, brewBinary, "info", "--json=v2", shllFormula) || calls[0].Transport != proc.TransportCaptureAll {
				t.Errorf("calls = %+v, want one captured formula info lookup", calls)
			}
		})
	}
}

func TestTrustUntrustedFormulae(t *testing.T) {
	gig := formulaPrefix + "gig"
	names := []string{shllFormula, gig}
	tests := []struct {
		name       string
		trustList  proc.Result
		failedName string
		want       []string
	}{
		{name: "one untrusted", trustList: proc.Result{Stdout: []byte(`{"formulae":["sahil87/tap/shll"]}`)}, want: []string{gig}},
		{name: "all individually trusted", trustList: proc.Result{Stdout: []byte(`{"formulae":["sahil87/tap/shll","sahil87/tap/gig"]}`)}},
		{name: "tap trusted", trustList: proc.Result{Stdout: []byte(`{"taps":["sahil87/tap"]}`)}},
		{name: "trust list unavailable", trustList: proc.Result{Err: proc.ErrNotFound}, want: names},
		{name: "continue after write failure", trustList: proc.Result{Stdout: []byte(`{}`)}, failedName: shllFormula, want: names},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				if slices.Equal(req.Args, []string{"trust", "--json=v1"}) {
					return tt.trustList
				}
				if slices.Equal(req.Args, []string{"trust", "--formula", tt.failedName}) {
					return proc.Result{ExitCode: 1}
				}
				return proc.Result{}
			}}
			installFakeRunner(t, f)
			state, _ := brewTrustList(context.Background())
			if ok := trustUntrustedFormulae(context.Background(), io.Discard, io.Discard, state, names); ok != (tt.failedName == "") {
				t.Errorf("trustUntrustedFormulae = %t, failed formula %q", ok, tt.failedName)
			}
			calls := f.recordedCalls()
			if len(calls) != 1+len(tt.want) || !invocationsContain(calls[:1], brewBinary, "trust", "--json=v1") {
				t.Fatalf("calls = %+v, want one trust query followed by writes for %v", calls, tt.want)
			}
			for i, formula := range tt.want {
				if !invocationsContain(calls[i+1:i+2], brewBinary, "trust", "--formula", formula) {
					t.Errorf("call %d = %+v, want trust --formula %s", i+1, calls[i+1], formula)
				}
			}
		})
	}
}

// --- probeInstalledVersion (the sole `brew list --formula --versions` read) ---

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

	// Not-installed → all zero values.
	installed, version = probeInstalledVersion(context.Background(), formulaPrefix+"wt")
	if installed || version != "" {
		t.Errorf("not-installed probe = (%v, %q), want (false, \"\")", installed, version)
	}
}

// Sanity guard kept from the prior ceremony tests: tapName is the bare tap, no
// trailing slash (distinct from formulaPrefix). Still referenced by doctor's
// tap-level trust check and the trust-JSON parse.
func TestTapName_NoTrailingSlash(t *testing.T) {
	if tapName != "sahil87/tap" {
		t.Fatalf("tapName = %q, want \"sahil87/tap\" (no trailing slash)", tapName)
	}
	if strings.HasSuffix(tapName, "/") {
		t.Fatalf("tapName = %q must not carry a trailing slash (that is formulaPrefix's job)", tapName)
	}
}

func TestBrewTrustAvailable_CapturesOlderBrewUsage(t *testing.T) {
	// Homebrew 4.x answers `brew trust --help` with its usage text and
	// "Unknown command" on stderr: unavailable, and nothing may reach the
	// terminal, so both streams must be captured.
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
