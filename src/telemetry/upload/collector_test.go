package upload_test

import (
	"context"
	"os"
	"testing"

	"github.com/shllai/shll-cli/src/telemetry"
	"github.com/shllai/shll-cli/src/telemetry/telemetrytest"
	"github.com/shllai/shll-cli/src/telemetry/upload"
)

// collectorEnv names a running collector to test against, for example
// http://localhost:8787/v1/ping from `pnpm dev` in the collector's repo. It is
// read by this test file only, so no built tool can be pointed elsewhere.
const collectorEnv = "SHLL_TELEMETRY_TEST_COLLECTOR"

// TestAgainstACollector takes the whole path against a real collector: every
// command-line tool records a use and the uploader sends it, then HexoKit
// sends its own ping and a follow-up for new client kinds. Every ping must be
// accepted, which is the collector's validation agreeing with this sender.
func TestAgainstACollector(t *testing.T) {
	endpoint := os.Getenv(collectorEnv)
	if endpoint == "" {
		t.Skipf("set %s to a collector's /v1/ping URL to run", collectorEnv)
	}
	telemetrytest.Isolate(t, endpoint)

	for _, tool := range telemetry.Tools() {
		if tool == "hexokit" {
			continue
		}
		telemetry.Start(tool, "1.2.3", []string{"list"}).Wait()
		report := telemetry.Inspect(tool, "1.2.3", "", nil)
		if report.LastDay == "" || report.RecordedDay != "" {
			t.Errorf("%s: last day %q, still recorded %q; want sent and nothing left over", tool, report.LastDay, report.RecordedDay)
		}
	}
	if left := upload.Flush(context.Background()); len(left) != 0 {
		t.Errorf("uses were left to send after every tool ran: %+v", left)
	}

	clients := []telemetry.Client{{Surface: "browser", OS: "macos", Browser: "chrome", Form: "desktop"}}
	if outcome, reason := upload.Send(context.Background(), "hexokit", "1.2.3", clients); outcome != telemetry.Sent {
		t.Errorf("hexokit: outcome %d (%q), want accepted", outcome, reason)
	}
	if outcome, reason := upload.Send(context.Background(), "hexokit", "1.2.3", clients); outcome != telemetry.Skipped || reason != telemetry.ReasonSentToday {
		t.Errorf("hexokit, same kinds again: outcome %d (%q)", outcome, reason)
	}
	more := []telemetry.Client{{Surface: "shell", OS: "linux", Browser: "electron", Form: "desktop"}, {Surface: "pwa", OS: "ios", Browser: "safari", Form: "mobile"}}
	if outcome, reason := upload.Send(context.Background(), "hexokit", "1.2.3", more); outcome != telemetry.Sent {
		t.Errorf("hexokit, new client kinds: outcome %d (%q), want accepted", outcome, reason)
	}

	machine := telemetry.ReadMachine()
	if machine.InstallID == "" {
		t.Fatal("no install ID after the run")
	}
	t.Logf("install ID used: %s", machine.InstallID)
}
