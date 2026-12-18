package upload_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/shllai/shll-cli/src/telemetry"
	"github.com/shllai/shll-cli/src/telemetry/telemetrytest"
	"github.com/shllai/shll-cli/src/telemetry/upload"
)

type server struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	bodies []map[string]any
	agents []string
}

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{status: http.StatusNoContent}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(data, &body)
		s.mu.Lock()
		s.bodies = append(s.bodies, body)
		s.agents = append(s.agents, r.Method+" "+r.Header.Get("Content-Type")+" "+r.Header.Get("User-Agent"))
		status := s.status
		s.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func TestARecordedUseIsUploaded(t *testing.T) {
	s := newServer(t)
	telemetrytest.Isolate(t, s.URL)

	telemetry.Start("wt", "v0.1.9", []string{"create"}).Wait()
	if s.count() != 1 {
		t.Fatalf("%d pings, want 1", s.count())
	}
	if got := s.agents[0]; got != "POST application/json wt/0.1.9" {
		t.Errorf("request was %q", got)
	}
	body := s.bodies[0]
	if body["tool"] != "wt" || body["version"] != "0.1.9" || len(body) != 7 {
		t.Errorf("ping body: %v", body)
	}
	if left := upload.Flush(context.Background()); len(left) != 0 {
		t.Errorf("flush after the upload still found work: %+v", left)
	}
}

func TestSendCarriesTheDaysClientKinds(t *testing.T) {
	s := newServer(t)
	telemetrytest.Isolate(t, s.URL)
	chrome := telemetry.Client{Surface: "browser", OS: "macos", Browser: "chrome", Form: "desktop"}
	phone := telemetry.Client{Surface: "pwa", OS: "ios", Browser: "safari", Form: "mobile"}

	if outcome, reason := upload.Send(context.Background(), "hexokit", "3.30.0", []telemetry.Client{chrome}); outcome != telemetry.Sent {
		t.Fatalf("first send: outcome %d (%q)", outcome, reason)
	}
	if outcome, reason := upload.Send(context.Background(), "hexokit", "3.30.0", []telemetry.Client{chrome}); outcome != telemetry.Skipped || reason != telemetry.ReasonSentToday {
		t.Fatalf("same kind again: outcome %d (%q)", outcome, reason)
	}
	if outcome, _ := upload.Send(context.Background(), "hexokit", "3.30.0", []telemetry.Client{phone}); outcome != telemetry.Sent {
		t.Fatalf("a new kind: outcome %d", outcome)
	}
	if got := len(s.bodies[1]["clients"].([]any)); got != 2 {
		t.Errorf("second ping carried %d kinds, want the cumulative 2", got)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	elsewhere := newServer(t)
	redirect := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	defer redirect.Close()
	telemetrytest.Isolate(t, redirect.URL)

	if outcome, _ := upload.Send(context.Background(), "hexokit", "3.30.0", []telemetry.Client{{Surface: "browser"}}); outcome != telemetry.Failed {
		t.Errorf("outcome %d, want a failure", outcome)
	}
	if elsewhere.count() != 0 {
		t.Error("the ping followed a redirect to another host")
	}
}

func TestAnAnswerThatNeverComesIsAbandoned(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	telemetrytest.Isolate(t, slow.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	began := time.Now()
	outcome, _ := upload.Send(ctx, "hexokit", "3.30.0", []telemetry.Client{{Surface: "browser"}})
	if outcome != telemetry.Failed || time.Since(began) > 2*time.Second {
		t.Errorf("outcome %d after %v, want a failure once the context ends", outcome, time.Since(began))
	}
}
