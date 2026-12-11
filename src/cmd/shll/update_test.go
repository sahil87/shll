package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sahil87/shll/internal/changelog"
	"github.com/sahil87/shll/internal/proc"
)

// fakeRunner is a test double for proc.Runner. Each invocation is recorded;
// behavior is driven by a per-Request response function so tests can simulate
// brew presence/absence, installed/not-installed, upgrade success/failure.
//
// runUpdate now dispatches its read-only capability probes concurrently, so the
// fake must be safe for concurrent calls — mu guards both the calls slice and the
// respond dispatch.
type fakeRunner struct {
	mu    sync.Mutex
	calls []proc.Request
	// respond returns the Result for a given Request. Default behavior (when
	// nil) is success with no captured stdout. Invoked under mu, so respond
	// functions must not call back into the runner.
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

// recordedCalls returns a snapshot copy of the recorded requests, taken under mu.
// Tests call this after runUpdate returns (probes have joined) to assert against a
// stable slice without racing the fake's internal state.
func (f *fakeRunner) recordedCalls() []proc.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]proc.Request, len(f.calls))
	copy(out, f.calls)
	return out
}

// installFakeRunner swaps proc.Runner for f.Runner and restores the prior runner
// after the test.
func installFakeRunner(t *testing.T, f *fakeRunner) {
	t.Helper()
	prev := proc.Runner
	t.Cleanup(func() { proc.Runner = prev })
	proc.Runner = f.Runner
}

// invocationsContain reports whether any recorded request matches the given
// (name, args...) prefix exactly. Helper for asserting brew commands.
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

func updateWrites(calls []proc.Request) []string {
	var writes []string
	for _, req := range calls {
		if req.Transport == proc.TransportStreamTail || req.Transport == proc.TransportForeground {
			writes = append(writes, argvString(req.Name, argvString(req.Args...)))
		}
	}
	return writes
}

func TestUpdate_ShllFormulaDependencyTrust(t *testing.T) {
	const info = `{"formulae":[{"dependencies":["gcc","sahil87/tap/future"]}]}`
	const partialTrust = `{"formulae":["sahil87/tap/shll"]}`
	const completeTrust = `{"formulae":["sahil87/tap/shll","sahil87/tap/future"]}`
	const refresh = "brew update --quiet"
	const capability = "brew trust --help"
	const lookup = "brew info --json=v2 sahil87/tap/shll"
	const trustList = "brew trust --json=v1"
	const trustSelf = "brew trust --formula sahil87/tap/shll"
	const trustFuture = "brew trust --formula sahil87/tap/future"
	const upgrade = "brew upgrade sahil87/tap/shll"

	tests := []struct {
		name               string
		args               []string
		devBuild           bool
		trustUnavailable   bool
		infoRequiresTrust  bool
		dryRun             bool
		info, trustState   string
		trustExit          int
		selfTrustExit      int
		wantWarning        bool
		wantPreviewTrust   string
		wantPreviewNote    bool
		wantBrewOperations []string
	}{
		{name: "trust future dependency before upgrade", info: info, trustState: partialTrust, wantBrewOperations: []string{refresh, capability, trustList, lookup, trustFuture, upgrade}},
		{name: "empty trust store", info: info, infoRequiresTrust: true, trustState: `{}`, wantBrewOperations: []string{refresh, capability, trustList, trustSelf, lookup, trustFuture, upgrade}},
		{name: "unreadable trust list", info: info, infoRequiresTrust: true, trustState: `invalid JSON`, wantBrewOperations: []string{refresh, capability, trustList, trustSelf, lookup, trustFuture, upgrade}},
		{name: "steady state", info: info, trustState: completeTrust, wantBrewOperations: []string{refresh, capability, trustList, lookup, upgrade}},
		{name: "dev build", devBuild: true, wantBrewOperations: []string{refresh}},
		{name: "subset excludes shll", args: []string{"hop"}, wantBrewOperations: []string{refresh}},
		{name: "trust unavailable", trustUnavailable: true, wantBrewOperations: []string{refresh, capability, upgrade}},
		{name: "read failure after shll trust", info: "invalid JSON", trustState: `{}`, infoRequiresTrust: true, wantWarning: true, wantBrewOperations: []string{refresh, capability, trustList, trustSelf, lookup, upgrade}},
		{name: "dependency trust write failure", info: info, trustState: partialTrust, trustExit: 1, wantWarning: true, wantBrewOperations: []string{refresh, capability, trustList, lookup, trustFuture, upgrade}},
		{name: "self trust write failure", trustState: `{}`, selfTrustExit: 1, wantWarning: true, wantBrewOperations: []string{refresh, capability, trustList, trustSelf, upgrade}},
		{name: "dry-run with readable formula", dryRun: true, info: info, trustState: partialTrust, wantPreviewTrust: trustFuture, wantBrewOperations: []string{capability, trustList, lookup}},
		{name: "dry-run with untrusted formula", dryRun: true, info: info, infoRequiresTrust: true, trustState: `{}`, wantPreviewTrust: trustSelf, wantPreviewNote: true, wantBrewOperations: []string{capability, trustList, lookup}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			selfTrusted := false
			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				switch argvString(append([]string{req.Name}, req.Args...)...) {
				case "brew --version", refresh, upgrade:
					return proc.Result{}
				case "brew list --formula --versions sahil87/tap/shll":
					if !tt.devBuild {
						return proc.Result{Stdout: []byte("shll 1.0.0\n")}
					}
					return proc.Result{Err: proc.ErrNotFound}
				case "brew list --formula --versions sahil87/tap/hop", "hop update":
					return proc.Result{}
				case capability:
					if !tt.trustUnavailable {
						return proc.Result{Stdout: []byte("Usage: brew trust")}
					}
				case lookup:
					if tt.infoRequiresTrust && !selfTrusted {
						return proc.Result{ExitCode: 1, Stderr: []byte("Refusing to load untrusted formula")}
					}
					return proc.Result{Stdout: []byte(tt.info)}
				case trustList:
					return proc.Result{Stdout: []byte(tt.trustState)}
				case trustSelf:
					selfTrusted = tt.selfTrustExit == 0
					return proc.Result{ExitCode: tt.selfTrustExit}
				case trustFuture:
					return proc.Result{ExitCode: tt.trustExit}
				}
				return allInstalledResponder()(req)
			}}
			installFakeRunner(t, f)
			var stdout, stderr bytes.Buffer
			if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, tt.dryRun, tt.args); err != nil {
				t.Fatalf("runUpdate() = %v, stderr: %s", err, &stderr)
			}
			var got []string
			for _, req := range f.recordedCalls() {
				if tt.dryRun && req.Transport != proc.TransportCapture && req.Transport != proc.TransportCaptureAll {
					t.Errorf("dry-run made a write: %+v", req)
				}
				if req.Name == brewBinary && req.Args[0] != "list" && req.Args[0] != "--version" {
					got = append(got, brewBinary+" "+argvString(req.Args...))
				}
			}
			if !slices.Equal(got, tt.wantBrewOperations) {
				t.Errorf("brew operations = %v, want %v", got, tt.wantBrewOperations)
			}
			wantStderr := ""
			if tt.wantWarning {
				wantStderr = shllDependencyTrustWarning + "\n"
			}
			if stderr.String() != wantStderr {
				t.Errorf("stderr = %q, want %q", &stderr, wantStderr)
			}
			if tt.dryRun {
				out := stdout.String()
				if !strings.Contains(out, "Would update 9 tools") || !strings.Contains(out, "  shll (self)  "+tt.wantPreviewTrust+"\n  shll (self)  "+upgrade+"\n") {
					t.Errorf("preview should show the trust row first and count tools, got:\n%s", out)
				}
				if tt.wantPreviewNote != strings.Contains(out, "Dependency trust will be resolved at run time.") {
					t.Errorf("preview dependency note presence = %t, want %t:\n%s", !tt.wantPreviewNote, tt.wantPreviewNote, out)
				}
				if tt.wantPreviewNote && strings.Contains(out, trustFuture) {
					t.Errorf("preview included a dependency it could not discover:\n%s", out)
				}
			}
		})
	}
}

func TestUpdate_BrewMissing(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent", err)
	}
	if !strings.Contains(stderr.String(), brewMissingHint) {
		t.Fatalf("stderr = %q, want to contain %q", stderr.String(), brewMissingHint)
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "update", "--quiet") {
		t.Fatal("brew update should not be invoked when brew is missing")
	}
	// The status line is NOT printed before the brew-missing bail-out — brew
	// presence is checked first.
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty when brew is missing", stdout.String())
	}
}

func TestUpdate_NoToolsInstalled(t *testing.T) {
	base := installedOnly()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate: %v, stderr = %q", err, &stderr)
	}
	want := []string{"brew update --quiet"}
	for _, formula := range brewFormulas() {
		want = append(want, "brew install "+formula)
	}
	if got := updateWrites(f.recordedCalls()); !slices.Equal(got, want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
	out := stdout.String()
	if !strings.Contains(out, "note: rk-desktop skipped — prerequisite unavailable") ||
		!strings.Contains(out, "==> [1/7] hexokit") ||
		!strings.Contains(out, "Done — 7 of 7 tools succeeded") ||
		strings.Contains(out, noToolsInstalledMsg) {
		t.Fatalf("stdout did not report the repair and prerequisite skip:\n%s", out)
	}
}

// helpAdvertisesSkipFlag returns help output containing the --skip-brew-update
// substring, so a probed tool reports flag support. Used by respond functions to
// drive the "supports the flag" path.
func helpAdvertisesSkipFlag() proc.Result {
	return proc.Result{Stdout: []byte("Usage: update [flags]\n  --skip-brew-update  skip brew update\n")}
}

// isUpdateHelpProbe reports whether req is a `<tool> update --help` capability
// probe (captured transport). The probe argv is the tool's Update[1:] followed by
// --help; for the current roster that is exactly ["update", "--help"].
func isUpdateHelpProbe(req proc.Request) bool {
	return len(req.Args) >= 1 && req.Args[len(req.Args)-1] == "--help"
}

func TestUpdate_AllInstalled(t *testing.T) {
	// Every brew list/--version call succeeds → shll itself plus every roster
	// tool are all installed. Help probes return empty stdout (no
	// --skip-brew-update), so each brew tool delegates to `<tool> update` with no
	// flag; rk-desktop takes its delegated `rk desktop update` path (no probe).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, brewBinary, "update", "--quiet") {
		t.Fatalf("expected brew update --quiet, calls: %+v", calls)
	}
	if !invocationsContain(calls, brewBinary, "upgrade", shllFormula) {
		t.Fatalf("expected self-upgrade brew upgrade %s, calls: %+v", shllFormula, calls)
	}
	// Each roster tool is upgraded via its own Update argv (no flag for the brew
	// tools here), and NOT via brew upgrade <formula>.
	for _, tool := range Roster {
		if !invocationsContain(calls, tool.Update[0], tool.Update[1:]...) {
			t.Errorf("expected delegated %s update (%s), calls: %+v", tool.Name, argvString(tool.Update...), calls)
		}
		if tool.brewManaged() && invocationsContain(calls, brewBinary, "upgrade", tool.Formula) {
			t.Errorf("did NOT expect brew upgrade %s — should delegate to `%s update`", tool.Formula, tool.Name)
		}
	}
}

func TestUpdate_SelfUpgradeOrdering(t *testing.T) {
	// shll self-upgrade must run BEFORE the roster loop so a follow-up
	// invocation picks up the new binary.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		// shll itself + full roster all installed.
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v", err)
	}

	// Find the indices of the shll self-upgrade (`brew upgrade shllFormula`) and
	// the first roster upgrade (Roster[0], now wt, delegated to `wt update`) in
	// the recorded call sequence. The first roster upgrade is a delegated
	// `<tool> update` invocation, not a brew upgrade.
	calls := f.recordedCalls()
	first := Roster[0]
	selfIdx, firstRosterIdx := -1, -1
	for i, c := range calls {
		if c.Name == brewBinary && len(c.Args) >= 2 && c.Args[0] == "upgrade" && c.Args[1] == shllFormula {
			if selfIdx == -1 {
				selfIdx = i
			}
			continue
		}
		// The delegated upgrade is `<tool> update[ --skip-brew-update]` — exclude
		// the concurrent `<tool> update --help` capability probe.
		if c.Name == first.Update[0] && len(c.Args) >= 1 && c.Args[0] == first.Update[1] && !isUpdateHelpProbe(c) {
			if firstRosterIdx == -1 {
				firstRosterIdx = i
			}
		}
	}
	if selfIdx == -1 || firstRosterIdx == -1 {
		t.Fatalf("missing expected upgrade calls (self=%d, firstRoster=%d), calls: %+v", selfIdx, firstRosterIdx, calls)
	}
	if selfIdx >= firstRosterIdx {
		t.Fatalf("shll self-upgrade index %d must be < first roster upgrade index %d", selfIdx, firstRosterIdx)
	}
}

func TestUpdate_SelfNotBrewInstalled(t *testing.T) {
	// Dev build (e.g. `go install`) — shll itself is not brew-installed.
	// shll update must skip the self-upgrade silently and still upgrade the
	// roster.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			if req.Args[3] == shllFormula {
				return proc.Result{Err: errors.New("not installed")}
			}
			return proc.Result{Stdout: []byte(req.Args[3] + " 1.0.0\n")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if invocationsContain(calls, brewBinary, "upgrade", shllFormula) {
		t.Fatal("brew upgrade for shll should NOT run when shll itself isn't brew-installed")
	}
	// Roster upgrades still happen — delegated to each tool's own Update argv.
	for _, tool := range Roster {
		if !invocationsContain(calls, tool.Update[0], tool.Update[1:]...) {
			t.Errorf("expected delegated %s update (%s)", tool.Name, argvString(tool.Update...))
		}
	}
}

func TestUpdate_SelfUpgradePinsTapMetadata(t *testing.T) {
	// The run refreshes the tap once and trusts that formula's dependencies, so
	// the self-upgrade must not auto-update again (a newer formula could add an
	// untrusted dependency). Only the self-upgrade carries the pin.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) == 4 && req.Args[0] == "list" {
			if req.Args[3] == shllFormula || req.Args[3] == formulaPrefix+"hop" {
				return proc.Result{Stdout: []byte(req.Args[3] + " 1.0.0\n")}
			}
			return proc.Result{Err: errors.New("not installed")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(false)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v (stderr=%q)", err, stderr.String())
	}
	sawUpgrade := false
	for _, req := range f.recordedCalls() {
		isSelfUpgrade := req.Name == brewBinary && slices.Equal(req.Args, []string{"upgrade", shllFormula})
		pinned := slices.Contains(req.Env, brewNoAutoUpdateEnv)
		switch {
		case isSelfUpgrade && !pinned:
			t.Errorf("self-upgrade env = %v, want %s", req.Env, brewNoAutoUpdateEnv)
		case !isSelfUpgrade && len(req.Env) > 0:
			t.Errorf("%s %v carries env %v; only the self-upgrade is pinned", req.Name, req.Args, req.Env)
		}
		sawUpgrade = sawUpgrade || isSelfUpgrade
	}
	if !sawUpgrade {
		t.Fatal("expected brew upgrade " + shllFormula)
	}
}

func TestUpdate_OnlyShllInstalled(t *testing.T) {
	// A brew-managed shll self-upgrades before a missing roster is installed.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			if req.Args[3] == shllFormula {
				return proc.Result{Stdout: []byte(shllFormula + " 1.0.0\n")}
			}
			return proc.Result{Err: errors.New("not installed")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(false)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, brewBinary, "update", "--quiet") {
		t.Fatal("expected brew update --quiet to run when shll is brewed even with no roster tools")
	}
	if !invocationsContain(calls, brewBinary, "upgrade", shllFormula) {
		t.Fatal("expected brew upgrade for shll itself")
	}
	// Every roster tool is installed, with no delegated update for a fresh install.
	wantWrites := []string{"brew update --quiet", "brew upgrade " + shllFormula}
	for _, formula := range brewFormulas() {
		wantWrites = append(wantWrites, "brew install "+formula)
	}
	wantWrites = append(wantWrites, "rk desktop install")
	if got := updateWrites(calls); !slices.Equal(got, wantWrites) {
		t.Fatalf("writes = %v, want %v", got, wantWrites)
	}
	for _, tool := range Roster {
		if tool.brewManaged() && invocationsContain(calls, brewBinary, "upgrade", tool.Formula) {
			t.Errorf("brew upgrade for uninstalled %s should NOT run", tool.Formula)
		}
		if invocationsContain(calls, tool.Update[0], tool.Update[1:]...) {
			t.Errorf("delegated update for uninstalled %s should NOT run", tool.Name)
		}
	}
	if strings.Contains(stdout.String(), "No shll tools installed") {
		t.Errorf("short-circuit message should NOT print when shll itself is brewed, got %q", stdout.String())
	}
}

func TestUpdate_ReprobesAfterSelfUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name       string
		selfExit   int
		dependency bool
	}{
		{name: "self-upgrade pulls in gig", dependency: true},
		{name: "current shll still repairs gig"},
		{name: "failed self-upgrade still repairs gig", selfExit: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("an install must not request release notes: %s", r.URL)
				w.WriteHeader(http.StatusNotFound)
			}))
			t.Cleanup(server.Close)
			t.Cleanup(changelog.SetTransportForTest(server.URL, server.Client()))

			base := installedOnly(shllFormula, formulaPrefix+"hop")
			gigInstalled := false
			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				if req.Name != brewBinary {
					return base(req)
				}
				switch argvString(req.Args...) {
				case "upgrade " + shllFormula:
					gigInstalled = tc.dependency
					return proc.Result{ExitCode: tc.selfExit}
				case "install " + formulaPrefix + "gig":
					gigInstalled = true
				case "list --formula --versions " + formulaPrefix + "gig":
					if gigInstalled {
						return proc.Result{Stdout: []byte("gig 0.2.0\n")}
					}
				}
				return base(req)
			}}
			installFakeRunner(t, f)
			var stdout, stderr bytes.Buffer
			err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"gig", "shll", "hop"})
			if tc.selfExit == 0 && err != nil || tc.selfExit != 0 && !errors.Is(err, errSilent) {
				t.Fatalf("runUpdate = %v, self exit = %d, stderr = %q", err, tc.selfExit, &stderr)
			}

			calls := f.recordedCalls()
			want := []string{"brew update --quiet", "brew upgrade " + shllFormula}
			if !tc.dependency {
				want = append(want, "brew install "+formulaPrefix+"gig")
			}
			want = append(want, "hop update")
			if got := updateWrites(calls); !slices.Equal(got, want) {
				t.Fatalf("writes = %v, want %v", got, want)
			}
			if invocationsContain(calls, "gig", "update", "--help") {
				t.Fatal("fresh installs must not get an update capability probe")
			}
			out := stdout.String()
			if !strings.Contains(out, "==> [2/3] gig\n") || !strings.Contains(out, "==> [3/3] hop\n") ||
				!strings.Contains(out, "What changed:\n  gig installed 0.2.0\n") {
				t.Fatalf("stdout did not keep gig's progress slot and install digest:\n%s", out)
			}
			if got := strings.Contains(out, "gig was installed with shll as a formula dependency"); got != tc.dependency {
				t.Fatalf("dependency note presence = %t, want %t:\n%s", got, tc.dependency, out)
			}
		})
	}
}

func TestUpdate_PartialInstalled(t *testing.T) {
	// Only hop and wt are installed.
	installedFormulas := map[string]bool{
		formulaPrefix + "hop": true,
		formulaPrefix + "wt":  true,
	}
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			formula := req.Args[3]
			if installedFormulas[formula] {
				return proc.Result{Stdout: []byte(formula + " 1.0.0\n")}
			}
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v", err)
	}
	calls := f.recordedCalls()
	// hop and wt are upgraded via their own `update` (help advertises no flag).
	if !invocationsContain(calls, "hop", "update") {
		t.Error("expected delegated hop update")
	}
	if !invocationsContain(calls, "wt", "update") {
		t.Error("expected delegated wt update")
	}
	for _, tool := range Roster {
		if tool.brewManaged() && !installedFormulas[tool.Formula] &&
			!invocationsContain(calls, brewBinary, "install", tool.Formula) {
			t.Errorf("missing tool %s was not installed", tool.Name)
		}
	}
	// Uninstalled tools get neither delegated update nor brew-upgrade fallback.
	if invocationsContain(calls, "idea", "update") || invocationsContain(calls, brewBinary, "upgrade", formulaPrefix+"idea") {
		t.Error("idea (uninstalled) should NOT be upgraded")
	}
	if invocationsContain(calls, "fab-kit", "update") || invocationsContain(calls, brewBinary, "upgrade", formulaPrefix+"fab-kit") {
		t.Error("fab-kit (uninstalled) should NOT be upgraded")
	}
	// The --help capability probe is issued only for installed tools.
	if !invocationsContain(calls, "hop", "update", "--help") {
		t.Error("expected hop update --help probe (hop is installed)")
	}
	if !invocationsContain(calls, "wt", "update", "--help") {
		t.Error("expected wt update --help probe (wt is installed)")
	}
	if invocationsContain(calls, "idea", "update", "--help") {
		t.Error("idea update --help should NOT be probed (idea is not installed)")
	}
	if invocationsContain(calls, "fab-kit", "update", "--help") {
		t.Error("fab-kit update --help should NOT be probed (fab-kit is not installed)")
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr should be empty for graceful degradation, got %q", stderr.String())
	}
}

func TestUpdate_BrewUpdateFails(t *testing.T) {
	// A failed metadata refresh must stop the run before any tool writes.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		// Match `brew update --quiet` specifically (not a `<tool> update --help`
		// capability probe, whose Name is the tool binary, not brew).
		if req.Name == brewBinary && len(req.Args) >= 1 && req.Args[0] == "update" {
			return proc.Result{ExitCode: 1}
		}
		// Everything else (brew --version, brew list, capability probes,
		// upgrades) succeeds — keeps the test focused on the brew-update branch.
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent (brew update non-zero exit)", err)
	}
	if !strings.Contains(stderr.String(), "brew update failed") {
		t.Fatalf("stderr = %q, want to contain \"brew update failed\"", stderr.String())
	}
	want := []string{"brew update --quiet"}
	if got := updateWrites(f.recordedCalls()); !slices.Equal(got, want) {
		t.Fatalf("writes = %v, want only the failed metadata refresh", got)
	}
}

func TestUpdate_OneUpgradeFails(t *testing.T) {
	// All installed (including shll itself); the first roster tool's delegated
	// `update` fails AND its brew fallback fails; the rest must still be
	// attempted. Exit non-zero overall.
	first := Roster[0]
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		// Fail the first roster entry's delegated update (not its --help probe)
		// and its fallback `brew upgrade <formula>`, so the tool genuinely fails.
		// Self-upgrade (brew upgrade shll) and the rest of the roster succeed.
		switch {
		case isRkDesktopProbe(req):
			return rkDesktopStatusResult(true)
		case req.Name == first.Update[0] && len(req.Args) == 1 && req.Args[0] == first.Update[1]:
			return proc.Result{ExitCode: 1}
		case req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "upgrade" && req.Args[1] == first.Formula:
			return proc.Result{ExitCode: 1}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent (overall failure)", err)
	}
	calls := f.recordedCalls()
	// Self-upgrade (brew upgrade) + every roster entry's delegated `update` must
	// have been attempted despite the roster[0] failure — best-effort policy.
	// Count brew-upgrade calls and delegated `<tool> update` calls (excluding the
	// `--help` capability probes).
	gotUpgrades := 0
	for _, c := range calls {
		switch {
		case c.Name == brewBinary && len(c.Args) >= 1 && c.Args[0] == "upgrade":
			gotUpgrades++
		case len(c.Args) == 1 && c.Args[0] == "update":
			gotUpgrades++
		}
	}
	// +1 for the shll self-upgrade (brew upgrade), +1 for roster[0]'s failed
	// delegation triggering its one fallback brew upgrade, −1 for rk-desktop's
	// two-token delegated argv (`rk desktop update`) not matching the
	// single-`update`-arg count above.
	want := len(Roster) + 1
	if gotUpgrades != want {
		t.Fatalf("upgrade attempts = %d, want %d (self + brew roster + one fallback, must continue through failure)", gotUpgrades, want)
	}
	if !invocationsContain(calls, rkBinary, "desktop", "update") {
		t.Errorf("expected the delegated `rk desktop update`, calls: %+v", calls)
	}
}

// allInstalledResponder models a REALISTIC fully-installed machine: every
// `brew list --formula --versions <formula>` succeeds and emits the formula's keg
// name (like real brew: `run-kit 1.0.0`, not the qualified formula). All
// non-`brew list` calls succeed with empty stdout (delegated updates, upgrades,
// --help probes).
func allInstalledResponder() func(proc.Request) proc.Result {
	return func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			leaf := strings.TrimPrefix(req.Args[3], formulaPrefix)
			return proc.Result{Stdout: []byte(leaf + " 1.0.0\n")}
		}
		return proc.Result{}
	}
}

// rkDesktopStatusResult renders a fake `rk desktop status` probe result from the
// tool's Probe spec: the `Installed:` line carries a version when installed is
// true, the spec's absent value otherwise.
func rkDesktopStatusResult(installed bool) proc.Result {
	tool, ok := rosterTool("rk-desktop")
	if !ok {
		return proc.Result{}
	}
	if installed {
		return proc.Result{Stdout: []byte(tool.Probe.LinePrefix + " 1.0.0\n")}
	}
	return proc.Result{Stdout: []byte(tool.Probe.LinePrefix + " " + tool.Probe.AbsentValue + "\n")}
}

// isRkDesktopProbe reports whether the request is rk-desktop's delegated
// installed-probe invocation (`rk desktop status`).
func isRkDesktopProbe(req proc.Request) bool {
	tool, ok := rosterTool("rk-desktop")
	if !ok {
		return false
	}
	return req.Name == tool.Probe.Argv[0] && strings.Join(req.Args, " ") == strings.Join(tool.Probe.Argv[1:], " ")
}

// installedOnly returns a respond function where only the named formulas report
// installed (via `brew list`), with all other requests succeeding (empty stdout).
// shll itself is reported not-brew-installed so the self-upgrade is skipped and
// the test stays focused on roster delegation. The `brew list` stdout emits the
// keg name (matching real brew output like `run-kit 3.0.0`, not the
// fully-qualified formula).
//
// The delegated rk-desktop probe (`rk desktop status`) is answered
// installed=TRUE by default — the pre-rk-desktop default fake's empty-success
// answer read as "installed" (no absent line), and keeping that default holds
// the existing goldens steady. Tests that exercise the rk-desktop skip/gate
// paths intercept isRkDesktopProbe BEFORE delegating to this responder.
func installedOnly(formulas ...string) func(proc.Request) proc.Result {
	set := make(map[string]bool, len(formulas))
	for _, f := range formulas {
		set[f] = true
	}
	return func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			if set[req.Args[3]] {
				leaf := strings.TrimPrefix(req.Args[3], formulaPrefix)
				return proc.Result{Stdout: []byte(leaf + " 1.0.0\n")}
			}
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}
}

func TestUpdate_FlagSupported(t *testing.T) {
	// run-kit is installed and `run-kit update --help` advertises
	// --skip-brew-update → run-kit is upgraded via `run-kit update --skip-brew-update`,
	// NOT brew upgrade.
	base := installedOnly(formulaPrefix + "hexokit")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && isUpdateHelpProbe(req) {
			return helpAdvertisesSkipFlag()
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, "hexokit", "update", skipBrewUpdateFlag) {
		t.Fatalf("expected `hexokit update %s`, calls: %+v", skipBrewUpdateFlag, calls)
	}
	if invocationsContain(calls, brewBinary, "upgrade", formulaPrefix+"hexokit") {
		t.Fatal("should NOT brew upgrade hexokit — must delegate to `hexokit update --skip-brew-update`")
	}
	if invocationsContain(calls, "hexokit", "update") {
		t.Fatal("expected the flagged form, not a bare `hexokit update`")
	}
}

// TestUpdate_GigDelegatesWithSkipFlag pins gig's registration (change bs53): an
// installed gig whose `gig update --help` advertises --skip-brew-update is upgraded
// by delegating to `gig update --skip-brew-update` (the update standard's probe),
// never `brew upgrade sahil87/tap/gig`.
func TestUpdate_GigDelegatesWithSkipFlag(t *testing.T) {
	base := installedOnly(formulaPrefix + "gig")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "gig" && isUpdateHelpProbe(req) {
			return helpAdvertisesSkipFlag()
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, "gig", "update", skipBrewUpdateFlag) {
		t.Fatalf("expected `gig update %s`, calls: %+v", skipBrewUpdateFlag, calls)
	}
	if invocationsContain(calls, brewBinary, "upgrade", formulaPrefix+"gig") {
		t.Fatal("should NOT brew upgrade gig — must delegate to `gig update --skip-brew-update`")
	}
}

// TestUpdate_GigNotInstalledSkippedSilently: a whole-roster run on a machine
// without gig never invokes gig (Constitution V — graceful degradation).
func TestUpdate_GigNotInstalledUsesInstall(t *testing.T) {
	base := installedOnly(formulaPrefix + "hop")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && slices.Equal(req.Args, []string{"trust", "--help"}) {
			return proc.Result{Stdout: []byte("Usage: brew trust")}
		}
		if req.Name == brewBinary && slices.Equal(req.Args, []string{"trust", "--formula", formulaPrefix + "gig"}) {
			return proc.Result{ExitCode: 1}
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	targets := []string{"gig", "hop"}
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, targets); err != nil {
		t.Fatalf("runUpdate: %v, stderr = %q", err, &stderr)
	}
	want := []string{"brew update --quiet", "brew trust --formula sahil87/tap/gig", "brew install sahil87/tap/gig", "hop update"}
	calls := f.recordedCalls()
	if got := updateWrites(calls); !slices.Equal(got, want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
	if invocationsContain(calls, "gig", "update", "--help") {
		t.Fatal("gig's update capability was probed before installation")
	}
	if !strings.Contains(stderr.String(), "shll update: gig: trust step exited 1 (continuing to install)") {
		t.Fatalf("stderr = %q, want caller-specific trust warning", &stderr)
	}
	if strings.Contains(stdout.String(), digestHeader) {
		t.Fatalf("an unreadable installed version should omit the digest, got:\n%s", &stdout)
	}
}

func TestUpdate_FlagUnsupportedVersionSkew(t *testing.T) {
	// hop is installed but `hop update --help` does NOT advertise the flag
	// (version skew) → hop is upgraded via `hop update` with no flag, and does
	// NOT fall back to brew upgrade.
	f := &fakeRunner{respond: installedOnly(formulaPrefix + "hop")}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, "hop", "update") {
		t.Fatalf("expected bare `hop update` (no flag), calls: %+v", calls)
	}
	if invocationsContain(calls, "hop", "update", skipBrewUpdateFlag) {
		t.Fatal("flag should NOT be passed when the tool does not advertise it")
	}
	if invocationsContain(calls, brewBinary, "upgrade", formulaPrefix+"hop") {
		t.Fatal("version-skew tool must run `hop update`, NOT fall back to brew upgrade")
	}
}

func TestUpdate_NoUpdateArgvFallsBackToBrew(t *testing.T) {
	// A (hypothetical future) roster tool with an empty Update argv that is
	// installed falls back to `brew upgrade <formula>`. Swap a single-entry
	// roster in for the duration of the test.
	prev := Roster
	t.Cleanup(func() { Roster = prev })
	legacy := Tool{Name: "legacy", Formula: formulaPrefix + "legacy"} // no Update argv
	Roster = []Tool{legacy}

	f := &fakeRunner{respond: installedOnly(legacy.Formula)}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, brewBinary, "upgrade", legacy.Formula) {
		t.Fatalf("expected brew upgrade fallback for a tool with no Update argv, calls: %+v", calls)
	}
	// No delegated update, and no --help probe (nothing to delegate to).
	if invocationsContain(calls, "legacy", "update") {
		t.Fatal("a tool with no Update argv must not be delegated to")
	}
	if invocationsContain(calls, "legacy", "update", "--help") {
		t.Fatal("a tool with no Update argv must not be capability-probed")
	}
}

func TestUpdate_StatusLinePrecedesProbes(t *testing.T) {
	// The status line is the first thing written to stdout, before any probe or
	// brew output. All installed; help advertises no flag.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	if !strings.HasPrefix(stdout.String(), updateStatusLine+"\n") {
		t.Fatalf("stdout = %q, want to start with %q", stdout.String(), updateStatusLine)
	}
}

func TestUpdate_BrewUpdateRunsExactlyOnce(t *testing.T) {
	// With multiple roster tools installed, the hoisted `brew update --quiet`
	// runs exactly once for the whole run.
	f := &fakeRunner{respond: installedOnly(
		formulaPrefix+"hexokit",
		formulaPrefix+"hop",
		formulaPrefix+"wt",
	)}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	count := 0
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary && len(c.Args) >= 2 && c.Args[0] == "update" && c.Args[1] == "--quiet" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("brew update --quiet ran %d times, want exactly 1", count)
	}
}

func TestUpdate_HeadersAndTail(t *testing.T) {
	// shll itself + the full roster are installed. With a bytes.Buffer (non-TTY)
	// stdout, the helper takes the plain branch, so the framing reads in the
	// ASCII `==>` / `Done — …` forms. The fakeRunner records calls but writes no
	// sub-tool bytes, so stdout contains exactly shll's own framing: the status
	// line, a `==> shll (self)` header before the self-upgrade, a `==> <tool>`
	// header per roster tool in order, then the all-succeeded tail.
	f := &fakeRunner{respond: allInstalledResponder()}
	installFakeRunner(t, f)
	// Deterministic clock: t0 then t0+72s → the tail reads `in 1m12s`.
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(72*time.Second))

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}

	// Each header after the first and the duration-bearing tail get a blank
	// line. With every tool present, all nine steps are upgrades.
	want := updateStatusLine + "\n" +
		"==> [1/9] shll (self)\n" +
		"\n==> [2/9] hexokit\n" +
		"\n==> [3/9] rk-desktop\n" +
		"\n==> [4/9] fab-kit\n" +
		"\n==> [5/9] gig\n" +
		"\n==> [6/9] wt\n" +
		"\n==> [7/9] idea\n" +
		"\n==> [8/9] tu\n" +
		"\n==> [9/9] hop\n" +
		"\nDone — 9 of 9 tools succeeded in 1m12s.\n"
	if got := stdout.String(); got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
	// Stream discipline: headers and tail go to stdout, never stderr.
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty (framing must not go to stderr)", stderr.String())
	}
}

func TestUpdate_HeaderPrecedesOutput(t *testing.T) {
	// The per-tool header must be written immediately BEFORE that tool's
	// foregrounded upgrade is invoked. We assert ordering by having the fake
	// snapshot stdout's length at the moment each delegated `<tool> update` runs:
	// the corresponding `==> <tool>` header must already be present in the buffer.
	base := installedOnly(formulaPrefix + "hop")
	var stdout, stderr bytes.Buffer
	var seenAtHopUpgrade string
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		// Delegated `hop update` (streamed-tail write), not the `hop update --help` probe.
		if req.Name == "hop" && req.Transport == proc.TransportStreamTail {
			seenAtHopUpgrade = stdout.String()
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hop"}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	// Only hop is selected, so its header uses [1/1].
	if !strings.Contains(seenAtHopUpgrade, "==> [1/1] hop\n") {
		t.Fatalf("at hop upgrade, stdout was %q, want it to already contain \"==> [1/1] hop\\n\"", seenAtHopUpgrade)
	}
}

func TestUpdate_PartialFailureTail(t *testing.T) {
	// hop and wt are present and selected. hop's delegated update fails
	// and so does its fallback brew upgrade, wt succeeds → the partial-failure
	// tail form with counts 1 succeeded, 1 failed. Exit stays errSilent
	// (unchanged).
	base := installedOnly(formulaPrefix+"hop", formulaPrefix+"wt")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		switch {
		case req.Name == "hop" && req.Transport == proc.TransportStreamTail:
			return proc.Result{ExitCode: 1}
		case req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "upgrade" && req.Args[1] == formulaPrefix+"hop":
			return proc.Result{ExitCode: 1}
		}
		return base(req)
	}}
	installFakeRunner(t, f)
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(72*time.Second))

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hop", "wt"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent (one tool failed)", err)
	}
	// Partial-failure tail carries the duration before the em-dash.
	if !strings.HasSuffix(stdout.String(), "1 succeeded, 1 failed in 1m12s — see above.\n") {
		t.Fatalf("stdout = %q, want to end with partial-failure tail", stdout.String())
	}
	// Honesty constraint: the tail never claims updated/up-to-date.
	if strings.Contains(stdout.String(), "updated") || strings.Contains(stdout.String(), "up-to-date") {
		t.Fatalf("stdout = %q, must not claim updated/up-to-date", stdout.String())
	}
}

func TestUpdate_SkippedSubsetNoHeaderNoTail(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result proc.Result
		note   string
	}{
		{"platform refusal", rkDesktopRefusalResult, "rk desktop is macOS-only"},
		{"missing prerequisite", proc.Result{Err: proc.ErrNotFound}, "prerequisite unavailable"},
		{"status failure", proc.Result{ExitCode: 1, Stderr: []byte("status failed")}, "prerequisite unavailable (status failed)"},
	} {
		for _, dryRun := range []bool{false, true} {
			t.Run(tc.name+fmt.Sprintf("/dry-run=%t", dryRun), func(t *testing.T) {
				f := &fakeRunner{respond: func(req proc.Request) proc.Result {
					if isRkDesktopProbe(req) {
						return tc.result
					}
					return proc.Result{}
				}}
				installFakeRunner(t, f)
				var stdout, stderr bytes.Buffer
				if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, dryRun, []string{"rk-desktop"}); err != nil {
					t.Fatalf("runUpdate = %v, stderr = %q", err, &stderr)
				}
				out := stdout.String()
				if !strings.HasPrefix(out, updateStatusLine+"\nnote: rk-desktop skipped — ") ||
					!strings.Contains(out, tc.note) || strings.Count(out, "\n") != 2 {
					t.Fatalf("stdout = %q, want only status and the %q skip note", out, tc.note)
				}
				if got := updateWrites(f.recordedCalls()); len(got) != 0 {
					t.Fatalf("skipped-only run made writes: %v", got)
				}
			})
		}
	}
}

func TestUpdate_DryRunPreview(t *testing.T) {
	// gig and rk-desktop are missing. The remaining tools are installed,
	// with hexokit and hop advertising --skip-brew-update.
	base := installedOnly(
		formulaPrefix+"wt", formulaPrefix+"idea", formulaPrefix+"tu",
		formulaPrefix+"hexokit", formulaPrefix+"hop", formulaPrefix+"fab-kit",
	)
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(false)
		}
		if (req.Name == "hexokit" || req.Name == "hop") && isUpdateHelpProbe(req) {
			return helpAdvertisesSkipFlag()
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	want := updateStatusLine + "\n" +
		"Would install 2 and update 6 tools (brew metadata refresh first):\n" +
		"  gig         brew install sahil87/tap/gig\n" +
		"  rk-desktop  rk desktop install\n" +
		"  hexokit     hexokit update --skip-brew-update\n" +
		"  fab-kit     fab-kit update\n" +
		"  wt          wt update\n" +
		"  idea        idea update\n" +
		"  tu          tu update\n" +
		"  hop         hop update --skip-brew-update\n"
	if got := stdout.String(); got != want {
		t.Fatalf("dry-run preview =\n%q\nwant\n%q", got, want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestUpdate_DryRunPreviewWithSelf(t *testing.T) {
	// With every tool present, the preview keeps the update-only header
	// and shll (self) goes first.
	f := &fakeRunner{respond: allInstalledResponder()}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	want := updateStatusLine + "\n" +
		"Would update 9 tools (brew metadata refresh first):\n" +
		"  shll (self)  brew upgrade sahil87/tap/shll\n" +
		"  hexokit      hexokit update\n" +
		"  rk-desktop   rk desktop update\n" +
		"  fab-kit      fab-kit update\n" +
		"  gig          gig update\n" +
		"  wt           wt update\n" +
		"  idea         idea update\n" +
		"  tu           tu update\n" +
		"  hop          hop update\n"
	if got := stdout.String(); got != want {
		t.Fatalf("dry-run preview with self =\n%q\nwant\n%q", got, want)
	}
}

func TestUpdate_DryRunNoWrites(t *testing.T) {
	// The self trust and upgrade, brew install, delegated install, and
	// delegated update all appear in the plan, with no write transport.
	base := installedOnly(shllFormula, formulaPrefix+"hop")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		switch {
		case isRkDesktopProbe(req):
			return rkDesktopStatusResult(false)
		case req.Name == brewBinary && slices.Equal(req.Args, []string{"trust", "--help"}):
			return proc.Result{Stdout: []byte("Usage: brew trust")}
		default:
			return base(req)
		}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, []string{"shll", "hop", "rk-desktop", "gig"}); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	calls := f.recordedCalls()

	// Read-only probes ARE present: brew list (install detection) and the
	// `<tool> update --help` capability probe.
	if !invocationsContain(calls, brewBinary, "list", "--formula", "--versions", shllFormula) {
		t.Errorf("expected brew list probe for shll itself, calls: %+v", calls)
	}
	probedHelp := false
	for _, c := range calls {
		if isUpdateHelpProbe(c) {
			probedHelp = true
			break
		}
	}
	if !probedHelp {
		t.Errorf("expected at least one `<tool> update --help` probe, calls: %+v", calls)
	}

	wantRows := []string{
		"Would install 2 and update 2 tools (brew metadata refresh first):",
		"  shll (self)  brew trust --formula sahil87/tap/shll",
		"  shll (self)  brew upgrade sahil87/tap/shll",
		"  gig          brew install sahil87/tap/gig",
		"  rk-desktop   rk desktop install",
		"  hop          hop update",
	}
	if !strings.Contains(stdout.String(), strings.Join(wantRows, "\n")) {
		t.Fatalf("stdout = %q, want the trust, upgrade, install, and update preview in order", &stdout)
	}
	if got := updateWrites(calls); len(got) != 0 {
		t.Fatalf("dry-run made writes: %v", got)
	}
}

func TestUpdate_DryRunGracefulDegradation(t *testing.T) {
	// A platform refusal prints its note and stays out of the action counts.
	base := installedOnly(formulaPrefix+"hop", formulaPrefix+"wt")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopRefusalResult
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	want := updateStatusLine + "\n" +
		"note: rk-desktop skipped — " + string(firstLine(rkDesktopRefusalResult.Stderr)) + "\n" +
		"Would install 5 and update 2 tools (brew metadata refresh first):\n" +
		"  hexokit  brew install sahil87/tap/hexokit\n" +
		"  fab-kit  brew install sahil87/tap/fab-kit\n" +
		"  gig      brew install sahil87/tap/gig\n" +
		"  idea     brew install sahil87/tap/idea\n" +
		"  tu       brew install sahil87/tap/tu\n" +
		"  wt       wt update\n" +
		"  hop      hop update\n"
	if got := stdout.String(); got != want {
		t.Fatalf("dry-run graceful preview =\n%q\nwant\n%q", got, want)
	}
}

// --- Subset targeting (`shll update [tool...]`, change b2vg) ---

func TestUpdate_SubsetUnknownTargetHardErrors(t *testing.T) {
	// A typo'd / unknown target must fail loudly BEFORE any brew work: exit
	// non-zero, stderr names the unknown arg and lists valid targets, and NO brew
	// subprocess (not even `brew --version`) runs.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hpo"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent for unknown target", err)
	}
	if !strings.Contains(stderr.String(), `"hpo"`) {
		t.Errorf("stderr = %q, want to name the unknown arg %q", stderr.String(), "hpo")
	}
	// The valid-target list is present so the user can self-correct (shll + roster).
	for _, want := range []string{shllTargetToken, "wt", "fab-kit"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr = %q, want to list valid target %q", stderr.String(), want)
		}
	}
	// No brew/network work — validation is up front.
	if len(f.recordedCalls()) != 0 {
		t.Fatalf("expected NO subprocess calls on unknown target, got %+v", f.recordedCalls())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty on unknown target", stdout.String())
	}
}

func TestUpdate_SubsetMultipleUnknownAllReported(t *testing.T) {
	// When multiple args are unknown, all are reported in one error (better
	// one-shot fix).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result { return proc.Result{} }}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"foo", "bar"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent", err)
	}
	if !strings.Contains(stderr.String(), `"foo"`) || !strings.Contains(stderr.String(), `"bar"`) {
		t.Fatalf("stderr = %q, want to name BOTH unknown args", stderr.String())
	}
}

func TestUpdate_SubsetNamedNotInstalledUsesInstall(t *testing.T) {
	f := &fakeRunner{respond: installedOnly(formulaPrefix + "hop")}
	installFakeRunner(t, f)
	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"gig"}); err != nil {
		t.Fatalf("runUpdate = %v, stderr = %q", err, &stderr)
	}
	want := []string{"brew update --quiet", "brew install sahil87/tap/gig"}
	if got := updateWrites(f.recordedCalls()); !slices.Equal(got, want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
}

func TestUpdate_SubsetShllSelfTargetOnly(t *testing.T) {
	// `shll update shll` with shll brew-installed → only the self-upgrade runs;
	// no roster tool is upgraded. The single `brew update --quiet` still runs once.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result { return proc.Result{} }}
	installFakeRunner(t, f)
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0) // sub-second → "0s"

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{shllTargetToken}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, brewBinary, "update", "--quiet") {
		t.Error("brew update --quiet should still run once for a subset (incl. shll-only)")
	}
	if !invocationsContain(calls, brewBinary, "upgrade", shllFormula) {
		t.Error("expected the shll self-upgrade")
	}
	// No roster tool is acted on.
	for _, tool := range Roster {
		if invocationsContain(calls, tool.Update[0], tool.Update[1]) {
			t.Errorf("roster tool %s must NOT be upgraded for `shll update shll`", tool.Name)
		}
		if invocationsContain(calls, brewBinary, "upgrade", tool.Formula) {
			t.Errorf("roster tool %s must NOT be brew-upgraded for `shll update shll`", tool.Name)
		}
	}
	// Subset of 1 → header [1/1] shll (self), tail M=1.
	if !strings.Contains(stdout.String(), "==> [1/1] shll (self)\n") {
		t.Errorf("stdout = %q, want `==> [1/1] shll (self)` header", stdout.String())
	}
	if !strings.HasSuffix(stdout.String(), "Done — 1 of 1 tools succeeded in 0s.\n") {
		t.Errorf("stdout = %q, want `Done — 1 of 1 tools …` tail", stdout.String())
	}
}

func TestUpdate_SubsetShllSelfNotBrewInstalledErrors(t *testing.T) {
	// `shll update shll` on a dev build (shll not brew-installed) → named-but-not-
	// installed error, the SAME error case as a roster tool.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" && req.Args[3] == shllFormula {
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{shllTargetToken})
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent for `shll update shll` on a dev build", err)
	}
	if !strings.Contains(stderr.String(), "shll: not installed") {
		t.Fatalf("stderr = %q, want to report `shll: not installed`", stderr.String())
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "upgrade", shllFormula) {
		t.Error("self-upgrade must NOT run when shll itself is not brew-installed")
	}
}

func TestUpdate_SubsetSelfFirstThenRosterOrder(t *testing.T) {
	// `shll update hop shll` → shll self-upgrade first, then hop. Arg order is
	// (hop, shll) but processing is (shll-self, then roster order).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result { return proc.Result{} }}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hop", shllTargetToken}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	selfIdx, hopIdx := -1, -1
	for i, c := range calls {
		if c.Name == brewBinary && len(c.Args) >= 2 && c.Args[0] == "upgrade" && c.Args[1] == shllFormula {
			selfIdx = i
		}
		if c.Name == "hop" && len(c.Args) == 1 && c.Args[0] == "update" {
			hopIdx = i
		}
	}
	if selfIdx == -1 || hopIdx == -1 {
		t.Fatalf("missing expected upgrades (self=%d, hop=%d), calls: %+v", selfIdx, hopIdx, calls)
	}
	if selfIdx >= hopIdx {
		t.Fatalf("shll self-upgrade (%d) must come before hop (%d)", selfIdx, hopIdx)
	}
	// Subset of 2 → headers [1/2] shll (self), [2/2] hop.
	if !strings.Contains(stdout.String(), "==> [1/2] shll (self)\n") || !strings.Contains(stdout.String(), "==> [2/2] hop\n") {
		t.Errorf("stdout = %q, want [1/2] shll (self) and [2/2] hop headers", stdout.String())
	}
}

func TestUpdate_SubsetArgOrderIndependentRosterOrder(t *testing.T) {
	// `shll update fab-kit wt` (both installed) → processed in roster order: wt
	// before fab-kit, regardless of arg order. M=2.
	f := &fakeRunner{respond: installedOnly(formulaPrefix+"fab-kit", formulaPrefix+"wt")}
	installFakeRunner(t, f)
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0) // sub-second → "0s"

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"fab-kit", "wt"}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	wtIdx, fabIdx := -1, -1
	for i, c := range calls {
		if c.Name == "wt" && len(c.Args) == 1 && c.Args[0] == "update" {
			wtIdx = i
		}
		if c.Name == "fab-kit" && len(c.Args) == 1 && c.Args[0] == "update" {
			fabIdx = i
		}
	}
	if wtIdx == -1 || fabIdx == -1 {
		t.Fatalf("missing wt/fab-kit upgrades (wt=%d, fab-kit=%d), calls: %+v", wtIdx, fabIdx, calls)
	}
	if fabIdx >= wtIdx {
		t.Fatalf("fab-kit (%d) must be processed before wt (%d) — roster order, not arg order", fabIdx, wtIdx)
	}
	// Only the two named tools are acted on (shll not named → no self-upgrade; idea/tu/rk/hop untouched).
	if invocationsContain(calls, brewBinary, "upgrade", shllFormula) {
		t.Error("shll self-upgrade must NOT run when shll is not named")
	}
	for _, name := range []string{"idea", "tu", "hexokit", "hop"} {
		if invocationsContain(calls, name, "update") {
			t.Errorf("unnamed tool %s must NOT be upgraded", name)
		}
	}
	// Counter denominator M=2.
	if !strings.Contains(stdout.String(), "==> [1/2] fab-kit\n") || !strings.Contains(stdout.String(), "==> [2/2] wt\n") {
		t.Errorf("stdout = %q, want [1/2] fab-kit and [2/2] wt headers", stdout.String())
	}
	if !strings.HasSuffix(stdout.String(), "Done — 2 of 2 tools succeeded in 0s.\n") {
		t.Errorf("stdout = %q, want `Done — 2 of 2 …` tail (M = subset size)", stdout.String())
	}
}

func TestUpdate_SubsetBrewUpdateRunsOnce(t *testing.T) {
	// `brew update --quiet` runs exactly once even for a single-tool subset.
	f := &fakeRunner{respond: installedOnly(formulaPrefix + "hop")}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hop"}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	count := 0
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary && len(c.Args) >= 2 && c.Args[0] == "update" && c.Args[1] == "--quiet" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("brew update --quiet ran %d times for a single-tool subset, want exactly 1", count)
	}
}

// --- rk-desktop delegated update (change t26g) -------------------------------

func TestUpdate_RkDesktopDelegatesToRkDesktopUpdate(t *testing.T) {
	// rk-desktop installed (per its probe) → the run foregrounds
	// `rk desktop update` — never a brew upgrade (no formula), never a
	// `--skip-brew-update` help probe (the flag is a brew concern).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			return proc.Result{Err: errors.New("not installed")} // nothing brew-installed (shll included)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, rkBinary, "desktop", "update") {
		t.Fatalf("expected the delegated `rk desktop update`, calls: %+v", calls)
	}
	if invocationsContain(calls, rkBinary, "desktop", "update", "--help") {
		t.Fatal("a delegated tool must NOT get a `--skip-brew-update` help probe")
	}
	if invocationsContain(calls, brewBinary, "upgrade") {
		t.Fatal("rk-desktop must never be brew-upgraded (no formula)")
	}
}

func TestUpdate_RkDesktopAbsentDelegatesInstall(t *testing.T) {
	// The successful absent probe makes rk-desktop a delegated install.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(false)
		}
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, rkBinary, "desktop", "install") ||
		invocationsContain(calls, rkBinary, "desktop", "update") {
		t.Fatalf("expected a delegated install without update, calls: %+v", calls)
	}
}

func TestUpdate_RkDesktopRefusalSkipsWithNote(t *testing.T) {
	// A platform refusal prints a skip note before the other tools start.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopRefusalResult
		}
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil (a platform refusal degrades to a skip)", err)
	}
	calls := f.recordedCalls()
	if invocationsContain(calls, rkBinary, "desktop", "install") ||
		invocationsContain(calls, rkBinary, "desktop", "update") {
		t.Fatal("rk-desktop must be skipped when its platform refuses")
	}
	if !strings.HasPrefix(stdout.String(), updateStatusLine+"\nnote: rk-desktop skipped — "+string(firstLine(rkDesktopRefusalResult.Stderr))) {
		t.Fatalf("stdout = %q, want platform skip note before tool headers", &stdout)
	}
}

func TestUpdate_RkDesktopRechecksPrerequisiteAfterBrewInstall(t *testing.T) {
	base := installedOnly(formulaPrefix + "hop")
	hexokitInstallAttempted := false
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		switch {
		case req.Name == brewBinary && slices.Equal(req.Args, []string{"install", hexokitFormula}):
			hexokitInstallAttempted = true
			return proc.Result{ExitCode: 1}
		case isRkDesktopProbe(req):
			if hexokitInstallAttempted {
				return proc.Result{Err: proc.ErrNotFound}
			}
			return rkDesktopStatusResult(false)
		}
		return base(req)
	}}
	installFakeRunner(t, f)
	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"rk-desktop", "hexokit", "hop"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate = %v, want errSilent for the failed hexokit install", err)
	}
	want := []string{"brew update --quiet", "brew install " + hexokitFormula, "hop update"}
	if got := updateWrites(f.recordedCalls()); !slices.Equal(got, want) {
		t.Fatalf("writes = %v, want %v", got, want)
	}
	out := stdout.String()
	if !strings.Contains(out, "==> [2/3] rk-desktop\nnote: rk-desktop skipped — prerequisite unavailable") ||
		!strings.Contains(out, "2 succeeded, 1 failed") {
		t.Fatalf("stdout should report the late skip and only the hexokit failure:\n%s", out)
	}
}

func TestUpdate_RkDesktopFailureNoBrewFallback(t *testing.T) {
	// rk-desktop installed but `rk desktop update` FAILS → the failure is
	// surfaced (exit 1) with NO brew-upgrade fallback and NO relink heal — a
	// delegated tool has no formula and no keg.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		switch {
		case isRkDesktopProbe(req):
			return rkDesktopStatusResult(true)
		case req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list":
			return proc.Result{Err: errors.New("not installed")}
		case req.Name == rkBinary && len(req.Args) == 2 && req.Args[0] == "desktop" && req.Args[1] == "update":
			return proc.Result{ExitCode: 1}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent (rk desktop update failed)", err)
	}
	calls := f.recordedCalls()
	if invocationsContain(calls, brewBinary, "upgrade") {
		t.Fatal("a delegated tool's failure must NOT fall back to brew upgrade")
	}
	if invocationsContain(calls, brewBinary, "link") {
		t.Fatal("a delegated tool's failure must NOT trigger the brew-link relink heal")
	}
}

func TestUpdate_RkDesktopDryRunPreview(t *testing.T) {
	// --dry-run previews the delegated argv (`rk desktop update`), no write.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	if !strings.Contains(stdout.String(), "rk desktop update") {
		t.Fatalf("dry-run preview = %q, want the `rk desktop update` row", stdout.String())
	}
	if invocationsContain(f.recordedCalls(), rkBinary, "desktop", "update") {
		t.Fatal("dry-run must NOT execute `rk desktop update`")
	}
}

func TestUpdate_SubsetDryRunPreviewFiltered(t *testing.T) {
	// `shll update --dry-run hop wt` (both installed, shll not named) → preview
	// lists exactly the two-tool subset in roster order (wt then hop), M=2, no write.
	f := &fakeRunner{respond: installedOnly(formulaPrefix+"hop", formulaPrefix+"wt")}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, []string{"hop", "wt"}); err != nil {
		t.Fatalf("runUpdate --dry-run subset err = %v, want nil", err)
	}
	want := updateStatusLine + "\n" +
		"Would update 2 tools (brew metadata refresh first):\n" +
		"  wt   wt update\n" +
		"  hop  hop update\n"
	if got := stdout.String(); got != want {
		t.Fatalf("subset dry-run preview =\n%q\nwant\n%q", got, want)
	}
	// No write of any kind in dry-run.
	for _, c := range f.recordedCalls() {
		if c.Transport == proc.TransportForeground || c.Transport == proc.TransportStreamTail {
			t.Errorf("subset dry-run must spawn no foreground/streamed (write) subprocess, got %+v", c)
		}
	}
}

func TestUpdate_DryRunEmptyRosterPreviewsInstalls(t *testing.T) {
	base := installedOnly()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(false)
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate = %v, stderr = %q", err, &stderr)
	}
	out := stdout.String()
	if !strings.HasPrefix(out, updateStatusLine+"\nWould install 8 and update 0 tools") ||
		!strings.Contains(out, "brew install sahil87/tap/hexokit") ||
		!strings.HasSuffix(out, "  rk-desktop  rk desktop install\n") {
		t.Fatalf("stdout = %q, want an install-only preview with brew tools first", out)
	}
	if got := updateWrites(f.recordedCalls()); len(got) != 0 {
		t.Fatalf("dry-run made writes: %v", got)
	}
}

// --- "What changed:" digest tail (change r01z) ---

// versionTransitionRunner is a stateful fake whose `brew list --formula
// --versions <formula>` returns beforeByFormula[formula] on its FIRST call for a
// formula (the pre-upgrade probe / before-capture) and afterByFormula[formula] on
// every subsequent call (the post-upgrade re-query) — so a tool's version
// "changes" across the upgrade. `brew --version` reports brew present; all other
// calls (brew update, upgrades, delegated `<tool> update`, `--help` probes)
// succeed with empty output. It is concurrency-safe (probeRoster runs probes in
// parallel) via its own mutex.
type versionTransitionRunner struct {
	mu     sync.Mutex
	seen   map[string]int // formula → number of `brew list` calls so far
	before map[string]string
	after  map[string]string
}

func (r *versionTransitionRunner) respond(req proc.Request) proc.Result {
	if req.Name == brewBinary && len(req.Args) > 0 && req.Args[0] == "--version" {
		return proc.Result{Stdout: []byte("Homebrew 4.0\n")}
	}
	// The delegated rk-desktop probe answers absent — digest tests are about the
	// brew tools; intercepting here keeps rk-desktop out of their actionable sets
	// (the pre-rk-desktop default's empty-success read as INSTALLED via the new
	// delegated probe, which would pull an extra tool into every golden).
	if isRkDesktopProbe(req) {
		return rkDesktopStatusResult(false)
	}
	if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
		formula := req.Args[3]
		r.mu.Lock()
		defer r.mu.Unlock()
		n := r.seen[formula]
		r.seen[formula]++
		leaf := strings.TrimPrefix(formula, formulaPrefix)
		if n == 0 {
			if v, ok := r.before[formula]; ok {
				return proc.Result{Stdout: []byte(leaf + " " + v + "\n")}
			}
			return proc.Result{Err: errors.New("not installed")}
		}
		if v, ok := r.after[formula]; ok {
			return proc.Result{Stdout: []byte(leaf + " " + v + "\n")}
		}
		if v, ok := r.before[formula]; ok {
			return proc.Result{Stdout: []byte(leaf + " " + v + "\n")}
		}
		return proc.Result{Err: errors.New("not installed")}
	}
	return proc.Result{}
}

func TestUpdate_DigestPrintsForBumpedTools(t *testing.T) {
	// hop bumps 0.1.16 → 0.1.18 (2 releases); shll not brew-installed so it's out.
	r := &versionTransitionRunner{
		seen:   map[string]int{},
		before: map[string]string{formulaPrefix + "hop": "0.1.16"},
		after:  map[string]string{formulaPrefix + "hop": "0.1.18"},
	}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))
	changelogServer(t, map[string]string{
		"hop": relJSON(
			[3]string{"v0.1.18", "feat: non-interactive agent support", "## What's Changed\n* agent mode"},
			[3]string{"v0.1.17", "fix: shim hardening", "## What's Changed\n* shim fix"},
			[3]string{"v0.1.16", "old", "old body"},
		),
	})

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "What changed:") {
		t.Fatalf("out missing digest header:\n%s", out)
	}
	// Non-TTY buffer → ASCII-degraded arrow (`->`). With inline bodies the digest
	// drops the cross-tool column alignment; the transition line carries the tool
	// name (unlike `shll changelog`, whose name is in the header above the body).
	if !strings.Contains(out, "hop 0.1.16 -> 0.1.18 (2 releases)") {
		t.Fatalf("out missing hop transition line:\n%s", out)
	}
	// Tag/title lines for each release, newest first, EACH FOLLOWED BY ITS FULL
	// BODY inline (change 13k3 — the notes render in-process, not one copy-paste away).
	if !strings.Contains(out, "v0.1.18  feat: non-interactive agent support") ||
		!strings.Contains(out, "v0.1.17  fix: shim hardening") {
		t.Fatalf("out missing release tag/title lines:\n%s", out)
	}
	if !strings.Contains(out, "* agent mode") || !strings.Contains(out, "* shim fix") {
		t.Fatalf("out missing inline release bodies:\n%s", out)
	}
	// v0.1.16 == old is excluded (outside (0.1.16, 0.1.18]).
	if strings.Contains(out, "old body") {
		t.Fatalf("out should exclude the release equal to the old bound:\n%s", out)
	}
	// The `Full notes:` tail line is GONE — the notes are inline now.
	if strings.Contains(out, "Full notes:") {
		t.Fatalf("out must NOT carry the dropped `Full notes:` line:\n%s", out)
	}
	// The digest is AFTER the summary tail.
	if strings.Index(out, "Done —") > strings.Index(out, "What changed:") {
		t.Fatalf("digest must follow the summary tail, out:\n%s", out)
	}
}

func TestUpdate_NoDigestWhenNothingBumped(t *testing.T) {
	// Same before/after version → no bump → the output is byte-identical to the
	// pre-change golden (no "What changed:" block). Uses the existing all-installed
	// golden from TestUpdate_HeadersAndTail.
	f := &fakeRunner{respond: allInstalledResponder()}
	installFakeRunner(t, f)
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(72*time.Second))

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	want := updateStatusLine + "\n" +
		"==> [1/9] shll (self)\n" +
		"\n==> [2/9] hexokit\n" +
		"\n==> [3/9] rk-desktop\n" +
		"\n==> [4/9] fab-kit\n" +
		"\n==> [5/9] gig\n" +
		"\n==> [6/9] wt\n" +
		"\n==> [7/9] idea\n" +
		"\n==> [8/9] tu\n" +
		"\n==> [9/9] hop\n" +
		"\nDone — 9 of 9 tools succeeded in 1m12s.\n"
	if got := stdout.String(); got != want {
		t.Fatalf("stdout with no bumps must equal the pre-change golden.\n got=%q\nwant=%q", got, want)
	}
	if strings.Contains(stdout.String(), "What changed:") {
		t.Fatalf("no digest expected when nothing bumped, got:\n%s", stdout.String())
	}
}

func TestUpdate_NoDigestUnderDryRun(t *testing.T) {
	// --dry-run performs no upgrade, so there are no bumps and no digest.
	r := &versionTransitionRunner{
		seen:   map[string]int{},
		before: map[string]string{formulaPrefix + "hop": "0.1.16"},
		after:  map[string]string{formulaPrefix + "hop": "0.1.18"},
	}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	if strings.Contains(stdout.String(), "What changed:") {
		t.Fatalf("dry-run must print no digest, got:\n%s", stdout.String())
	}
}

func TestUpdate_DigestSubsetNamesOnlyBumped(t *testing.T) {
	// Subset run `shll update hop`: only hop is acted on and bumped, so the digest
	// names ONLY hop.
	r := &versionTransitionRunner{
		seen:   map[string]int{},
		before: map[string]string{formulaPrefix + "hop": "0.1.16", formulaPrefix + "wt": "1.0.0"},
		after:  map[string]string{formulaPrefix + "hop": "0.1.18", formulaPrefix + "wt": "1.1.0"},
	}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))
	changelogServer(t, map[string]string{
		"hop": relJSON([3]string{"v0.1.18", "hop18", "b"}, [3]string{"v0.1.17", "hop17", "b"}),
		"wt":  relJSON([3]string{"v1.1.0", "wt110", "b"}),
	})

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hop"}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	out := stdout.String()
	// The digest covers ONLY the bumped subset member (hop) — its transition line
	// is present and wt (outside the subset) never appears.
	if !strings.Contains(out, "hop 0.1.16 -> 0.1.18 (2 releases)") {
		t.Fatalf("out missing hop transition line:\n%s", out)
	}
	if strings.Contains(out, "wt 1.0.0") || strings.Contains(out, "wt110") {
		t.Fatalf("subset digest must NOT render wt (not in the subset), out:\n%s", out)
	}
}

func TestUpdate_DigestUnavailableDegradesToCompareURL(t *testing.T) {
	// hop bumps, but the release fetch fails (server 404s) → the digest degrades
	// hop's entry to the compare URL and the exit code stays 0.
	r := &versionTransitionRunner{
		seen:   map[string]int{},
		before: map[string]string{formulaPrefix + "hop": "0.1.16"},
		after:  map[string]string{formulaPrefix + "hop": "0.1.18"},
	}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))
	changelogServer(t, map[string]string{}) // no repos → 404 → unavailable

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil (fetch failure must not change exit code)", err)
	}
	out := stdout.String()
	// Non-TTY buffer → ASCII-degraded arrow + dash.
	if !strings.Contains(out, "hop 0.1.16 -> 0.1.18 -- see "+changelog.CompareURL("hop", "0.1.16", "0.1.18")) {
		t.Fatalf("out missing compare-URL degradation for hop:\n%s", out)
	}
}

func TestUpdate_DigestMixedAvailableAndUnavailable(t *testing.T) {
	// Two tools bump in one run: wt's releases are served (available), run-kit's repo
	// 404s (unavailable). The digest must render wt as a full transition + title
	// lines AND run-kit as a compare-URL fallback in the SAME block — partial
	// degradation, exit code unaffected. wt precedes run-kit (roster order). run-kit
	// is MIGRATED here (leaf run-kit from the current formula), a normal delegated
	// bump, not a migration.
	r := &versionTransitionRunner{
		seen:   map[string]int{},
		before: map[string]string{formulaPrefix + "wt": "1.0.0", formulaPrefix + "hexokit": "0.1.0"},
		after:  map[string]string{formulaPrefix + "wt": "1.1.0", formulaPrefix + "hexokit": "0.2.0"},
	}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))
	// wt served; run-kit's repo slug absent → 404 → unavailable.
	changelogServer(t, map[string]string{
		"wt": relJSON([3]string{"v1.1.0", "wt110", "b"}),
	})

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	out := stdout.String()
	// wt: full transition + a release tag/title line (tag+title separated by two
	// spaces), rendered via the shared renderReleases helper.
	if !strings.Contains(out, "wt 1.0.0 -> 1.1.0 (1 release)") || !strings.Contains(out, "v1.1.0  wt110") {
		t.Fatalf("out missing available wt entry:\n%s", out)
	}
	// hexokit: compare-URL fallback (hexokit slug) — no bodies exist to inline.
	if !strings.Contains(out, "hexokit 0.1.0 -> 0.2.0 -- see "+changelog.CompareURL("hexokit", "0.1.0", "0.2.0")) {
		t.Fatalf("out missing unavailable hexokit fallback:\n%s", out)
	}
	// hexokit precedes wt (roster order).
	if strings.Index(out, "hexokit 0.1.0") > strings.Index(out, "wt 1.0.0") {
		t.Fatalf("digest must render hexokit before wt (roster order):\n%s", out)
	}
	// Tool blocks are blank-line separated (mirroring runChangelog's per-tool
	// separation): hexokit's transition line is followed by a blank line before
	// wt's — tools are never separated more weakly than the releases within one
	// tool.
	if !strings.Contains(out, "\n\n  wt 1.0.0") {
		t.Fatalf("out missing blank line between hexokit and wt digest blocks:\n%s", out)
	}
}

func TestUpdate_DigestNoColumnAlignmentWithInlineBodies(t *testing.T) {
	// With full bodies inline (change 13k3), the cross-tool two-pass column
	// alignment is DROPPED — the per-tool transition line keeps only the 2-space
	// digestToolIndent and is otherwise unpadded (padding is meaningless across
	// multi-line body blocks). tu (2) and fab-kit (7) differ in name width and their
	// transitions differ in width, so under the OLD contract they would have been
	// padded to align; here neither is padded.
	r := &versionTransitionRunner{
		seen:   map[string]int{},
		before: map[string]string{formulaPrefix + "tu": "0.6.2", formulaPrefix + "fab-kit": "1.0.0"},
		after:  map[string]string{formulaPrefix + "tu": "0.6.4", formulaPrefix + "fab-kit": "1.10.0"},
	}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))
	changelogServer(t, map[string]string{
		"tu":      relJSON([3]string{"v0.6.4", "t4", "tu body"}, [3]string{"v0.6.3", "t3", "b"}),
		"fab-kit": relJSON([3]string{"v1.10.0", "f", "fab body"}),
	})

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	out := stdout.String()
	// Unpadded transition lines: just the 2-space indent + `{tool} {old} -> {new}
	// (N release[s])`, no column padding after the tool name or the transition.
	if !strings.Contains(out, "  tu 0.6.2 -> 0.6.4 (2 releases)\n") {
		t.Fatalf("out missing UNpadded tu transition line:\n%s", out)
	}
	if !strings.Contains(out, "  fab-kit 1.0.0 -> 1.10.0 (1 release)\n") {
		t.Fatalf("out missing UNpadded fab-kit transition line:\n%s", out)
	}
	// Bodies render inline for both tools.
	if !strings.Contains(out, "tu body") || !strings.Contains(out, "fab body") {
		t.Fatalf("out missing inline bodies for tu/fab-kit:\n%s", out)
	}
}

func TestParseBrewVersion_MultiKegPicksMax(t *testing.T) {
	// A multi-keg `brew list --versions` line lists every installed version in
	// ARBITRARY order; parseBrewVersion must pick the MAX by numeric compare so a
	// multi-keg host reports the current version, not an oldest-keg stale value.
	cases := map[string]string{
		"tu 0.6.2 0.6.4":        "0.6.4",  // ascending
		"tu 0.6.4 0.6.2":        "0.6.4",  // descending — fields[1] is the OLDEST
		"tu 0.6.2 0.6.10 0.6.4": "0.6.10", // numeric, not lexical
		"tu 0.6.4":              "0.6.4",  // single keg
		"tu":                    "",       // no version field
	}
	for in, want := range cases {
		if got := parseBrewVersion(in + "\n"); got != want {
			t.Errorf("parseBrewVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMakeBump_NormalizesVersions(t *testing.T) {
	// brew can report revision-suffixed versions like `0.6.4_1`. makeBump must
	// normalize BOTH sides (strip `v` + `_N`) so the digest transition and the
	// compare URL stay on the toolkit's tag footing — and a revision-only change
	// (`0.6.4` → `0.6.4_1`) must NOT register as a bump (they normalize equal).
	cases := []struct {
		name       string
		old, new   string
		wantOK     bool
		wantOldNew [2]string // only checked when wantOK
	}{
		{"revision suffix stripped", "0.6.2", "0.6.4_1", true, [2]string{"0.6.2", "0.6.4"}},
		{"v-prefix stripped", "v0.6.2", "v0.6.4", true, [2]string{"0.6.2", "0.6.4"}},
		{"both forms mixed", "0.6.2_1", "v0.6.4", true, [2]string{"0.6.2", "0.6.4"}},
		{"revision-only change is no bump", "0.6.4", "0.6.4_1", false, [2]string{}},
		{"empty new suppresses", "0.6.2", "", false, [2]string{}},
		{"empty old suppresses", "", "0.6.4", false, [2]string{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, ok := makeBump("tu", "tu", c.old, c.new)
			if ok != c.wantOK {
				t.Fatalf("makeBump(%q, %q) ok = %v, want %v", c.old, c.new, ok, c.wantOK)
			}
			if !c.wantOK {
				return
			}
			if b.old != c.wantOldNew[0] || b.new != c.wantOldNew[1] {
				t.Errorf("makeBump(%q, %q) = {old:%q new:%q}, want {old:%q new:%q}",
					c.old, c.new, b.old, b.new, c.wantOldNew[0], c.wantOldNew[1])
			}
		})
	}
}

// --- legacy-only machines after the migration-guard retirement (change h3f6) ---

const hexokitFormula = formulaPrefix + "hexokit"

// assertNoLegacyFormulaReference fails the test if any recorded subprocess call
// references the retired legacy formula `sahil87/tap/rk`. shll never probes or
// acts on the legacy formula anymore — that is the whole point of retiring the
// guard (brew prints a rename warning on every reference to the old name).
func assertNoLegacyFormulaReference(t *testing.T, calls []proc.Request) {
	t.Helper()
	legacy := formulaPrefix + "rk"
	for _, c := range calls {
		for _, a := range c.Args {
			if a == legacy {
				t.Fatalf("subprocess call references the retired legacy formula %s: %+v", legacy, c)
			}
		}
	}
}

func TestUpdate_LegacyOnlyMachineInstallsHexokit(t *testing.T) {
	// Whole-roster repair uses the current formula even on a legacy-only host.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			if req.Args[3] == formulaPrefix+"hop" {
				return proc.Result{Stdout: []byte("hop 0.1.18\n")}
			}
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	assertNoLegacyFormulaReference(t, calls)
	if !invocationsContain(calls, brewBinary, "install", hexokitFormula) {
		t.Fatal("expected install of the current hexokit formula")
	}
	if invocationsContain(calls, "hexokit", "update") || invocationsContain(calls, "rk", "update") {
		t.Fatal("a legacy-only machine's hexokit is not installed — it must not be upgraded")
	}
	if !invocationsContain(calls, "hop", "update") {
		t.Fatal("the installed roster tool (hop) must still be upgraded")
	}
}

func TestUpdate_LegacyOnlyMachineNamedAliasInstallsHexokit(t *testing.T) {
	for _, alias := range []string{"rk", "run-kit"} {
		t.Run(alias, func(t *testing.T) {
			f := &fakeRunner{respond: installedOnly()}
			installFakeRunner(t, f)
			var stdout, stderr bytes.Buffer
			if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{alias}); err != nil {
				t.Fatalf("runUpdate = %v, stderr = %q", err, &stderr)
			}
			calls := f.recordedCalls()
			assertNoLegacyFormulaReference(t, calls)
			want := []string{"brew update --quiet", "brew install sahil87/tap/hexokit"}
			if got := updateWrites(calls); !slices.Equal(got, want) {
				t.Fatalf("writes = %v, want %v", got, want)
			}
			if !strings.HasPrefix(stdout.String(), "note: "+alias+" is now hexokit\n"+updateStatusLine) {
				t.Fatalf("stdout = %q, want the alias notice before the status line", &stdout)
			}
		})
	}
}

// --- end-of-run agent-skill refresh -------------------------------------------

// shllOnlyInstalledFake responds as if ONLY shll itself is brew-installed: the
// shll-formula `brew list` probe reports a version, every other formula probe fails
// (not installed), and everything else (brew --version, brew update, brew upgrade,
// shll setup agent) succeeds silently. The minimal fixture for exercising the
// end-of-run refresh without roster-tool noise.
func shllOnlyInstalledFake() *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) > 0 && req.Args[0] == "list" {
			if req.Args[len(req.Args)-1] == shllFormula {
				return proc.Result{Stdout: []byte("shll 1.0.0\n")}
			}
			return proc.Result{Err: errors.New("not installed")}
		}
		return proc.Result{}
	}}
}

// placeAgentSkill writes a SKILL.md at the ~/.claude skill target under a fresh
// temp HOME and returns the matching env func. content may be stale or canonical —
// the refresh guard keys on existence only.
func placeAgentSkill(t *testing.T, content string) func(string) string {
	t.Helper()
	return envFunc(map[string]string{"HOME": placeAgentSkillHome(t, content)})
}

// placeAgentSkillHome is placeAgentSkill for cobra-driven tests, whose RunE reads
// the real environment: it returns the temp HOME so the caller can t.Setenv it.
func placeAgentSkillHome(t *testing.T, content string) string {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "skills", skillDirName, skillFileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	return home
}

// refreshArgs is the argv tail of the end-of-run agent-skill refresh subprocess
// (`shll setup agent --yes`), spelled out here rather than derived from refreshArgv
// so these tests pin the contract instead of echoing the implementation.
var refreshArgs = []string{setupSub, setupAgentLeaf, "--" + yesFlag}

// isRefreshCall reports whether req is the end-of-run agent-skill refresh.
func isRefreshCall(req proc.Request) bool {
	return req.Name == shllTargetToken && slices.Equal(req.Args, refreshArgs)
}

// refreshPreviewLine is the dry-run preview line for that refresh — the exact
// user-visible line, not built from the production format string.
const refreshPreviewLine = "Then: shll setup agent --yes (refresh agent skills and re-wire agent hooks)"

func TestUpdate_RefreshesPlacedAgentSkills(t *testing.T) {
	f := shllOnlyInstalledFake()
	installFakeRunner(t, f)
	env := placeAgentSkill(t, "# stale placement\n")

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, []string{"shll"}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	// The refresh runs as a SUBPROCESS — the new binary on PATH places the new
	// bytes, never the running (old) process in-memory — and always carries --yes,
	// with no flag passed to `shll update`: the hexokit delegation inside it must
	// never stop an update on a confirmation.
	if !invocationsContain(f.recordedCalls(), shllTargetToken, refreshArgs...) {
		t.Fatalf("expected an `shll setup agent --yes` refresh subprocess, calls: %+v", f.recordedCalls())
	}
	// … and never the prompt-capable flag-less form.
	if invocationsContain(f.recordedCalls(), shllTargetToken, setupSub, setupAgentLeaf) {
		t.Fatalf("the refresh must not run without --yes, calls: %+v", f.recordedCalls())
	}
	if !strings.Contains(stdout.String(), agentSkillRefreshHeader) {
		t.Errorf("stdout must carry the refresh header %q, got:\n%s", agentSkillRefreshHeader, stdout.String())
	}
	// The refresh runs after the roster loop but is not a tool: the summary tail
	// still counts only shll (self).
	if !strings.Contains(stdout.String(), "1 of 1 tools succeeded") {
		t.Errorf("refresh must not perturb the tool count, got:\n%s", stdout.String())
	}
}

func TestUpdate_NoPlacementSkipsRefresh(t *testing.T) {
	f := shllOnlyInstalledFake()
	installFakeRunner(t, f)
	// HOME exists but holds no placed skill — the user never opted in.
	env := envFunc(map[string]string{"HOME": t.TempDir()})

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	for _, c := range f.recordedCalls() {
		if c.Name == shllTargetToken {
			t.Fatalf("no prior placement → no unsolicited `shll setup agent` run, got: %s %v", c.Name, c.Args)
		}
	}
	if strings.Contains(stdout.String(), agentSkillRefreshHeader) {
		t.Errorf("no placement → no refresh header, got:\n%s", stdout.String())
	}
}

func TestUpdate_DryRunPreviewsSkillRefresh(t *testing.T) {
	f := shllOnlyInstalledFake()
	installFakeRunner(t, f)
	env := placeAgentSkill(t, "# stale placement\n")

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	// The preview mirrors the live path's placement guard (principle №5) and
	// renders the SAME argv the live refresh runs (refreshArgv is the single
	// source of truth) — `shll setup agent --yes`, with no flag passed…
	if !strings.Contains(stdout.String(), refreshPreviewLine+"\n") {
		t.Errorf("dry-run with a placement must preview %q, got:\n%s", refreshPreviewLine, stdout.String())
	}
	// … without running it.
	for _, c := range f.recordedCalls() {
		if c.Name == shllTargetToken {
			t.Fatalf("dry-run must not spawn the refresh, got: %s %v", c.Name, c.Args)
		}
	}
}

func TestUpdate_DryRunNoPlacementOmitsRefreshLine(t *testing.T) {
	f := shllOnlyInstalledFake()
	installFakeRunner(t, f)
	env := envFunc(map[string]string{"HOME": t.TempDir()})

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, true, nil); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, want nil", err)
	}
	if strings.Contains(stdout.String(), refreshPreviewLine) {
		t.Errorf("dry-run without a placement must not preview the refresh, got:\n%s", stdout.String())
	}
}

func TestUpdate_RefreshFailureWarnsAndContinues(t *testing.T) {
	f := shllOnlyInstalledFake()
	base := f.respond
	f.respond = func(req proc.Request) proc.Result {
		if isRefreshCall(req) {
			return proc.Result{ExitCode: 2} // child ran and failed; RunForeground → (2, nil)
		}
		return base(req)
	}
	installFakeRunner(t, f)
	env := placeAgentSkill(t, "# stale placement\n")

	var stdout, stderr bytes.Buffer
	// Best-effort adjunct: a failed refresh never fails the update run.
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("a failed refresh must not fail the update, err = %v", err)
	}
	if want := "agent skill refresh exited 2 (continuing)"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
	}
}

func TestUpdate_RefreshShllNotOnPathSkipsSilently(t *testing.T) {
	f := shllOnlyInstalledFake()
	base := f.respond
	f.respond = func(req proc.Request) proc.Result {
		if req.Name == shllTargetToken {
			return proc.Result{ExitCode: -1, Err: proc.ErrNotFound} // dev build, not on PATH
		}
		return base(req)
	}
	installFakeRunner(t, f)
	env := placeAgentSkill(t, "# stale placement\n")

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	if strings.Contains(stderr.String(), "agent skill refresh") {
		t.Errorf("shll missing from PATH must skip silently (doctor surfaces staleness), stderr = %q", stderr.String())
	}
}

// --- delegation-path unlinked-keg self-heal ---

// unlinkedDelegationRunner models a MIGRATED machine (current run-kit formula
// installed, no legacy keg) whose keg is UNLINKED: brew reports the formula
// installed, yet every `run-kit …` invocation fails with proc.ErrNotFound until a
// `brew link run-kit` runs. This is the state the live 2026-07-19 incident hit — a
// half-completed rename migration left the binaries off PATH — where the migration
// gate classifies "migrated → normal delegation" and the delegated `run-kit update`
// dies. linkFails drives the degraded branch (`brew link` exits non-zero → no retry,
// original ErrNotFound propagates).
//
// Concurrency-safe (probes run in parallel).
type unlinkedDelegationRunner struct {
	mu        sync.Mutex
	linkFails bool // `brew link hexokit` exits non-zero
	linked    bool // set once `brew link hexokit` succeeds
}

func (r *unlinkedDelegationRunner) respond(req proc.Request) proc.Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case req.Name == brewBinary && len(req.Args) > 0 && req.Args[0] == "--version":
		return proc.Result{Stdout: []byte("Homebrew 6.0.4\n")}
	case req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list":
		// The formula IS installed per brew — that is the whole point of the
		// pathology (probe says installed, binary off PATH). Same version before and
		// after so the digest re-query records no bump.
		if req.Args[3] == hexokitFormula {
			return proc.Result{Stdout: []byte("hexokit 3.8.2\n")}
		}
		return proc.Result{Err: errors.New("not installed")}
	case req.Name == brewBinary && len(req.Args) >= 2 && req.Args[0] == "link" && req.Args[1] == "hexokit":
		if r.linkFails {
			return proc.Result{ExitCode: 1}
		}
		r.linked = true
		return proc.Result{}
	case req.Name == "hexokit":
		// EVERY run-kit invocation — the `update --help` probe and the delegated
		// `update` alike — is off PATH until the keg is linked.
		if !r.linked {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}
	return proc.Result{}
}

// countInvocations counts recorded requests matching the (name, args...) prefix
// exactly — the counting sibling of invocationsContain, for asserting a retry
// happened (or did not).
func countInvocations(calls []proc.Request, name string, args ...string) int {
	n := 0
	for _, c := range calls {
		if c.Name != name || len(c.Args) != len(args) {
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
			n++
		}
	}
	return n
}

func TestUpdate_DelegationUnlinkedKegSelfHeal(t *testing.T) {
	// Migrated + unlinked: the delegated `run-kit update` returns ErrNotFound even
	// though brew reports the formula installed. upgradeTool must self-heal — run
	// `brew link run-kit`, print the relink note, retry the delegation ONCE — and
	// the run must succeed.
	r := &unlinkedDelegationRunner{}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hexokit"}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil (self-heal should rescue the run)", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, brewBinary, "link", "hexokit") {
		t.Fatalf("expected `brew link hexokit` for the unlinked delegation, calls: %+v", calls)
	}
	// The delegation ran twice: the ErrNotFound first attempt, then the post-link
	// retry. (No --skip-brew-update: the help probe also hit the unlinked binary, so
	// the flag was correctly not detected.)
	if got := countInvocations(calls, "hexokit", "update"); got != 2 {
		t.Fatalf("`hexokit update` invocations = %d, want 2 (attempt + post-link retry), calls: %+v", got, calls)
	}
	// The link must land BETWEEN the two delegation attempts.
	firstUpdate, link := -1, -1
	for i, c := range calls {
		if c.Name == "hexokit" && len(c.Args) == 1 && c.Args[0] == "update" && firstUpdate == -1 {
			firstUpdate = i
		}
		if c.Name == brewBinary && len(c.Args) == 2 && c.Args[0] == "link" {
			link = i
		}
	}
	if link < firstUpdate {
		t.Fatalf("`brew link` at call %d must FOLLOW the failed delegation at call %d (heal on evidence, not preemptively)", link, firstUpdate)
	}
	if !strings.Contains(stdout.String(), "brew link hexokit") {
		t.Fatalf("stdout missing the relink note:\n%s", stdout.String())
	}
	// The healed retry succeeded, so the delegation-failure fallback must NOT fire.
	if invocationsContain(calls, brewBinary, "upgrade", hexokitFormula) {
		t.Fatal("no fallback brew upgrade after a successful self-heal retry")
	}
}

func TestUpdate_DelegationUnlinkedKegLinkFails(t *testing.T) {
	// The degraded relink branch: `brew link` exits non-zero → NO retry, the link
	// failure is surfaced on stderr, the relink note does NOT print — and the
	// delegation-failure fallback then rescues the tool with a direct
	// `brew upgrade` (which relinks the keg as a side effect).
	r := &unlinkedDelegationRunner{linkFails: true}
	f := &fakeRunner{respond: r.respond}
	installFakeRunner(t, f)
	installFakeClock(t, time.Unix(1000, 0), time.Unix(1000, 0))

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"hexokit"})
	if err != nil {
		t.Fatalf("runUpdate err = %v, want nil (the brew fallback should rescue the run)", err)
	}
	calls := f.recordedCalls()
	if got := countInvocations(calls, "hexokit", "update"); got != 1 {
		t.Fatalf("`hexokit update` invocations = %d, want 1 (a failed link must NOT retry)", got)
	}
	if !strings.Contains(stderr.String(), "brew link exited 1") {
		t.Fatalf("stderr missing the link-failure surface:\n%s", stderr.String())
	}
	if strings.Contains(stdout.String(), "retrying") {
		t.Fatalf("the relink note must NOT print when the link failed:\n%s", stdout.String())
	}
	if !invocationsContain(calls, brewBinary, "upgrade", hexokitFormula) {
		t.Fatalf("expected the fallback `brew upgrade %s` after the failed heal, calls: %+v", hexokitFormula, calls)
	}
	if !strings.Contains(stdout.String(), "falling back to 'brew upgrade "+hexokitFormula+"'") {
		t.Fatalf("stdout missing the fallback note:\n%s", stdout.String())
	}
}

// --- delegation-failure brew fallback ---

func TestUpdate_DelegatedFailureBrewFallbackRescues(t *testing.T) {
	// The live idea ≤ 0.1.2 catch-22: the tool's own `update` dies (its internal
	// 120s deadline SIGKILLed its brew child), so shll falls back ONCE to a direct
	// `brew upgrade <formula>` — which carries no deadline — and the run succeeds.
	base := installedOnly(formulaPrefix + "idea")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "idea" && len(req.Args) == 1 && req.Args[0] == "update" {
			return proc.Result{ExitCode: 1}
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil (the fallback should rescue the run)", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, brewBinary, "upgrade", formulaPrefix+"idea") {
		t.Fatalf("expected fallback `brew upgrade %sidea`, calls: %+v", formulaPrefix, calls)
	}
	// The fallback must FOLLOW the failed delegation (rescue on evidence, never
	// preemptively).
	delegated, fallback := -1, -1
	for i, c := range calls {
		if c.Name == "idea" && len(c.Args) == 1 && c.Args[0] == "update" && delegated == -1 {
			delegated = i
		}
		if c.Name == brewBinary && len(c.Args) == 2 && c.Args[0] == "upgrade" && c.Args[1] == formulaPrefix+"idea" {
			fallback = i
		}
	}
	if fallback < delegated {
		t.Fatalf("fallback at call %d must FOLLOW the failed delegation at call %d", fallback, delegated)
	}
	if !strings.Contains(stdout.String(), "falling back to 'brew upgrade "+formulaPrefix+"idea'") {
		t.Fatalf("stdout missing the fallback note:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "exit code 1") {
		t.Fatalf("the fallback note must carry the delegated failure detail:\n%s", stdout.String())
	}
}

func TestUpdate_DelegatedFailureFallbackAlsoFails(t *testing.T) {
	// Both the delegation and the fallback fail → the tool is reported failed,
	// the run exits non-zero, and exactly ONE fallback attempt was made (the
	// fallback is single-shot, never a retry loop).
	base := installedOnly(formulaPrefix + "idea")
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		switch {
		case req.Name == "idea" && len(req.Args) == 1 && req.Args[0] == "update":
			return proc.Result{ExitCode: 1}
		case req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "upgrade" && req.Args[1] == formulaPrefix+"idea":
			return proc.Result{ExitCode: 1}
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent (a failed fallback must not mask the failure)", err)
	}
	if got := countInvocations(f.recordedCalls(), brewBinary, "upgrade", formulaPrefix+"idea"); got != 1 {
		t.Fatalf("fallback brew upgrade attempts = %d, want exactly 1", got)
	}
}

func TestUpgradeTool_NoFallbackOnCanceledContext(t *testing.T) {
	// A canceled context reports the RUN's failure, not the tool's — the
	// fallback must not fire (no misleading note, no doomed brew upgrade
	// attempt on the same dead ctx).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{ExitCode: -1} // the signal-kill sentinel a cancellation yields
	}}
	installFakeRunner(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var stdout, stderr bytes.Buffer
	tool := Tool{Name: "idea", Formula: formulaPrefix + "idea", Update: []string{"idea", "update"}}
	code, err := upgradeTool(ctx, &stdout, &stderr, tool, probeResult{})
	if err == nil && code == 0 {
		t.Fatal("expected the canceled delegation to remain a failure")
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "upgrade", tool.Formula) {
		t.Fatal("fallback brew upgrade must not fire on a canceled context")
	}
	if strings.Contains(stdout.String(), "falling back") {
		t.Fatalf("fallback note must not print on a canceled context:\n%s", stdout.String())
	}
}

func TestUpdate_NoArgvFailureNoDoubleBrewUpgrade(t *testing.T) {
	// A tool with no Update argv whose primary `brew upgrade` fails must NOT get
	// a second brew upgrade — the fallback exists for the delegation path only
	// (the primary command here already IS brew upgrade).
	prev := Roster
	t.Cleanup(func() { Roster = prev })
	legacy := Tool{Name: "legacy", Formula: formulaPrefix + "legacy"} // no Update argv
	Roster = []Tool{legacy}

	base := installedOnly(legacy.Formula)
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "upgrade" && req.Args[1] == legacy.Formula {
			return proc.Result{ExitCode: 1}
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent", err)
	}
	if got := countInvocations(f.recordedCalls(), brewBinary, "upgrade", legacy.Formula); got != 1 {
		t.Fatalf("brew upgrade attempts = %d, want exactly 1 (no fallback on the brew path)", got)
	}
	if strings.Contains(stdout.String(), "falling back") {
		t.Fatalf("the fallback note must not print on the no-argv path:\n%s", stdout.String())
	}
}

// --- --yes on `shll update` is an accepted no-op (change dk79) -----------------

// runUpdateCmd drives `shll update` through the real root command (the only place
// the --yes flag exists now that runUpdate takes no yes parameter). RunE reads the
// real environment, so HOME is pointed at home for the placement probe. The argv
// handed to cobra is always explicit and non-nil — a nil SetArgs would make cobra
// fall back to the test binary's own os.Args.
func runUpdateCmd(t *testing.T, home string, flags ...string) (stdout, stderr string, err error) {
	t.Helper()
	t.Setenv("HOME", home)
	return runRootCmd(t, append([]string{"update"}, flags...))
}

func TestUpdate_YesFlagAcceptedAndInert(t *testing.T) {
	// HexoKit's dashboard runs `shll update --yes`: both spellings must still
	// parse, and must change nothing — the flag-less run already refreshes with
	// --yes, so every form spawns the identical set of calls.
	run := func(t *testing.T, flags ...string) []proc.Request {
		t.Helper()
		f := shllOnlyInstalledFake()
		installFakeRunner(t, f)
		if _, stderr, err := runUpdateCmd(t, placeAgentSkillHome(t, "# stale placement\n"), flags...); err != nil {
			t.Fatalf("shll update %v err = %v; stderr=%q", flags, err, stderr)
		}
		return f.recordedCalls()
	}
	argvOf := func(calls []proc.Request) []string {
		out := make([]string, 0, len(calls))
		for _, c := range calls {
			out = append(out, argvString(append([]string{c.Name}, c.Args...)...))
		}
		slices.Sort(out) // the roster probes run concurrently — order is not contractual
		return out
	}

	baseline := run(t)
	if !invocationsContain(baseline, shllTargetToken, refreshArgs...) {
		t.Fatalf("flag-less run must refresh with `shll setup agent --yes`, calls: %+v", baseline)
	}
	for _, flag := range []string{"--" + yesFlag, "-" + yesFlagShorthand} {
		t.Run(flag, func(t *testing.T) {
			if got, want := argvOf(run(t, flag)), argvOf(baseline); !slices.Equal(got, want) {
				t.Errorf("`shll update %s` calls = %v, want the flag-less set %v", flag, got, want)
			}
		})
	}
}

func TestUpdate_DryRunYesMatchesDryRun(t *testing.T) {
	run := func(t *testing.T, flags ...string) string {
		t.Helper()
		f := shllOnlyInstalledFake()
		installFakeRunner(t, f)
		stdout, stderr, err := runUpdateCmd(t, placeAgentSkillHome(t, "# stale placement\n"), flags...)
		if err != nil {
			t.Fatalf("shll update %v err = %v; stderr=%q", flags, err, stderr)
		}
		for _, c := range f.recordedCalls() {
			if c.Name == shllTargetToken {
				t.Fatalf("dry-run must not spawn the refresh, got: %s %v", c.Name, c.Args)
			}
		}
		return stdout
	}
	plain := run(t, "--"+dryRunFlag)
	if !strings.Contains(plain, refreshPreviewLine+"\n") {
		t.Fatalf("dry-run must preview %q, got:\n%s", refreshPreviewLine, plain)
	}
	if withYes := run(t, "--"+dryRunFlag, "--"+yesFlag); withYes != plain {
		t.Errorf("--dry-run --yes output differs from --dry-run:\n--- with --yes\n%s\n--- without\n%s", withYes, plain)
	}
}

func TestUpdate_YesNeverLeaksIntoToolArgvs(t *testing.T) {
	// hexokit is installed and advertises --skip-brew-update, shll itself is
	// brew-installed so the self-upgrade runs, and a placement exists so the
	// refresh DOES run with --yes — which must stay confined to the refresh: the
	// per-tool delegated update argv and the self-upgrade are fixed by the update
	// standard.
	base := installedOnly(formulaPrefix+"hexokit", shllFormula)
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && isUpdateHelpProbe(req) {
			return helpAdvertisesSkipFlag()
		}
		return base(req)
	}}
	installFakeRunner(t, f)
	env := placeAgentSkill(t, "# stale placement\n")

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	calls := f.recordedCalls()
	if !invocationsContain(calls, "hexokit", "update", skipBrewUpdateFlag) {
		t.Fatalf("expected the unchanged `hexokit update %s` argv, calls: %+v", skipBrewUpdateFlag, calls)
	}
	if !invocationsContain(calls, brewBinary, "upgrade", shllFormula) {
		t.Fatalf("expected the unchanged `brew upgrade %s` self-upgrade, calls: %+v", shllFormula, calls)
	}
	if !invocationsContain(calls, shllTargetToken, refreshArgs...) {
		t.Fatalf("expected the `shll setup agent --yes` refresh, calls: %+v", calls)
	}
	for _, c := range calls {
		if isRefreshCall(c) {
			continue
		}
		if slices.Contains(c.Args, "--"+yesFlag) {
			t.Fatalf("--yes leaked into a non-refresh argv: %s %v", c.Name, c.Args)
		}
	}
}

func TestUpdate_YesFlagWiredThroughCobra(t *testing.T) {
	cmd := newUpdateCmd()
	fl := cmd.Flags().Lookup(yesFlag)
	if fl == nil {
		t.Fatal("update must register a --yes flag")
	}
	if fl.Shorthand != yesFlagShorthand {
		t.Errorf("--yes shorthand = %q, want %q", fl.Shorthand, yesFlagShorthand)
	}
	if fl.Usage != updateYesUsage {
		t.Errorf("--yes usage = %q, want the update-specific string %q", fl.Usage, updateYesUsage)
	}
	// The flag is inert but stays a documented part of the surface: visible in
	// help, and not deprecated (cobra would print a deprecation line on every
	// dashboard-triggered run).
	if fl.Hidden || fl.Deprecated != "" {
		t.Errorf("--yes must stay visible and undeprecated, got Hidden=%v Deprecated=%q", fl.Hidden, fl.Deprecated)
	}
	// The --skip-brew-update literal in update's help is a frozen textual contract
	// (probed by substring) — the --yes wording must not have displaced it.
	if !strings.Contains(cmd.Long, skipBrewUpdateFlag) {
		t.Errorf("update Long help lost the literal %q", skipBrewUpdateFlag)
	}
}

// oscProgressMarker is the shared prefix of every OSC 9;4 sequence — the
// substring the zero-emission assertions scan stderr for.
const oscProgressMarker = "\x1b]9;4"

func TestUpdate_ProgressEmissionOrder_Success(t *testing.T) {
	// The self-upgrade and missing gig each have a progress boundary.
	forceProgressTTY(t)
	installFakeRunner(t, shllOnlyInstalledFake())

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"shll", "gig"}); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	want := "\x1b]9;4;3;0\x07" + "\x1b]9;4;1;0\x07" + "\x1b]9;4;1;50\x07" + "\x1b]9;4;1;100\x07" + "\x1b]9;4;0;0\x07"
	if got := stderr.String(); got != want {
		t.Fatalf("stderr = %q, want exact progress order %q", got, want)
	}
}

func TestUpdate_ProgressErrorPulseAndErrorTail(t *testing.T) {
	// The first of two install steps fails, so progress pulses at 50% and
	// resumes there for the next install before closing in the error state.
	forceProgressTTY(t)
	base := installedOnly()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && slices.Equal(req.Args, []string{"install", formulaPrefix + "gig"}) {
			return proc.Result{ExitCode: 1}
		}
		return base(req)
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"gig", "idea"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent", err)
	}
	want := "\x1b]9;4;3;0\x07" + "\x1b]9;4;1;0\x07" + "\x1b]9;4;2;50\x07" + "\x1b]9;4;1;50\x07" + "\x1b]9;4;2;100\x07" + "\x1b]9;4;0;0\x07"
	if got := stderr.String(); got != want {
		t.Fatalf("stderr = %q, want exact progress order %q", got, want)
	}
}

func TestUpdate_ProgressRemoveOnBrewUpdateFailure(t *testing.T) {
	// The brew metadata refresh fails after the reporter started: indeterminate
	// was emitted, the deferred remove must still fire on the errSilent return,
	// and no determinate/error progress is ever set.
	forceProgressTTY(t)
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 1 && req.Args[0] == "update" {
			return proc.Result{ExitCode: 1}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUpdate err = %v, want errSilent", err)
	}
	got := stderr.String()
	indet := strings.Index(got, "\x1b]9;4;3;0\x07")
	remove := strings.Index(got, "\x1b]9;4;0;0\x07")
	if indet == -1 || remove == -1 || remove < indet {
		t.Fatalf("stderr = %q, want indeterminate then deferred remove", got)
	}
	if strings.Contains(got, "\x1b]9;4;1;") || strings.Contains(got, "\x1b]9;4;2;") {
		t.Fatalf("stderr = %q, want no set/errorState after brew update failure", got)
	}
}

func TestUpdate_ProgressSilentOnNonWritePaths(t *testing.T) {
	// Dry-run and the skipped-only short-circuit never construct the reporter, so
	// even with the TTY seam forced no OSC byte reaches stderr.
	forceProgressTTY(t)

	t.Run("dry-run", func(t *testing.T) {
		installFakeRunner(t, shllOnlyInstalledFake())
		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, true, nil); err != nil {
			t.Fatalf("runUpdate err = %v, want nil", err)
		}
		if strings.Contains(stderr.String(), oscProgressMarker) {
			t.Fatalf("stderr = %q, want no OSC progress on dry-run", stderr.String())
		}
	})

	t.Run("skipped-only", func(t *testing.T) {
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if isRkDesktopProbe(req) {
				return rkDesktopRefusalResult
			}
			return proc.Result{}
		}})
		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), envFunc(nil), &stdout, &stderr, false, []string{"rk-desktop"}); err != nil {
			t.Fatalf("runUpdate err = %v, want nil", err)
		}
		if strings.Contains(stderr.String(), oscProgressMarker) {
			t.Fatalf("stderr = %q, want no OSC progress on the skipped-only short-circuit", stderr.String())
		}
	})
}

// --- agent-refresh transport (change yud0) ------------------------------------

func TestUpdate_RefreshSubprocessKeepsForegroundTransport(t *testing.T) {
	// The end-of-run agent-skill refresh keeps RunForeground (inherited stdio):
	// it always carries --yes, so nothing in it prompts, but it stays outside the
	// null-stdin streamed transport the write-phase children use.
	f := shllOnlyInstalledFake()
	installFakeRunner(t, f)
	env := placeAgentSkill(t, "# stale placement\n")

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
		t.Fatalf("runUpdate err = %v, want nil", err)
	}
	refreshForeground := false
	for _, c := range f.recordedCalls() {
		if isRefreshCall(c) {
			if c.Transport != proc.TransportForeground {
				t.Fatalf("refresh transport = %v, want TransportForeground (inherited stdin)", c.Transport)
			}
			refreshForeground = true
		}
	}
	if !refreshForeground {
		t.Fatalf("expected the `shll setup agent --yes` refresh subprocess, calls: %+v", f.recordedCalls())
	}
}
