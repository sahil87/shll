// Package telemetrytest lets a tool's tests exercise its telemetry wiring
// against a local server. Import it from test files only: it is the single
// way to move the endpoint, and it needs a *testing.T to do it.
package telemetrytest

import (
	"testing"
	"time"

	"github.com/sahil87/shll/src/telemetry"
	"github.com/sahil87/shll/src/telemetry/internal/hook"
)

// Isolate points the sender at endpoint for the rest of the test and gives it
// a private home: a temporary HOME and XDG_STATE_HOME, DO_NOT_TRACK and CI
// cleared, and the notice recorded as shown long enough ago for sending to be
// on. It returns the temporary home.
func Isolate(t testing.TB, endpoint string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("CI", "")
	previous := hook.Endpoint
	hook.Endpoint = endpoint
	t.Cleanup(func() { hook.Endpoint = previous })
	if err := telemetry.MarkNoticeShown(hook.Now().Add(-2 * telemetry.NoticeGrace)); err != nil {
		t.Fatalf("record the telemetry notice: %v", err)
	}
	return home
}

// SetNow replaces the sender's clock for the rest of the test.
func SetNow(t testing.TB, now func() time.Time) {
	t.Helper()
	previous := hook.Now
	hook.Now = now
	t.Cleanup(func() { hook.Now = previous })
}
