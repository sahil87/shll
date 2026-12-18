package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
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

// brewKegs models Homebrew's keg inventory as `shll uninstall` reads it:
// `brew list --formula --versions <formula>` exits 0 with `<name> <versions…>`
// when installed and 1 when absent; `brew uninstall` removes the named kegs,
// except that `retain` keeps an older keg behind with a zero exit (Homebrew
// removes only the linked keg without --force).
type brewKegs struct {
	installed map[string][]string // formula → versions
	retain    map[string]string   // formula → version left behind by uninstall
}

func (b *brewKegs) respond(req proc.Request) proc.Result {
	if req.Name != brewBinary {
		return proc.Result{Err: proc.ErrNotFound}
	}
	switch {
	case slices.Equal(req.Args, []string{"tap"}):
		return proc.Result{Stdout: []byte(tapName + "\n")}
	case len(req.Args) == 4 && slices.Equal(req.Args[:3], []string{"list", "--formula", "--versions"}):
		if versions, ok := b.installed[req.Args[3]]; ok {
			return proc.Result{Stdout: []byte(req.Args[3] + " " + strings.Join(versions, " ") + "\n")}
		}
		return proc.Result{ExitCode: 1}
	case req.Args[0] == "uninstall":
		for _, name := range req.Args[1:] {
			if old, ok := b.retain[name]; ok {
				b.installed[name] = []string{old}
				continue
			}
			delete(b.installed, name)
		}
		return proc.Result{}
	}
	return proc.Result{Err: errors.New("unexpected brew arguments")}
}

// installedFormulasFake installs each named formula at version 1.0.0.
func installedFormulasFake(names ...string) *fakeRunner {
	kegs := &brewKegs{installed: make(map[string][]string, len(names))}
	for _, name := range names {
		kegs.installed[name] = []string{"1.0.0"}
	}
	return &fakeRunner{respond: kegs.respond}
}

func fixedClock(t *testing.T) {
	t.Helper()
	t.Setenv(releases.EnvShllHome, t.TempDir())
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(72*time.Second))
}

var _ = bufio.ErrTooLong

func TestUninstall_WholeSuiteOneStreamedCall(t *testing.T) {
	hop, gig, hexokit := formulaPrefix+"hop", formulaPrefix+"gig", formulaPrefix+"hexokit"
	f := installedFormulasFake(hop, gig, hexokit, shllFormula)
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
	for _, want := range []string{"rk-desktop: " + delegatedUninstallNote, "curl -fsSL https://shll.ai/install | sh",
		"Done — 4 of 4 tools succeeded in 1m12s.", "hexokit daemon stop", shellUnwireHint} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, &stdout)
		}
	}
}

func TestUninstall_VerifiesEveryTargetAndReportsRetainedKeg(t *testing.T) {
	// `brew uninstall` removes the linked keg and can exit 0 while an older keg
	// remains; verification re-probes each target so the leftover is reported.
	hop := formulaPrefix + "hop"
	kegs := &brewKegs{
		installed: map[string][]string{hop: {"1.0.0"}, shllFormula: {"1.0.0", "2.0.0"}},
		retain:    map[string]string{shllFormula: "1.0.0"},
	}
	f := &fakeRunner{respond: kegs.respond}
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
	out := stdout.String()
	if !strings.Contains(out, shllFormula+"  (2.0.0)") || !strings.Contains(out, "1 succeeded, 1 failed") ||
		strings.Contains(out, "shll has been uninstalled") {
		t.Errorf("stdout should show the newest planned version and report partial removal:\n%s", out)
	}
	if !invocationsContain(f.recordedCalls(), brewBinary, "uninstall", hop, shllFormula) {
		t.Error("expected one batch uninstall")
	}
}

func TestUninstall_VerificationProbesOnlyRemovedTargets(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	// Only hop is installed. After removal, a probe of the never-targeted gig
	// fails — verification must not read it, so the removal still succeeds.
	hop, gig := formulaPrefix+"hop", formulaPrefix+"gig"
	f := installedFormulasFake(hop)
	base := f.respond
	removed := false
	f.respond = func(req proc.Request) proc.Result {
		if req.Name == brewBinary && req.Args[0] == "uninstall" {
			removed = true
		}
		if removed && len(req.Args) == 4 && req.Args[3] == gig {
			return proc.Result{ExitCode: 2, Stderr: []byte("Error: Cellar unreadable")}
		}
		return base(req)
	}
	installFakeRunner(t, f)
	fixedClock(t)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	afterRemoval := false
	for _, req := range f.recordedCalls() {
		if req.Args[0] == "uninstall" {
			afterRemoval = true
			continue
		}
		if afterRemoval && len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] != hop {
			t.Errorf("verification probed %s, want only the removed target %s", req.Args[3], hop)
		}
	}
}

func TestUninstall_InventoryReadFailureStopsRemoval(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	tests := []struct {
		name   string
		match  func(proc.Request) bool
		result proc.Result
	}{
		{name: "per-formula probe failed", match: func(req proc.Request) bool {
			return len(req.Args) == 4 && req.Args[2] == "--versions" && req.Args[3] == formulaPrefix+"hop"
		}, result: proc.Result{ExitCode: 2, Stderr: []byte("Error: Cellar unreadable")}},
		{name: "shll probe transport error", match: func(req proc.Request) bool {
			return len(req.Args) == 4 && req.Args[2] == "--versions" && req.Args[3] == shllFormula
		}, result: proc.Result{Err: errors.New("signal: killed")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := installedFormulasFake(formulaPrefix+"hop", shllFormula)
			base := f.respond
			f.respond = func(req proc.Request) proc.Result {
				if req.Name == brewBinary && tt.match(req) {
					return tt.result
				}
				return base(req)
			}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
			if !errors.Is(err, errSilent) || !strings.Contains(stderr.String(), "could not read Homebrew inventory") {
				t.Errorf("runUninstall() = %v, stderr = %q, want inventory error", err, &stderr)
			}
			for _, req := range f.recordedCalls() {
				if req.Args[0] == "uninstall" {
					t.Errorf("inventory failure allowed brew uninstall: %+v", req)
				}
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout should omit the incomplete inventory and plan:\n%s", &stdout)
			}
		})
	}
}

func TestUninstall_VerificationFailureIsNotRemoval(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	for _, failure := range []proc.Result{{ExitCode: 2, Stderr: []byte("Error: Cellar unreadable")}, {Err: errors.New("signal: killed")}} {
		t.Run(fmt.Sprintf("%+v", failure), func(t *testing.T) {
			hop := formulaPrefix + "hop"
			f := installedFormulasFake(hop, shllFormula)
			base := f.respond
			brewUninstalled := false
			f.respond = func(req proc.Request) proc.Result {
				if req.Args[0] == "uninstall" {
					brewUninstalled = true
				}
				if brewUninstalled && req.Name == brewBinary && len(req.Args) == 4 && req.Args[2] == "--versions" {
					return failure
				}
				return base(req)
			}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
			if !errors.Is(err, errSilent) || !strings.Contains(stderr.String(), "could not verify removal") {
				t.Errorf("runUninstall() = %v, stderr = %q, want verification failure", err, &stderr)
			}
			if !invocationsContain(f.recordedCalls(), brewBinary, "uninstall", hop, shllFormula) {
				t.Error("expected the removal before verification failure")
			}
			out := stdout.String()
			if strings.Contains(out, "succeeded") || strings.Contains(out, "shll has been uninstalled") {
				t.Errorf("stdout should omit success and farewell when inventory is unreadable:\n%s", out)
			}
		})
	}
}

func TestUninstall_DevBuildOnlyRemovesInstalledFormulas(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	hop := formulaPrefix + "hop"
	f := installedFormulasFake(hop)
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
	t.Setenv(releases.EnvShllHome, t.TempDir())
	f := installedFormulasFake()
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
	t.Setenv(releases.EnvShllHome, t.TempDir())
	f := installedFormulasFake(formulaPrefix + "hop")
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
	t.Setenv(releases.EnvShllHome, t.TempDir())
	f := installedFormulasFake(formulaPrefix + "hop")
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
	f := installedFormulasFake(formulaPrefix + "hop")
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
	t.Setenv(releases.EnvShllHome, t.TempDir())
	hexokit := formulaPrefix + "hexokit"
	f := installedFormulasFake(hexokit, shllFormula)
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
	for _, want := range []string{"curl -fsSL https://shll.ai/install | sh", openSentinel, closeSentinel, legacyOpenSentinel, legacyCloseSentinel} {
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
	f := installedFormulasFake(formulaPrefix + "hop")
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
	t.Setenv(releases.EnvShllHome, t.TempDir())
	f := installedFormulasFake(formulaPrefix + "hop")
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
	t.Setenv(releases.EnvShllHome, t.TempDir())
	hop, wt := formulaPrefix+"hop", formulaPrefix+"wt"
	f := installedFormulasFake(hop, wt, shllFormula)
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
	t.Setenv(releases.EnvShllHome, t.TempDir())
	hop, hexokit := formulaPrefix+"hop", formulaPrefix+"hexokit"
	for _, result := range []proc.Result{{ExitCode: 1}, {Err: proc.ErrNotFound}} {
		f := installedFormulasFake(hop, hexokit, shllFormula)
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
		// A failed batch must never recommend forcing removal: the retained-keg
		// hint belongs only to a zero-exit uninstall that left an older keg.
		if strings.Contains(stderr.String(), "--force") || strings.Contains(stderr.String(), "an older version") {
			t.Errorf("stderr = %q, a failed batch must not suggest 'brew uninstall --force'", &stderr)
		}
		if result.Err == nil {
			for _, name := range []string{"hop", "hexokit", "shll"} {
				if want := fmt.Sprintf(stillInstalledFmt, name); !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want %q for a tool the failed batch left installed", &stderr, want)
				}
			}
		}
	}
}

func TestUninstall_DirectBrewFreeRemovesAllAndPrunesDirs(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	t.Setenv(releases.EnvShllHome, home)

	hkTool, _ := rosterTool("hexokit")
	wtTool, _ := rosterTool("wt")
	seedDirectInstall(t, home, "hexokit", "3.10.0", map[string]string{"hexokit": "hk"}, hkTool.releaseSpec().Symlinks)
	seedDirectInstall(t, home, "wt", "0.5.0", map[string]string{"wt": "wt"}, wtTool.releaseSpec().Symlinks)
	seedDirectInstall(t, home, "tmux", "3.8a", map[string]string{"tmux": "tm"}, releases.TmuxSpec().Symlinks)
	seedDirectInstall(t, home, "shll", "0.9.0", map[string]string{"shll": "sh"}, shllSelf.releaseSpec().Symlinks)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound} // Brew-free machine
	}}
	installFakeRunner(t, f)
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(2*time.Second))

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected empty managed home %s to be pruned, stat err = %v", home, err)
	}
	out := stdout.String()
	for _, want := range []string{"Done — 4 of 4 tools succeeded", shllFarewellMsg, hexokitDaemonStopHint, shellUnwireHint} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
}

func TestUninstall_DirectBrewFreeNothingInstalled(t *testing.T) {
	t.Setenv(releases.EnvShllHome, filepath.Join(t.TempDir(), "empty-shll"))
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	if !strings.Contains(stdout.String(), uninstallNothingMsg) {
		t.Errorf("stdout = %q, want %q", stdout.String(), uninstallNothingMsg)
	}
}

func TestUninstall_DirectDryRunNoDeletes(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	t.Setenv(releases.EnvShllHome, home)
	wtTool, _ := rosterTool("wt")
	seedDirectInstall(t, home, "wt", "0.5.0", map[string]string{"wt": "wt"}, wtTool.releaseSpec().Symlinks)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, true, false, nil); err != nil {
		t.Fatalf("runUninstall --dry-run = %v", err)
	}
	if !strings.Contains(stdout.String(), "Would uninstall 1 tools:") || !strings.Contains(stdout.String(), "remove ") {
		t.Errorf("dry-run preview unexpected:\n%s", stdout.String())
	}
	if _, ok := releases.InstalledVersion(home, "wt", "wt"); !ok {
		t.Errorf("dry-run must not delete wt")
	}
}

func TestUninstall_BrewWithoutTapSkipsFormulaProbes(t *testing.T) {
	t.Setenv(releases.EnvShllHome, filepath.Join(t.TempDir(), "empty-shll"))

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && slices.Equal(req.Args, []string{"tap"}) {
			return proc.Result{Stdout: []byte("homebrew/cask\n")}
		}
		t.Errorf("unexpected call when sahil87/tap is absent: %s %v", req.Name, req.Args)
		return proc.Result{ExitCode: 1}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil); err != nil {
		t.Fatalf("runUninstall() = %v, stderr: %s", err, &stderr)
	}
	if !strings.Contains(stdout.String(), uninstallNothingMsg) {
		t.Errorf("stdout = %q, want %q", stdout.String(), uninstallNothingMsg)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
	calls := f.recordedCalls()
	if len(calls) != 1 || calls[0].Name != brewBinary || !slices.Equal(calls[0].Args, []string{"tap"}) {
		t.Fatalf("calls = %+v, want exactly 1 brew tap call", calls)
	}
	assertBrewQuietEnv(t, calls[0])
}

func TestUninstall_BrewTapFailureAbortsBeforeRemoval(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	t.Setenv(releases.EnvShllHome, home)
	wtTool, _ := rosterTool("wt")
	seedDirectInstall(t, home, "wt", "0.5.0", map[string]string{"wt": "wt"}, wtTool.releaseSpec().Symlinks)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && slices.Equal(req.Args, []string{"tap"}) {
			return proc.Result{ExitCode: 2, Stderr: []byte("Error: Cellar unreadable\n")}
		}
		return proc.Result{ExitCode: 1}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, false, true, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runUninstall() = %v, want errSilent when brew tap fails", err)
	}
	if !strings.Contains(stderr.String(), "could not read Homebrew inventory") {
		t.Errorf("stderr = %q, want inventory error", stderr.String())
	}
	if _, ok := releases.InstalledVersion(home, "wt", "wt"); !ok {
		t.Errorf("direct-installed wt must not be removed when brew inventory fails")
	}
}
