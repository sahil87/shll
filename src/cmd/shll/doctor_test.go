package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

// doctorVersionState is how a single tool's `--version` probe should behave in a
// test, mapped to a proc.Result by doctorFake.
type doctorVersionState int

// dvOK is the zero value so tools absent from a state map default to "installed
// and runnable" — a test only names the tools it wants to misbehave.
const (
	dvOK           doctorVersionState = iota // on PATH, reports a version
	dvMissing                                // proc.ErrNotFound (binary absent)
	dvUnreportable                           // on PATH but --version errors
	dvEmpty                                  // on PATH, --version prints nothing (normalize → "")
)

// doctorFake builds a fakeRunner whose `<tool> --version` response is driven by a
// per-tool state map. Tools absent from the map default to dvOK with a generic
// version, so a test only needs to name the tools it wants to misbehave.
//
// Trust: by default the fake reports `brew trust` AVAILABLE and the whole
// sahil87 tap trusted (so the per-tool trust sub-check runs but never WARNs) —
// matching the steady state after `shll install`, so existing goldens hold. Use
// doctorFakeTrust to drive untrusted / older-brew scenarios.
func doctorFake(states map[string]doctorVersionState) *fakeRunner {
	return doctorFakeTrust(states, trustState{available: true, tapTrusted: true})
}

// trustState configures the brew-trust answers a doctorFake gives. available
// drives the `brew trust --help` capability probe; tapTrusted adds the tap to the
// JSON `taps` array; trustedFormulae lists individually-trusted qualified formula
// names for the JSON `formulae` array.
type trustState struct {
	available       bool
	tapTrusted      bool
	trustedFormulae []string
}

// doctorFakeTrust is doctorFake with explicit control over the brew-trust
// answers, for the trust sub-check tests.
func doctorFakeTrust(states map[string]doctorVersionState, ts trustState) *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		// `tmux -V` probe.
		if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		// `<tool> --version` probe.
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			switch states[req.Name] {
			case dvMissing:
				return proc.Result{Err: proc.ErrNotFound}
			case dvUnreportable:
				return proc.Result{Err: errors.New("boom")}
			case dvEmpty:
				return proc.Result{Stdout: []byte("\n  \n")}
			default: // dvOK
				return proc.Result{Stdout: []byte(req.Name + " v1.2.3\n")}
			}
		}
		// rk-desktop's delegated probe (`rk desktop status`): the states map keys
		// on the tool NAME ("rk-desktop"), defaulting to installed like the
		// --version branch.
		if isRkDesktopProbe(req) {
			switch states["rk-desktop"] {
			case dvMissing:
				return rkDesktopStatusResult(false)
			case dvUnreportable:
				return proc.Result{Err: errors.New("boom")}
			default: // dvOK
				return rkDesktopStatusResult(true)
			}
		}
		// `brew trust --help` capability probe.
		if req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "trust" && req.Args[1] == "--help" {
			if !ts.available {
				return proc.Result{Err: errors.New("Error: Unknown command: trust")}
			}
			return proc.Result{Stdout: []byte("Usage: brew trust --formula <formula>\n")}
		}
		// `brew trust --json=v1` trust-state query.
		if req.Name == brewBinary && len(req.Args) == 2 && req.Args[0] == "trust" && req.Args[1] == "--json=v1" {
			if !ts.available {
				return proc.Result{Err: errors.New("Error: Unknown command: trust")}
			}
			taps := "[]"
			if ts.tapTrusted {
				taps = `["` + tapName + `"]`
			}
			quoted := make([]string, len(ts.trustedFormulae))
			for i, fm := range ts.trustedFormulae {
				quoted[i] = `"` + fm + `"`
			}
			formulae := "[" + strings.Join(quoted, ", ") + "]"
			body := `{"taps": ` + taps + `, "formulae": ` + formulae + `, "casks": [], "commands": []}`
			return proc.Result{Stdout: []byte(body)}
		}
		// `brew list --formula --versions <formula>` — doctor itself no longer runs
		// any brew list probe (the migration facts were retired with the rk→run-kit
		// guard); respond sensibly anyway so an accidental probe cannot skew a test.
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			return proc.Result{Stdout: []byte(strings.TrimPrefix(req.Args[3], formulaPrefix) + " 1.2.3\n")}
		}
		return proc.Result{}
	}}
}

// rcEnv returns an env func that resolves zsh and points the rc path at the given
// rc file (via ZDOTDIR), so the wiring check reads a t.TempDir() file and NEVER
// touches the real ~/.zshrc.
func rcEnv(rcDir string) func(string) string {
	return envFunc(map[string]string{
		"SHELL":              "/bin/zsh",
		"ZDOTDIR":            rcDir,
		"HOME":               rcDir,
		releases.EnvShllHome: filepath.Join(rcDir, "shll-home"),
	})
}

func installCellarPaths(t *testing.T) {
	t.Helper()
	prevPath := proc.Path
	prevEval := evalSymlinksFunc
	t.Cleanup(func() {
		proc.Path = prevPath
		evalSymlinksFunc = prevEval
	})
	proc.Path = func(name string) string {
		if name == "tmux" {
			return "/usr/bin/tmux"
		}
		return "/opt/homebrew/bin/" + name
	}
	evalSymlinksFunc = func(p string) (string, error) {
		base := filepath.Base(p)
		return "/opt/homebrew/Cellar/" + base + "/1.2.3/bin/" + base, nil
	}
}

// writeWiredRC creates a canonically wired .zshenv (`# >>> shll path >>>`) and
// .zshrc (1-line `# >>> shll >>>` eval) inside a fresh temp dir and returns the
// dir (suitable for ZDOTDIR).
func writeWiredRC(t *testing.T) string {
	t.Helper()
	installTmuxPathFake(t, "/usr/bin/tmux")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".zshenv"), buildPathBlock(), 0o644); err != nil {
		t.Fatalf("write zshenv: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte("export FOO=bar\n"+tNewBlockZsh), 0o644); err != nil {
		t.Fatalf("write rc: %v", err)
	}
	return dir
}

// writeUnwiredRC creates a .zshrc with no shll block and returns its dir.
func writeUnwiredRC(t *testing.T) string {
	t.Helper()
	installTmuxPathFake(t, "/usr/bin/tmux")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte("export FOO=bar\n"), 0o644); err != nil {
		t.Fatalf("write rc: %v", err)
	}
	return dir
}

// writeCorruptRC creates a .zshrc with an shll open sentinel but NO matching
// close sentinel (locateBlock reports partial) and returns its dir.
func writeCorruptRC(t *testing.T) string {
	t.Helper()
	installTmuxPathFake(t, "/usr/bin/tmux")
	dir := t.TempDir()
	corrupt := "export FOO=bar\n" + openSentinel + "\neval \"$(shll shell-init zsh)\"\n" // open, no close
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte(corrupt), 0o644); err != nil {
		t.Fatalf("write rc: %v", err)
	}
	return dir
}

// resultByTool indexes a JSON-decoded result slice by tool name.
func resultByTool(results []doctorResult) map[string]doctorResult {
	m := make(map[string]doctorResult, len(results))
	for _, r := range results {
		m[r.Tool] = r
	}
	return m
}

// --- text output, marker derivation ------------------------------------------

func TestDoctor_AllOKWired(t *testing.T) {
	installFakeRunner(t, doctorFake(nil)) // all dvOK
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if err != nil {
		t.Fatalf("runDoctor err = %v, want nil (all OK)", err)
	}
	out := stdout.String()
	// One line per tool, every line OK, no problem tail.
	for _, tool := range Roster {
		if !lineFor(out, tool.Name) {
			t.Errorf("missing line for %q in:\n%s", tool.Name, out)
		}
	}
	if strings.Contains(out, markerFail) || strings.Contains(out, markerWarn) {
		t.Errorf("all-OK output contains WARN/FAIL:\n%s", out)
	}
	if strings.Contains(out, "have problems") {
		t.Errorf("all-OK output should have no problem tail:\n%s", out)
	}
	// Shell-init tools show "wired"; others do not.
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "wt ") || strings.HasPrefix(line, "tu ") || strings.HasPrefix(line, "hop ") {
			if !strings.Contains(line, "wired") {
				t.Errorf("shell-init tool line missing 'wired': %q", line)
			}
		}
	}
}

func TestDoctor_MissingBinaryFails(t *testing.T) {
	installFakeRunner(t, doctorFake(map[string]doctorVersionState{"hop": dvMissing}))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent (a tool is FAIL)", err)
	}
	out := stdout.String()
	if !lineHas(out, "hop", markerFail) {
		t.Errorf("hop line not FAIL:\n%s", out)
	}
	if !lineHas(out, "hop", "run 'shll install'") {
		t.Errorf("missing install suggestion for hop:\n%s", out)
	}
	if !strings.Contains(out, "have problems") {
		t.Errorf("expected problem-count tail:\n%s", out)
	}
}

// TestDoctor_ProblemTailDenominatorExcludesShll guards that the summary-tail
// denominator counts only the checkable roster tools (len(Roster)), NOT the
// prepended always-OK shll row. With exactly one roster failure (hop) the tail
// must read "1 of 6 tools have problems", never "1 of 7" — the shll row can
// never register a problem, so including it in the denominator would misreport.
func TestDoctor_ProblemTailDenominatorCountsAllRows(t *testing.T) {
	// The denominator is every rendered row INCLUDING the shll row, which became
	// checkable (agent-skill staleness WARN) — a problems count can now include
	// it, so a len(Roster) denominator could mis-report "7 of 6".
	installFakeRunner(t, doctorFake(map[string]doctorVersionState{"hop": dvMissing}))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	_ = runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	out := stdout.String()

	want := fmt.Sprintf("1 of %d tools have problems", len(Roster)+2)
	if !strings.Contains(out, want) {
		t.Errorf("problem tail denominator wrong: want %q in output:\n%s", want, out)
	}
}

func TestDoctor_UnreportableVersionFails(t *testing.T) {
	for _, state := range []doctorVersionState{dvUnreportable, dvEmpty} {
		installFakeRunner(t, doctorFake(map[string]doctorVersionState{"fab-kit": state}))
		dir := writeWiredRC(t)
		var stdout, stderr bytes.Buffer
		err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
		if !errors.Is(err, errSilent) {
			t.Fatalf("state %d: err = %v, want errSilent", state, err)
		}
		out := stdout.String()
		if !lineHas(out, "fab-kit", markerFail) {
			t.Errorf("state %d: fab-kit not FAIL:\n%s", state, out)
		}
		if !strings.Contains(out, "fab-kit --version' failed") {
			t.Errorf("state %d: missing reinstall suggestion:\n%s", state, out)
		}
		if !strings.Contains(out, "shll update fab-kit") {
			t.Errorf("state %d: missing update suggestion:\n%s", state, out)
		}
	}
}

func TestDoctor_UnwiredShellInitWarnsExitZero(t *testing.T) {
	installFakeRunner(t, doctorFake(nil)) // all installed + runnable
	dir := writeUnwiredRC(t)

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if err != nil {
		t.Fatalf("err = %v, want nil (WARN must not fail exit)", err)
	}
	out := stdout.String()
	// hexokit/wt/tu/hop ship shell-init → WARN when unwired; idea/fab-kit/gig → OK.
	for _, name := range []string{"hexokit", "wt", "tu", "hop"} {
		if !lineHas(out, name, markerWarn) {
			t.Errorf("%s not WARN when unwired:\n%s", name, out)
		}
	}
	for _, name := range []string{"idea", "fab-kit", "gig"} {
		if lineHas(out, name, markerWarn) || lineHas(out, name, markerFail) {
			t.Errorf("%s should be OK (no wiring check):\n%s", name, out)
		}
	}
	if !strings.Contains(out, suggestNotWired) {
		t.Errorf("missing not-wired suggestion:\n%s", out)
	}
}

func TestDoctor_CorruptBlockWarnsWithDistinctSuggestion(t *testing.T) {
	// An rc file with an unclosed shll sentinel: shell-setup would refuse to
	// modify it, so doctor must surface the corrupt-block suggestion (manual
	// cleanup) — NOT the plain "run shll setup shell" not-wired hint — and stay
	// exit 0 (WARN, not FAIL).
	installFakeRunner(t, doctorFake(nil)) // all installed + runnable
	dir := writeCorruptRC(t)

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if err != nil {
		t.Fatalf("err = %v, want nil (corrupt block is WARN, not FAIL)", err)
	}
	out := stdout.String()
	for _, name := range []string{"hexokit", "wt", "tu", "hop"} {
		if !lineHas(out, name, markerWarn) {
			t.Errorf("%s not WARN on corrupt block:\n%s", name, out)
		}
	}
	if !strings.Contains(out, suggestCorruptBlock) {
		t.Errorf("missing corrupt-block suggestion:\n%s", out)
	}
	if strings.Contains(out, suggestNotWired) {
		t.Errorf("corrupt block should NOT emit the plain not-wired suggestion:\n%s", out)
	}
}

func TestDoctor_MissingDominatesWiring(t *testing.T) {
	// wt is a shell-init tool that is ALSO missing on PATH; the binary FAIL must
	// dominate the (would-be) wiring WARN.
	installFakeRunner(t, doctorFake(map[string]doctorVersionState{"wt": dvMissing}))
	dir := writeUnwiredRC(t)
	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent", err)
	}
	out := stdout.String()
	if !lineHas(out, "wt", markerFail) {
		t.Errorf("wt should be FAIL (binary missing dominates wiring):\n%s", out)
	}
}

// --- unresolvable $SHELL degradation ------------------------------------------

func TestDoctor_UnresolvableShellDegradesToWarn(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	installFakeRunner(t, doctorFake(nil)) // all installed + runnable
	// $SHELL is unsupported → wiring cannot resolve. Binary checks still run.
	dir := t.TempDir()
	env := envFunc(map[string]string{"SHELL": "/bin/sh", releases.EnvShllHome: dir})

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, env, &stdout, &stderr)
	if err != nil {
		t.Fatalf("err = %v, want nil (degradation is WARN, not FAIL)", err)
	}
	out := stdout.String()
	for _, name := range []string{"hexokit", "wt", "tu", "hop"} {
		if !lineHas(out, name, markerWarn) {
			t.Errorf("%s should WARN on unresolvable $SHELL:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "$SHELL is") {
		t.Errorf("missing unresolvable-$SHELL suggestion:\n%s", out)
	}
	// Non-shell-init tools are unaffected (still OK).
	if lineHas(out, "idea", markerWarn) {
		t.Errorf("idea must not WARN on unresolvable $SHELL:\n%s", out)
	}
}

// --- JSON output --------------------------------------------------------------

func TestDoctor_JSONShapeAndExit(t *testing.T) {
	installFakeRunner(t, doctorFake(map[string]doctorVersionState{
		"hop": dvMissing,
		"tu":  dvOK, // tu OK but unwired below → WARN
	}))
	dir := writeUnwiredRC(t)

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr)
	// hop is FAIL → exit 1, same as text.
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent (FAIL present)", err)
	}
	raw := stdout.Bytes()
	// No ANSI in JSON mode.
	if bytes.Contains(raw, []byte("\x1b[")) {
		t.Errorf("JSON output contains ANSI escape:\n%s", raw)
	}
	// Trailing newline.
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		t.Errorf("JSON output missing trailing newline")
	}
	var results []doctorResult
	if err := json.Unmarshal(raw, &results); err != nil {
		t.Fatalf("JSON unmarshal err = %v\noutput:\n%s", err, raw)
	}
	// One shll-first object plus one per roster tool plus tmux.
	if len(results) != len(Roster)+2 {
		t.Fatalf("JSON has %d objects, want %d (shll + roster + tmux)", len(results), len(Roster)+2)
	}
	// shll-first object, then roster order preserved (offset by 1).
	if results[0].Tool != shllSelf.Name {
		t.Errorf("JSON[0].tool = %q, want %q (shll-first)", results[0].Tool, shllSelf.Name)
	}
	for i, tool := range Roster {
		if results[i+1].Tool != tool.Name {
			t.Errorf("JSON[%d].tool = %q, want %q (roster order)", i+1, results[i+1].Tool, tool.Name)
		}
	}
	by := resultByTool(results)

	hop := by["hop"]
	if hop.Status != markerFail || hop.OnPath || hop.VersionOK || hop.Version != "" {
		t.Errorf("hop json = %+v, want FAIL/missing", hop)
	}
	if !hop.ShellInit {
		t.Errorf("hop.shell_init = false, want true (hop ships shell-init)")
	}
	if hop.Suggestion != "run 'shll install'" {
		t.Errorf("hop.suggestion = %q, want the suite repair command", hop.Suggestion)
	}

	tu := by["tu"]
	if tu.Status != markerWarn || !tu.OnPath || !tu.VersionOK || tu.Wired {
		t.Errorf("tu json = %+v, want WARN/onpath/version_ok/unwired", tu)
	}
	if tu.Version != "v1.2.3" {
		t.Errorf("tu.version = %q, want v1.2.3", tu.Version)
	}

	// hexokit ships shell-init (completion + tmux guard shim re-assert) →
	// shell_init:true, so it gets the wiring check (WARN when unwired).
	hexokit := by["hexokit"]
	if !hexokit.ShellInit {
		t.Errorf("hexokit.shell_init = false, want true (hexokit ships shell-init)")
	}
	if hexokit.Status != markerWarn || hexokit.Wired {
		t.Errorf("hexokit json = %+v, want WARN/unwired", hexokit)
	}

	// idea ships no shell-init → shell_init:false, OK, no wiring concern.
	idea := by["idea"]
	if idea.ShellInit {
		t.Errorf("idea.shell_init = true, want false (idea ships no shell-init)")
	}
	if idea.Status != markerOK {
		t.Errorf("idea.status = %q, want OK", idea.Status)
	}
	if idea.Wired {
		t.Errorf("idea.wired = true, want false")
	}
}

func TestDoctor_JSONAllOKExitZero(t *testing.T) {
	installFakeRunner(t, doctorFake(nil))
	dir := writeWiredRC(t)
	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr)
	if err != nil {
		t.Fatalf("err = %v, want nil (all OK)", err)
	}
	var results []doctorResult
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, r := range results {
		if r.Status != markerOK {
			t.Errorf("%s json status = %q, want OK", r.Tool, r.Status)
		}
	}
	// Wired shell-init tools report wired:true.
	by := resultByTool(results)
	for _, name := range []string{"hexokit", "wt", "tu", "hop"} {
		if !by[name].Wired {
			t.Errorf("%s.wired = false, want true (block present)", name)
		}
	}
}

// --- shll-first self row (change bb7r) ----------------------------------------

func TestDoctor_ShllFirstRowText(t *testing.T) {
	installFakeRunner(t, doctorFake(nil)) // all roster tools OK
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil (all OK incl. shll)", err)
	}
	out := stdout.String()
	// shll is the FIRST line and is OK.
	firstLine := strings.SplitN(out, "\n", 2)[0]
	if !strings.HasPrefix(firstLine, shllSelf.Name+" ") {
		t.Errorf("first line = %q, want to start with %q (shll-first)", firstLine, shllSelf.Name)
	}
	if !lineHas(out, shllSelf.Name, markerOK) {
		t.Errorf("shll row not OK:\n%s", out)
	}
	// shll ships no shell-init → its row must NOT say "wired".
	if strings.Contains(firstLine, "wired") {
		t.Errorf("shll row = %q, must not show wiring detail (shll ships no shell-init)", firstLine)
	}
}

func TestDoctor_ShllFirstObjectJSON(t *testing.T) {
	installFakeRunner(t, doctorFake(nil))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor(json) err = %v, want nil", err)
	}
	var results []doctorResult
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(results) == 0 || results[0].Tool != shllSelf.Name {
		t.Fatalf("results[0] = %+v, want shll-first object", results)
	}
	shll := results[0]
	if shll.Status != markerOK || !shll.OnPath || !shll.VersionOK {
		t.Errorf("shll json = %+v, want OK/onpath/version_ok", shll)
	}
	if shll.ShellInit {
		t.Errorf("shll.shell_init = true, want false (shll ships no shell-init)")
	}
	if shll.Wired {
		t.Errorf("shll.wired = true, want false (no wiring check applies to shll)")
	}
	if strings.TrimSpace(shll.Version) == "" {
		t.Errorf("shll.version = %q, want a non-empty version from the package var", shll.Version)
	}
}

func TestDoctor_ShllRowNeverPerturbsExit(t *testing.T) {
	// The always-OK shll row must NOT mask a roster FAIL: a missing roster tool
	// still drives exit 1, and an all-clean roster still exits 0 — the shll row
	// is transparent to the any-FAIL→exit-1 contract.
	t.Run("roster FAIL still exits non-zero", func(t *testing.T) {
		installFakeRunner(t, doctorFake(map[string]doctorVersionState{"hop": dvMissing}))
		dir := writeWiredRC(t)
		var stdout, stderr bytes.Buffer
		err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
		if !errors.Is(err, errSilent) {
			t.Fatalf("err = %v, want errSilent (a roster tool FAILs despite the OK shll row)", err)
		}
		if !lineHas(stdout.String(), shllSelf.Name, markerOK) {
			t.Errorf("shll row should still be OK even when the run fails:\n%s", stdout.String())
		}
	})
	t.Run("clean roster still exits 0", func(t *testing.T) {
		installFakeRunner(t, doctorFake(nil))
		dir := writeWiredRC(t)
		var stdout, stderr bytes.Buffer
		if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
	})
}

// --- trust sub-check (change 260626-0854) -------------------------------------

func TestDoctor_InstalledUntrustedWarns(t *testing.T) {
	// brew ships `trust`; the tap is NOT trusted and only `hop` is individually
	// trusted. Homebrew /Cellar/ tools WARN as untrusted with the actionable
	// suggestion. WARN → exit 0.
	installCellarPaths(t)
	f := doctorFakeTrust(nil, trustState{
		available:       true,
		tapTrusted:      false,
		trustedFormulae: []string{formulaPrefix + "hop"},
	})
	installFakeRunner(t, f)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".zshenv"), buildPathBlock(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte("export FOO=bar\n"+tNewBlockZsh), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if err != nil {
		t.Fatalf("runDoctor err = %v, want nil (untrusted is WARN, not FAIL)", err)
	}
	out := stdout.String()
	// hop is trusted → not a trust-WARN (it is a wired shell-init tool → OK).
	if lineHas(out, "hop", markerWarn) {
		t.Errorf("hop is individually trusted; should not WARN:\n%s", out)
	}
	// The other installed roster tools are untrusted → WARN with the suggestion.
	for _, name := range []string{"wt", "idea", "tu", "hexokit", "fab-kit"} {
		if !lineHas(out, name, markerWarn) {
			t.Errorf("%s untrusted should WARN:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "formula not trusted") {
		t.Errorf("missing not-trusted suggestion:\n%s", out)
	}
	if !strings.Contains(out, "future upgrades will fail without it") {
		t.Errorf("not-trusted suggestion missing the upgrade-warning tail:\n%s", out)
	}
}

func TestDoctor_TapLevelTrustCounts(t *testing.T) {
	// Whole-tap trust (taps:[sahil87/tap], no individual formulae) means every
	// roster formula counts trusted → no trust WARN anywhere.
	f := doctorFakeTrust(nil, trustState{available: true, tapTrusted: true})
	installFakeRunner(t, f)
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil", err)
	}
	out := stdout.String()
	if strings.Contains(out, "formula not trusted") {
		t.Errorf("tap-level trust must count for every formula — no not-trusted WARN expected:\n%s", out)
	}
	if strings.Contains(out, markerWarn) || strings.Contains(out, markerFail) {
		t.Errorf("all trusted + wired → no WARN/FAIL:\n%s", out)
	}
}

func TestDoctor_TrustUnavailableSkipsCheck(t *testing.T) {
	// Older brew lacking `brew trust` → the trust sub-check is skipped silently:
	// even though nothing is "trusted", no WARN is emitted and the run exits 0.
	f := doctorFakeTrust(nil, trustState{available: false})
	installFakeRunner(t, f)
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil (trust unavailable degrades silently)", err)
	}
	out := stdout.String()
	if strings.Contains(out, "formula not trusted") {
		t.Errorf("trust unavailable must NOT emit a not-trusted WARN:\n%s", out)
	}
	if strings.Contains(out, markerWarn) {
		t.Errorf("trust unavailable + all wired → no WARN at all:\n%s", out)
	}
}

func TestDoctor_BinaryFailDominatesTrust(t *testing.T) {
	// hop is missing on PATH AND untrusted → the binary FAIL dominates the
	// would-be trust WARN (worst-check-wins).
	f := doctorFakeTrust(map[string]doctorVersionState{"hop": dvMissing}, trustState{
		available:  true,
		tapTrusted: false, // nothing trusted
	})
	installFakeRunner(t, f)
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent (hop FAILs)", err)
	}
	out := stdout.String()
	if !lineHas(out, "hop", markerFail) {
		t.Errorf("hop should be FAIL (binary missing dominates trust WARN):\n%s", out)
	}
	// hop's line must carry the install suggestion, NOT the trust suggestion.
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "hop ") && strings.Contains(line, "formula not trusted") {
			t.Errorf("hop FAIL line must not carry the trust suggestion: %q", line)
		}
	}
}

func TestDoctor_ShllRowNoTrustCheck(t *testing.T) {
	// The shll self row is built directly (not via evaluateTool) and carries no
	// trust check — it stays OK even when nothing is trusted.
	f := doctorFakeTrust(nil, trustState{available: true, tapTrusted: false})
	installFakeRunner(t, f)
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	_ = runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	out := stdout.String()
	if !lineHas(out, shllSelf.Name, markerOK) {
		t.Errorf("shll self row must stay OK regardless of trust state:\n%s", out)
	}
	firstLine := strings.SplitN(out, "\n", 2)[0]
	if strings.Contains(firstLine, "formula not trusted") {
		t.Errorf("shll row must not carry a trust suggestion: %q", firstLine)
	}
}

func TestDoctor_UntrustedJSONWarn(t *testing.T) {
	// --json parity: a Homebrew /Cellar/ untrusted tool renders WARN with the
	// not-trusted suggestion in the JSON object too.
	installCellarPaths(t)
	f := doctorFakeTrust(nil, trustState{available: true, tapTrusted: false})
	installFakeRunner(t, f)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".zshenv"), buildPathBlock(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte("export FOO=bar\n"+tNewBlockZsh), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor(json) err = %v, want nil (WARN, exit 0)", err)
	}
	var results []doctorResult
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	by := resultByTool(results)
	wt := by["wt"]
	if wt.Status != markerWarn {
		t.Errorf("wt json status = %q, want WARN (untrusted)", wt.Status)
	}
	if !strings.Contains(wt.Suggestion, "formula not trusted") {
		t.Errorf("wt json suggestion = %q, want not-trusted hint", wt.Suggestion)
	}
	// shll stays OK in JSON too.
	if results[0].Tool != shllSelf.Name || results[0].Status != markerOK {
		t.Errorf("shll json object = %+v, want OK", results[0])
	}
}

// --- registration -------------------------------------------------------------

func TestDoctor_RegisteredOnRoot(t *testing.T) {
	root := newRootCmd()
	found := false
	for _, sub := range root.Commands() {
		if sub.Name() == "doctor" {
			found = true
		}
	}
	if !found {
		t.Error("doctor not registered on root")
	}
	if !strings.Contains(rootLong, "shll doctor") {
		t.Error("rootLong does not document shll doctor")
	}
}

// --- run-kit after the migration-guard retirement (change h3f6) -----------------

func TestDoctor_LegacyOnlyMachineNoMigrationFindings(t *testing.T) {
	// A legacy-only machine (old `rk` binary on PATH; the retired migration probes
	// are gone) gets an ORDINARY run-kit row: the legacy-name PATH fallback still
	// reports a version honestly, and doctor emits no migration WARN and runs no
	// `brew list` probe of the retired legacy formula.
	base := doctorFakeTrust(map[string]doctorVersionState{}, trustState{available: true, tapTrusted: true})
	inner := base.respond
	base.respond = func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound} // new-name binary absent
		}
		if req.Name == "rk" && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("rk v2.5.13\n")} // legacy binary present
		}
		return inner(req)
	}
	installFakeRunner(t, base)
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil", err)
	}
	out := stdout.String()
	// No migration findings of any kind.
	if strings.Contains(out, "pending migration") || strings.Contains(out, "leftover") {
		t.Fatalf("doctor must emit no migration findings after the guard retirement:\n%s", out)
	}
	// The legacy-name fallback reported a version → an ordinary non-FAIL row.
	if lineHas(out, "hexokit", markerFail) {
		t.Fatalf("hexokit must not FAIL when the legacy `rk` binary is on PATH (PATH fallback):\n%s", out)
	}
	// The retired legacy formula is never probed (doctor runs no migration facts).
	assertNoLegacyFormulaReference(t, base.recordedCalls())
}

func TestDoctor_MigratedHexokitLegacyBinaryOnPathNotFail(t *testing.T) {
	// A run-kit whose binary is on PATH only under the legacy `rk` name must NOT
	// FAIL — the PATH-probe legacy fallback (a kept LegacyNames surface) finds it:
	// `run-kit --version` fails ErrNotFound but `rk --version` succeeds → OK.
	base := doctorFakeTrust(map[string]doctorVersionState{}, trustState{available: true, tapTrusted: true})
	inner := base.respond
	base.respond = func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound} // not on PATH under the new name
		}
		if req.Name == "rk" && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("rk v3.0.0\n")} // legacy binary present
		}
		return inner(req)
	}
	installFakeRunner(t, base)
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil", err)
	}
	out := stdout.String()
	// run-kit is migrated (current formula installed) and the fallback probe found
	// the `rk` binary → OK, never FAIL.
	if lineHas(out, "hexokit", markerFail) {
		t.Fatalf("hexokit must not FAIL when the legacy `rk` binary is on PATH (PATH fallback):\n%s", out)
	}
}

// --- helpers ------------------------------------------------------------------

// lineFor reports whether output has a line starting with the tool name.
func lineFor(output, tool string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, tool+" ") {
			return true
		}
	}
	return false
}

// lineHas reports whether the line for tool contains the given marker.
func lineHas(output, tool, marker string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, tool+" ") && strings.Contains(line, marker) {
			return true
		}
	}
	return false
}

// --- shll-row agent-skill staleness check -------------------------------------

// placeDoctorSkill writes a SKILL.md at the ~/.claude skill target under the given
// HOME dir (the same dir rcEnv points HOME at).
func placeDoctorSkill(t *testing.T, home, content string) {
	t.Helper()
	path := filepath.Join(home, ".claude", "skills", skillDirName, skillFileName)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
}

func TestDoctor_StaleAgentSkillWarns(t *testing.T) {
	installFakeRunner(t, doctorFake(nil)) // all tools OK
	dir := writeWiredRC(t)
	placeDoctorSkill(t, dir, "# placed by an older shll\n")

	var stdout, stderr bytes.Buffer
	// WARN never affects the exit — stale skill alone keeps doctor at exit 0.
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil (WARN never fails)", err)
	}
	out := stdout.String()
	if !strings.Contains(out, suggestSkillStale) {
		t.Errorf("stale placed skill must WARN with %q, got:\n%s", suggestSkillStale, out)
	}
	// The WARN sits on the shll row.
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "shll ") && !strings.Contains(line, markerWarn) {
			t.Errorf("shll row must carry the WARN marker, got: %q", line)
		}
	}
}

func TestDoctor_CurrentAgentSkillOK(t *testing.T) {
	installFakeRunner(t, doctorFake(nil))
	dir := writeWiredRC(t)
	placeDoctorSkill(t, dir, agentSkillContent) // canonical bytes — current

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil", err)
	}
	if strings.Contains(stdout.String(), suggestSkillStale) {
		t.Errorf("a current placement must not WARN, got:\n%s", stdout.String())
	}
}

func TestDoctor_AbsentAgentSkillOK(t *testing.T) {
	// agent-setup is opt-in: no placement → no check, no nag (the existing all-OK
	// tests also cover this implicitly; this pins the intent explicitly).
	installFakeRunner(t, doctorFake(nil))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil", err)
	}
	if strings.Contains(stdout.String(), suggestSkillStale) {
		t.Errorf("no placement must not WARN, got:\n%s", stdout.String())
	}
}

// --- rk-desktop delegated evaluation (change t26g) ---------------------------

func TestDoctor_RkDesktopOK(t *testing.T) {
	// rk-desktop installed per its probe → OK row, no trust/wiring check
	// (shell_init:false), version from the Installed: line.
	installFakeRunner(t, doctorFake(nil))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v, want nil", err)
	}
	out := stdout.String()
	if !lineHas(out, "rk-desktop", markerOK) {
		t.Errorf("rk-desktop line not OK:\n%s", out)
	}
}

func TestDoctor_RkDesktopMissingFailsWithDelegatedHint(t *testing.T) {
	// rk-desktop absent → FAIL with the DELEGATED install hint (`rk desktop
	// install`), never a `brew install` suggestion (no formula), and never a
	// trust WARN.
	installFakeRunner(t, doctorFake(map[string]doctorVersionState{"rk-desktop": dvMissing}))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent (rk-desktop FAIL)", err)
	}
	out := stdout.String()
	if !lineHas(out, "rk-desktop", markerFail) {
		t.Errorf("rk-desktop line not FAIL:\n%s", out)
	}
	if !strings.Contains(out, "rk desktop install") {
		t.Errorf("missing the delegated install hint for rk-desktop:\n%s", out)
	}
	if strings.Contains(out, "brew install") && lineHas(out, "rk-desktop", "brew install") {
		t.Errorf("rk-desktop must never carry a brew install suggestion:\n%s", out)
	}
}

func TestDoctor_RkDesktopNoTrustCheck(t *testing.T) {
	// Trust available, NOTHING trusted → every installed brew tool WARNs, but the
	// delegated rk-desktop (no formula) stays OK — the trust sub-check must not
	// apply to it.
	installFakeRunner(t, doctorFakeTrust(nil, trustState{available: true}))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	_ = runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
	out := stdout.String()
	if !lineHas(out, "rk-desktop", markerOK) {
		t.Errorf("rk-desktop must stay OK when untrusted (no formula):\n%s", out)
	}
	if lineHas(out, "rk-desktop", markerWarn) {
		t.Errorf("rk-desktop must never WARN on trust:\n%s", out)
	}
}

func TestDoctor_RkDesktopJSONFields(t *testing.T) {
	// --json: rk-desktop's object reports shell_init:false, wired:false, and its
	// probe-derived version.
	installFakeRunner(t, doctorFake(nil))
	dir := writeWiredRC(t)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor --json err = %v, want nil", err)
	}
	var results []doctorResult
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	r, ok := resultByTool(results)["rk-desktop"]
	if !ok {
		t.Fatalf("no rk-desktop object in:\n%s", stdout.String())
	}
	if r.Status != markerOK || r.ShellInit || r.Wired || !r.OnPath || !r.VersionOK {
		t.Errorf("rk-desktop object = %+v, want OK/shell_init:false/wired:false/on_path/version_ok", r)
	}
	if r.Version == "" {
		t.Errorf("rk-desktop object carries no version: %+v", r)
	}
}

func TestDoctor_DirectManagedSkipsBrewTrustWarn(t *testing.T) {
	// Direct-managed tools under SHLL_HOME never trigger brew-trust WARN even
	// when brew trust is available and nothing is trusted.
	dir := writeWiredRC(t)
	home := filepath.Join(dir, "shll-home")
	wtTool, _ := rosterTool("wt")
	seedDirectInstall(t, home, "wt", "0.5.0", map[string]string{"wt": "wt"}, wtTool.releaseSpec().Symlinks)

	f := doctorFakeTrust(nil, trustState{available: true, tapTrusted: false})
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
		t.Fatalf("runDoctor err = %v", err)
	}
	if lineHas(stdout.String(), "wt", markerWarn) {
		t.Errorf("direct-managed wt must not WARN on brew trust:\n%s", stdout.String())
	}
}

func TestDoctor_TmuxRow_SystemManagedAndBelowFloor(t *testing.T) {
	t.Run("system tmux 3.8a without features OK in text and JSON", func(t *testing.T) {
		dir := writeWiredRC(t)
		installFakeRunner(t, doctorFake(nil))

		var stdout, stderr bytes.Buffer
		if err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr); err != nil {
			t.Fatalf("runDoctor json err = %v", err)
		}
		if strings.Contains(stdout.String(), `"hexokit_features"`) {
			t.Errorf("JSON must omit hexokit_features when empty:\n%s", stdout.String())
		}
		var results []doctorResult
		if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
			t.Fatal(err)
		}
		tm := resultByTool(results)["tmux"]
		if tm.Status != markerOK || tm.Version != "3.8a" || tm.Source != releases.TmuxSourceSystem || len(tm.HexokitFeatures) != 0 {
			t.Errorf("tmux json = %+v, want OK / 3.8a / system / nil features", tm)
		}

		stdout.Reset()
		stderr.Reset()
		if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
			t.Fatalf("runDoctor text err = %v", err)
		}
		if !lineHas(stdout.String(), "tmux", "system") || strings.Contains(stdout.String(), "hexokit_features") {
			t.Errorf("expected plain 'system' without hexokit_features in text:\n%s", stdout.String())
		}
	})

	t.Run("shll-managed tmux 3.8a-hk1 with hexokit_features takes precedence over system tmux", func(t *testing.T) {
		dir := writeWiredRC(t) // sets system /usr/bin/tmux on PATH
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "tmux", "3.8a-hk1", map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		managedBin := filepath.Join(releases.BinDir(home), "tmux")

		base := doctorFake(nil)
		inner := base.respond
		base.respond = func(req proc.Request) proc.Result {
			if req.Name == managedBin && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux 3.8a-hk1\n")}
			}
			if req.Name == managedBin && len(req.Args) >= 2 && req.Args[0] == "-S" {
				return proc.Result{Stdout: []byte("option-notify,no-target,no-pty\n")}
			}
			return inner(req)
		}
		installFakeRunner(t, base)

		var stdout, stderr bytes.Buffer
		if err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr); err != nil {
			t.Fatalf("runDoctor json err = %v", err)
		}
		var results []doctorResult
		if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
			t.Fatal(err)
		}
		tm := resultByTool(results)["tmux"]
		wantFeatures := []string{"option-notify", "no-target", "no-pty"}
		if tm.Status != markerOK || tm.Version != "3.8a-hk1" || tm.Source != releases.TmuxSourceManaged || strings.Join(tm.HexokitFeatures, ",") != strings.Join(wantFeatures, ",") {
			t.Errorf("tmux json = %+v, want OK / 3.8a-hk1 / shll-managed / %v", tm, wantFeatures)
		}

		stdout.Reset()
		stderr.Reset()
		if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
			t.Fatalf("runDoctor text err = %v", err)
		}
		wantDetail := "shll-managed (hexokit_features: option-notify,no-target,no-pty)"
		if !lineHas(stdout.String(), "tmux", wantDetail) {
			t.Errorf("expected %q on tmux line:\n%s", wantDetail, stdout.String())
		}
	})

	t.Run("system tmux 3.3a below floor FAILs", func(t *testing.T) {
		dir := writeWiredRC(t)
		f := doctorFake(nil)
		base := f.respond
		f.respond = func(req proc.Request) proc.Result {
			if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux 3.3a\n")}
			}
			return base(req)
		}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		err := runDoctor(context.Background(), true, rcEnv(dir), &stdout, &stderr)
		if !errors.Is(err, errSilent) {
			t.Fatalf("err = %v, want errSilent (tmux < 3.8 FAILs)", err)
		}
		var results []doctorResult
		if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
			t.Fatal(err)
		}
		tm := resultByTool(results)["tmux"]
		if tm.Status != markerFail || tm.Version != "3.3a" || !strings.Contains(tm.Suggestion, "below 3.8") {
			t.Errorf("tmux json = %+v, want FAIL / 3.3a / below 3.8 hint", tm)
		}
	})

	t.Run("missing tmux FAILs", func(t *testing.T) {
		dir := writeWiredRC(t)
		installTmuxPathFake(t, "")
		installFakeRunner(t, doctorFake(nil))

		var stdout, stderr bytes.Buffer
		err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr)
		if !errors.Is(err, errSilent) {
			t.Fatalf("err = %v, want errSilent (missing tmux FAILs)", err)
		}
		if !lineHas(stdout.String(), "tmux", markerFail) || !lineHas(stdout.String(), "tmux", suggestMissing) {
			t.Errorf("expected tmux FAIL with install suggestion:\n%s", stdout.String())
		}
	})
}

func TestDoctor_PreMigrationEvalOnlyBlockWarnsNotWired(t *testing.T) {
	cases := []struct {
		name      string
		rcContent string
	}{
		{
			name:      "pre-migration eval-only new sentinel",
			rcContent: "export FOO=bar\n# >>> shll >>>\neval \"$(shll shell-init zsh)\"\n# <<< shll <<<\n",
		},
		{
			name:      "pre-S2 verbose _rk_shims block",
			rcContent: "export FOO=bar\n" + tVerboseBlockZsh,
		},
		{
			name:      "legacy sentinel eval-only",
			rcContent: "export FOO=bar\n" + tLegacyBlockZsh,
		},
		{
			name:      "bare unmanaged eval line",
			rcContent: "export FOO=bar\neval \"$(shll shell-init zsh)\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte(tc.rcContent), 0o644); err != nil {
				t.Fatalf("write .zshrc: %v", err)
			}
			fact := resolveWiringFact(rcEnv(dir))
			if fact.wired {
				t.Fatalf("expected wired=false for %s, got %+v", tc.name, fact)
			}
			if !fact.outdatedWiring {
				t.Fatalf("expected outdatedWiring=true for %s, got %+v", tc.name, fact)
			}

			installFakeRunner(t, doctorFake(nil))
			var stdout, stderr bytes.Buffer
			if err := runDoctor(context.Background(), false, rcEnv(dir), &stdout, &stderr); err != nil {
				t.Fatalf("runDoctor err = %v", err)
			}
			if !lineHas(stdout.String(), "hexokit", markerWarn) || !strings.Contains(stdout.String(), suggestNotWired) {
				t.Errorf("expected hexokit WARN with not-wired suggestion for %s:\n%s", tc.name, stdout.String())
			}
		})
	}
}
