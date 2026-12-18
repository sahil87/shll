// Package telemetrytest lets a tool's tests exercise its telemetry wiring
// against a local server. Import it from test files only: it is the single
// way to move the endpoint, and it needs a *testing.T to do it.
package telemetrytest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/shllai/shll-cli/src/telemetry"
	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
	"github.com/shllai/shll-cli/src/telemetry/upload"
)

// An isolated test owns clock restoration so it can join its uploads first.
var clockOwner testing.TB

// Isolate points the sender at endpoint for the rest of the test and gives it
// a private home: a temporary HOME and XDG_STATE_HOME, DO_NOT_TRACK and CI
// cleared, and the notice recorded as shown long enough ago for sending to be
// on. It returns the temporary home.
//
// A tool normally records its use and starts `shll telemetry flush` in the
// background. Under Isolate the upload runs in the test's own process
// instead, so the test server sees the ping and Run.Wait gives it up to
// 300 ms, without a shll binary on PATH.
func Isolate(t testing.TB, endpoint string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("CI", "")
	previousEndpoint, previousKick, previousNow := hook.Endpoint, hook.Kick, hook.Now
	previousOwner := clockOwner
	clockOwner = t
	ctx, cancelUploads := context.WithCancel(context.Background())
	var uploads sync.WaitGroup
	hook.Endpoint = endpoint
	hook.Kick = func() (<-chan struct{}, func()) {
		ctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		uploads.Add(1)
		go func() {
			defer uploads.Done()
			defer close(done)
			defer cancel()
			upload.Flush(ctx)
		}()
		return done, cancel
	}
	t.Cleanup(func() {
		cancelUploads()
		uploads.Wait()
		hook.Endpoint, hook.Kick, hook.Now = previousEndpoint, previousKick, previousNow
		clockOwner = previousOwner
	})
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
	if clockOwner != t {
		t.Cleanup(func() { hook.Now = previous })
	}
}
