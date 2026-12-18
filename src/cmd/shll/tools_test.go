package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestRosterOrder pins the exact roster contract: importance-descending with
// dependency adjacency — run-kit first, rk-desktop immediately after it (its
// `rk desktop …` delegations need the run-kit binary), then the rest in the
// order the change resolved. Every roster-driven surface (install/update/
// uninstall walk order, list/doctor/version row order, shell-init composition)
// inherits this order from the single slice, so the exact sequence IS the
// contract — a comment cannot fail CI, so this test guards against an
// accidental reorder.
func TestRosterOrder(t *testing.T) {
	want := []string{"hexokit", "rk-desktop", "fab-kit", "gig", "wt", "idea", "tu", "hop"}
	if len(Roster) != len(want) {
		t.Fatalf("len(Roster) = %d, want %d", len(Roster), len(want))
	}
	for i, name := range want {
		if Roster[i].Name != name {
			t.Errorf("Roster[%d].Name = %q, want %q", i, Roster[i].Name, name)
		}
	}
}

// TestRosterBrewManagedShape pins the brew-vs-delegated split: every roster
// entry except rk-desktop is brew-managed (Formula set, no Install argv, no
// Probe), and the invariants the brew helpers rely on hold (a brew-managed tool
// always has a tap-qualified formula).
func TestRosterBrewManagedShape(t *testing.T) {
	for _, tool := range Roster {
		if !tool.brewManaged() {
			continue // the delegated seam is pinned by TestRkDesktopEntry
		}
		if !strings.HasPrefix(tool.Formula, formulaPrefix) {
			t.Errorf("%s: Formula = %q, want tap-qualified (%s<name>)", tool.Name, tool.Formula, formulaPrefix)
		}
		if len(tool.Install) != 0 {
			t.Errorf("%s: brew-managed tool must not carry a delegated Install argv", tool.Name)
		}
		if tool.Probe != nil {
			t.Errorf("%s: brew-managed tool must not carry a Probe", tool.Name)
		}
	}
}

// TestRkDesktopEntry pins the roster's first delegated (non-brew) entry: no
// Formula (no brew helper may touch it), install/update delegating to
// `rk desktop install`/`rk desktop update`, the installed-probe parsing the
// `Installed:` line of `rk desktop status`, Repo pointing at hexokit (it ships
// with hexokit — no repo of its own), no shell-init, and a SkillHint (required
// of every entry by TestRosterSkillHints).
func TestRkDesktopEntry(t *testing.T) {
	tool, ok := rosterTool("rk-desktop")
	if !ok {
		t.Fatal("rk-desktop missing from Roster")
	}
	if tool.brewManaged() {
		t.Errorf("rk-desktop Formula = %q, want empty (delegated, non-brew)", tool.Formula)
	}
	if got := strings.Join(tool.Install, " "); got != "rk desktop install" {
		t.Errorf("rk-desktop Install = %q, want %q", got, "rk desktop install")
	}
	if got := strings.Join(tool.Update, " "); got != "rk desktop update" {
		t.Errorf("rk-desktop Update = %q, want %q", got, "rk desktop update")
	}
	if tool.Probe == nil {
		t.Fatal("rk-desktop Probe = nil, want the `rk desktop status` probe spec")
	}
	if got := strings.Join(tool.Probe.Argv, " "); got != "rk desktop status" {
		t.Errorf("rk-desktop Probe.Argv = %q, want %q", got, "rk desktop status")
	}
	if tool.Probe.LinePrefix != "Installed:" || tool.Probe.AbsentValue != "not installed" {
		t.Errorf("rk-desktop Probe = %+v, want LinePrefix %q / AbsentValue %q", tool.Probe, "Installed:", "not installed")
	}
	if tool.Repo != "hexokit" {
		t.Errorf("rk-desktop Repo = %q, want %q (it ships in the hexokit repo)", tool.Repo, "hexokit")
	}
	if len(tool.ShellInit) != 0 {
		t.Errorf("rk-desktop must not carry ShellInit (no shell integration)")
	}
	if tool.SkillHint == "" {
		t.Error("rk-desktop SkillHint must be non-empty (TestRosterSkillHints contract)")
	}
}

// TestIsRkDesktopRefusal pins the unsupported-platform refusal matcher: it keys
// on run-kit's errDesktopMacOnly message substring — never a hardcoded darwin
// check — so a platform refusal is distinguishable from a real failure.
func TestIsRkDesktopRefusal(t *testing.T) {
	if !isRkDesktopRefusal([]byte("Error: rk desktop is macOS-only (the shell is packaged as a macOS .app)\n")) {
		t.Error("macOS-only refusal message not detected")
	}
	if !isRkDesktopRefusal([]byte("Error: xk desktop requires a graphical display on Linux (no DISPLAY or WAYLAND_DISPLAY set; pass --force to install anyway)\n")) {
		t.Error("headless Linux refusal message not detected")
	}
	if isRkDesktopRefusal([]byte("Installed: v1.2.3\n")) {
		t.Error("ordinary status output misdetected as a refusal")
	}
	if isRkDesktopRefusal(nil) {
		t.Error("empty output misdetected as a refusal")
	}
}

func TestRosterDirectPackagingSpecs(t *testing.T) {
	if shllSelf.Tarball != "shll-{os}-{arch}.tar.gz" {
		t.Errorf("shllSelf.Tarball = %q", shllSelf.Tarball)
	}
	wantTarball := map[string]string{
		"hexokit": "hexokit-{os}-{arch}.tar.gz",
		"fab-kit": "brew-{os}-{arch}.tar.gz",
		"gig":     "gig-{os}-{arch}.tar.gz",
		"wt":      "wt-{os}-{arch}.tar.gz",
		"idea":    "idea-{os}-{arch}.tar.gz",
		"tu":      "tu-go-{os}-{arch}.tar.gz",
		"hop":     "hop-{os}-{arch}.tar.gz",
	}
	for _, tool := range Roster {
		if tool.Name == "rk-desktop" {
			if tool.directManaged() {
				t.Error("rk-desktop must remain delegated (not directManaged)")
			}
			continue
		}
		if tool.Tarball != wantTarball[tool.Name] {
			t.Errorf("%s Tarball = %q, want %q", tool.Name, tool.Tarball, wantTarball[tool.Name])
		}
		spec := tool.releaseSpec()
		if len(spec.Binaries) == 0 || len(spec.Symlinks) == 0 {
			t.Errorf("%s releaseSpec missing Binaries or Symlinks: %+v", tool.Name, spec)
		}
	}
	hk, _ := rosterTool("hexokit")
	if len(hk.Symlinks) != 4 || hk.Symlinks[1] != "xk" {
		t.Errorf("hexokit Symlinks = %v, want [hexokit xk rk run-kit]", hk.Symlinks)
	}
	if len(hk.PostUpdate) == 0 {
		t.Error("hexokit must declare PostUpdate")
	}
	fab, _ := rosterTool("fab-kit")
	fabSpec := fab.releaseSpec()
	if len(fabSpec.Symlinks) != 2 || fabSpec.Symlinks[0].TargetBin != "fab" || fabSpec.Symlinks[1].TargetBin != "fab-kit" {
		t.Errorf("fab-kit Symlinks = %+v", fabSpec.Symlinks)
	}
}

// --- shllSelf shared descriptor (change bb7r) ---

func TestShllSelf_Descriptor(t *testing.T) {
	// The shared shll-self descriptor's field contract — single-sourced and reused
	// by list/doctor/install.
	if shllSelf.Name != shllTargetToken {
		t.Errorf("shllSelf.Name = %q, want %q", shllSelf.Name, shllTargetToken)
	}
	if shllSelf.Description != shllSelfDescription {
		t.Errorf("shllSelf.Description = %q, want %q", shllSelf.Description, shllSelfDescription)
	}
	if shllSelf.Repo != shllRepoSlug {
		t.Errorf("shllSelf.Repo = %q, want %q (→ github.com/shllai/shll-cli)", shllSelf.Repo, shllRepoSlug)
	}
	if githubOrgBase != "https://github.com/shllai/" {
		t.Errorf("githubOrgBase = %q, want %q", githubOrgBase, "https://github.com/shllai/")
	}
	// shll has no managed Formula/ShellInit/Update — it is not a Roster tool.
	if shllSelf.Formula != "" || len(shllSelf.ShellInit) != 0 || len(shllSelf.Update) != 0 {
		t.Errorf("shllSelf must not carry Formula/ShellInit/Update, got %+v", shllSelf)
	}
}

func TestShllSelf_NotInRoster(t *testing.T) {
	// The descriptor must NOT have leaked into Roster (Constitution III +
	// roster-order invariant). Roster stays exactly the 8 managed sub-tools
	// (7 brew-managed + the delegated rk-desktop).
	if len(Roster) != 8 {
		t.Errorf("len(Roster) = %d, want 8 (managed sub-tools only)", len(Roster))
	}
	if rosterHas(shllTargetToken) {
		t.Error("shll must NOT be a Roster entry")
	}
}

func TestShllSelfVersion_FromPackageVar(t *testing.T) {
	// shllSelfVersion reads the package version var (normalized), never a
	// subprocess. Swap the var to confirm the source.
	prev := version
	t.Cleanup(func() { version = prev })
	version = "9.9.9"
	if got := shllSelfVersion(); got != "v9.9.9" {
		t.Errorf("shllSelfVersion() = %q, want %q (normalized package var)", got, "v9.9.9")
	}
}

// --- resolveTargets (shared subset resolver, change b2vg) ---

func toolNames(tools []Tool) []string {
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	return names
}

func TestResolveTargets_RosterOrderRegardlessOfArgOrder(t *testing.T) {
	// Args in reverse roster order must still resolve to roster order: fab-kit
	// precedes wt in the new importance-descending roster.
	selected, self, aliased, err := resolveTargets([]string{"wt", "fab-kit"})
	if err != nil {
		t.Fatalf("resolveTargets err = %v, want nil", err)
	}
	if self {
		t.Error("selfSelected should be false when shll is not named")
	}
	if len(aliased) != 0 {
		t.Errorf("aliased = %v, want empty (no legacy alias named)", aliased)
	}
	got := toolNames(selected)
	want := []string{"fab-kit", "wt"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("selected = %v, want %v (roster order, not arg order)", got, want)
	}
}

func TestResolveTargets_ShllSelectsSelf(t *testing.T) {
	// `shll` sets selfSelected and returns no roster
	// Tools when it is the only arg.
	selected, self, _, err := resolveTargets([]string{shllTargetToken})
	if err != nil {
		t.Fatalf("resolveTargets(shll) err = %v, want nil", err)
	}
	if !self {
		t.Error("selfSelected should be true when shll is named")
	}
	if len(selected) != 0 {
		t.Errorf("selected = %v, want empty (shll is not a roster Tool)", toolNames(selected))
	}

}

func TestResolveTargets_MultipleUnknownAllReported(t *testing.T) {
	_, _, _, err := resolveTargets([]string{"foo", "wt", "bar"})
	if err == nil {
		t.Fatal("resolveTargets with unknown args should error")
	}
	if !strings.Contains(err.Error(), `"foo"`) || !strings.Contains(err.Error(), `"bar"`) {
		t.Fatalf("err = %v, want to name BOTH unknown args foo and bar", err)
	}
	// The valid-target list is present (shll + roster).
	if !strings.Contains(err.Error(), "valid targets:") {
		t.Errorf("err = %v, want to list valid targets", err)
	}
}

func TestResolveTargets_EmptyArgs(t *testing.T) {
	selected, self, aliased, err := resolveTargets(nil)
	if err != nil {
		t.Fatalf("resolveTargets(nil) err = %v, want nil", err)
	}
	if self {
		t.Error("selfSelected should be false for empty args")
	}
	if len(selected) != 0 {
		t.Errorf("selected = %v, want empty for empty args", toolNames(selected))
	}
	if len(aliased) != 0 {
		t.Errorf("aliased = %v, want empty for empty args", aliased)
	}
}

// --- legacy alias rk → run-kit (change 9bak) ---

func TestResolveTargets_LegacyAliasResolvesToCanonical(t *testing.T) {
	// `rk` resolves to the canonical hexokit tool and
	// is signalled via the aliased slice so the caller can print the rename notice.
	selected, _, aliased, err := resolveTargets([]string{"rk"})
	if err != nil {
		t.Fatalf("resolveTargets([rk]) err = %v, want nil", err)
	}
	got := toolNames(selected)
	if len(got) != 1 || got[0] != "hexokit" {
		t.Fatalf("resolveTargets([rk]) selected = %v, want [hexokit]", got)
	}
	if len(aliased) != 1 || aliased[0] != "rk" {
		t.Fatalf("resolveTargets([rk]) aliased = %v, want [rk]", aliased)
	}
}

func TestResolveTargets_RepeatedAliasRecordedOnce(t *testing.T) {
	// Args form a SET: a repeated alias token (`rk rk`) resolves to a single
	// canonical selection AND is recorded once in aliased, so the caller prints one
	// rename notice (the once-per-run notice contract) — not one per occurrence.
	selected, _, aliased, err := resolveTargets([]string{"rk", "rk"})
	if err != nil {
		t.Fatalf("resolveTargets([rk rk]) err = %v, want nil", err)
	}
	got := toolNames(selected)
	if len(got) != 1 || got[0] != "hexokit" {
		t.Fatalf("resolveTargets([rk rk]) selected = %v, want [hexokit]", got)
	}
	if len(aliased) != 1 || aliased[0] != "rk" {
		t.Fatalf("resolveTargets([rk rk]) aliased = %v, want [rk] (recorded once)", aliased)
	}
}

func TestResolveTargets_ValidTargetsListsCanonicalOnly(t *testing.T) {
	// The unknown-target diagnostic lists the canonical `run-kit`, never the legacy
	// alias `rk`.
	_, _, _, err := resolveTargets([]string{"nope"})
	if err == nil {
		t.Fatal("resolveTargets with unknown arg should error")
	}
	if !strings.Contains(err.Error(), "hexokit") {
		t.Errorf("err = %v, want valid-targets to include canonical hexokit", err)
	}
	// The bare legacy token `rk` must NOT appear as a valid target (it appears only
	// inside `run-kit`). Guard against a bare `, rk,` / `: rk,` listing.
	if strings.Contains(err.Error(), " rk,") || strings.Contains(err.Error(), " rk)") {
		t.Errorf("err = %v, valid-targets must not advertise the legacy alias rk", err)
	}
}

func TestPrintAliasNotices(t *testing.T) {
	var buf bytes.Buffer
	printAliasNotices(&buf, []string{"rk"})
	if got, want := buf.String(), "note: rk is now hexokit\n"; got != want {
		t.Errorf("printAliasNotices = %q, want %q", got, want)
	}
	// Empty slice prints nothing.
	buf.Reset()
	printAliasNotices(&buf, nil)
	if buf.Len() != 0 {
		t.Errorf("printAliasNotices(nil) wrote %q, want empty", buf.String())
	}

	// Defensive: a repeated token is announced once, and a token absent from
	// legacyAliases is skipped (never a malformed `note: X is now ` line).
	buf.Reset()
	printAliasNotices(&buf, []string{"rk", "rk", "bogus"})
	if got, want := buf.String(), "note: rk is now hexokit\n"; got != want {
		t.Errorf("printAliasNotices([rk rk bogus]) = %q, want %q", got, want)
	}
}

// --- hexokit rename (run-kit → hexokit, change guq7) ---

func TestRosterHexokitEntry(t *testing.T) {
	tool, ok := rosterTool("hexokit")
	if !ok {
		t.Fatal("hexokit must be in the roster")
	}
	if tool.Formula != formulaPrefix+"hexokit" {
		t.Errorf("hexokit Formula = %q, want %q", tool.Formula, formulaPrefix+"hexokit")
	}
	if got := strings.Join(tool.Update, " "); got != "hexokit update" {
		t.Errorf("hexokit Update = %q, want %q", got, "hexokit update")
	}
	if got, want := strings.Join(tool.ShellInit, " "), "hexokit shell-init "+shellPlaceholder; got != want {
		t.Errorf("hexokit ShellInit = %q, want %q", got, want)
	}
	if tool.Repo != "hexokit" {
		t.Errorf("hexokit Repo = %q, want %q", tool.Repo, "hexokit")
	}
	if got := strings.Join(tool.LegacyNames, ","); got != "rk,run-kit" {
		t.Errorf("hexokit LegacyNames = %q, want %q", got, "rk,run-kit")
	}
	if rosterHas("run-kit") {
		t.Error("run-kit must no longer be a canonical roster name (it is a legacy alias)")
	}
}

func TestResolveTargets_RunKitAliasResolvesToHexokit(t *testing.T) {
	// The legacy alias `run-kit` resolves to hexokit and is recorded for the rename notice.
	selected, _, aliased, err := resolveTargets([]string{"run-kit"})
	if err != nil {
		t.Fatalf("resolveTargets([run-kit]) err = %v, want nil", err)
	}
	if got := toolNames(selected); len(got) != 1 || got[0] != "hexokit" {
		t.Fatalf("resolveTargets([run-kit]) selected = %v, want [hexokit]", got)
	}
	if len(aliased) != 1 || aliased[0] != "run-kit" {
		t.Fatalf("resolveTargets([run-kit]) aliased = %v, want [run-kit]", aliased)
	}
	// Both aliases together still select hexokit once and print one notice each.
	selected, _, aliased, err = resolveTargets([]string{"run-kit", "rk"})
	if err != nil {
		t.Fatalf("resolveTargets([run-kit rk]) err = %v", err)
	}
	if got := toolNames(selected); len(got) != 1 || got[0] != "hexokit" {
		t.Fatalf("resolveTargets([run-kit rk]) selected = %v, want [hexokit]", got)
	}
	var buf bytes.Buffer
	printAliasNotices(&buf, aliased)
	if got, want := buf.String(), "note: run-kit is now hexokit\n"; got != want {
		// Set semantics: rk maps to the already-wanted hexokit, so only the first
		// alias seen is recorded.
		t.Errorf("notices = %q, want %q", got, want)
	}
}

// TestRosterGigEntry pins gig's registration (change bs53): a brew-managed tool
// shaped like idea — own `update`, default `gig skill` argv, no shell
// integration, no delegated seam, no legacy names, no proactive hint.
func TestRosterGigEntry(t *testing.T) {
	tool, ok := rosterTool("gig")
	if !ok {
		t.Fatal("gig must be in the roster")
	}
	if tool.Formula != formulaPrefix+"gig" {
		t.Errorf("gig Formula = %q, want %q", tool.Formula, formulaPrefix+"gig")
	}
	if !tool.brewManaged() {
		t.Error("gig must be brew-managed")
	}
	if got := strings.Join(tool.Update, " "); got != "gig update" {
		t.Errorf("gig Update = %q, want %q", got, "gig update")
	}
	if got := strings.Join(skillArgv(tool), " "); got != "gig skill" {
		t.Errorf("gig skill argv = %q, want %q", got, "gig skill")
	}
	if tool.Repo != "gig" {
		t.Errorf("gig Repo = %q, want %q", tool.Repo, "gig")
	}
	if tool.Description == "" || tool.SkillHint == "" {
		t.Errorf("gig needs a Description and a SkillHint, got %+v", tool)
	}
	if len(tool.ShellInit) != 0 || len(tool.Skill) != 0 || len(tool.Install) != 0 || tool.Probe != nil || len(tool.LegacyNames) != 0 || tool.ProactiveHint != "" {
		t.Errorf("gig must carry no ShellInit/Skill/Install/Probe/LegacyNames/ProactiveHint, got %+v", tool)
	}
}

// TestResolveTargets_GigIsValidTarget checks that update resolves and lists gig.
func TestResolveTargets_GigIsValidTarget(t *testing.T) {
	selected, _, _, err := resolveTargets([]string{"gig"})
	if err != nil {
		t.Fatalf("resolveTargets(gig) err = %v, want nil", err)
	}
	if got := toolNames(selected); len(got) != 1 || got[0] != "gig" {
		t.Fatalf("selected = %v, want [gig]", got)
	}
	if got := validTargets(); !strings.Contains(got, "fab-kit, gig, wt") {
		t.Errorf("validTargets = %q, want gig between fab-kit and wt", got)
	}
}

// TestLongHelp_RosterListsIncludeGig pins every roster and valid-target list in the install/update/uninstall Long help (change bs53):
// each names gig between fab-kit and wt. Whitespace is collapsed first because
// the lists wrap across lines.
func TestLongHelp_RosterListsIncludeGig(t *testing.T) {
	collapse := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	cases := []struct {
		cmd  string
		long string
		want []string
	}{
		{"install", newInstallCmd().Long, []string{
			"(`hexokit`, `rk-desktop`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`)",
		}},
		{"update", newUpdateCmd().Long, []string{
			"Valid targets are shll, hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop.",
		}},
		{"uninstall", newUninstallCmd().Long, []string{
			"(`hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`)",
		}},
	}
	for _, c := range cases {
		long := collapse(c.long)
		for _, w := range c.want {
			if !strings.Contains(long, w) {
				t.Errorf("%s Long help must contain %q, got:\n%s", c.cmd, w, long)
			}
		}
	}
}
