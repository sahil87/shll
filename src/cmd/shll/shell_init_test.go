package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
)

// shellInitFakeBuilder constructs a fakeRunner that simulates per-tool installation
// state and shell-init outputs.
//
// installedFormulas selects which roster formulas are "installed" — for a tool
// whose formula is absent from this map, the fake returns proc.ErrNotFound from
// its `<tool> shell-init <shell>` invocation, mirroring real exec.LookPath
// behavior when the binary is missing from PATH. For installed tools, outputs
// supplies the canned stdout (missing entries default to empty stdout success).
func shellInitFake(installedFormulas map[string]bool, outputs map[string]string, errors map[string]error) *fakeRunner {
	// Map binary name → formula so the fake can resolve "is this tool's binary
	// on the simulated PATH?" from the Roster.
	formulaByName := map[string]string{}
	for _, t := range Roster {
		formulaByName[t.Name] = t.Formula
	}
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		// Simulate ErrNotFound for tools whose formula isn't installed.
		if formula, ok := formulaByName[req.Name]; ok && !installedFormulas[formula] {
			return proc.Result{Err: proc.ErrNotFound}
		}
		key := strings.Join(append([]string{req.Name}, req.Args...), " ")
		if e, ok := errors[key]; ok {
			return proc.Result{Err: e}
		}
		if out, ok := outputs[key]; ok {
			return proc.Result{Stdout: []byte(out)}
		}
		return proc.Result{}
	}}
}

// stdErr is a tiny helper for "any non-nil error" cases.
func stdErr(msg string) error { return errors.New(msg) }

func TestShellInit_ZshAllIntegratorsInstalled(t *testing.T) {
	f := shellInitFake(
		map[string]bool{
			formulaPrefix + "hexokit": true,
			formulaPrefix + "tu":      true,
			formulaPrefix + "hop":     true,
			formulaPrefix + "wt":      true,
		},
		map[string]string{
			"hexokit shell-init zsh": "## hexokit init\nexport HK=1\n",
			"tu shell-init zsh":      "## tu init\nexport TU=1\n",
			"hop shell-init zsh":     "## hop init\nexport HOP=1\n",
			"wt shell-init zsh":      "## wt init\nexport WT=1\n",
		},
		nil,
	)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runShellInit(context.Background(), "zsh", &stdout, &stderr); err != nil {
		t.Fatalf("runShellInit err = %v", err)
	}
	// shll's PATH snippet precedes the roster blocks in deterministic order.
	want := "# ── shll ──\n" + shllPathInitBlock() +
		"# ── hexokit ──\n## hexokit init\nexport HK=1\n" +
		"# ── wt ──\n## wt init\nexport WT=1\n" +
		"# ── tu ──\n## tu init\nexport TU=1\n" +
		"# ── hop ──\n## hop init\nexport HOP=1\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr should be empty, got %q", stderr.String())
	}
}

func TestShellInit_OnlyTuInstalled(t *testing.T) {
	f := shellInitFake(
		map[string]bool{formulaPrefix + "tu": true}, // hop, wt missing
		map[string]string{"tu shell-init zsh": "## tu only\n"},
		nil,
	)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runShellInit(context.Background(), "zsh", &stdout, &stderr); err != nil {
		t.Fatalf("runShellInit err = %v", err)
	}
	if got, want := stdout.String(), "# ── shll ──\n"+shllPathInitBlock()+"# ── tu ──\n## tu only\n"; got != want {
		t.Fatalf("stdout = %q, want %q (shll PATH + tu, with separator)", got, want)
	}
	// Uninstalled tools (hop, wt) get NO separator — the separator is emitted
	// only for tools whose output reaches stdout (installed + non-erroring).
	if strings.Contains(stdout.String(), "# ── hop ──") || strings.Contains(stdout.String(), "# ── wt ──") {
		t.Fatalf("stdout = %q, must NOT contain separators for uninstalled hop/wt", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr should be empty for missing hop and wt, got %q", stderr.String())
	}
}

func TestShellInit_OnlyHopInstalled(t *testing.T) {
	f := shellInitFake(
		map[string]bool{formulaPrefix + "hop": true}, // tu, wt missing
		map[string]string{"hop shell-init bash": "## hop bash\n"},
		nil,
	)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runShellInit(context.Background(), "bash", &stdout, &stderr); err != nil {
		t.Fatalf("runShellInit err = %v", err)
	}
	if got, want := stdout.String(), "# ── shll ──\n"+shllPathInitBlock()+"# ── hop ──\n## hop bash\n"; got != want {
		t.Fatalf("stdout = %q, want %q (shll PATH + hop, with separator)", got, want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr should be empty for missing tu and wt, got %q", stderr.String())
	}
}

func TestShellInit_OnlyWtInstalled(t *testing.T) {
	f := shellInitFake(
		map[string]bool{formulaPrefix + "wt": true}, // tu, hop missing
		map[string]string{"wt shell-init zsh": "## wt only\n"},
		nil,
	)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runShellInit(context.Background(), "zsh", &stdout, &stderr); err != nil {
		t.Fatalf("runShellInit err = %v", err)
	}
	if got, want := stdout.String(), "# ── shll ──\n"+shllPathInitBlock()+"# ── wt ──\n## wt only\n"; got != want {
		t.Fatalf("stdout = %q, want %q (shll PATH + wt, with separator)", got, want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr should be empty for missing tu and hop, got %q", stderr.String())
	}
}

// TestShellInit_OnlyHexokitCompletionOnly covers an hexokit older than v3.24.6:
// its `shell-init` prints completion only (no tmux guard shim re-assert). That
// output must be composed verbatim like any integrator's — harmless, exit 0.
func TestShellInit_OnlyHexokitCompletionOnly(t *testing.T) {
	completionOnly := "# hexokit(1) zsh completion\ncompdef _hexokit hexokit\ncompdef _hexokit rk\n"
	f := shellInitFake(
		map[string]bool{formulaPrefix + "hexokit": true}, // wt, tu, hop missing
		map[string]string{"hexokit shell-init zsh": completionOnly},
		nil,
	)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runShellInit(context.Background(), "zsh", &stdout, &stderr); err != nil {
		t.Fatalf("runShellInit err = %v", err)
	}
	if got, want := stdout.String(), "# ── shll ──\n"+shllPathInitBlock()+"# ── hexokit ──\n"+completionOnly; got != want {
		t.Fatalf("stdout = %q, want %q (shll PATH + hexokit, with separator)", got, want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr should be empty, got %q", stderr.String())
	}
}

// TestShellInit_HexokitFailureDropped asserts a failing `hexokit shell-init`
// (first in roster order) contributes no bytes and no separator, reports on
// stderr only, and does not stop the later integrators from composing.
func TestShellInit_HexokitFailureDropped(t *testing.T) {
	f := shellInitFake(
		map[string]bool{
			formulaPrefix + "hexokit": true,
			formulaPrefix + "wt":      true,
		},
		map[string]string{"wt shell-init zsh": "WT\n"},
		map[string]error{"hexokit shell-init zsh": stdErr("boom")},
	)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runShellInit(context.Background(), "zsh", &stdout, &stderr)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent", err)
	}
	if got, want := stdout.String(), "# ── shll ──\n"+shllPathInitBlock()+"# ── wt ──\nWT\n"; got != want {
		t.Fatalf("stdout = %q, want %q (hexokit's failure must not reach stdout)", got, want)
	}
	if !strings.Contains(stderr.String(), "shll shell-init: hexokit:") {
		t.Fatalf("stderr = %q, want a hexokit diagnostic line", stderr.String())
	}
}

func TestShellInit_NoIntegratingToolsInstalled(t *testing.T) {
	f := shellInitFake(map[string]bool{}, nil, nil)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runShellInit(context.Background(), "zsh", &stdout, &stderr); err != nil {
		t.Fatalf("runShellInit err = %v", err)
	}
	want := "# ── shll ──\n" + shllPathInitBlock()
	if stdout.String() != want {
		t.Fatalf("stdout = %q, want %q (shll PATH block only)", stdout.String(), want)
	}
}

func TestShellInit_PathOrderingAndIdempotencyInRealShells(t *testing.T) {
	f := shellInitFake(map[string]bool{}, nil, nil)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runShellInit(context.Background(), "bash", &stdout, &stderr); err != nil {
		t.Fatalf("runShellInit err = %v", err)
	}
	snippet := stdout.String()

	for _, shellBin := range []string{"bash", "zsh"} {
		if _, err := exec.LookPath(shellBin); err != nil {
			continue
		}
		t.Run(shellBin, func(t *testing.T) {
			// Double eval with rk/shims already on PATH: shll/bin is prepended
			// idempotently (appears exactly once) with zero _rk_shims surgery.
			script := "export HOME=/tmp/u XDG_DATA_HOME=/tmp/u/.local/share SHLL_HOME=''\n" +
				"export PATH=/tmp/u/.local/share/rk/shims:/usr/bin:/bin\n" +
				snippet + "\n" + snippet + "\n" +
				`printf '%s' "$PATH"`
			cmd := exec.Command(shellBin, "-c", script)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s eval failed: %v\n%s", shellBin, err, out)
			}
			want := "/tmp/u/.local/share/shll/bin:/tmp/u/.local/share/rk/shims:/usr/bin:/bin"
			if string(out) != want {
				t.Errorf("%s PATH = %q, want %q", shellBin, string(out), want)
			}
		})

		t.Run(shellBin+"/moves-ahead-of-brew", func(t *testing.T) {
			// Simulates ~/.zshenv adding shll/bin first, then brew shellenv
			// prepending /home/linuxbrew/.linuxbrew/bin ahead of it before
			// ~/.zshrc evals `shll shell-init`. shll/bin must move back to front
			// and deduplicate cleanly.
			script := "export HOME=/tmp/u XDG_DATA_HOME=/tmp/u/.local/share SHLL_HOME=''\n" +
				"export PATH=/home/linuxbrew/.linuxbrew/bin:/tmp/u/.local/share/shll/bin:/usr/bin:/tmp/u/.local/share/shll/bin:/bin\n" +
				snippet + "\n" + snippet + "\n" +
				`printf '%s' "$PATH"`
			cmd := exec.Command(shellBin, "-c", script)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s eval failed: %v\n%s", shellBin, err, out)
			}
			want := "/tmp/u/.local/share/shll/bin:/home/linuxbrew/.linuxbrew/bin:/usr/bin:/bin"
			if string(out) != want {
				t.Errorf("%s PATH = %q, want %q", shellBin, string(out), want)
			}
		})

		t.Run(shellBin+"/empty-path", func(t *testing.T) {
			script := "export HOME=/tmp/u XDG_DATA_HOME=/tmp/u/.local/share SHLL_HOME='' PATH=''\n" +
				snippet + "\n" +
				`printf '%s' "$PATH"`
			cmd := exec.Command(shellBin, "-c", script)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s eval failed: %v\n%s", shellBin, err, out)
			}
			want := "/tmp/u/.local/share/shll/bin"
			if string(out) != want {
				t.Errorf("%s PATH = %q, want %q", shellBin, string(out), want)
			}
		})
	}
}

func TestShellInit_DeterministicOrder(t *testing.T) {
	f := shellInitFake(
		map[string]bool{
			formulaPrefix + "hexokit": true,
			formulaPrefix + "tu":      true,
			formulaPrefix + "hop":     true,
			formulaPrefix + "wt":      true,
		},
		map[string]string{
			"hexokit shell-init zsh": "HK\n",
			"tu shell-init zsh":      "TU\n",
			"hop shell-init zsh":     "HOP\n",
			"wt shell-init zsh":      "WT\n",
		},
		nil,
	)
	installFakeRunner(t, f)

	var a, b bytes.Buffer
	for _, dst := range []*bytes.Buffer{&a, &b} {
		if err := runShellInit(context.Background(), "zsh", dst, &bytes.Buffer{}); err != nil {
			t.Fatalf("runShellInit err = %v", err)
		}
	}
	if a.String() != b.String() {
		t.Fatalf("non-deterministic output: %q vs %q", a.String(), b.String())
	}
	want := "# ── shll ──\n" + shllPathInitBlock() +
		"# ── hexokit ──\nHK\n# ── wt ──\nWT\n# ── tu ──\nTU\n# ── hop ──\nHOP\n"
	if a.String() != want {
		t.Fatalf("order = %q, want %q (HK then WT then TU then HOP in roster order, each separator-prefixed)", a.String(), want)
	}
}

func TestShellInit_UnsupportedShell(t *testing.T) {
	cmd := newShellInitCmd()
	cmd.SetArgs([]string{"fish"})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for fish shell")
	}
	var withCode *errExitCode
	if !errors.As(err, &withCode) || withCode.code != 2 {
		t.Fatalf("err = %v, want errExitCode{code:2}", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout must be empty (eval-safe), got %q", stdout.String())
	}
	if !strings.Contains(withCode.msg, "unsupported shell") {
		t.Fatalf("error msg = %q, want to mention unsupported shell", withCode.msg)
	}
}

func TestShellInit_MissingShellArg(t *testing.T) {
	cmd := newShellInitCmd()
	cmd.SetArgs([]string{})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for missing shell arg")
	}
	var withCode *errExitCode
	if !errors.As(err, &withCode) || withCode.code != 2 {
		t.Fatalf("err = %v, want errExitCode{code:2}", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout must be empty (eval-safe), got %q", stdout.String())
	}
}

func TestShellInit_SubToolFailure(t *testing.T) {
	// All three integrators installed; hop (the last one in roster order) fails.
	// Asserts eval-safety: the surviving integrators wt and tu (both before hop)
	// reach the user, while hop's bytes do not.
	f := shellInitFake(
		map[string]bool{
			formulaPrefix + "tu":  true,
			formulaPrefix + "hop": true,
			formulaPrefix + "wt":  true,
		},
		map[string]string{
			"tu shell-init zsh": "TU\n",
			"wt shell-init zsh": "WT\n",
		},
		map[string]error{"hop shell-init zsh": stdErr("boom")},
	)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runShellInit(context.Background(), "zsh", &stdout, &stderr)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent", err)
	}
	// stdout must be eval-safe — wt and tu (each with separator) reach stdout,
	// while hop (last in roster order) contributes NO bytes and NO `# ── hop ──`
	// separator (the separator is emitted only on the success-write path).
	want := "# ── shll ──\n" + shllPathInitBlock() +
		"# ── wt ──\nWT\n# ── tu ──\nTU\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q, want %q (hop's failure must not pollute stdout or get a separator; tu and wt still contribute)", stdout.String(), want)
	}
	if strings.Contains(stdout.String(), "# ── hop ──") {
		t.Fatalf("stdout = %q, must NOT contain a separator for the erroring hop", stdout.String())
	}
	if !strings.Contains(stderr.String(), "hop") {
		t.Fatalf("stderr should mention hop failure, got %q", stderr.String())
	}
}

func TestShellInit_ReassertPathNoRkShimsSurgery(t *testing.T) {
	f := shellInitFake(nil, nil, nil)
	installFakeRunner(t, f)

	for _, shell := range supportedShells {
		var stdout, stderr bytes.Buffer
		if err := runShellInit(context.Background(), shell, &stdout, &stderr); err != nil {
			t.Fatalf("runShellInit(%q) err = %v", shell, err)
		}
		got := stdout.String()
		want := "# ── shll ──\n" + shllPathReassertBlock
		if got != want {
			t.Fatalf("runShellInit(%q) stdout = %q, want %q", shell, got, want)
		}
		if strings.Contains(got, "_rk_shims") {
			t.Fatalf("runShellInit(%q) must not emit _rk_shims PATH surgery: %q", shell, got)
		}
	}
}
