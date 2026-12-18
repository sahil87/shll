package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
)

// skillGlossaryFake builds a fake where the named formulas report installed via the
// PATH probe (`<tool> --version` succeeds); every other tool's --version returns
// ErrNotFound (not on PATH). The bare glossary uses toolInstalled (→ `--version`),
// never brew — so this fake also fails any `brew` call, pinning the no-brew contract.
func skillGlossaryFake(installed map[string]bool) *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary {
			// The glossary must never shell out to brew — surface a loud failure if it does.
			return proc.Result{Err: errors.New("brew must not be invoked by shll skill")}
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			if installed[req.Name] {
				return proc.Result{Stdout: []byte(req.Name + " v1.0.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
}

// --- Bare glossary (T012 / R1, R2) -------------------------------------------

func TestSkill_Glossary_InstalledOnlyShllFirst(t *testing.T) {
	// wt and hop installed; the other four not on PATH.
	f := skillGlossaryFake(map[string]bool{"wt": true, "hop": true})
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, nil); err != nil {
		t.Fatalf("runSkill(bare) err = %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("glossary wrote to stderr: %q", stderr.String())
	}
	out := stdout.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	// Expect: shll row, wt row, hop row, blank line, hint line = 5 lines.
	if len(lines) != 5 {
		t.Fatalf("glossary line count = %d, want 5 (shll + 2 installed + blank + hint). output:\n%s", len(lines), out)
	}
	if !strings.HasPrefix(lines[0], shllSelf.Name) {
		t.Errorf("first row must be shll, got %q", lines[0])
	}
	if !strings.Contains(lines[0], shllSelf.Description) {
		t.Errorf("shll row must carry its description, got %q", lines[0])
	}
	// Roster order assertion below is index-paired to the live Roster.
	if !strings.HasPrefix(lines[1], "wt") || !strings.HasPrefix(lines[2], "hop") {
		t.Errorf("installed rows must be wt then hop (roster order), got %q, %q", lines[1], lines[2])
	}
	// Uninstalled tools are omitted.
	for _, absent := range []string{"idea", "tu", "hexokit", "fab-kit"} {
		if strings.Contains(out, "\n"+absent+" ") || strings.HasPrefix(out, absent+" ") {
			t.Errorf("uninstalled tool %q must be omitted from the glossary, got:\n%s", absent, out)
		}
	}
	// Trailing hint teaches the second step.
	if !strings.Contains(out, skillHintLine) {
		t.Errorf("glossary must end with the hint %q, got:\n%s", skillHintLine, out)
	}
	// No bundle contents (a bundle would contain the H1 "# shll skill").
	if strings.Contains(out, "# shll skill") {
		t.Errorf("bare glossary must NOT concatenate bundles, got:\n%s", out)
	}
}

func TestSkill_Glossary_NoBrewCalls(t *testing.T) {
	f := skillGlossaryFake(map[string]bool{"wt": true})
	installFakeRunner(t, f)
	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, nil); err != nil {
		t.Fatalf("runSkill(bare) err = %v", err)
	}
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			t.Errorf("glossary must make NO brew calls, but recorded %+v", c)
		}
	}
}

func TestSkill_Glossary_AlwaysShowsShll(t *testing.T) {
	// No roster tool installed → only the shll row + hint survive.
	f := skillGlossaryFake(map[string]bool{})
	installFakeRunner(t, f)
	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, nil); err != nil {
		t.Fatalf("runSkill(bare) err = %v", err)
	}
	out := stdout.String()
	if !strings.HasPrefix(out, shllSelf.Name) {
		t.Errorf("glossary must always lead with the shll row even when nothing else is installed, got:\n%s", out)
	}
	if !strings.Contains(out, skillHintLine) {
		t.Errorf("glossary must always print the hint, got:\n%s", out)
	}
}

// --- Per-tool passthrough (T012 / R3, R4, R5, R6) ----------------------------

func TestSkill_Passthrough_ByteIdentical(t *testing.T) {
	bundle := "# hop skill\n\nWhen to use hop …\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hop" && len(req.Args) == 1 && req.Args[0] == skillSubcommand {
			return proc.Result{Stdout: []byte(bundle), ExitCode: 0}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"hop"}); err != nil {
		t.Fatalf("runSkill(hop) err = %v", err)
	}
	if stdout.String() != bundle {
		t.Errorf("stdout = %q, want byte-identical %q", stdout.String(), bundle)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr must be empty on success, got %q", stderr.String())
	}
	// The invocation must be `hop skill`, via the capture-all transport.
	var found bool
	for _, c := range f.recordedCalls() {
		if c.Name == "hop" && len(c.Args) == 1 && c.Args[0] == skillSubcommand {
			found = true
			if c.Transport != proc.TransportCaptureAll {
				t.Errorf("passthrough transport = %v, want TransportCaptureAll", c.Transport)
			}
		}
	}
	if !found {
		t.Errorf("expected a `hop skill` invocation, calls: %+v", f.recordedCalls())
	}
}

// TestSkill_Passthrough_Gig pins gig's registration (change bs53): `shll skill
// gig` is a valid name and passes `gig skill`'s bundle through byte-identically.
func TestSkill_Passthrough_Gig(t *testing.T) {
	bundle := "# gig skill bundle\n\nWhich agent CLI plays a role …\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "gig" && len(req.Args) == 1 && req.Args[0] == skillSubcommand {
			return proc.Result{Stdout: []byte(bundle), ExitCode: 0}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"gig"}); err != nil {
		t.Fatalf("runSkill(gig) err = %v; stderr=%q", err, stderr.String())
	}
	if stdout.String() != bundle {
		t.Errorf("stdout = %q, want byte-identical %q", stdout.String(), bundle)
	}
}

func TestSkill_Passthrough_RkAliasResolvesToHexokit(t *testing.T) {
	bundle := "# hexokit skill\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 1 && req.Args[0] == skillSubcommand {
			return proc.Result{Stdout: []byte(bundle), ExitCode: 0}
		}
		// The alias must NOT invoke a literal `rk skill`.
		if req.Name == "rk" {
			t.Errorf("rk alias must resolve to hexokit, not invoke `rk`: %+v", req)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"rk"}); err != nil {
		t.Fatalf("runSkill(rk) err = %v", err)
	}
	if stdout.String() != bundle {
		t.Errorf("stdout = %q, want hexokit's bundle %q", stdout.String(), bundle)
	}
}

func TestSkill_UnknownName_UsageExit2(t *testing.T) {
	f := &fakeRunner{}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"wombat"})
	var ec *errExitCode
	if !errors.As(err, &ec) {
		t.Fatalf("unknown name err = %v, want *errExitCode", err)
	}
	if ec.code != usageExitCode {
		t.Errorf("exit code = %d, want %d (usage)", ec.code, usageExitCode)
	}
	if !strings.Contains(ec.msg, "wombat") {
		t.Errorf("diagnostic must name the offending input, got %q", ec.msg)
	}
	// The diagnostic must list the valid tools so an agent can recover.
	for _, name := range []string{"shll", "wt", "hop", "fab-kit"} {
		if !strings.Contains(ec.msg, name) {
			t.Errorf("diagnostic must list valid target %q, got %q", name, ec.msg)
		}
	}
	if stdout.Len() != 0 {
		t.Errorf("unknown name must write nothing to stdout, got %q", stdout.String())
	}
	// No subprocess should have been attempted for an unknown name.
	if len(f.recordedCalls()) != 0 {
		t.Errorf("unknown name must make no subprocess call, got %+v", f.recordedCalls())
	}
}

func TestSkill_NotInstalled_OneLineNoticeExit1(t *testing.T) {
	// `idea skill` → ErrNotFound (not on PATH).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "idea" {
			return proc.Result{ExitCode: -1, Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"idea"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("not-installed err = %v, want errSilent (exit 1)", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("not-installed must write nothing to stdout, got %q", stdout.String())
	}
	diag := stderr.String()
	if !strings.Contains(diag, "idea is not installed — run 'shll install'") {
		t.Errorf("stderr should be a one-line not-installed notice, got %q", diag)
	}
	if strings.Count(strings.TrimRight(diag, "\n"), "\n") != 0 {
		t.Errorf("notice must be exactly one line, got %q", diag)
	}
}

func TestSkill_Unsupported_SuppressesChildStderrExit1(t *testing.T) {
	// `wt skill` exits non-zero (version predates the subcommand) and writes its own
	// error to stderr. shll must emit ONE notice and NOT leak the child's stderr.
	childErr := `Error: unknown command "skill" for "wt"` + "\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "wt" && len(req.Args) == 1 && req.Args[0] == skillSubcommand {
			return proc.Result{Stderr: []byte(childErr), ExitCode: 1}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"wt"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("unsupported err = %v, want errSilent (exit 1)", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("unsupported must write nothing to stdout, got %q", stdout.String())
	}
	diag := stderr.String()
	if !strings.Contains(diag, "wt") || !strings.Contains(diag, "does not support 'skill'") {
		t.Errorf("stderr should be the one-line unsupported notice, got %q", diag)
	}
	// The softened wording: hedged (the version MAY predate skill — no bare
	// imperative), with the update suggestion scoped to the one tool (the doubled
	// tool-name arg lands in `shll update wt`).
	if !strings.Contains(diag, "may predate") {
		t.Errorf("notice must hedge (\"may predate\"), not assert updating as the fix, got %q", diag)
	}
	if !strings.Contains(diag, "'shll update wt'") {
		t.Errorf("notice must scope the update suggestion to the tool ('shll update wt'), got %q", diag)
	}
	// The child's own error text must NOT leak.
	if strings.Contains(diag, "unknown command") {
		t.Errorf("child's raw stderr must be suppressed, got %q", diag)
	}
	if strings.Count(strings.TrimRight(diag, "\n"), "\n") != 0 {
		t.Errorf("notice must be exactly one line, got %q", diag)
	}
}

// --- Roster Skill argv override (fab-kit → `fab skill`) ----------------------

// TestSkillArgv_DefaultAndOverride pins both resolver branches directly: a tool
// with no Skill override composes {Name, skillSubcommand}; fab-kit's roster entry
// carries the {"fab", "skill"} override (its `skill` lives on the `fab` router
// binary, not the `fab-kit` binary).
func TestSkillArgv_DefaultAndOverride(t *testing.T) {
	wt, ok := rosterTool("wt")
	if !ok {
		t.Fatalf("wt missing from Roster")
	}
	if got := skillArgv(wt); len(got) != 2 || got[0] != "wt" || got[1] != skillSubcommand {
		t.Errorf("skillArgv(wt) = %v, want [wt %s] (default branch)", got, skillSubcommand)
	}
	fk, ok := rosterTool("fab-kit")
	if !ok {
		t.Fatalf("fab-kit missing from Roster")
	}
	if got := skillArgv(fk); len(got) != 2 || got[0] != "fab" || got[1] != skillSubcommand {
		t.Errorf("skillArgv(fab-kit) = %v, want [fab %s] (roster override)", got, skillSubcommand)
	}
	// Defensive copy: mutating the returned argv must not write through to the
	// shared Roster entry's Skill slice (skillArgv copies on the override branch).
	got := skillArgv(fk)
	got[0] = "mutated"
	if fresh := skillArgv(fk); fresh[0] != "fab" {
		t.Errorf("skillArgv must return a defensive copy — roster Skill entry mutated to %v", fresh)
	}
}

func TestSkill_Passthrough_FabKitOverrideInvokesFabSkill(t *testing.T) {
	bundle := "# fab-kit skill\n\nWhen to reach for fab …\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "fab" && len(req.Args) == 1 && req.Args[0] == skillSubcommand {
			return proc.Result{Stdout: []byte(bundle), ExitCode: 0}
		}
		// The override must NOT invoke a literal `fab-kit skill` — fab-kit's
		// bundle lives on the `fab` router binary.
		if req.Name == "fab-kit" {
			t.Errorf("fab-kit's Skill override must invoke `fab`, not `fab-kit`: %+v", req)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"fab-kit"}); err != nil {
		t.Fatalf("runSkill(fab-kit) err = %v", err)
	}
	if stdout.String() != bundle {
		t.Errorf("stdout = %q, want byte-identical %q", stdout.String(), bundle)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr must be empty on success, got %q", stderr.String())
	}
	// The invocation must be exactly `fab skill`, via the capture-all transport.
	var found bool
	for _, c := range f.recordedCalls() {
		if c.Name == "fab" && len(c.Args) == 1 && c.Args[0] == skillSubcommand {
			found = true
			if c.Transport != proc.TransportCaptureAll {
				t.Errorf("override passthrough transport = %v, want TransportCaptureAll", c.Transport)
			}
		}
	}
	if !found {
		t.Errorf("expected a `fab skill` invocation, calls: %+v", f.recordedCalls())
	}
}

func TestSkillTopic_FabKitOverrideInvokesFabSkillTopic(t *testing.T) {
	page := "# fab skill: dispatch\n\nHow fab dispatch works …\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "fab" && len(req.Args) == 2 && req.Args[0] == skillSubcommand && req.Args[1] == "dispatch" {
			return proc.Result{Stdout: []byte(page), ExitCode: 0}
		}
		// The override must NOT invoke a literal `fab-kit skill dispatch`.
		if req.Name == "fab-kit" {
			t.Errorf("fab-kit's Skill override must invoke `fab`, not `fab-kit`: %+v", req)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"fab-kit", "dispatch"}); err != nil {
		t.Fatalf("runSkill(fab-kit dispatch) err = %v", err)
	}
	if stdout.String() != page {
		t.Errorf("stdout = %q, want byte-identical %q", stdout.String(), page)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr must be empty on success, got %q", stderr.String())
	}
	// The invocation must be exactly `fab skill dispatch`.
	var found bool
	for _, c := range f.recordedCalls() {
		if c.Name == "fab" && len(c.Args) == 2 && c.Args[0] == skillSubcommand && c.Args[1] == "dispatch" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a `fab skill dispatch` invocation, calls: %+v", f.recordedCalls())
	}
	// Appending the topic must not have aliased into the roster's Skill backing
	// array — fab-kit's entry stays exactly {"fab", "skill"}.
	fk, ok := rosterTool("fab-kit")
	if !ok {
		t.Fatalf("fab-kit missing from Roster")
	}
	if len(fk.Skill) != 2 || fk.Skill[0] != "fab" || fk.Skill[1] != skillSubcommand {
		t.Errorf("roster Skill slice mutated by the topic append: %v, want [fab %s]", fk.Skill, skillSubcommand)
	}
}

func TestSkill_ShllSelf_ByteIdenticalToEmbed(t *testing.T) {
	// `shll skill shll` serves the embedded bundle in-process — no subprocess.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		t.Errorf("shll skill shll must NOT spawn a subprocess (would recurse), got %+v", req)
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	want, err := skillFS.ReadFile(skillEmbedPath)
	if err != nil {
		t.Fatalf("read embedded bundle: %v", err)
	}
	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"shll"}); err != nil {
		t.Fatalf("runSkill(shll) err = %v", err)
	}
	if !bytes.Equal(stdout.Bytes(), want) {
		t.Errorf("shll skill shll stdout is not byte-identical to the embedded bundle (got %d bytes, want %d)", stdout.Len(), len(want))
	}
	if stderr.Len() != 0 {
		t.Errorf("shll skill shll stderr must be empty, got %q", stderr.String())
	}
}

// --- Topic passthrough (two-arg form: R1, R3, R4, R5, R6) --------------------

func TestSkillTopic_Passthrough_ByteIdentical(t *testing.T) {
	page := "# rk skill: display\n\nHow to drive the dashboard …\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 2 && req.Args[0] == skillSubcommand && req.Args[1] == "display" {
			return proc.Result{Stdout: []byte(page), ExitCode: 0}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"hexokit", "display"}); err != nil {
		t.Fatalf("runSkill(hexokit display) err = %v", err)
	}
	if stdout.String() != page {
		t.Errorf("stdout = %q, want byte-identical %q", stdout.String(), page)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr must be empty on success, got %q", stderr.String())
	}
	// The invocation must be `run-kit skill display`, via the capture-all transport.
	var found bool
	for _, c := range f.recordedCalls() {
		if c.Name == "hexokit" && len(c.Args) == 2 && c.Args[0] == skillSubcommand && c.Args[1] == "display" {
			found = true
			if c.Transport != proc.TransportCaptureAll {
				t.Errorf("topic passthrough transport = %v, want TransportCaptureAll", c.Transport)
			}
		}
	}
	if !found {
		t.Errorf("expected a `hexokit skill display` invocation, calls: %+v", f.recordedCalls())
	}
}

func TestSkillTopic_RkAliasResolvesToHexokit(t *testing.T) {
	page := "# hexokit skill: display\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 2 && req.Args[0] == skillSubcommand && req.Args[1] == "display" {
			return proc.Result{Stdout: []byte(page), ExitCode: 0}
		}
		// The alias must NOT invoke a literal `rk skill display`.
		if req.Name == "rk" {
			t.Errorf("rk alias must resolve to hexokit, not invoke `rk`: %+v", req)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"rk", "display"}); err != nil {
		t.Fatalf("runSkill(rk display) err = %v", err)
	}
	if stdout.String() != page {
		t.Errorf("stdout = %q, want hexokit's topic page %q", stdout.String(), page)
	}
}

func TestSkillTopic_UnknownTopic_PropagatesChildStderrAndExitCode(t *testing.T) {
	// The child (a real `<tool> skill <topic>`) rejects an unknown topic: it exits
	// non-zero and names the valid topics on stderr. shll must forward BOTH verbatim —
	// the child's stderr bytes and the child's own exit code (NOT flattened to 1).
	childErr := "unknown topic \"nope\" (valid: display, windows)\n"
	const childCode = 2
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 2 && req.Args[0] == skillSubcommand && req.Args[1] == "nope" {
			return proc.Result{Stderr: []byte(childErr), ExitCode: childCode}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"hexokit", "nope"})
	var ec *errExitCode
	if !errors.As(err, &ec) {
		t.Fatalf("unknown-topic err = %v, want *errExitCode carrying the child's code", err)
	}
	if ec.code != childCode {
		t.Errorf("exit code = %d, want the child's own code %d (mirrored, not flattened)", ec.code, childCode)
	}
	// The empty msg means translateExit writes nothing extra — the child's stderr is
	// the whole diagnostic. Assert the errExitCode carries no message.
	if ec.msg != "" {
		t.Errorf("errExitCode.msg = %q, want empty (child stderr is the only diagnostic)", ec.msg)
	}
	if stdout.Len() != 0 {
		t.Errorf("a failed topic must write nothing to stdout, got %q", stdout.String())
	}
	// The child's stderr bytes must reach shll's stderr VERBATIM (not suppressed, not rewrapped).
	if stderr.String() != childErr {
		t.Errorf("stderr = %q, want the child's bytes verbatim %q", stderr.String(), childErr)
	}
}

func TestSkillTopic_TimedOutOrKilled_CuratedNoticeExit1(t *testing.T) {
	// A `<tool> skill <topic>` child killed by the skillProbeTimeout deadline (or any
	// signal) surfaces from proc.RunCaptured as code -1 with nil err — Go's
	// *exec.ExitError.ExitCode() sentinel, NOT a real child exit code. shll must NOT
	// mirror -1 (that would wrap to process exit 255 with zero stderr); it must emit a
	// curated one-line operational notice and exit 1, never leaking the negative code.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 2 && req.Args[0] == skillSubcommand && req.Args[1] == "display" {
			return proc.Result{ExitCode: -1, Err: nil}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"hexokit", "display"})
	// Must be errSilent (exit 1), NOT an errExitCode carrying a negative code.
	if !errors.Is(err, errSilent) {
		t.Fatalf("timed-out/killed child err = %v, want errSilent (exit 1)", err)
	}
	var ec *errExitCode
	if errors.As(err, &ec) {
		t.Fatalf("timed-out/killed child must NOT return an errExitCode (would leak code %d), got %+v", ec.code, ec)
	}
	if stdout.Len() != 0 {
		t.Errorf("a killed topic child must write nothing to stdout, got %q", stdout.String())
	}
	diag := stderr.String()
	// The curated notice names the tool and the topic and does not leak "-1".
	if !strings.Contains(diag, "hexokit") || !strings.Contains(diag, "display") {
		t.Errorf("stderr should be the curated timeout notice naming tool+topic, got %q", diag)
	}
	if !strings.Contains(diag, "timed out") {
		t.Errorf("stderr should state the child timed out or was killed, got %q", diag)
	}
	if strings.Contains(diag, "-1") {
		t.Errorf("the negative sentinel code must not leak into the notice, got %q", diag)
	}
	if strings.Count(strings.TrimRight(diag, "\n"), "\n") != 0 {
		t.Errorf("notice must be exactly one line, got %q", diag)
	}
}

func TestSkillTopic_NotInstalled_OneLineNoticeExit1(t *testing.T) {
	// Topic form + tool not on PATH → the curated not-installed notice, exit 1.
	// Classification precedes propagation (there is no usable child exit code).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "idea" {
			return proc.Result{ExitCode: -1, Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"idea", "sometopic"})
	if !errors.Is(err, errSilent) {
		t.Fatalf("not-installed (topic form) err = %v, want errSilent (exit 1)", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("not-installed must write nothing to stdout, got %q", stdout.String())
	}
	diag := stderr.String()
	if !strings.Contains(diag, "idea is not installed — run 'shll install'") {
		t.Errorf("stderr should be the one-line not-installed notice, got %q", diag)
	}
	if strings.Count(strings.TrimRight(diag, "\n"), "\n") != 0 {
		t.Errorf("notice must be exactly one line, got %q", diag)
	}
}

func TestSkillTopic_UnknownTool_UsageExit2NoSubprocess(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		t.Errorf("an unknown tool name must not spawn a subprocess, got %+v", req)
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"wombat", "topic"})
	var ec *errExitCode
	if !errors.As(err, &ec) {
		t.Fatalf("unknown tool (topic form) err = %v, want *errExitCode", err)
	}
	if ec.code != usageExitCode {
		t.Errorf("exit code = %d, want %d (usage)", ec.code, usageExitCode)
	}
	if !strings.Contains(ec.msg, "wombat") {
		t.Errorf("diagnostic must name the offending tool, got %q", ec.msg)
	}
	if stdout.Len() != 0 {
		t.Errorf("unknown tool must write nothing to stdout, got %q", stdout.String())
	}
}

func TestSkillTopic_ShllSelf_NoTopicsUsageExit2NoSubprocess(t *testing.T) {
	// `shll skill shll <topic>` — shll ships no topics. Served in-process (a subprocess
	// self-invocation would recurse into the composer): one stderr line, usage exit 2.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		t.Errorf("shll skill shll <topic> must NOT spawn a subprocess, got %+v", req)
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"shll", "display"})
	var ec *errExitCode
	if !errors.As(err, &ec) {
		t.Fatalf("shll self topic err = %v, want *errExitCode", err)
	}
	if ec.code != usageExitCode {
		t.Errorf("exit code = %d, want %d (usage)", ec.code, usageExitCode)
	}
	if stdout.Len() != 0 {
		t.Errorf("shll self topic must write nothing to stdout, got %q", stdout.String())
	}
	diag := stderr.String()
	if !strings.Contains(diag, "no topic") {
		t.Errorf("stderr should state shll ships no topic pages, got %q", diag)
	}
	if !strings.Contains(diag, "display") {
		t.Errorf("stderr should name the requested topic, got %q", diag)
	}
	if strings.Count(strings.TrimRight(diag, "\n"), "\n") != 0 {
		t.Errorf("notice must be exactly one line, got %q", diag)
	}
}

func TestSkillTopic_ShllSelf_ReservedTopicsEmptyExit0NoSubprocess(t *testing.T) {
	// `shll skill shll topics` — the skill standard's reserved enumeration topic binds
	// every adopting tool. shll ships zero topic pages, so the answer is the empty list:
	// zero bytes on stdout, empty stderr, exit 0. Served in-process, no subprocess.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		t.Errorf("shll skill shll topics must NOT spawn a subprocess, got %+v", req)
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runSkill(context.Background(), &stdout, &stderr, []string{"shll", skillReservedTopic})
	if err != nil {
		t.Fatalf("shll skill shll topics err = %v, want nil (exit 0)", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("zero topic pages must print empty stdout (zero bytes), got %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr must be empty on success, got %q", stderr.String())
	}
}

func TestSkillCmd_LongHelpNamesReservedTopicsTopic(t *testing.T) {
	// The Long help teaches the reserved enumeration topic — the discoverability surface
	// a caller consults before pulling any bundle.
	long := newSkillCmd().Long
	if !strings.Contains(long, "shll skill <tool> topics") {
		t.Errorf("skill Long help must name the reserved `topics` enumeration form, got:\n%s", long)
	}
	if !strings.Contains(long, "shll skill shll topics") {
		t.Errorf("skill Long help must state shll's own `topics` behavior, got:\n%s", long)
	}
}

// TestSkill_ArgCount_ThreeArgsUsageExit2 drives the REAL cobra command: the arg-count
// contract shifts from >1 to >2, so `shll skill a b c` (three args) is a usage error.
func TestSkill_ArgCount_ThreeArgsUsageExit2(t *testing.T) {
	installFakeRunner(t, &fakeRunner{})

	cmd := newSkillCmd()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetArgs([]string{"a", "b", "c"})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("three args must be a usage error, got nil")
	}
	// cobra's MaximumNArgs(2) rejects 3 args with an "accepts at most 2 arg(s)" message —
	// classified as a usage error (exit 2) by translateExit's isUsageError prefix match.
	if !isUsageError(err) {
		t.Errorf("three-arg error %q must classify as a usage error (exit 2)", err)
	}
}

// --- Drift guard + budget (T014 / R7) ----------------------------------------

// TestSkillEmbedMatchesCanonical is the drift guard: the embedded shll bundle bytes
// MUST equal the canonical docs/site/skill.md. The test file lives at
// src/cmd/shll/, so the canonical source is three levels up. Mirrors
// TestStandardsEmbedMatchesCanonical — the same sync + drift-guard mechanism.
func TestSkillEmbedMatchesCanonical(t *testing.T) {
	embedded, err := skillFS.ReadFile(skillEmbedPath)
	if err != nil {
		t.Fatalf("read embedded bundle: %v", err)
	}
	canonicalPath := filepath.Join("..", "..", "..", "docs", "site", "skill.md")
	canonical, err := os.ReadFile(canonicalPath)
	if err != nil {
		t.Fatalf("read canonical %s: %v", canonicalPath, err)
	}
	if !bytes.Equal(embedded, canonical) {
		t.Errorf("embedded skill/skill.md has drifted from canonical docs/site/skill.md — run scripts/sync-standards.sh and commit the refreshed copy")
	}
}

const skillCoreLineBudget = 200

func TestSkillBundle_WithinLineBudget(t *testing.T) {
	// The skill standard caps the core bundle at ≤200 lines (principle №9).
	data, err := skillFS.ReadFile(skillEmbedPath)
	if err != nil {
		t.Fatalf("read embedded bundle: %v", err)
	}
	n := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++ // a final line with no trailing newline still counts
	}
	if n > skillCoreLineBudget {
		t.Errorf("skill bundle is %d lines, over the %d-line hard budget", n, skillCoreLineBudget)
	}
}

func TestSkill_Passthrough_RunKitAliasResolvesToHexokit(t *testing.T) {
	// The prior canonical name `run-kit` is a legacy alias of hexokit: `shll skill
	// run-kit tutorial` invokes `hexokit skill tutorial`, never a literal `run-kit`.
	page := "# hexokit skill: tutorial\n"
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 2 && req.Args[0] == skillSubcommand && req.Args[1] == "tutorial" {
			return proc.Result{Stdout: []byte(page), ExitCode: 0}
		}
		if req.Name == "run-kit" {
			t.Errorf("run-kit alias must resolve to hexokit, not invoke `run-kit`: %+v", req)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runSkill(context.Background(), &stdout, &stderr, []string{"run-kit", "tutorial"}); err != nil {
		t.Fatalf("runSkill(run-kit tutorial) err = %v", err)
	}
	if stdout.String() != page {
		t.Errorf("stdout = %q, want hexokit's topic page %q", stdout.String(), page)
	}
}
