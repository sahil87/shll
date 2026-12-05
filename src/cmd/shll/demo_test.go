package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	demoFixtureMain = `package main
import "fmt"
var version string
func main() { fmt.Printf("fixture shll (%s)\n", version) }
`
	demoCommandTimeout = 60 * time.Second
	demoResolveError   = "Could not resolve the Before commit. Check the base branch or pass a valid --before ref."
)

var demoScriptPath = filepath.Join("..", "..", "..", "scripts", "demo.sh")

type demoFixture struct {
	root, home, bin, scratch, outside string
	goCache, goModCache               string
}

// The fixture supplies its own Go module and Git history. It runs the real script.
func newDemoFixture(t *testing.T, commands string) demoFixture {
	t.Helper()
	f := demoFixture{
		root: t.TempDir(), home: t.TempDir(), bin: t.TempDir(),
		scratch: t.TempDir(), outside: t.TempDir(),
	}
	f.write(t, "scripts/demo.sh", readDemoFile(t, demoScriptPath))
	f.write(t, "src/go.mod", "module demo.example/fixture\n\ngo 1.22\n")
	f.write(t, "src/cmd/shll/main.go", demoFixtureMain)
	f.write(t, "docs/demos/x.demo", commands)
	f.git(t, "init", "-b", "main")

	// Keep the caller's Go caches, but omit fab and all real toolkit tools.
	goEnv := demoCommand(t, "go", "env", "GOCACHE", "GOMODCACHE")
	caches, err := goEnv.Output()
	if err != nil {
		t.Fatalf("go env: %v", err)
	}
	var ok bool
	f.goCache, f.goModCache, ok = strings.Cut(strings.TrimSuffix(string(caches), "\n"), "\n")
	if !ok {
		t.Fatalf("unexpected go env output: %q", caches)
	}
	for _, name := range []string{"bash", "cat", "chmod", "dirname", "env", "git", "go",
		"mkdir", "mktemp", "mv", "rm", "tail", "tr", "wc", "timeout", "gtimeout"} {
		path, err := exec.LookPath(name)
		if err != nil {
			if name == "timeout" || name == "gtimeout" {
				continue
			}
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(f.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func readDemoFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (f demoFixture) write(t *testing.T, path, body string) {
	t.Helper()
	path = filepath.Join(f.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func demoCommand(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), demoCommandTimeout)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd
}

func (f demoFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := demoCommand(t, "git", args...)
	cmd.Dir = f.root
	cmd.Env = []string{
		"HOME=" + f.home, "PATH=" + os.Getenv("PATH"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f demoFixture) commit(t *testing.T, label string) string {
	t.Helper()
	f.git(t, "add", "src")
	f.git(t, "-c", "user.name=Demo Test", "-c", "user.email=demo@example.com",
		"commit", "--no-gpg-sign", "-m", label)
	return f.git(t, "rev-parse", "--short", "HEAD")
}

type demoResult struct {
	stdout, stderr string
	exit           int
}

func (f demoFixture) run(t *testing.T, args ...string) demoResult {
	t.Helper()
	cmd := demoCommand(t, "bash", append([]string{filepath.Join(f.root, "scripts", "demo.sh")}, args...)...)
	cmd.Dir = f.outside
	cmd.Env = []string{
		"HOME=" + f.home, "PATH=" + f.bin, "TMPDIR=" + f.scratch,
		"GOCACHE=" + f.goCache, "GOMODCACHE=" + f.goModCache,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"DEMO_CALLER_ONLY=caller-env-sentinel", "XDG_CONFIG_HOME=" + f.home,
	}
	cmd.Stdin = strings.NewReader("caller input\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var exit int
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() < 0 {
			t.Fatalf("demo.sh %v: %v\n%s", args, err, stderr.String())
		}
		exit = exitErr.ExitCode()
	}
	return demoResult{stdout.String(), stderr.String(), exit}
}

func (r demoResult) requireExit(t *testing.T, want int) {
	t.Helper()
	if r.exit != want {
		t.Fatalf("exit = %d, want %d\nstdout: %s\nstderr: %s", r.exit, want, r.stdout, r.stderr)
	}
}

func requireDemoText(t *testing.T, actual string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !strings.Contains(actual, fragment) {
			t.Errorf("missing %q in:\n%s", fragment, actual)
		}
	}
}

func (f demoFixture) requireCleanup(t *testing.T) {
	t.Helper()
	trees := f.git(t, "worktree", "list", "--porcelain")
	if strings.Count(trees, "worktree ") != 1 {
		t.Errorf("found an unexpected worktree:\n%s", trees)
	}
	entries, err := os.ReadDir(f.scratch)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("leftover scratch entries: %v", entries)
	}
}

func TestDemoUsage(t *testing.T) {
	f := newDemoFixture(t, "shll\n")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing name", nil},
		{"two names", []string{"x", "second"}},
		{"unsafe name", []string{"../x"}},
		{"unknown flag", []string{"x", "--unknown"}},
		{"option as ref", []string{"x", "--before", "-HEAD"}},
		{"extra arguments", []string{"x", "--before", "HEAD", "extra"}},
		{"unknown demo", []string{"unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.run(t, tc.args...)
			r.requireExit(t, 2)
			if r.stdout != "" {
				t.Errorf("unexpected stdout: %q", r.stdout)
			}
			requireDemoText(t, r.stderr, "Usage: just demo <name> [--before [<ref>]]")
			if tc.name == "unknown demo" {
				requireDemoText(t, r.stderr, "Available demos:\n  x\n")
			}
		})
	}
}

func TestDemoTranscript(t *testing.T) {
	const commands = "# skipped comment\n  # also skipped\n\n  \nshll\nprintf output; printf problem >&2; exit 7\nread -r line || echo EOF"
	f := newDemoFixture(t, commands)
	r := f.run(t, "x")
	r.requireExit(t, 0)
	const want = "$ shll\nfixture shll (dev)\n[exit 0]\n" +
		"$ printf output; printf problem >&2; exit 7\noutput\n[stderr]\nproblem\n[exit 7]\n" +
		"$ read -r line || echo EOF\nEOF\n[exit 0]\n"
	if got := readDemoFile(t, filepath.Join(f.root, ".demo", "x-after.md")); got != want {
		t.Errorf("transcript = %q, want %q", got, want)
	}
	requireDemoText(t, r.stdout, "./.demo/x-after.md (",
		"Before was not produced. Use --before to compare with the base.",
		"### After (working tree)\n\n```console\n"+want+"```\n")
	requireDemoText(t, r.stderr, "Building shll from the working tree")
	f.requireCleanup(t)
}

func TestDemoRigIsolation(t *testing.T) {
	tools := demoFakeTools(t)
	toolsInOrder := make([]string, 0, len(tools))
	for name := range tools {
		toolsInOrder = append(toolsInOrder, name)
	}
	sort.Strings(toolsInOrder)

	// Reveal the exact command environment and check a config that exists only in the caller HOME.
	commands := []string{`if [ -f "$HOME/.shll-demo-config" ]; then cat "$HOME/.shll-demo-config"; fi`, "env"}
	for _, name := range toolsInOrder {
		commands = append(commands, name+" sample argv")
	}
	f := newDemoFixture(t, strings.Join(commands, "\n"))
	const configSentinel = "caller-config-sentinel"
	if err := os.WriteFile(filepath.Join(f.home, ".shll-demo-config"), []byte(configSentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	r := f.run(t, "x")
	r.requireExit(t, 0)
	for _, name := range toolsInOrder {
		requireDemoText(t, r.stdout, "$ "+name+" sample argv\nfake "+name+": sample argv\n[exit 0]")
	}
	for _, sentinel := range []string{configSentinel, f.home, "DEMO_CALLER_ONLY=", "XDG_CONFIG_HOME="} {
		if strings.Contains(r.stdout, sentinel) {
			t.Errorf("caller data %q reached the transcript", sentinel)
		}
	}
	requireDemoEnvironment(t, f.scratch, r.stdout)
	f.requireCleanup(t)
}

func requireDemoEnvironment(t *testing.T, scratch, report string) {
	t.Helper()
	_, output, foundCommand := strings.Cut(report, "$ env\n")
	dump, _, foundExit := strings.Cut(output, "\n[exit 0]\n")
	if !foundCommand || !foundExit {
		t.Fatalf("missing successful env command:\n%s", report)
	}
	env := make(map[string]string)
	for _, line := range strings.Split(dump, "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("invalid env line: %q", line)
		}
		env[name] = value
	}
	scratch, err := filepath.EvalSymlinks(scratch)
	if err != nil {
		t.Fatal(err)
	}
	home := env["HOME"]
	rig := filepath.Dir(home)
	want := map[string]string{
		"HOME": home, "PATH": filepath.Join(rig, "bin") + ":/usr/bin:/bin",
		"TERM": "xterm-256color", "LANG": "C.UTF-8", "NO_COLOR": "1",
		"PWD": filepath.Join(rig, "work"),
	}
	if !strings.HasPrefix(home, scratch+string(os.PathSeparator)) || filepath.Base(home) != "home" {
		t.Errorf("HOME = %q, want a rig home under %s", home, scratch)
	}
	for name, value := range want {
		if env[name] != value {
			t.Errorf("%s = %q, want %q", name, env[name], value)
		}
		delete(env, name)
	}
	// Bash supplies these even when launched with env -i.
	delete(env, "SHLVL")
	delete(env, "_")
	if len(env) != 0 {
		t.Errorf("unexpected environment: %v", env)
	}
}

func TestDemoBefore(t *testing.T) {
	f := newDemoFixture(t, "shll\n")
	const source = "src/cmd/shll/main.go"
	first := f.commit(t, "first")
	f.write(t, source, strings.Replace(demoFixtureMain, "fixture shll", "main", 1))
	base := f.commit(t, "main")
	f.git(t, "checkout", "-b", "change")
	f.write(t, source, strings.Replace(demoFixtureMain, "fixture shll", "change head", 1))
	head := f.commit(t, "change head")
	f.write(t, source, strings.Replace(demoFixtureMain, "fixture shll", "working tree", 1))

	for _, tc := range []struct {
		name, sha, marker string
		args              []string
	}{
		{"default", base, "main", []string{"x", "--before"}},
		{"explicit", first, "fixture shll", []string{"x", "--before", "HEAD~2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.run(t, tc.args...)
			r.requireExit(t, 0)
			before := "$ shll\n" + tc.marker + " (" + tc.sha + ")\n[exit 0]\n"
			after := "$ shll\nworking tree (" + head + ")\n[exit 0]\n"
			requireDemoText(t, r.stdout, "./.demo/x-before.md (", "./.demo/x-after.md (",
				"### Before ("+tc.sha+")\n\n```console\n"+before+"```\n",
				"### After (working tree)\n\n```console\n"+after+"```\n")
			for pass, want := range map[string]string{"before": before, "after": after} {
				if got := readDemoFile(t, filepath.Join(f.root, ".demo", "x-"+pass+".md")); got != want {
					t.Errorf("%s transcript = %q, want %q", pass, got, want)
				}
			}
			f.requireCleanup(t)
		})
	}
}

func TestDemoUnresolvableBefore(t *testing.T) {
	f := newDemoFixture(t, "shll\n")
	f.commit(t, "base")
	r := f.run(t, "x", "--before", "missing-ref")
	r.requireExit(t, 1)
	if r.stdout != "" || strings.TrimSpace(r.stderr) != demoResolveError {
		t.Errorf("stdout = %q, stderr = %q", r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(f.root, ".demo")); !os.IsNotExist(err) {
		t.Errorf("expected no output directory after a resolve failure, stat error = %v", err)
	}
	f.requireCleanup(t)
}

func TestDemoBuildFailures(t *testing.T) {
	f := newDemoFixture(t, "shll\n")
	const source = "src/cmd/shll/main.go"
	const broken = "package main\nfunc incomplete("
	f.write(t, source, broken)
	f.commit(t, "broken base")
	f.write(t, source, demoFixtureMain)

	r := f.run(t, "x", "--before", "HEAD")
	r.requireExit(t, 0)
	requireDemoText(t, r.stdout, "Before was not produced: the base build failed.",
		"### After (working tree)", "$ shll\nfixture shll (")
	if strings.Contains(r.stdout, "x-before.md") {
		t.Errorf("report listed a missing transcript:\n%s", r.stdout)
	}
	if _, err := os.Stat(filepath.Join(f.root, ".demo", "x-before.md")); !os.IsNotExist(err) {
		t.Errorf("expected no Before transcript, stat error = %v", err)
	}
	f.requireCleanup(t)

	f.write(t, source, broken)
	r = f.run(t, "x")
	r.requireExit(t, 1)
	if r.stdout != "" {
		t.Errorf("unexpected report after a failed build: %q", r.stdout)
	}
	requireDemoText(t, r.stderr, "Could not build the working tree.")
	f.requireCleanup(t)
}

func demoFakeTools(t *testing.T) map[string]bool {
	t.Helper()
	script := readDemoFile(t, demoScriptPath)
	array := regexp.MustCompile(`(?m)^FAKE_TOOLS=\(([^)]*)\)$`).FindStringSubmatch(script)
	if array == nil {
		t.Fatalf("%s has no FAKE_TOOLS array", demoScriptPath)
	}
	fakes := make(map[string]bool)
	for _, name := range strings.Fields(array[1]) {
		fakes[name] = true
	}
	return fakes
}

func TestDemoFakeToolsCoverRoster(t *testing.T) {
	fakes := demoFakeTools(t)
	requireFake := func(name string) {
		t.Helper()
		if !fakes[name] {
			t.Errorf("FAKE_TOOLS is missing %q", name)
		}
	}
	requireFake("brew")
	for _, tool := range Roster {
		if tool.brewManaged() {
			requireFake(tool.Name)
		}
		for _, name := range tool.LegacyNames {
			requireFake(name)
		}
		commands := [][]string{tool.Update, tool.Install, skillArgv(tool), tool.ShellInit}
		if tool.Probe != nil {
			commands = append(commands, tool.Probe.Argv)
		}
		for _, argv := range commands {
			if len(argv) > 0 {
				requireFake(argv[0])
			}
		}
	}
}
