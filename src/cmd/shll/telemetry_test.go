package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/src/telemetry"
	"github.com/shllai/shll-cli/src/telemetry/telemetrytest"
)

// telemetryRig isolates the shared telemetry files, counts pings at a local
// server, stamps shll with a release version and fakes the roster's version
// probes.
func telemetryRig(t *testing.T, installed map[string]bool) *atomic.Int32 {
	t.Helper()
	var pings atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pings.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	telemetrytest.Isolate(t, server.URL)

	prevVersion, prevPath := version, proc.Path
	version = "v0.1.40"
	proc.Path = func(name string) string { return "/opt/tools/bin/" + name }
	t.Cleanup(func() { version, proc.Path = prevVersion, prevPath })
	installFakeRunner(t, listFake(installed))
	return &pings
}

func telemetryStatusText(t *testing.T) string {
	t.Helper()
	var stdout bytes.Buffer
	if err := runTelemetryStatus(context.Background(), &stdout, false); err != nil {
		t.Fatalf("runTelemetryStatus err = %v", err)
	}
	return stdout.String()
}

func TestTelemetryStatus_ShowsEachInstalledToolsPayload(t *testing.T) {
	installed := allInstalled()
	installed["gig"] = false
	pings := telemetryRig(t, installed)

	out := telemetryStatusText(t)
	for _, want := range []string{
		"Telemetry: on",
		"Install ID: not created yet",
		"Sent to: " + telemetry.Endpoint,
		"Public numbers: " + telemetry.Dashboard,
		`"tool":"shll","install_id":"","version":"0.1.40"`,
		`"tool":"hexokit","install_id":"","version":"0.1.0"`,
		`"tool":"fab-kit"`, `"tool":"wt"`, `"tool":"idea"`, `"tool":"tu"`, `"tool":"hop"`,
		`"install_id" is filled in once the ID exists.`,
		`hexokit also sends "clients"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status output is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"tool":"gig"`) || !strings.Contains(out, "no — "+notInstalledLabel) {
		t.Errorf("a tool that is not installed must show no payload:\n%s", out)
	}
	if strings.Contains(out, "rk-desktop") {
		t.Errorf("rk-desktop is not a telemetry tool:\n%s", out)
	}

	// Status is read-only: no ping, no ID, no file.
	if pings.Load() != 0 {
		t.Errorf("status sent %d pings", pings.Load())
	}
	path, _ := telemetry.ConfigPath()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("status created %s (stat err %v)", path, err)
	}
}

func TestTelemetryStatus_PayloadIsWhatIsSent(t *testing.T) {
	var body atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		body.Store(buf.String())
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	telemetrytest.Isolate(t, server.URL)
	prev := version
	version = "v0.1.40"
	t.Cleanup(func() { version = prev })
	installFakeRunner(t, listFake(map[string]bool{}))

	startTelemetry([]string{"list"}).Wait()
	sent, _ := body.Load().(string)
	if sent == "" {
		t.Fatal("shll sent no ping")
	}
	if out := telemetryStatusText(t); !strings.Contains(out, "  "+sent+"\n") {
		t.Errorf("status does not print the body that was sent\nsent: %s\nstatus:\n%s", sent, out)
	}
}

func TestTelemetryStatus_JSON(t *testing.T) {
	telemetryRig(t, allInstalled())
	var stdout bytes.Buffer
	if err := runTelemetryStatus(context.Background(), &stdout, true); err != nil {
		t.Fatalf("runTelemetryStatus err = %v", err)
	}
	var status telemetryStatus
	if err := json.Unmarshal(stdout.Bytes(), &status); err != nil {
		t.Fatalf("status --json is not JSON: %v\n%s", err, stdout.String())
	}
	if !status.Enabled || status.Endpoint != telemetry.Endpoint || status.Dashboard != telemetry.Dashboard {
		t.Errorf("status = %+v", status)
	}
	if len(status.Tools) != len(telemetry.Tools()) || status.Tools[0].Name != telemetryTool {
		t.Fatalf("status lists %d tools, want shll first and %d in all", len(status.Tools), len(telemetry.Tools()))
	}
	for _, tool := range status.Tools {
		var payload map[string]any
		if err := json.Unmarshal(tool.Payload, &payload); err != nil || payload["tool"] != tool.Name || !tool.Sends {
			t.Errorf("tool %s: sends=%v payload=%s err=%v", tool.Name, tool.Sends, tool.Payload, err)
		}
	}
}

func TestTelemetryStatus_UsesLegacyBinaryChannel(t *testing.T) {
	for _, name := range hexokitTool(t).LegacyNames {
		t.Run(name, func(t *testing.T) {
			telemetryRig(t, map[string]bool{name: true})
			proc.Path = func(binary string) string {
				if binary == name {
					return filepath.Join(t.TempDir(), "Cellar", "hexokit", "0.1.0", "bin", name)
				}
				return ""
			}
			out := telemetryStatusText(t)
			if !strings.Contains(out, `"tool":"hexokit","install_id":"","version":"0.1.0"`) || !strings.Contains(out, `"channel":"brew"`) {
				t.Errorf("status did not use the channel from %s:\n%s", name, out)
			}
		})
	}
}

func TestTelemetryDisableAndEnable(t *testing.T) {
	pings := telemetryRig(t, allInstalled())
	startTelemetry([]string{"list"}).Wait()
	if pings.Load() != 1 {
		t.Fatalf("%d pings before disabling, want 1", pings.Load())
	}

	var stdout, stderr bytes.Buffer
	if err := runTelemetryDisable(&stdout); err != nil {
		t.Fatalf("disable err = %v", err)
	}
	if !strings.Contains(stdout.String(), "Telemetry is off") {
		t.Errorf("disable printed %q", stdout.String())
	}
	out := telemetryStatusText(t)
	if !strings.Contains(out, "Telemetry: off — turned off with `shll telemetry disable`") ||
		!strings.Contains(out, "Install ID: not created yet") {
		t.Errorf("status after disable:\n%s", out)
	}

	stdout.Reset()
	t.Setenv("DO_NOT_TRACK", "1")
	if err := runTelemetryEnable(&stdout, &stderr); err != nil {
		t.Fatalf("enable err = %v", err)
	}
	if !strings.Contains(stdout.String(), "Telemetry is on") || !strings.Contains(stderr.String(), "DO_NOT_TRACK is set in this shell") {
		t.Errorf("enable printed %q / %q", stdout.String(), stderr.String())
	}
	if out := telemetryStatusText(t); !strings.Contains(out, "Telemetry: off — DO_NOT_TRACK is set in this shell") {
		t.Errorf("status under DO_NOT_TRACK:\n%s", out)
	}
	t.Setenv("DO_NOT_TRACK", "")
	if out := telemetryStatusText(t); !strings.Contains(out, "Telemetry: on") {
		t.Errorf("status after enable:\n%s", out)
	}
}

func TestStartTelemetry_CountsUseOnly(t *testing.T) {
	cases := []struct {
		args []string
		want int32
	}{
		{[]string{"list"}, 1},
		{[]string{"doctor", "--json"}, 1},
		{[]string{"update"}, 1},
		{[]string{"update", "wt"}, 1},
		{nil, 1},
		{[]string{"update", "--help"}, 0},
		{[]string{"shell-init", "zsh"}, 0},
		{[]string{"version"}, 0},
		{[]string{"--version"}, 0},
		{[]string{"-v"}, 0},
		{[]string{"skill"}, 0},
		{[]string{"skill", "wt"}, 0},
		{[]string{"telemetry", "flush"}, 0},
		{[]string{"update", "--", "-v"}, 1},
		{[]string{"help-dump"}, 0},
		{[]string{"telemetry", "status"}, 0},
		{[]string{"telemetry", "disable"}, 0},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			pings := telemetryRig(t, allInstalled())
			startTelemetry(tc.args).Wait()
			if got := pings.Load(); got != tc.want {
				t.Errorf("shll %v sent %d pings, want %d", tc.args, got, tc.want)
			}
		})
	}
}

func TestStartTelemetry_DevBuildSendsNothing(t *testing.T) {
	pings := telemetryRig(t, allInstalled())
	version = "v0.1.39-4-g1a2b3c4"
	startTelemetry([]string{"list"}).Wait()
	if pings.Load() != 0 {
		t.Errorf("a development build sent %d pings", pings.Load())
	}
	if out := telemetryStatusText(t); !strings.Contains(out, "no — development build") {
		t.Errorf("status of a development build:\n%s", out)
	}
}

func TestTelemetry_RootHelpListsIt(t *testing.T) {
	if !strings.Contains(rootLong, "shll telemetry") {
		t.Error("rootLong must list shll telemetry")
	}
}

// recordUse writes the file a tool leaves behind after a counted run, as if
// the uploader it started had not run yet.
func recordUse(t *testing.T, tool, version string) {
	t.Helper()
	dir, err := telemetry.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	body := `{"pending":{"day":"` + day + `","version":"` + version + `","channel":"other"}}`
	if err := os.WriteFile(filepath.Join(dir, tool+".json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTelemetryFlush_SendsWhatTheToolsRecorded(t *testing.T) {
	pings := telemetryRig(t, allInstalled())

	var stdout bytes.Buffer
	if err := runTelemetryFlush(context.Background(), &stdout); err != nil {
		t.Fatalf("flush err = %v", err)
	}
	if got := stdout.String(); got != "Nothing recorded today is waiting to be sent.\n" || pings.Load() != 0 {
		t.Errorf("flush with nothing recorded printed %q and sent %d pings", got, pings.Load())
	}

	recordUse(t, "wt", "0.1.9")
	recordUse(t, "hop", "0.2.9")
	if out := telemetryStatusText(t); !strings.Contains(out, "not sent yet") {
		t.Errorf("status does not show the recorded uses:\n%s", out)
	}

	stdout.Reset()
	if err := runTelemetryFlush(context.Background(), &stdout); err != nil {
		t.Fatalf("flush err = %v", err)
	}
	if got := stdout.String(); got != "wt: sent\nhop: sent\n" {
		t.Errorf("flush printed %q", got)
	}
	if pings.Load() != 2 {
		t.Errorf("flush sent %d pings, want 2", pings.Load())
	}
	if out := telemetryStatusText(t); strings.Contains(out, "not sent yet") {
		t.Errorf("status still shows recorded uses after the flush:\n%s", out)
	}

	// The switches that stop a tool stop the uploader as well.
	recordUse(t, "idea", "0.1.5")
	t.Setenv("DO_NOT_TRACK", "1")
	stdout.Reset()
	_ = runTelemetryFlush(context.Background(), &stdout)
	if got := stdout.String(); got != "idea: not sent — DO_NOT_TRACK is set\n" || pings.Load() != 2 {
		t.Errorf("flush under DO_NOT_TRACK printed %q and has sent %d pings", got, pings.Load())
	}
}

// `shll telemetry flush` is what the tools start in the background, so it
// must never record a use and start itself again.
func TestTelemetryFlush_IsNotAUseOfShll(t *testing.T) {
	pings := telemetryRig(t, allInstalled())
	startTelemetry([]string{"telemetry", "flush"}).Wait()
	if pings.Load() != 0 {
		t.Errorf("shll telemetry flush counted as use: %d pings", pings.Load())
	}
	if got := telemetry.UploaderCommand(); got != "shll telemetry flush" {
		t.Errorf("the tools start %q, but the command here is `shll telemetry flush`", got)
	}
}

// `shll telemetry flush --detach` is what the tools run: it starts the upload
// as a process of its own and returns before that process has done anything.
func TestTelemetryFlush_DetachStartsTheUploadAndReturns(t *testing.T) {
	out := filepath.Join(t.TempDir(), "argv")
	fake := filepath.Join(t.TempDir(), "shll")
	script := "#!/bin/sh\n/bin/sleep 0.3\nprintf '%s ' \"$@\" > " + out + "\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prev := selfExecutable
	selfExecutable = func() (string, error) { return fake, nil }
	t.Cleanup(func() { selfExecutable = prev })

	began := time.Now()
	if err := runTelemetryFlushDetached(); err != nil {
		t.Fatalf("detach err = %v", err)
	}
	if waited := time.Since(began); waited > 150*time.Millisecond {
		t.Errorf("--detach waited %v for the upload", waited)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(out); err == nil && len(data) > 0 {
			if got := strings.TrimSpace(string(data)); got != "telemetry flush" {
				t.Errorf("the upload was started with %q", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the upload was never started")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// A shll that cannot start itself says so, and the tool falls back.
	selfExecutable = func() (string, error) { return filepath.Join(t.TempDir(), "missing"), nil }
	if err := runTelemetryFlushDetached(); err == nil {
		t.Error("--detach reported success although nothing could be started")
	}
}

func TestTelemetryFlush_HasTheDetachFlag(t *testing.T) {
	cmd, _, err := newTelemetryCmd().Find([]string{"flush"})
	if err != nil || cmd.Flags().Lookup(detachFlag) == nil {
		t.Fatalf("`shll telemetry flush` has no --%s flag (find err %v)", detachFlag, err)
	}
}
