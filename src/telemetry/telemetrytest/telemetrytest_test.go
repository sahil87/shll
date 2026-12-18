package telemetrytest_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shllai/shll-cli/src/telemetry"
	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
	"github.com/shllai/shll-cli/src/telemetry/telemetrytest"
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

type uploadCleanupProbe struct {
	started, release chan struct{}
	finished         chan bool
	isolated         func() bool
}

func (*uploadCleanupProbe) Send(context.Context, hook.Post, string, string, []telemetry.Client) (telemetry.Outcome, telemetry.Reason) {
	return telemetry.Skipped, telemetry.ReasonNone
}

func (p *uploadCleanupProbe) Flush(ctx context.Context, _ hook.Post) []telemetry.Flushed {
	p.started <- struct{}{}
	select {
	case <-ctx.Done():
		p.finished <- p.isolated()
	case <-p.release:
		p.finished <- false
	}
	return nil
}

func TestIsolateCancelsAndJoinsEveryUploadBeforeRestoring(t *testing.T) {
	const endpoint = "http://127.0.0.1:8080/v1/ping"
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	previous := hook.Engine
	t.Cleanup(func() { hook.Engine = previous })
	probe := &uploadCleanupProbe{started: make(chan struct{}, 2), release: make(chan struct{}), finished: make(chan bool, 2)}
	hook.Engine = probe

	t.Run("exits without calling Wait", func(t *testing.T) {
		var started int
		t.Cleanup(func() {
			close(probe.release)
			for i := 0; i < started; i++ {
				if isolated := <-probe.finished; !isolated {
					t.Error("upload was not canceled and joined while the fixture was still active")
				}
			}
		})
		home := telemetrytest.Isolate(t, endpoint)
		now := time.Now().Add(time.Hour)
		telemetrytest.SetNow(t, func() time.Time { return now })
		probe.isolated = func() bool {
			return os.Getenv("HOME") == home && os.Getenv("XDG_STATE_HOME") == "" &&
				hook.Endpoint == endpoint && hook.Kick != nil && hook.Now().Equal(now)
		}
		for _, tool := range []string{"wt", "hop"} {
			telemetry.Start(tool, "1.2.3", nil)
			select {
			case <-probe.started:
				started++
			case <-time.After(5 * time.Second):
				t.Fatal("isolated upload never started")
			}
		}
	})
}
