package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/shll/internal/proc"
)

// installStdinTTY swaps the package-level stdinIsTTY seam for the test duration so
// the confirmation-gate prompt path (which requires an interactive stdin) can be
// exercised with a bytes.Buffer / strings.Reader test stdin. tty controls the forced
// answer to stdinIsTTY. Mirrors installFakeRunner / installFakeClock.
func installStdinTTY(t *testing.T, tty bool) {
	t.Helper()
	prev := stdinIsTTY
	t.Cleanup(func() { stdinIsTTY = prev })
	stdinIsTTY = func(io.Reader) bool { return tty }
}

// installedFormulasFake returns a fakeRunner whose `brew list --formula --versions
// <formula>` reports installed (with a version line) exactly for the formulas in
// installed, and not-installed otherwise. A successful brew uninstall removes
// all installed formulas unless a test overrides the response.
func installedFormulasFake(installed map[string]bool) *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name != brewBinary {
			return proc.Result{}
		}
		switch req.Args[0] {
		case "uninstall":
			installed = nil
		case "list":
			formula := req.Args[len(req.Args)-1]
			if installed[formula] {
				leaf := formula
				if i := strings.LastIndex(formula, "/"); i >= 0 {
					leaf = formula[i+1:]
				}
				return proc.Result{Stdout: []byte(leaf + " 1.0.0\n")}
			}
			return proc.Result{ExitCode: 1}
		}
		return proc.Result{}
	}}
}

func fixedClock(t *testing.T) {
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(72*time.Second))
}

func TestUninstall_WholeSuiteOneStreamedCall(t *testing.T) {
	hop, gig, hexokit := formulaPrefix+"hop", formulaPrefix+"gig", formulaPrefix+"hexokit"
	f := installedFormulasFake(map[string]bool{hop: true, gig: true, hexokit: true, shllFormula: true})
	installFakeRunner(t, f)
	fixedClock(t)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	var writes []proc.Request
	for _, req := range f.recordedCalls() {
		if req.Transport != proc.TransportCapture && req.Transport != proc.TransportCaptureAll {
			writes = append(writes, req)
		}
	}
	if len(writes) != 1 || writes[0].Transport != proc.TransportStreamTail ||
		!invocationsContain(writes, brewBinary, "uninstall", hop, gig, hexokit, shllFormula) {
		t.Errorf("writes = %+v, want one streamed uninstall in reverse roster order with shll last", writes)
	}
	for _, want := range []string{"rk-desktop: " + delegatedUninstallNote, "curl -fsSL https://hexokit.com/install | sh",
		"Done — 4 of 4 tools succeeded in 1m12s.", "hexokit daemon stop", shellUnwireHint} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, &stdout)
		}
	}
}

func TestUninstall_VerifiesEveryTargetAndReportsRetainedKeg(t *testing.T) {
	hop := formulaPrefix + "hop"
	f := installedFormulasFake(map[string]bool{hop: true, shllFormula: true})
	base := f.respond
	brewUninstalled := false
	f.respond = func(req proc.Request) proc.Result {
		if req.Name == brewBinary && req.Args[0] == "uninstall" {
			brewUninstalled = true
		}
		if req.Name == brewBinary && req.Args[0] == "list" && req.Args[3] == shllFormula {
			// Brew removes the linked 2.0.0 keg and leaves 1.0.0 installed.
			if brewUninstalled {
				return proc.Result{Stdout: []byte("shll 1.0.0\n")}
			}
			return proc.Result{Stdout: []byte("shll 1.0.0 2.0.0\n")}
		}
		return base(req)
	}
	installFakeRunner(t, f)
	fixedClock(t)

	var stdout, stderr bytes.Buffer
	err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
	if code := translateExit(err); code != 1 {
		t.Fatalf("exit code = %d, want 1 with a keg still installed", code)
	}
	const hint = "shll: an older version is still installed — run 'brew uninstall --force sahil87/tap/shll'"
	if !strings.Contains(stderr.String(), hint) {
		t.Errorf("stderr = %q, want hint %q", &stderr, hint)
	}
	if out := stdout.String(); !strings.Contains(out, "1 succeeded, 1 failed") || strings.Contains(out, "shll has been uninstalled") {
		t.Errorf("stdout should report partial removal and omit the farewell:\n%s", out)
	}
	var afterWrite []proc.Request
	calls := f.recordedCalls()
	for i, req := range calls {
		if req.Transport == proc.TransportStreamTail {
			afterWrite = calls[i+1:]
			break
		}
	}
	if len(afterWrite) != 2 || !invocationsContain(afterWrite, brewBinary, "list", "--formula", "--versions", hop) ||
		!invocationsContain(afterWrite, brewBinary, "list", "--formula", "--versions", shllFormula) {
		t.Errorf("calls after uninstall = %+v, want a verification read for each target", afterWrite)
	}
}

func TestUninstall_InventoryReadFailureStopsRemoval(t *testing.T) {
	hop := formulaPrefix + "hop"
	for _, formula := range []string{hop, shllFormula} {
		t.Run(formula, func(t *testing.T) {
			f := installedFormulasFake(map[string]bool{hop: true, shllFormula: true})
			base := f.respond
			f.respond = func(req proc.Request) proc.Result {
				if req.Name == brewBinary && req.Args[0] == "list" && req.Args[3] == formula {
					return proc.Result{ExitCode: 1, Stderr: []byte("Error: inventory unavailable")}
				}
				return base(req)
			}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
			if !errors.Is(err, errSilent) || !strings.Contains(stderr.String(), "could not read Homebrew inventory for "+formula) {
				t.Errorf("runUninstall() = %v, stderr = %q, want inventory error for %s", err, &stderr, formula)
			}
			for _, req := range f.recordedCalls() {
				if req.Name == brewBinary && req.Args[0] == "uninstall" {
					t.Errorf("inventory failure allowed brew uninstall: %+v", req)
				}
			}
			name := strings.TrimPrefix(formula, formulaPrefix)
			if out := stdout.String(); strings.Contains(out, name+": not installed") || strings.Contains(out, uninstallPlanHeader) {
				t.Errorf("stdout misrepresented the incomplete inventory:\n%s", out)
			}
		})
	}
}

func TestUninstall_VerificationFailureIsNotRemoval(t *testing.T) {
	hop := formulaPrefix + "hop"
	tests := []struct {
		formula string
		result  proc.Result
	}{
		{formula: hop, result: proc.Result{ExitCode: 1, Stderr: []byte("Error: refusing to load formula")}},
		{formula: shllFormula, result: proc.Result{Err: proc.ErrNotFound}},
	}
	for _, tt := range tests {
		t.Run(tt.formula, func(t *testing.T) {
			f := installedFormulasFake(map[string]bool{hop: true, shllFormula: true})
			base := f.respond
			brewUninstalled := false
			f.respond = func(req proc.Request) proc.Result {
				if req.Name == brewBinary && req.Args[0] == "uninstall" {
					brewUninstalled = true
				}
				if brewUninstalled && req.Name == brewBinary && req.Args[0] == "list" && req.Args[3] == tt.formula {
					return tt.result
				}
				return base(req)
			}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
			if !errors.Is(err, errSilent) || !strings.Contains(stderr.String(), "could not verify removal with 'brew list --formula --versions "+tt.formula+"'") {
				t.Errorf("runUninstall() = %v, stderr = %q, want verification failure for %s", err, &stderr, tt.formula)
			}
			out := stdout.String()
			if !strings.Contains(out, "1 succeeded, 1 failed") {
				t.Errorf("unverified removal must count as a failure:\n%s", out)
			}
			if strings.Contains(out, "shll has been uninstalled") != (tt.formula != shllFormula) {
				t.Errorf("farewell should depend on verified removal of shll:\n%s", out)
			}
		})
	}
}

func TestUninstall_DevBuildOnlyRemovesInstalledFormulas(t *testing.T) {
	hop := formulaPrefix + "hop"
	f := installedFormulasFake(map[string]bool{hop: true})
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	var writes []proc.Request
	for _, req := range f.recordedCalls() {
		if req.Transport != proc.TransportCapture && req.Transport != proc.TransportCaptureAll {
			writes = append(writes, req)
		}
	}
	if len(writes) != 1 || !invocationsContain(writes, brewBinary, "uninstall", hop) {
		t.Errorf("writes = %+v, want only hop removed", writes)
	}
	if strings.Contains(stdout.String(), "shll has been uninstalled") {
		t.Errorf("unexpected farewell: %s", &stdout)
	}
}

func TestUninstall_NothingInstalled(t *testing.T) {
	f := installedFormulasFake(nil)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, false, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	if !strings.Contains(stdout.String(), uninstallNothingMsg) || strings.Contains(stdout.String(), uninstallProceedPrompt) {
		t.Errorf("stdout = %q, want nothing to uninstall and no prompt", &stdout)
	}
	for _, req := range f.recordedCalls() {
		if req.Transport != proc.TransportCapture && req.Transport != proc.TransportCaptureAll {
			t.Errorf("unexpected write: %+v", req)
		}
	}
}

func TestUninstall_RejectsPositionalArgsBeforeBrew(t *testing.T) {
	for _, arg := range []string{"tu", "shll", "rk", "run-kit", "rk-desktop", "unknown"} {
		t.Run(arg, func(t *testing.T) {
			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				return proc.Result{Err: proc.ErrNotFound}
			}}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			cmd := newRootCmd()
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs([]string{"uninstall", "--yes", arg})
			if code := translateExit(cmd.Execute()); code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			const want = "shll uninstall: tool names are no longer accepted — the toolkit is removed as a whole; run 'shll uninstall'\n"
			if got := stderr.String(); got != want || stdout.Len() != 0 {
				t.Errorf("stdout = %q, stderr = %q, want empty stdout and %q", &stdout, got, want)
			}
			if calls := f.recordedCalls(); len(calls) != 0 {
				t.Errorf("calls = %+v, want no subprocesses", calls)
			}
		})
	}
}

func TestUninstall_PromptAbortNoWrite(t *testing.T) {
	f := installedFormulasFake(map[string]bool{formulaPrefix + "hop": true})
	installFakeRunner(t, f)
	installStdinTTY(t, true)

	var stdout, stderr bytes.Buffer
	// Not --yes, not --dry-run: the gate prints the plan + prompt, reads `n\n`.
	if err := runUninstall(context.Background(), strings.NewReader("n\n"), &stdout, &stderr, false, false, nil); err != nil {
		t.Fatalf("runUninstall err = %v, want nil (a declined prompt aborts at exit 0)", err)
	}
	if !strings.Contains(stdout.String(), uninstallPlanHeader) {
		t.Errorf("expected the removal plan header, stdout: %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), uninstallProceedPrompt) {
		t.Errorf("expected the Proceed? prompt, stdout: %q", stdout.String())
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "uninstall", formulaPrefix+"hop") {
		t.Errorf("a declined prompt must not issue any brew uninstall")
	}
	if !strings.Contains(stdout.String(), uninstallAbortedMsg) {
		t.Errorf("expected the aborted message, stdout: %q", stdout.String())
	}
}

func TestUninstall_PromptMalformedAnswerAborts(t *testing.T) {
	f := installedFormulasFake(map[string]bool{formulaPrefix + "hop": true})
	installFakeRunner(t, f)
	installStdinTTY(t, true)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader("maybe\n"), &stdout, &stderr, false, false, nil); err != nil {
		t.Fatalf("runUninstall err = %v, want nil", err)
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "uninstall", formulaPrefix+"hop") {
		t.Errorf("`maybe` must be treated as no — no brew uninstall expected")
	}
}

func TestUninstall_PromptAffirmativeProceeds(t *testing.T) {
	f := installedFormulasFake(map[string]bool{formulaPrefix + "hop": true})
	installFakeRunner(t, f)
	installStdinTTY(t, true)
	fixedClock(t)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader("y\n"), &stdout, &stderr, false, false, nil); err != nil {
		t.Fatalf("runUninstall err = %v, want nil", err)
	}
	if !invocationsContain(f.recordedCalls(), brewBinary, "uninstall", formulaPrefix+"hop") {
		t.Errorf("an affirmative answer must proceed to brew uninstall")
	}
}

func TestUninstall_CleanupHintsBeforeConfirmation(t *testing.T) {
	hexokit := formulaPrefix + "hexokit"
	f := installedFormulasFake(map[string]bool{hexokit: true, shllFormula: true})
	installFakeRunner(t, f)
	installStdinTTY(t, true)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader("y\n"), &stdout, &stderr, false, false, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	plan, after, found := strings.Cut(stdout.String(), uninstallProceedPrompt)
	if !found {
		t.Fatalf("missing confirmation prompt:\n%s", &stdout)
	}
	for _, cmd := range []string{"hexokit daemon stop", "shll setup shell --uninstall", "rk desktop uninstall", "move HexoKit.app to the Trash"} {
		if !strings.Contains(plan, cmd) || strings.Contains(after, cmd) {
			t.Errorf("want %q only before confirmation:\n%s", cmd, &stdout)
		}
	}
	for _, want := range []string{"curl -fsSL https://hexokit.com/install | sh", openSentinel, closeSentinel, legacyOpenSentinel, legacyCloseSentinel} {
		if !strings.Contains(after, want) {
			t.Errorf("missing post-removal guidance %q:\n%s", want, after)
		}
	}
	for _, req := range f.recordedCalls() {
		if req.Name != brewBinary {
			t.Errorf("cleanup must be print-only; got subprocess %+v", req)
		}
	}
}

func TestUninstall_YesBypassesPrompt(t *testing.T) {
	f := installedFormulasFake(map[string]bool{formulaPrefix + "hop": true})
	installFakeRunner(t, f)
	fixedClock(t)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil); err != nil {
		t.Fatalf("runUninstall err = %v, want nil", err)
	}
	if strings.Contains(stdout.String(), uninstallProceedPrompt) {
		t.Errorf("--yes must NOT print the prompt, stdout: %q", stdout.String())
	}
	if !invocationsContain(f.recordedCalls(), brewBinary, "uninstall", formulaPrefix+"hop") {
		t.Errorf("--yes must proceed to brew uninstall")
	}
}

func TestUninstall_NonTTYRefuses(t *testing.T) {
	f := installedFormulasFake(map[string]bool{formulaPrefix + "hop": true})
	installFakeRunner(t, f)
	installStdinTTY(t, false) // non-interactive stdin

	var stdout, stderr bytes.Buffer
	err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, false, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUninstall err = %v, want errSilent", err)
	}
	if !strings.Contains(stderr.String(), "--yes") {
		t.Errorf("expected a --yes hint on stderr, got %q", stderr.String())
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "uninstall", formulaPrefix+"hop") {
		t.Errorf("a non-TTY refusal must not issue any brew uninstall")
	}
}

func TestUninstall_DryRunPreviewNoWritesBypassesGate(t *testing.T) {
	hop, wt := formulaPrefix+"hop", formulaPrefix+"wt"
	f := installedFormulasFake(map[string]bool{hop: true, wt: true, shllFormula: true})
	installFakeRunner(t, f)
	installStdinTTY(t, false)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, true, false, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	out := stdout.String()
	want := "Would uninstall 3 tools:\n  toolkit  brew uninstall " + hop + " " + wt + " " + shllFormula + "\n"
	if !strings.HasSuffix(out, want) || strings.Count(out, "brew uninstall") != 1 {
		t.Errorf("stdout = %q, want one preview row ending in %q", out, want)
	}
	if strings.Contains(out, uninstallProceedPrompt) || stderr.Len() != 0 {
		t.Errorf("dry-run should bypass the prompt, stdout = %q, stderr = %q", out, &stderr)
	}
	for _, req := range f.recordedCalls() {
		if req.Transport != proc.TransportCapture && req.Transport != proc.TransportCaptureAll {
			t.Errorf("dry-run made a write: %+v", req)
		}
	}
}

func TestUninstall_BatchFailureExitsOne(t *testing.T) {
	hop, hexokit := formulaPrefix+"hop", formulaPrefix+"hexokit"
	for _, result := range []proc.Result{{ExitCode: 1}, {Err: proc.ErrNotFound}} {
		f := installedFormulasFake(map[string]bool{hop: true, hexokit: true, shllFormula: true})
		base := f.respond
		f.respond = func(req proc.Request) proc.Result {
			if req.Name == brewBinary && req.Args[0] == "uninstall" {
				return result
			}
			return base(req)
		}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
		if code := translateExit(err); code != 1 {
			t.Errorf("exit code = %d, want 1 for brew result %+v", code, result)
		}
		var writes []proc.Request
		for _, req := range f.recordedCalls() {
			if req.Transport != proc.TransportCapture && req.Transport != proc.TransportCaptureAll {
				writes = append(writes, req)
			}
		}
		if len(writes) != 1 || !invocationsContain(writes, brewBinary, "uninstall", hop, hexokit, shllFormula) {
			t.Errorf("writes = %+v, want one uninstall attempt", writes)
		}
		for _, unexpected := range []string{"shll has been uninstalled", "an older version", "Done"} {
			if strings.Contains(stdout.String(), unexpected) {
				t.Errorf("stdout = %q, should omit success output %q", &stdout, unexpected)
			}
		}
	}
}

func TestUninstall_BrewMissing(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUninstall err = %v, want errSilent", err)
	}
	if !strings.Contains(stderr.String(), uninstallBrewMissingHint) {
		t.Errorf("stderr = %q, want the uninstall-specific brew-missing hint", stderr.String())
	}
	// The hint must say "shll uninstall", not "shll update"/"shll install".
	if strings.Contains(stderr.String(), "shll update requires") || strings.Contains(stderr.String(), "shll install requires") {
		t.Errorf("stderr = %q, must not use another command's brew-missing hint", stderr.String())
	}
}
