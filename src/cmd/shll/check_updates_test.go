package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
	"github.com/shllai/shll-cli/internal/versions"
)

// checkUpdatesRedirectServer starts an httptest.Server answering
// /shllai/<repo>/releases/latest with a 302 Location redirect to
// /shllai/<repo>/releases/tag/<tag> for repos present in tags (404 otherwise),
// and guards the changelog API seam so any accidental api.github.com call fails
// the test.
func checkUpdatesRedirectServer(t *testing.T, tags map[string]string) {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for repo, tag := range tags {
			if r.URL.Path == "/shllai/"+repo+"/releases/latest" {
				w.Header().Set("Location", srv.URL+"/shllai/"+repo+"/releases/tag/"+tag)
				w.WriteHeader(http.StatusFound)
				return
			}
		}
		http.NotFound(w, r)
	}))
	restoreRel := releases.SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil })

	apiGuard := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("GitHub REST API was called — --source github must use /releases/latest redirects")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	restoreAPI := changelog.SetTransportForTest(apiGuard.URL, apiGuard.Client())

	t.Cleanup(func() {
		srv.Close()
		restoreRel()
		apiGuard.Close()
		restoreAPI()
	})
}

// checkUpdatesManifestServer starts an httptest.Server answering every request
// with the given status/body and points the internal/versions manifest seams at
// it for the test (mirroring changelogServer for the GitHub seam). It also
// installs a hermetic 404 redirect server and empty tmux PATH fake so tests
// whose mock manifest omits "tmux" never hit the real network or host PATH;
// tests exercising the tmux redirect fallback call checkUpdatesRedirectServer
// after checkUpdatesManifestServer to override it.
func checkUpdatesManifestServer(t *testing.T, status int, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	restore := versions.SetTransportForTest(srv.URL, srv.Client())
	t.Cleanup(func() {
		srv.Close()
		restore()
	})
	checkUpdatesRedirectServer(t, nil)
	installTmuxPathFake(t, "")
}

// checkUpdatesManifestGuard points the manifest seam at a server that FAILS the
// test if it is ever hit — for cases that must return before any manifest fetch
// (usage errors, the brew gate).
func checkUpdatesManifestGuard(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("manifest endpoint was fetched — this path must return before any network access")
		w.WriteHeader(http.StatusInternalServerError)
	}))
	restore := versions.SetTransportForTest(srv.URL, srv.Client())
	t.Cleanup(func() {
		srv.Close()
		restore()
	})
}

// checkUpdatesBrewFake returns a fakeRunner where brew is present and
// `brew list --formula --versions <formula>` answers from the installed map
// (formula → stdout line); formulas absent from the map are not installed.
func checkUpdatesBrewFake(installed map[string]string) *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name != brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if len(req.Args) == 1 && req.Args[0] == "tap" {
			return proc.Result{Stdout: []byte(tapName + "\n")}
		}
		if len(req.Args) == 4 && req.Args[0] == "list" && req.Args[1] == "--formula" && req.Args[2] == "--versions" {
			if line, ok := installed[req.Args[3]]; ok {
				return proc.Result{Stdout: []byte(line)}
			}
			return proc.Result{Err: errors.New("exit 1: not installed")}
		}
		return proc.Result{Err: fmt.Errorf("unexpected brew invocation: %v", req.Args)}
	}}
}

// happyManifest is a schema-1 manifest where shll has a notable patch bump
// (notify: patch), wt is up to date, and run-kit has a non-notable patch bump
// (notify: minor — the intake's worked example).
const happyManifest = `{
	"schema": 1,
	"generated_at": "2026-07-19T09:32:11Z",
	"tools": {
		"shll":    {"latest": "0.1.6", "notify": "patch", "formula": "shll"},
		"wt":      {"latest": "0.1.3", "notify": "minor", "formula": "wt"},
		"hexokit": {"latest": "3.8.2", "notify": "minor", "formula": "hexokit"}
	}
}`

// happyBrew installs shll@0.1.5, wt@0.1.3, run-kit@3.8.1; everything else is
// missing.
func happyBrew() map[string]string {
	return map[string]string{
		shllFormula:               "shll 0.1.5\n",
		formulaPrefix + "wt":      "wt 0.1.3\n",
		formulaPrefix + "hexokit": "hexokit 3.8.1\n",
	}
}

func TestCheckUpdates_ReleasedHappyPathTable(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	checkUpdatesManifestServer(t, http.StatusOK, happyManifest)
	installFakeRunner(t, checkUpdatesBrewFake(happyBrew()))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, false); err != nil {
		t.Fatalf("runCheckUpdates err = %v, want nil", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	out := stdout.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	// One row per tool: shll first, then the roster, then managed tmux.
	if len(lines) != len(Roster)+2 {
		t.Fatalf("line count = %d, want %d. output:\n%s", len(lines), len(Roster)+2, out)
	}
	// shll first: notable patch bump under notify:patch. Non-TTY buffer → the
	// arrow ASCII-degrades to `->` and no ANSI is emitted.
	if !strings.HasPrefix(lines[0], "shll") || !strings.Contains(lines[0], "0.1.5 -> 0.1.6") || !strings.Contains(lines[0], checkStatusUpdate+checkStatusNotableSuffix) {
		t.Errorf("shll row = %q, want installed -> latest + %q", lines[0], checkStatusUpdate+checkStatusNotableSuffix)
	}
	// run-kit (roster position 1): patch bump under notify:minor → update
	// available but NOT notable (the intake's worked example).
	if !strings.HasPrefix(lines[1], "hexokit") || !strings.Contains(lines[1], "3.8.1 -> 3.8.2") || !strings.Contains(lines[1], checkStatusUpdate) {
		t.Errorf("hexokit row = %q, want 3.8.1 -> 3.8.2 update available", lines[1])
	}
	if strings.Contains(lines[1], checkStatusNotableSuffix) {
		t.Errorf("hexokit row = %q — a patch-only bump under notify:minor must NOT be notable", lines[1])
	}
	// rk-desktop (roster position 2): the delegated probe can't reach `rk` in
	// this fake → not installed, version column carries the label.
	if !strings.HasPrefix(lines[2], "rk-desktop") || !strings.Contains(lines[2], notInstalledLabel) {
		t.Errorf("rk-desktop row = %q, want %q", lines[2], notInstalledLabel)
	}
	// gig (roster position 4, right after fab-kit): not installed in this fake.
	if !strings.HasPrefix(lines[4], "gig") || !strings.Contains(lines[4], notInstalledLabel) {
		t.Errorf("gig row = %q, want %q", lines[4], notInstalledLabel)
	}
	// wt (roster position 5): up to date, single version shown.
	if !strings.HasPrefix(lines[5], "wt") || !strings.Contains(lines[5], "0.1.3") || !strings.Contains(lines[5], checkStatusUpToDate) {
		t.Errorf("wt row = %q, want up to date at 0.1.3", lines[5])
	}
	// idea (roster position 6): not installed, version column carries the label.
	if !strings.HasPrefix(lines[6], "idea") || !strings.Contains(lines[6], notInstalledLabel) {
		t.Errorf("idea row = %q, want %q", lines[6], notInstalledLabel)
	}
	// A self-labeling aggregation: no per-tool headers, no ANSI.
	if strings.Contains(out, "==>") || strings.Contains(out, "▸") || strings.Contains(out, "\033[") {
		t.Errorf("output must carry no per-tool headers and no ANSI:\n%s", out)
	}
}

func TestCheckUpdates_JSONContractReleased(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	checkUpdatesManifestServer(t, http.StatusOK, happyManifest)
	installFakeRunner(t, checkUpdatesBrewFake(happyBrew()))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
		t.Fatalf("runCheckUpdates err = %v, want nil", err)
	}
	raw := stdout.String()

	var report struct {
		Schema int    `json:"schema"`
		Source string `json:"source"`
		Tools  []struct {
			Name            string `json:"name"`
			Formula         string `json:"formula"`
			Installed       string `json:"installed"`
			Latest          string `json:"latest"`
			Notify          string `json:"notify"`
			UpdateAvailable bool   `json:"update_available"`
			Notable         *bool  `json:"notable"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, raw)
	}
	if report.Schema != checkUpdatesSchema || report.Source != sourceReleased {
		t.Errorf("envelope = schema %d source %q, want %d %q", report.Schema, report.Source, checkUpdatesSchema, sourceReleased)
	}
	// Unresolvable-row rule: only shll, wt, run-kit resolve (both sides known);
	// the other tools (incl. the delegated rk-desktop) are omitted. Order: shll
	// first, then roster order.
	if len(report.Tools) != 3 {
		t.Fatalf("tools len = %d, want 3 (unresolved rows omitted):\n%s", len(report.Tools), raw)
	}
	shll, rk, wt := report.Tools[0], report.Tools[1], report.Tools[2]
	if shll.Name != "shll" || rk.Name != "hexokit" || wt.Name != "wt" {
		t.Fatalf("row order = %s, %s, %s — want shll, hexokit, wt", shll.Name, rk.Name, wt.Name)
	}
	// The intake's worked example row, field by field.
	if rk.Formula != "hexokit" || rk.Installed != "3.8.1" || rk.Latest != "3.8.2" || rk.Notify != "minor" {
		t.Errorf("hexokit row = %+v", rk)
	}
	if !rk.UpdateAvailable || rk.Notable == nil || *rk.Notable {
		t.Errorf("hexokit verdicts = update_available %v notable %v, want true / false (patch bump, notify:minor)", rk.UpdateAvailable, rk.Notable)
	}
	if !shll.UpdateAvailable || shll.Notable == nil || !*shll.Notable {
		t.Errorf("shll verdicts = update_available %v notable %v, want true / true (patch bump, notify:patch)", shll.UpdateAvailable, shll.Notable)
	}
	if wt.UpdateAvailable || wt.Notable == nil || *wt.Notable {
		t.Errorf("wt verdicts = update_available %v notable %v, want false / false (up to date)", wt.UpdateAvailable, wt.Notable)
	}
	// Released rows carry an EXPLICIT "notable": false — never omitted (the
	// *bool + omitempty encoding must not drop the false value here).
	if !strings.Contains(raw, `"notable": false`) {
		t.Errorf("released output must carry an explicit \"notable\": false:\n%s", raw)
	}
	// list/doctor encoder precedent: 2-space indent, trailing newline.
	if !strings.HasPrefix(raw, "{\n  ") || !strings.HasSuffix(raw, "}\n") {
		t.Errorf("output must be 2-space-indented with a trailing newline:\n%q", raw)
	}
}

func TestCheckUpdates_GithubJSONOmitsNotifyNotable(t *testing.T) {
	// GitHub backend: latest tags come from GitHub /releases/latest redirects
	// via internal/releases (zero api.github.com calls). No notify policy
	// exists, so rows omit the notify and notable keys entirely — honest
	// omission, not invented defaults.
	t.Setenv(releases.EnvShllHome, t.TempDir())
	checkUpdatesRedirectServer(t, map[string]string{
		"shll-cli": "v0.1.6",
		"wt":       "v0.1.3",
	})
	checkUpdatesManifestGuard(t) // the github backend must never fetch the manifest
	installFakeRunner(t, checkUpdatesBrewFake(happyBrew()))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceGithub, true); err != nil {
		t.Fatalf("runCheckUpdates err = %v, want nil", err)
	}
	raw := stdout.String()
	var report checkUpdatesReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, raw)
	}
	if report.Source != sourceGithub {
		t.Errorf("source = %q, want %q", report.Source, sourceGithub)
	}
	// run-kit's repo is absent from the server map (404 → per-tool degrade), so
	// only shll and wt resolve.
	if len(report.Tools) != 2 || report.Tools[0].Name != "shll" || report.Tools[1].Name != "wt" {
		t.Fatalf("tools = %+v, want shll, wt", report.Tools)
	}
	if !report.Tools[0].UpdateAvailable {
		t.Errorf("shll update_available = false, want true (0.1.5 -> 0.1.6)")
	}
	if strings.Contains(raw, `"notify"`) || strings.Contains(raw, `"notable"`) {
		t.Errorf("github rows must omit the notify/notable keys entirely:\n%s", raw)
	}
}

func TestCheckUpdates_GithubPerToolFailureDegrades(t *testing.T) {
	// One repo's redirect fails (404) while another succeeds: the failed tool
	// degrades per-tool — `unavailable` in the human table, omitted from the
	// JSON — and the run still exits 0 (Constitution V, the changelog
	// degradation precedent).
	t.Setenv(releases.EnvShllHome, t.TempDir())
	checkUpdatesRedirectServer(t, map[string]string{
		"tu": "v0.6.4",
	})
	installFakeRunner(t, checkUpdatesBrewFake(map[string]string{
		formulaPrefix + "wt": "wt 0.1.3\n",
		formulaPrefix + "tu": "tu 0.6.2\n",
	}))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceGithub, false); err != nil {
		t.Fatalf("runCheckUpdates err = %v, want nil (per-tool degradation)", err)
	}
	out := stdout.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	// Roster order: shll, hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop.
	if !strings.HasPrefix(lines[5], "wt") || !strings.Contains(lines[5], "0.1.3") || !strings.Contains(lines[5], checkStatusUnavailable) {
		t.Errorf("wt row = %q, want installed version + %q", lines[5], checkStatusUnavailable)
	}
	if !strings.HasPrefix(lines[7], "tu") || !strings.Contains(lines[7], "0.6.2 -> 0.6.4") {
		t.Errorf("tu row = %q, want a resolved transition", lines[7])
	}

	// And the JSON run omits the failed row.
	stdout.Reset()
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceGithub, true); err != nil {
		t.Fatalf("runCheckUpdates (json) err = %v", err)
	}
	var report checkUpdatesReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(report.Tools) != 1 || report.Tools[0].Name != "tu" {
		t.Errorf("tools = %+v, want just tu (wt's failed fetch omitted)", report.Tools)
	}
}

func TestCheckUpdates_UnknownSourceValueUsageError(t *testing.T) {
	checkUpdatesManifestGuard(t)
	f := checkUpdatesBrewFake(nil)
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runCheckUpdates(context.Background(), &stdout, &stderr, "bogus", false)
	var ec *errExitCode
	if !errors.As(err, &ec) || ec.code != usageExitCode {
		t.Fatalf("err = %v, want errExitCode{code: %d}", err, usageExitCode)
	}
	if !strings.Contains(ec.msg, `"bogus"`) {
		t.Errorf("msg = %q, want the offending value named", ec.msg)
	}
	if !strings.Contains(ec.msg, sourceReleased) || !strings.Contains(ec.msg, sourceGithub) {
		t.Errorf("msg = %q, want the valid set named (%s, %s)", ec.msg, sourceReleased, sourceGithub)
	}
	// The usage error fires before any brew or network access.
	if calls := f.recordedCalls(); len(calls) != 0 {
		t.Errorf("recorded %d subprocess calls, want 0 (usage error must precede all work): %v", len(calls), calls)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

func TestCheckUpdates_ManifestFetchFailureExit1(t *testing.T) {
	checkUpdatesManifestServer(t, http.StatusInternalServerError, "boom")
	installFakeRunner(t, checkUpdatesBrewFake(happyBrew()))

	var stdout, stderr bytes.Buffer
	err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true)
	if !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent (whole check fails — one fetch)", err)
	}
	if !strings.Contains(stderr.String(), "shll check-updates:") {
		t.Errorf("stderr = %q, want a shll check-updates diagnostic", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty (no partial JSON on a failed check)", stdout.String())
	}
}

func TestCheckUpdates_UnsupportedSchemaFailsCheck(t *testing.T) {
	checkUpdatesManifestServer(t, http.StatusOK, `{"schema": 2, "tools": {}}`)
	installFakeRunner(t, checkUpdatesBrewFake(happyBrew()))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, false); !errors.Is(err, errSilent) {
		t.Fatalf("err = %v, want errSilent (unsupported manifest schema)", err)
	}
	if stderr.Len() == 0 {
		t.Error("stderr empty, want a diagnostic")
	}
}

func TestCheckUpdates_DirectInstallWithoutBrew(t *testing.T) {
	home := filepath.Join(t.TempDir(), "shll-home")
	t.Setenv(releases.EnvShllHome, home)
	wtTool, _ := rosterTool("wt")
	seedDirectInstall(t, home, "wt", "0.1.2", map[string]string{"wt": "wt"}, wtTool.releaseSpec().Symlinks)
	seedDirectInstall(t, home, "shll", "0.1.5", map[string]string{"shll": "shll"}, shllSelf.releaseSpec().Symlinks)

	checkUpdatesManifestServer(t, http.StatusOK, happyManifest)
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound} // Brew-free machine
	}})

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, false); err != nil {
		t.Fatalf("runCheckUpdates err = %v, stderr: %s", err, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "0.1.5 -> 0.1.6") || !strings.Contains(out, "0.1.2 -> 0.1.3") {
		t.Errorf("expected direct-managed versions in table:\n%s", out)
	}
}

func TestCheckUpdates_NotInManifestRow(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	// A tool installed locally but absent from the manifest: the human row says
	// so (nothing hidden from humans); the JSON omits it (unresolvable-row rule).
	checkUpdatesManifestServer(t, http.StatusOK, `{
		"schema": 1,
		"tools": {"shll": {"latest": "0.1.5", "notify": "patch", "formula": "shll"}}
	}`)
	installFakeRunner(t, checkUpdatesBrewFake(happyBrew()))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, false); err != nil {
		t.Fatalf("runCheckUpdates err = %v", err)
	}
	lines := strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
	// Roster order: shll, hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop.
	if !strings.HasPrefix(lines[5], "wt") || !strings.Contains(lines[5], "0.1.3") || !strings.Contains(lines[5], checkStatusNotInManifest) {
		t.Errorf("wt row = %q, want installed version + %q", lines[5], checkStatusNotInManifest)
	}

	stdout.Reset()
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
		t.Fatalf("runCheckUpdates (json) err = %v", err)
	}
	var report checkUpdatesReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("json: %v", err)
	}
	if len(report.Tools) != 1 || report.Tools[0].Name != "shll" {
		t.Errorf("tools = %+v, want just shll (wt not in manifest → omitted)", report.Tools)
	}
}

func TestCheckUpdates_EmptyResolvedSetEmitsEmptyArray(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	// Nothing installed: tools is [] — never null — so consumers index
	// unconditionally.
	checkUpdatesManifestServer(t, http.StatusOK, `{"schema": 1, "tools": {}}`)
	installFakeRunner(t, checkUpdatesBrewFake(nil))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
		t.Fatalf("runCheckUpdates err = %v", err)
	}
	if !strings.Contains(stdout.String(), `"tools": []`) {
		t.Errorf("output must carry \"tools\": [] (never null):\n%s", stdout.String())
	}
}

func TestCheckUpdates_RegisteredInRoot(t *testing.T) {
	// The subcommand is wired into the root and listed in the user-facing
	// rootLong surface (thirteen subcommands; help-dump picks it up from the
	// same tree walk automatically).
	root := newRootCmd()
	found := false
	for _, sub := range root.Commands() {
		if sub.Name() == "check-updates" {
			found = true
			if sub.Hidden {
				t.Error("check-updates must be user-facing, not hidden")
			}
		}
	}
	if !found {
		t.Fatal("check-updates is not registered on the root command")
	}
	if !strings.Contains(rootLong, "shll check-updates") {
		t.Error("rootLong must list shll check-updates")
	}
}

// --- manifest legacy-key fallback (run-kit → hexokit, change guq7) ------------

func TestManifestEntry_LegacyKeyFallback(t *testing.T) {
	var hexokit checkTarget
	for _, tgt := range checkUpdateTargets() {
		if tgt.name == "hexokit" {
			hexokit = tgt
		}
	}
	if hexokit.name == "" {
		t.Fatal("hexokit check target missing")
	}
	legacy := versions.ManifestTool{Latest: "3.20.21", Notify: "minor", Formula: "run-kit"}
	current := versions.ManifestTool{Latest: "3.20.22", Notify: "patch", Formula: "hexokit"}

	// Pre-rename manifest: only the run-kit key → resolved through the legacy name.
	got, ok := manifestEntry(versions.Manifest{Tools: map[string]versions.ManifestTool{"run-kit": legacy}}, hexokit)
	if !ok || got != legacy {
		t.Errorf("legacy-only manifest: got %+v, %v — want the run-kit row", got, ok)
	}
	// Both keys → the current name wins.
	got, ok = manifestEntry(versions.Manifest{Tools: map[string]versions.ManifestTool{"run-kit": legacy, "hexokit": current}}, hexokit)
	if !ok || got != current {
		t.Errorf("both-keys manifest: got %+v, %v — want the hexokit row", got, ok)
	}
	// Neither → not in manifest.
	if _, ok := manifestEntry(versions.Manifest{Tools: map[string]versions.ManifestTool{"wt": current}}, hexokit); ok {
		t.Error("manifest without either key must report not-in-manifest")
	}
}

func TestCheckUpdates_JSONResolvesHexokitFromLegacyManifestKey(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	// The shll.ai manifest also carries the legacy `run-kit` key: the JSON row is named
	// hexokit (the roster name) but carries the run-kit row's latest/notify.
	checkUpdatesManifestServer(t, http.StatusOK, `{
	"schema": 1,
	"generated_at": "2026-09-28T00:00:00Z",
	"tools": {"run-kit": {"latest": "3.20.22", "notify": "minor", "formula": "run-kit"}}
}`)
	installFakeRunner(t, checkUpdatesBrewFake(map[string]string{
		formulaPrefix + "hexokit": "hexokit 3.20.21\n",
	}))

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
		t.Fatalf("runCheckUpdates err = %v, stderr %q", err, stderr.String())
	}
	var report struct {
		Tools []struct {
			Name            string `json:"name"`
			Formula         string `json:"formula"`
			Latest          string `json:"latest"`
			UpdateAvailable bool   `json:"update_available"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	if len(report.Tools) != 1 {
		t.Fatalf("tools = %+v, want exactly the hexokit row", report.Tools)
	}
	row := report.Tools[0]
	if row.Name != "hexokit" || row.Formula != "hexokit" || row.Latest != "3.20.22" || !row.UpdateAvailable {
		t.Errorf("hexokit row = %+v, want name/formula hexokit, latest 3.20.22, update available", row)
	}
}

func TestCheckUpdates_BrewWithoutTapRunsSingleTapProbe(t *testing.T) {
	t.Setenv(releases.EnvShllHome, t.TempDir())
	checkUpdatesManifestServer(t, http.StatusOK, happyManifest)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary {
			if len(req.Args) == 1 && req.Args[0] == "tap" {
				return proc.Result{Stdout: []byte("homebrew/cask\n")}
			}
			t.Errorf("unexpected brew call when sahil87/tap is absent: brew %v", req.Args)
			return proc.Result{ExitCode: 1}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, false); err != nil {
		t.Fatalf("runCheckUpdates err = %v, stderr: %q", err, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
	var brewCalls []proc.Request
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			brewCalls = append(brewCalls, c)
		}
	}
	if len(brewCalls) != 1 || len(brewCalls[0].Args) != 1 || brewCalls[0].Args[0] != "tap" {
		t.Fatalf("brew calls = %+v, want exactly 1 brew tap call across all concurrent targets", brewCalls)
	}
	assertBrewQuietEnv(t, brewCalls[0])
}

// --- managed tmux row --------------------------------------------------------

func TestCheckUpdates_ManagedTmux_ReleasedAndGithub(t *testing.T) {
	const tmuxManifest = `{
		"schema": 1,
		"generated_at": "2026-12-17T00:00:00Z",
		"tools": {
			"tmux": {"latest": "3.8a-hk3", "notify": "minor", "formula": "tmux"}
		}
	}`

	findTmuxItem := func(t *testing.T, raw []byte) checkUpdateItem {
		t.Helper()
		var report checkUpdatesReport
		if err := json.Unmarshal(raw, &report); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, string(raw))
		}
		for _, item := range report.Tools {
			if item.Name == releases.TmuxBinaryName {
				return item
			}
		}
		t.Fatalf("tmux row missing from tools[]:\n%s", string(raw))
		return checkUpdateItem{}
	}

	t.Run("managed absent with system 3.8a reports update_available and notable", func(t *testing.T) {
		t.Setenv(releases.EnvShllHome, t.TempDir())
		checkUpdatesManifestServer(t, http.StatusOK, tmuxManifest)
		installTmuxPathFake(t, "/usr/bin/tmux")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux 3.8a\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
			t.Fatalf("runCheckUpdates json err = %v, stderr=%q", err, stderr.String())
		}
		item := findTmuxItem(t, stdout.Bytes())
		if item.Formula != "tmux" || item.Installed != "3.8a" || item.Latest != "3.8a-hk3" || item.Notify != versions.NotifyMinor {
			t.Fatalf("tmux json = %+v", item)
		}
		if !item.UpdateAvailable || item.Notable == nil || !*item.Notable {
			t.Fatalf("tmux verdicts = update_available:%v notable:%v, want true/true", item.UpdateAvailable, item.Notable)
		}

		stdout.Reset()
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, false); err != nil {
			t.Fatalf("runCheckUpdates table err = %v", err)
		}
		if !strings.Contains(stdout.String(), "tmux") || !strings.Contains(stdout.String(), "3.8a -> 3.8a-hk3") || !strings.Contains(stdout.String(), checkStatusUpdate+checkStatusNotableSuffix) {
			t.Fatalf("expected tmux transition in table:\n%s", stdout.String())
		}
	})

	t.Run("managed absent with no system tmux reports installed=none and update_available", func(t *testing.T) {
		t.Setenv(releases.EnvShllHome, t.TempDir())
		checkUpdatesManifestServer(t, http.StatusOK, tmuxManifest)
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
			t.Fatalf("runCheckUpdates err = %v", err)
		}
		item := findTmuxItem(t, stdout.Bytes())
		if item.Installed != tmuxNoneInstalled || item.Latest != "3.8a-hk3" || !item.UpdateAvailable || item.Notable == nil || !*item.Notable {
			t.Fatalf("tmux json = %+v, want installed=none, update_available=true, notable=true", item)
		}
	})

	t.Run("managed behind (3.8a-hk1 -> 3.8a-hk3) reports update_available and notable", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "shll-home")
		t.Setenv(releases.EnvShllHome, home)
		seedDirectInstall(t, home, "tmux", "3.8a-hk1", map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		checkUpdatesManifestServer(t, http.StatusOK, tmuxManifest)
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
			t.Fatalf("runCheckUpdates err = %v", err)
		}
		item := findTmuxItem(t, stdout.Bytes())
		if item.Installed != "3.8a-hk1" || item.Latest != "3.8a-hk3" || !item.UpdateAvailable || item.Notable == nil || !*item.Notable {
			t.Fatalf("tmux json = %+v, want 3.8a-hk1 -> 3.8a-hk3 notable", item)
		}
	})

	t.Run("managed current (3.8a-hk3) reports up to date", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "shll-home")
		t.Setenv(releases.EnvShllHome, home)
		seedDirectInstall(t, home, "tmux", "3.8a-hk3", map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		checkUpdatesManifestServer(t, http.StatusOK, tmuxManifest)
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
			t.Fatalf("runCheckUpdates err = %v", err)
		}
		item := findTmuxItem(t, stdout.Bytes())
		if item.Installed != "3.8a-hk3" || item.Latest != "3.8a-hk3" || item.UpdateAvailable || item.Notable == nil || *item.Notable {
			t.Fatalf("tmux json = %+v, want up to date with notable=false", item)
		}

		stdout.Reset()
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, false); err != nil {
			t.Fatalf("runCheckUpdates table err = %v", err)
		}
		if !strings.Contains(stdout.String(), "3.8a-hk3") || !strings.Contains(stdout.String(), checkStatusUpToDate) {
			t.Fatalf("expected up to date tmux row:\n%s", stdout.String())
		}
	})

	t.Run("released backend falls back to GitHub redirect when manifest omits tmux", func(t *testing.T) {
		t.Setenv(releases.EnvShllHome, t.TempDir())
		checkUpdatesManifestServer(t, http.StatusOK, happyManifest)
		checkUpdatesRedirectServer(t, map[string]string{releases.TmuxRepo: "v3.8a-hk3"})
		installTmuxPathFake(t, "/usr/bin/tmux")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux 3.8a\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceReleased, true); err != nil {
			t.Fatalf("runCheckUpdates err = %v", err)
		}
		item := findTmuxItem(t, stdout.Bytes())
		if item.Installed != "3.8a" || item.Latest != "3.8a-hk3" || item.Notify != versions.NotifyMinor || !item.UpdateAvailable || item.Notable == nil || !*item.Notable {
			t.Fatalf("tmux fallback json = %+v", item)
		}
	})

	t.Run("github backend resolves managed tmux without notify or notable", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "shll-home")
		t.Setenv(releases.EnvShllHome, home)
		seedDirectInstall(t, home, "tmux", "3.8a-hk1", map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		checkUpdatesRedirectServer(t, map[string]string{releases.TmuxRepo: "v3.8a-hk3"})
		checkUpdatesManifestGuard(t)
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runCheckUpdates(context.Background(), &stdout, &stderr, sourceGithub, true); err != nil {
			t.Fatalf("runCheckUpdates github err = %v", err)
		}
		item := findTmuxItem(t, stdout.Bytes())
		if item.Installed != "3.8a-hk1" || item.Latest != "3.8a-hk3" || !item.UpdateAvailable || item.Notify != "" || item.Notable != nil {
			t.Fatalf("tmux github json = %+v, want notify/notable omitted", item)
		}
	})
}
