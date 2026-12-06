package telemetry

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/sahil87/shll/src/telemetry/internal/hook"
)

// collectorEnv names a running collector to test against, for example
// http://localhost:8787/v1/ping from `pnpm dev` in the collector's repo. It is
// read by this test file only, so no built tool can be pointed elsewhere.
const collectorEnv = "SHLL_TELEMETRY_TEST_COLLECTOR"

// TestAgainstACollector sends one real ping per tool, then HexoKit's
// follow-up for a new client kind. Every one must be accepted, which is the
// collector's own validation agreeing with this sender's payload.
func TestAgainstACollector(t *testing.T) {
	endpoint := os.Getenv(collectorEnv)
	if endpoint == "" {
		t.Skipf("set %s to a collector's /v1/ping URL to run", collectorEnv)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("CI", "")
	previous := hook.Endpoint
	hook.Endpoint = endpoint
	t.Cleanup(func() { hook.Endpoint = previous })
	if err := MarkNoticeShown(time.Now().Add(-2 * NoticeGrace)); err != nil {
		t.Fatal(err)
	}

	for _, tool := range Tools() {
		var clients []Client
		if tool == "hexokit" {
			clients = []Client{{Surface: "browser", OS: "macos", Browser: "chrome", Form: "desktop"}}
		}
		if outcome, reason := Send(context.Background(), tool, "1.2.3", clients); outcome != Sent {
			t.Errorf("%s: outcome %d (%q), want accepted", tool, outcome, reason)
		}
		if outcome, reason := Send(context.Background(), tool, "1.2.3", clients); outcome != Skipped || reason != ReasonSentToday {
			t.Errorf("%s: second send the same day: outcome %d (%q)", tool, outcome, reason)
		}
	}

	more := []Client{{Surface: "shell", OS: "linux", Browser: "electron", Form: "desktop"}, {Surface: "pwa", OS: "ios", Browser: "safari", Form: "mobile"}}
	if outcome, reason := Send(context.Background(), "hexokit", "1.2.3", more); outcome != Sent {
		t.Errorf("hexokit, new client kinds: outcome %d (%q), want accepted", outcome, reason)
	}

	cfg, err := machineConfig()
	if err != nil || cfg.InstallID == "" {
		t.Fatalf("config after the run: %+v, %v", cfg, err)
	}
	t.Logf("install ID used: %s", cfg.InstallID)
}
