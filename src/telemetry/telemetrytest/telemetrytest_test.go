package telemetrytest_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sahil87/shll/src/telemetry"
	"github.com/sahil87/shll/src/telemetry/telemetrytest"
)

// A tool's own test looks like this: a local server, Isolate, then the two
// calls its main makes.
func TestIsolateLetsAToolTestItsWiring(t *testing.T) {
	var pings atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pings.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	telemetrytest.Isolate(t, server.URL)

	telemetry.Start("wt", "1.2.3", []string{"list"}).Wait()
	telemetry.Start("wt", "1.2.3", []string{"list"}).Wait()
	if got := pings.Load(); got != 1 {
		t.Errorf("%d pings on one day, want 1", got)
	}

	telemetrytest.SetNow(t, func() time.Time { return time.Now().Add(24 * time.Hour) })
	telemetry.Start("wt", "1.2.3", []string{"list"}).Wait()
	if got := pings.Load(); got != 2 {
		t.Errorf("%d pings after a day passed, want 2", got)
	}

	t.Setenv("DO_NOT_TRACK", "1")
	telemetrytest.SetNow(t, func() time.Time { return time.Now().Add(48 * time.Hour) })
	telemetry.Start("wt", "1.2.3", []string{"list"}).Wait()
	if got := pings.Load(); got != 2 {
		t.Errorf("DO_NOT_TRACK=1 still sent: %d pings", got)
	}
}
