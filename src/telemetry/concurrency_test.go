package telemetry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

func blockResponse(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	started, released := make(chan struct{}), make(chan struct{})
	var firstRequest, firstRelease sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		firstRequest.Do(func() { close(started) })
		<-released
		w.WriteHeader(http.StatusNoContent)
	}))
	release := func() { firstRelease.Do(func() { close(released) }) }
	t.Cleanup(server.Close)
	t.Cleanup(release)
	hook.Endpoint = server.URL
	return started, release
}

func await(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(requestTimeout):
		t.Fatal("timed out waiting for telemetry")
	}
}

func TestAbandonedRunCannotRecordLateResponse(t *testing.T) {
	newRig(t)
	started, release := blockResponse(t)
	path, _ := toolStatePath("wt")
	run := Start("wt", "0.1.8", nil)
	await(t, started)
	run.Wait()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	release()
	await(t, run.worker.done)
	if got := readToolState(path); got.Day != "" || got.Attempt == "" {
		t.Errorf("abandoned request changed its reservation: %+v", got)
	}
	otherPath, _ := toolStatePath("wt")
	if _, err := os.Stat(otherPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("abandoned request wrote to the new state directory: %v", err)
	}
}

func TestSendRetiresWhenResponseBodyStalls(t *testing.T) {
	r := newRig(t)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(http.StatusGone)
		w.(http.Flusher).Flush()
		<-release
	}))
	t.Cleanup(server.Close)
	defer close(release)
	hook.Endpoint = server.URL
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	outcome, reason := Send(ctx, "wt", "1.2.3", nil)
	r.expect(outcome, reason, Retired, ReasonNone)
	if got := r.state("wt"); got.Retired != "1.2.3" || got.Attempt != "" {
		t.Errorf("response headers did not record retirement: %+v", got)
	}
}

func TestCompletionUsesPlannedPaths(t *testing.T) {
	r := newRig(t)
	started, release := blockResponse(t)
	path, _ := toolStatePath("wt")
	run := Start("wt", "0.1.8", nil)
	await(t, started)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	release()
	await(t, run.worker.done)
	if got := readToolState(path); got.Day != r.now.Format(dayLayout) || got.Attempt != "" {
		t.Errorf("completed request did not update the original state: %+v", got)
	}
	otherPath, _ := toolStatePath("wt")
	if _, err := os.Stat(otherPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("completed request wrote to the new state directory: %v", err)
	}
}

func TestRigJoinsAnUploadWithoutWait(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		close(started)
		<-req.Context().Done()
	}))
	t.Cleanup(server.Close)
	var run *Run
	t.Run("exits with a request in flight", func(t *testing.T) {
		newRig(t)
		hook.Endpoint = server.URL
		run = Start("wt", "1.2.3", nil)
		await(t, started)
	})
	if run == nil || run.worker == nil {
		t.Fatal("the in-process upload never started")
	}
	select {
	case <-run.worker.done:
	default:
		run.worker.cancel()
		await(t, run.worker.done)
		t.Error("the upload outlived the fixture")
	}
}

func TestDisableDiscardsInFlightCompletion(t *testing.T) {
	for _, enable := range []bool{false, true} {
		name := "disabled"
		if enable {
			name = "new install ID"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			started, release := blockResponse(t)
			run := Start("wt", "0.1.8", nil)
			await(t, started)
			if err := Disable(); err != nil {
				t.Fatal(err)
			}
			if enable {
				if err := Enable(); err != nil {
					t.Fatal(err)
				}
				hook.Endpoint = r.collector.URL
				outcome, reason := r.send("hop", "1.2.3")
				r.expect(outcome, reason, Sent, ReasonNone)
			}
			release()
			await(t, run.worker.done)
			path, _ := toolStatePath("wt")
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("late response recreated forgotten history: %v", err)
			}
		})
	}
}

func TestStaleCompletionPreservesNewerAttemptAndRetirement(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	old, reason := plan("wt", "1.2.3", nil)
	if reason != ReasonNone {
		t.Fatal(reason)
	}
	oldPayload, oldID, reason, err := old.reserve(ctx, other)
	if reason != ReasonNone || err != nil {
		t.Fatalf("first reservation: %q, %v", reason, err)
	}
	r.now = r.now.Add(retryAfter)
	newer, reason := plan("wt", "1.2.4", nil)
	if reason != ReasonNone {
		t.Fatal(reason)
	}
	newPayload, newID, reason, err := newer.reserve(ctx, other)
	if reason != ReasonNone || err != nil {
		t.Fatalf("second reservation: %q, %v", reason, err)
	}
	old.complete(ctx, oldPayload, oldID, Sent)
	if st := r.state("wt"); st.AttemptID != newID || st.Day != "" {
		t.Fatalf("stale completion changed the newer reservation: %+v", st)
	}
	newer.complete(ctx, newPayload, newID, Retired)
	old.complete(ctx, oldPayload, oldID, Sent)
	if st := r.state("wt"); st.Retired != "1.2.4" || st.Day != "" || st.Attempt != "" {
		t.Errorf("stale completion changed the retirement: %+v", st)
	}
}

func TestCompletionClearsOnlyUsesTheAnswerCovers(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		outcome       Outcome
		nextDay, keep bool
	}{
		{name: "accepted on the same day", version: "1.2.4", outcome: Sent},
		{name: "accepted on the previous day", version: "1.2.3", outcome: Sent, nextDay: true, keep: true},
		{name: "rejected on the previous day", version: "1.2.3", outcome: Rejected, nextDay: true, keep: true},
		{name: "retired release covers an older release", version: "1.2.2", outcome: Retired},
		{name: "retired release covers an older release the next day", version: "1.2.2", outcome: Retired, nextDay: true},
		{name: "retired release leaves a newer release", version: "1.2.4", outcome: Retired, keep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			countKicks(t)
			ctx := context.Background()
			j, reason := plan("wt", "1.2.3", nil)
			if reason != ReasonNone {
				t.Fatal(reason)
			}
			if !tc.nextDay {
				Start("wt", tc.version, nil).Wait()
			}
			p, id, reason, err := j.reserve(ctx, other)
			if reason != ReasonNone || err != nil {
				t.Fatalf("reservation: %q, %v", reason, err)
			}
			if tc.nextDay {
				r.now = r.now.Add(24 * time.Hour)
				Start("wt", tc.version, nil).Wait()
			}
			before := r.state("wt").Pending
			if before == nil {
				t.Fatal("no pending use before completion")
			}
			j.complete(ctx, p, id, tc.outcome)
			state := r.state("wt")
			if tc.keep && (state.Pending == nil || *state.Pending != *before) || !tc.keep && state.Pending != nil {
				t.Errorf("completion left pending %+v, previous %+v, wanted to keep it: %t", state.Pending, before, tc.keep)
			}
			if state.AttemptID != "" || state.Attempt != "" {
				t.Errorf("completion left an attempt: %+v", state)
			}
		})
	}
}

func TestCompletionWithAUseRecordedDuringTheRequest(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		status        int
		outcome       Outcome
		keep          bool
	}{
		{name: "204 answers the day", version: "1.2.4", status: http.StatusNoContent, outcome: Sent},
		{name: "400 answers the day", version: "1.2.2", status: http.StatusBadRequest, outcome: Rejected},
		{name: "410 keeps a newer release", version: "1.2.4", status: http.StatusGone, outcome: Retired, keep: true},
		{name: "410 covers an older release", version: "1.2.2", status: http.StatusGone, outcome: Retired},
		{name: "no answer keeps the new use", version: "1.2.4", outcome: Failed, keep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			kicks := countKicks(t)
			Start("wt", "1.2.3", nil).Wait()
			want := *r.state("wt").Pending
			want.Version, want.Channel = tc.version, channelBrew
			r.collector.answer(tc.status)
			post := func(ctx context.Context, endpoint, agent string, body []byte) (int, bool) {
				r.now = r.now.Add(time.Minute)
				exe := filepath.Join(r.home, "Cellar", "wt", "bin", "wt")
				StartFrom("wt", tc.version, exe, nil).Wait()
				if use := r.state("wt").Pending; use == nil || *use != want || *kicks != 1 {
					t.Errorf("during the request: use %+v, want %+v, kicks %d", use, want, *kicks)
				}
				if tc.outcome == Failed {
					return 0, false
				}
				return testPost(ctx, endpoint, agent, body)
			}
			got := (engine{}).Flush(context.Background(), post)
			if len(got) != 1 || got[0].Outcome != tc.outcome {
				t.Fatalf("flush: %+v, want outcome %d", got, tc.outcome)
			}
			if use := r.state("wt").Pending; tc.keep && (use == nil || *use != want) || !tc.keep && use != nil {
				t.Errorf("after completion: pending %+v, want to keep %+v: %t", use, want, tc.keep)
			}
		})
	}
}

func TestPlanBeforeDisableCannotCreateID(t *testing.T) {
	r := newRig(t)
	j, reason := plan("wt", "1.2.3", nil)
	if reason != ReasonNone {
		t.Fatal(reason)
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	outcome, reason, _ := j.run(context.Background(), testPost)
	r.expect(outcome, reason, Skipped, ReasonDisabled)
	if cfg, err := machineConfig(); err != nil || !cfg.Disabled || cfg.InstallID != "" {
		t.Errorf("planned request changed opt-out: %+v, %v", cfg, err)
	}
	if count := r.collector.count(); count != 0 {
		t.Errorf("%d requests after Disable", count)
	}
}

func TestInspectReportsStandingReasons(t *testing.T) {
	r := newRig(t)
	r.send("wt", "1.2.3")
	r.collector.answer(http.StatusTooManyRequests)
	r.send("hop", "1.2.3")
	for tool, want := range map[string]Reason{"wt": ReasonSentToday, "hop": ReasonRetryLater} {
		outcome, reason := r.send(tool, "1.2.3")
		r.expect(outcome, reason, Skipped, want)
		if got := Inspect(tool, "1.2.3", "", nil).Off; got != ReasonNone {
			t.Errorf("Inspect(%q).Off = %q, want no standing reason", tool, got)
		}
	}
}

func TestNoticeWriteFailureLeavesGraceUnstarted(t *testing.T) {
	r := newRig(t)
	path, _ := noticePath()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	stderrIsTerminal = func() bool { return true }
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	noticeOut = file
	Start("wt", "1.2.3", nil).Wait()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed write left a notice marker: %v", err)
	}
	r.now = r.now.Add(NoticeGrace)
	if outcome, reason := r.send("wt", "1.2.3"); outcome != Skipped || reason != ReasonNoNotice {
		t.Fatalf("failed notice made a later send eligible: %d, %q", outcome, reason)
	}
	noticeOut = r.notice
	Start("wt", "1.2.3", nil).Wait()
	if shown, ok := NoticeShownAt(); !ok || !shown.Equal(r.now) || r.notice.String() != Notice {
		t.Errorf("retry did not show and record the notice: %v, %v", shown, ok)
	}
}
