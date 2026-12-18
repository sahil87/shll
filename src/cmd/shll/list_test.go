package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
)

// listFake constructs a fakeRunner for `shll list`'s install probe. The probe is
// the same `<tool> --version` invocation `shll version` uses for brew-managed
// tools, so the fake keys off req.Name and the "--version" arg: a tool present
// in installed responds with success; an absent tool returns proc.ErrNotFound
// (mirroring exec.LookPath when the binary is missing from PATH). The delegated
// rk-desktop probe (`rk desktop status`) answers from the same map, keyed on
// the tool name.
func listFake(installed map[string]bool) *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		// Delegated (non-brew) probe: rk-desktop's `rk desktop status`.
		if tool, ok := rosterTool("rk-desktop"); ok && req.Name == tool.Probe.Argv[0] && strings.Join(req.Args, " ") == strings.Join(tool.Probe.Argv[1:], " ") {
			if installed[tool.Name] {
				return proc.Result{Stdout: []byte(tool.Probe.LinePrefix + " v0.1.0\n")}
			}
			return proc.Result{Stdout: []byte(tool.Probe.LinePrefix + " " + tool.Probe.AbsentValue + "\n")}
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			if installed[req.Name] {
				return proc.Result{Stdout: []byte(req.Name + " v0.1.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
}

// allInstalled returns an install map marking every roster tool installed.
func allInstalled() map[string]bool {
	m := make(map[string]bool, len(Roster))
	for _, t := range Roster {
		m[t.Name] = true
	}
	return m
}

func TestList_AllInstalled(t *testing.T) {
	installFakeRunner(t, listFake(allInstalled()))

	var stdout bytes.Buffer
	if err := runList(context.Background(), &stdout, false); err != nil {
		t.Fatalf("runList err = %v", err)
	}
	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	// One shll-first row plus one row per roster tool.
	if len(lines) != len(Roster)+1 {
		t.Fatalf("line count = %d, want %d. output:\n%s", len(lines), len(Roster)+1, stdout.String())
	}
	// Row 0 is the shll-first row: installed marker, manager description, repo URL.
	shllLine := lines[0]
	if !strings.HasPrefix(strings.TrimSpace(shllLine), statusASCIIInstalled) {
		t.Errorf("shll row = %q, want installed marker %q", shllLine, statusASCIIInstalled)
	}
	if fields := strings.Fields(shllLine); len(fields) < 2 || fields[1] != shllSelf.Name {
		t.Errorf("shll row = %q, want name %q as the second field", shllLine, shllSelf.Name)
	}
	if !strings.Contains(shllLine, shllSelf.Description) {
		t.Errorf("shll row = %q, want manager description %q", shllLine, shllSelf.Description)
	}
	if !strings.Contains(shllLine, githubOrgBase+shllSelf.Repo) {
		t.Errorf("shll row = %q, want repo URL %q", shllLine, githubOrgBase+shllSelf.Repo)
	}
	// Remaining rows follow roster order (offset by 1 for the shll row); each
	// carries the installed ASCII marker (non-TTY).
	for i, tool := range Roster {
		line := lines[i+1]
		if !strings.Contains(line, tool.Name) {
			t.Errorf("line %d = %q, want to contain %q", i+1, line, tool.Name)
		}
		if !strings.HasPrefix(strings.TrimSpace(line), statusASCIIInstalled) {
			t.Errorf("line %d = %q, want installed marker %q", i+1, line, statusASCIIInstalled)
		}
	}
}

func TestList_SomeMissing(t *testing.T) {
	// Everything installed except run-kit. Its PATH probe (and the legacy `rk`
	// fallback, also absent from the map) both fail → missing marker.
	installed := allInstalled()
	installed["hexokit"] = false
	installFakeRunner(t, listFake(installed))

	var stdout bytes.Buffer
	if err := runList(context.Background(), &stdout, false); err != nil {
		t.Fatalf("runList err = %v (must never error on a missing tool)", err)
	}
	sawHexokit := false
	for _, line := range strings.Split(stdout.String(), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		// The name is the second field (after the status marker).
		if len(fields) >= 2 && fields[1] == "hexokit" {
			sawHexokit = true
			if fields[0] != statusASCIIMissing {
				t.Fatalf("hexokit row = %q, want missing marker %q", line, statusASCIIMissing)
			}
		}
		if len(fields) >= 2 && fields[1] == "hop" {
			if fields[0] != statusASCIIInstalled {
				t.Fatalf("hop row = %q, want installed marker %q", line, statusASCIIInstalled)
			}
		}
	}
	if !sawHexokit {
		t.Fatal("expected a hexokit row in the output")
	}
}

func TestList_RepoLinks(t *testing.T) {
	installFakeRunner(t, listFake(allInstalled()))

	var stdout bytes.Buffer
	if err := runList(context.Background(), &stdout, false); err != nil {
		t.Fatalf("runList err = %v", err)
	}
	out := stdout.String()
	for _, tool := range Roster {
		want := githubOrgBase + tool.Repo
		if !strings.Contains(out, want) {
			t.Errorf("output missing repo URL %q for %s. output:\n%s", want, tool.Name, out)
		}
	}
	// Regression guard for the repo-slug 404 footgun: rk-desktop's Name and Repo
	// diverge (it ships in the hexokit repo), so hexokit and rk-desktop MUST both
	// resolve to .../hexokit — never the pre-rename .../run-kit slug, nor a dead
	// .../rk* link (the "rk" prefix covers both .../rk and .../rk-desktop).
	if !strings.Contains(out, githubOrgBase+"hexokit") {
		t.Errorf("hexokit row must resolve to %s. output:\n%s", githubOrgBase+"hexokit", out)
	}
	for _, dead := range []string{"run-kit", "rk"} {
		if strings.Contains(out, githubOrgBase+dead) {
			t.Errorf("output must NOT contain the dead %s link. output:\n%s", githubOrgBase+dead, out)
		}
	}
}

func TestList_JSON(t *testing.T) {
	// run-kit missing, the rest installed, so `installed` is exercised in both states.
	installed := allInstalled()
	installed["hexokit"] = false
	installFakeRunner(t, listFake(installed))

	var stdout bytes.Buffer
	if err := runList(context.Background(), &stdout, true); err != nil {
		t.Fatalf("runList(json) err = %v", err)
	}
	out := stdout.String()

	// Trailing newline, no ANSI escapes.
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("JSON output must end with a trailing newline")
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("JSON output must contain no ANSI escapes, got:\n%s", out)
	}

	// HTML escaping is disabled: a description with `&`/`<`/`>` (fab-kit's
	// "workspace & workflow toolkit") must serialize as the literal character,
	// not the \uXXXX form — so raw --json bytes stay legible and match the table
	// column. Guards against a regression back to the default-escaping encoder.
	// htmlEscapedAmp is the 6-byte sequence the default encoder emits for `&`.
	const htmlEscapedAmp = "\\u0026"
	if strings.Contains(out, htmlEscapedAmp) {
		t.Errorf("JSON must not HTML-escape `&` to %s (want literal `&`), got:\n%s", htmlEscapedAmp, out)
	}
	if !strings.Contains(out, "workspace & workflow") {
		t.Errorf("JSON should contain the literal `&` from fab-kit's description, got:\n%s", out)
	}

	// The `self` field is `omitempty`: it must appear exactly ONCE in the raw
	// bytes (the shll object), never on the 6 managed-tool objects.
	if n := strings.Count(out, `"self"`); n != 1 {
		t.Errorf(`raw JSON has %d "self" keys, want 1 (only the shll object), got:\n%s`, n, out)
	}

	var items []listItem
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("output is not valid JSON: %v\noutput:\n%s", err, out)
	}
	// One shll-first object plus one per roster tool.
	if len(items) != len(Roster)+1 {
		t.Fatalf("JSON array len = %d, want %d", len(items), len(Roster)+1)
	}
	// Object 0 is the shll-first object: self:true, installed:true, manager desc.
	shll := items[0]
	if shll.Name != shllSelf.Name {
		t.Errorf("item 0 name = %q, want %q (shll-first)", shll.Name, shllSelf.Name)
	}
	if !shll.Self {
		t.Errorf("item 0 self = false, want true (shll-self marker)")
	}
	if !shll.Installed {
		t.Errorf("item 0 installed = false, want true (shll is the running binary)")
	}
	if shll.Description != shllSelf.Description {
		t.Errorf("item 0 description = %q, want %q", shll.Description, shllSelf.Description)
	}
	if shll.Repo != githubOrgBase+shllSelf.Repo {
		t.Errorf("item 0 repo = %q, want %q", shll.Repo, githubOrgBase+shllSelf.Repo)
	}
	// Managed-tool objects follow in roster order (offset by 1) and MUST NOT carry
	// the self flag — so `select(.self != true)` yields exactly the managed tools.
	for i, tool := range Roster {
		got := items[i+1]
		if got.Name != tool.Name {
			t.Errorf("item %d name = %q, want %q (roster order)", i+1, got.Name, tool.Name)
		}
		if got.Self {
			t.Errorf("item %d (%s) self = true, want false (only shll is self)", i+1, tool.Name)
		}
		if got.Description != tool.Description {
			t.Errorf("item %d description = %q, want %q", i+1, got.Description, tool.Description)
		}
		if got.Repo != githubOrgBase+tool.Repo {
			t.Errorf("item %d repo = %q, want full URL %q", i+1, got.Repo, githubOrgBase+tool.Repo)
		}
		wantInstalled := tool.Name != "hexokit"
		if got.Installed != wantInstalled {
			t.Errorf("item %d (%s) installed = %v, want %v", i+1, tool.Name, got.Installed, wantInstalled)
		}
	}
}

func TestList_NoANSI_Plain(t *testing.T) {
	installFakeRunner(t, listFake(allInstalled()))

	var stdout bytes.Buffer
	if err := runList(context.Background(), &stdout, false); err != nil {
		t.Fatalf("runList err = %v", err)
	}
	// A bytes.Buffer is never a TTY, so the ASCII status-marker path runs — no
	// ANSI escapes anywhere in the default output.
	if strings.Contains(stdout.String(), "\x1b[") {
		t.Fatalf("non-TTY output must contain no ANSI escape, got:\n%s", stdout.String())
	}
}

func TestList_Order(t *testing.T) {
	installFakeRunner(t, listFake(allInstalled()))

	// JSON path: index-paired to the live Roster, so a future reorder moves
	// expected and actual in lockstep (no edit needed).
	var stdout bytes.Buffer
	if err := runList(context.Background(), &stdout, true); err != nil {
		t.Fatalf("runList(json) err = %v", err)
	}
	var items []listItem
	if err := json.Unmarshal(stdout.Bytes(), &items); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	// shll-first, then the roster (roster order) — len(Roster)+1 total.
	if len(items) != len(Roster)+1 {
		t.Fatalf("len = %d, want %d", len(items), len(Roster)+1)
	}
	if items[0].Name != shllSelf.Name {
		t.Errorf("position 0 = %q, want %q (shll-first)", items[0].Name, shllSelf.Name)
	}
	for i, tool := range Roster {
		if items[i+1].Name != tool.Name {
			t.Errorf("position %d = %q, want %q (Roster order)", i+1, items[i+1].Name, tool.Name)
		}
	}
}

func TestList_RosterFieldsNonEmpty(t *testing.T) {
	// Guard against adding a tool to Roster without filling the new fields:
	// every Description and every Repo must be non-empty.
	for _, tool := range Roster {
		if strings.TrimSpace(tool.Description) == "" {
			t.Errorf("tool %q has an empty Description", tool.Name)
		}
		if strings.TrimSpace(tool.Repo) == "" {
			t.Errorf("tool %q has an empty Repo", tool.Name)
		}
	}
}
