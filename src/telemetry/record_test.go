package telemetry

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

// countKicks replaces the uploader with a counter, so a test can see what a
// tool does on its own: record, and ask for an upload.
func countKicks(t *testing.T) *int {
	t.Helper()
	kicks := 0
	previous := hook.Kick
	hook.Kick = func() (<-chan struct{}, func()) {
		kicks++
		done := make(chan struct{})
		close(done)
		return done, func() {}
	}
	t.Cleanup(func() { hook.Kick = previous })
	return &kicks
}

func TestAToolRecordsAndTheUploaderSends(t *testing.T) {
	r := newRig(t)
	kicks := countKicks(t)

	Start("wt", "v0.1.8", []string{"create"}).Wait()
	if r.collector.count() != 0 {
		t.Fatalf("the tool itself made %d requests", r.collector.count())
	}
	use := r.state("wt").Pending
	if use == nil || use.Day != "2026-12-06" || use.Version != "0.1.8" || use.Channel != "other" {
		t.Fatalf("recorded use: %+v", use)
	}
	if *kicks != 1 {
		t.Fatalf("the uploader was started %d times, want 1", *kicks)
	}
	if cfg, _ := machineConfig(); cfg.InstallID != "" {
		t.Error("recording a use created the install ID; only an upload does")
	}

	// More runs the same day neither record again nor start the uploader again.
	Start("wt", "v0.1.8", []string{"list"}).Wait()
	Start("wt", "v0.1.8", []string{"delete", "x"}).Wait()
	if *kicks != 1 {
		t.Errorf("the uploader was started %d times on one day, want 1", *kicks)
	}

	flushed := flush(context.Background())
	if len(flushed) != 1 || flushed[0].Tool != "wt" || flushed[0].Outcome != Sent {
		t.Fatalf("flush: %+v", flushed)
	}
	req, fields := r.collector.last(t)
	if fields["tool"] != "wt" || fields["version"] != "0.1.8" || fields["channel"] != "other" || req.userAgent != "wt/0.1.8" {
		t.Errorf("uploaded ping: %s (user agent %q)", req.body, req.userAgent)
	}
	if got := r.state("wt"); got.Day != "2026-12-06" || got.Pending != nil {
		t.Errorf("state after the upload: %+v", got)
	}

	// Once answered, the day is done: nothing to record, nothing to send.
	Start("wt", "v0.1.8", []string{"list"}).Wait()
	if got := flush(context.Background()); len(got) != 0 || *kicks != 1 || r.collector.count() != 1 {
		t.Errorf("after the day was answered: flush %+v, %d kicks, %d requests", got, *kicks, r.collector.count())
	}

	r.now = r.now.Add(24 * time.Hour)
	Start("wt", "v0.1.8", []string{"list"}).Wait()
	if *kicks != 2 || r.state("wt").Pending == nil {
		t.Errorf("the next day: %d kicks, state %+v", *kicks, r.state("wt"))
	}
}

func TestFlushSendsEveryRecordedToolUnderOneID(t *testing.T) {
	r := newRig(t)
	countKicks(t)
	for _, tool := range []string{"hop", "idea", "wt"} {
		Start(tool, "1.2.3", nil).Wait()
	}
	flushed := flush(context.Background())
	if len(flushed) != 3 {
		t.Fatalf("flush handled %d tools, want 3: %+v", len(flushed), flushed)
	}
	ids := map[string]bool{}
	r.collector.mu.Lock()
	for _, req := range r.collector.requests {
		ids[string(req.body[strings.Index(string(req.body), `"install_id"`):][:52])] = true
	}
	r.collector.mu.Unlock()
	if r.collector.count() != 3 || len(ids) != 1 {
		t.Errorf("%d requests under %d install IDs, want 3 under 1", r.collector.count(), len(ids))
	}
}

func TestFlushCarriesTheRecordedChannel(t *testing.T) {
	r := newRig(t)
	countKicks(t)
	Start("fab-kit", "2.34.0", nil).Wait()
	path, _ := toolStatePath("fab-kit")
	state := readToolState(path)
	state.Pending.Channel = "brew"
	if err := writeJSON(context.Background(), path, state, privateDir); err != nil {
		t.Fatal(err)
	}
	flush(context.Background())
	if _, fields := r.collector.last(t); fields["channel"] != "brew" {
		t.Errorf("uploaded channel %v, want the recorded brew", fields["channel"])
	}
}

func TestAUseFromAnEarlierDayIsDropped(t *testing.T) {
	r := newRig(t)
	countKicks(t)
	Start("wt", "0.1.8", nil).Wait()
	r.now = r.now.Add(24 * time.Hour)
	flushed := flush(context.Background())
	if len(flushed) != 1 || flushed[0].Outcome != Skipped || flushed[0].Reason != ReasonStale {
		t.Fatalf("flush: %+v", flushed)
	}
	if r.collector.count() != 0 || r.state("wt").Pending != nil {
		t.Errorf("a stale use: %d requests, state %+v", r.collector.count(), r.state("wt"))
	}
}

func TestRecordRechecksOptOutAfterPlanning(t *testing.T) {
	r := newRig(t)
	j, reason := plan("wt", "1.2.3", nil)
	if reason != ReasonNone {
		t.Fatal(reason)
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if kick := j.record(); kick || r.state("wt").Pending != nil {
		t.Fatalf("planned run crossed the opt-out: kick %t, state %+v", kick, r.state("wt"))
	}
	if err := Enable(); err != nil {
		t.Fatal(err)
	}
	if got := flush(context.Background()); len(got) != 0 || r.collector.count() != 0 {
		t.Errorf("re-enabling found a use to upload: %+v", got)
	}
}

func TestFlushDoesNotRetryAForgottenUse(t *testing.T) {
	for _, newDay := range []bool{false, true} {
		name := "no replacement"
		if newDay {
			name = "replacement on the next day"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			countKicks(t)
			Start("wt", "1.2.3", nil).Wait()
			plannedAt := r.now
			var want *pendingUse
			hook.Now = func() time.Time {
				// Flush has read Pending and is sampling the planning time.
				hook.Now = func() time.Time { return r.now }
				if err := Disable(); err != nil {
					t.Fatal(err)
				}
				if err := Enable(); err != nil {
					t.Fatal(err)
				}
				if newDay {
					r.now = r.now.Add(24 * time.Hour)
					Start("wt", "1.2.4", nil).Wait()
					want = r.state("wt").Pending
				}
				return plannedAt
			}
			got := flush(context.Background())
			if len(got) != 1 || got[0].Outcome != Skipped || r.collector.count() != 0 {
				t.Errorf("flush reserved an outdated use: %+v, %d requests", got, r.collector.count())
			}
			state := r.state("wt")
			if state.Attempt != "" || state.AttemptID != "" || (want == nil) != (state.Pending == nil) ||
				(want != nil && state.Pending != nil && *state.Pending != *want) {
				t.Errorf("flush changed state: %+v, pending %+v, want %+v", state, state.Pending, want)
			}
			if cfg, err := machineConfig(); err != nil || cfg.InstallID != "" {
				t.Errorf("flush created an install ID: %+v, %v", cfg, err)
			}
		})
	}
}

func TestFlushRetriesASameDayReplacementOnlyOnce(t *testing.T) {
	for _, twice := range []bool{false, true} {
		name := "uploads the replacement"
		if twice {
			name = "keeps a second replacement"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			kicks := countKicks(t)
			Start("wt", "1.2.3", nil).Wait()
			kicked := r.state("wt").Pending.Kicked
			exe := filepath.Join(r.home, "Cellar", "wt", "bin", "wt")
			reads := 0
			var updating bool
			hook.Now = func() time.Time {
				if !updating {
					reads++
					// The first and third reads are the two plans, after each snapshot.
					updating = true
					if reads == 1 {
						StartFrom("wt", "1.2.3", exe, nil).Wait()
					} else if twice && reads == 3 {
						StartFrom("wt", "1.2.5", exe, nil).Wait()
					}
					updating = false
				}
				return r.now
			}
			got := flush(context.Background())
			if len(got) != 1 || got[0].Tool != "wt" || *kicks != 1 {
				t.Fatalf("flush returned %+v after %d kicks", got, *kicks)
			}
			if twice {
				use := r.state("wt").Pending
				if got[0].Outcome != Skipped || r.collector.count() != 0 || use == nil || use.Version != "1.2.5" || use.Kicked != kicked {
					t.Errorf("second replacement: flush %+v, pending %+v, requests %d", got, use, r.collector.count())
				}
				return
			}
			if got[0].Outcome != Sent || r.collector.count() != 1 {
				t.Fatalf("first replacement: flush %+v, requests %d", got, r.collector.count())
			}
			if _, body := r.collector.last(t); body["version"] != "1.2.3" || body["channel"] != channelBrew {
				t.Errorf("uploaded the wrong metadata: %v", body)
			}
		})
	}
}

func TestFlushRechecksMidnightAtReservationAndBeforePosting(t *testing.T) {
	for _, tc := range []struct {
		name string
		read int
	}{
		{name: "before reservation", read: 2},
		{name: "after reservation", read: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			countKicks(t)
			r.now = time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC)
			Start("wt", "1.2.3", nil).Wait()
			want := *r.state("wt").Pending
			reads := 0
			hook.Now = func() time.Time {
				reads++
				if reads >= tc.read {
					return r.now.Add(2 * time.Minute)
				}
				return r.now
			}
			got := flush(context.Background())
			if len(got) != 1 || got[0].Outcome != Skipped || got[0].Reason != ReasonStale || r.collector.count() != 0 {
				t.Fatalf("flush at midnight: %+v, requests %d", got, r.collector.count())
			}
			state := r.state("wt")
			if state.Pending == nil || *state.Pending != want {
				t.Errorf("crossing midnight changed pending use: %+v, want %+v", state.Pending, want)
			}
			cfg, err := machineConfig()
			if err != nil || tc.read == 2 && (cfg.InstallID != "" || state.AttemptID != "" || state.Attempt != "") {
				t.Errorf("stale reservation: config %+v, state %+v, error %v", cfg, state, err)
			}
		})
	}
}

func TestOptOutAfterReservationPreventsPosting(t *testing.T) {
	r := newRig(t)
	countKicks(t)
	Start("wt", "1.2.3", nil).Wait()
	reads := 0
	hook.Now = func() time.Time {
		reads++
		if reads == 3 {
			if err := Disable(); err != nil {
				t.Fatal(err)
			}
			if err := Enable(); err != nil {
				t.Fatal(err)
			}
			Start("wt", "1.2.4", nil).Wait()
		}
		return r.now
	}
	got := flush(context.Background())
	if len(got) != 1 || got[0].Outcome != Skipped || r.collector.count() != 0 {
		t.Errorf("old reservation survived opt-out: %+v, requests %d", got, r.collector.count())
	}
	if use := r.state("wt").Pending; use == nil || use.Version != "1.2.4" || r.state("wt").Attempt != "" {
		t.Errorf("newly recorded use: state %+v, pending %+v", r.state("wt"), use)
	}
}

func TestDropPendingRechecksTheAnsweredDayAfterOptOut(t *testing.T) {
	r := newRig(t)
	countKicks(t)
	Start("wt", "1.2.3", nil).Wait()
	use := *r.state("wt").Pending
	ctx := context.Background()
	if got := flush(ctx); len(got) != 1 || got[0].Outcome != Sent {
		t.Fatalf("first flush: %+v", got)
	}
	j, reason := plan("wt", use.Version, nil)
	if reason != ReasonSentToday {
		t.Fatalf("planned deletion after the first answer: %q", reason)
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if err := Enable(); err != nil {
		t.Fatal(err)
	}
	Start("wt", "1.2.3", nil).Wait()
	if got := r.state("wt").Pending; got == nil || *got != use {
		t.Fatalf("test needs the same metadata after opt-out: pending %+v, want %+v", got, use)
	}
	j.dropPending(ctx, &use)
	if got := r.state("wt").Pending; got == nil || *got != use {
		t.Errorf("the old answer cleared the new use: %+v", got)
	}
	if got := flush(ctx); len(got) != 1 || got[0].Outcome != Sent || r.collector.count() != 2 {
		t.Errorf("flush after re-enabling: %+v, requests %d", got, r.collector.count())
	}
}

func TestStartRecordsAcrossMidnightDuringRetryHold(t *testing.T) {
	r := newRig(t)
	kicks := countKicks(t)
	r.now = time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC)
	failedAt := r.now
	r.collector.answer(http.StatusServiceUnavailable)
	Start("wt", "1.2.3", nil).Wait()
	if got := flush(context.Background()); len(got) != 1 || got[0].Outcome != Failed {
		t.Fatalf("yesterday's attempt: %+v", got)
	}

	r.now = failedAt.Add(2 * time.Minute)
	Start("wt", "1.2.3", nil).Wait()
	want := pendingUse{Day: r.now.Format(dayLayout), Version: "1.2.3", Channel: other}
	if got := r.state("wt").Pending; got == nil || *got != want || *kicks != 1 {
		t.Fatalf("today's run during the hold: pending %+v, want %+v, kicks %d", got, want, *kicks)
	}
	if got := flush(context.Background()); len(got) != 1 || got[0].Reason != ReasonRetryLater {
		t.Errorf("today's flush during the hold: %+v", got)
	}

	r.now = failedAt.Add(retryAfter)
	r.collector.answer(http.StatusNoContent)
	Start("wt", "1.2.3", nil).Wait()
	if *kicks != 2 {
		t.Fatalf("after the hold: %d kicks, want 2", *kicks)
	}
	if got := flush(context.Background()); len(got) != 1 || got[0].Outcome != Sent || r.state("wt").Day != want.Day {
		t.Errorf("today's flush after the hold: %+v, state %+v", got, r.state("wt"))
	}
}

func TestDelayedRecordLeavesTheNewDaysUseAlone(t *testing.T) {
	r := newRig(t)
	kicks := countKicks(t)
	r.now = time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC)
	r.collector.answer(http.StatusServiceUnavailable)
	Start("wt", "1.2.3", nil).Wait()
	if got := flush(context.Background()); len(got) != 1 || got[0].Outcome != Failed {
		t.Fatalf("yesterday's attempt: %+v", got)
	}
	delayed, reason := plan("wt", "1.2.4", nil)
	if reason != ReasonRetryLater {
		t.Fatalf("planned during the hold: %q", reason)
	}
	r.now = r.now.Add(2 * time.Minute)
	Start("wt", "1.2.5", nil).Wait()
	want := pendingUse{Day: r.now.Format(dayLayout), Version: "1.2.5", Channel: other}
	if kick := delayed.record(); kick || *kicks != 1 {
		t.Errorf("a stale recording started an uploader: kick %t, total kicks %d", kick, *kicks)
	}
	if got := r.state("wt").Pending; got == nil || *got != want {
		t.Errorf("the stale recording changed today's pending use: %+v, want %+v", got, want)
	}
}

func TestKickHoldAppliesAcrossVersionsAndOutOfOrder(t *testing.T) {
	r := newRig(t)
	kicks := countKicks(t)
	early, reason := plan("wt", "1.2.4", nil)
	if reason != ReasonNone {
		t.Fatal(reason)
	}
	early.channel = channelBrew
	r.now = r.now.Add(retryAfter + 5*time.Minute)
	Start("wt", "1.2.3", nil).Wait()
	kickedAt := r.now
	firstKick := kickedAt.Format(time.RFC3339)
	r.now = kickedAt.Add(time.Minute)
	if kick := early.record(); kick {
		t.Error("an older plan bypassed the newer kick time")
	}
	if use := r.state("wt").Pending; use == nil || use.Version != "1.2.4" || use.Channel != channelBrew || use.Kicked != firstKick {
		t.Errorf("the older plan did not update metadata while preserving the kick: %+v", use)
	}
	// A small clock rollback still suppresses the kick when versions alternate.
	r.now = kickedAt.Add(-time.Minute)
	Start("wt", "1.2.3", nil).Wait()
	if use := r.state("wt").Pending; use == nil || use.Version != "1.2.3" || use.Channel != other || use.Kicked != firstKick || *kicks != 1 {
		t.Errorf("switching releases during the hold: pending %+v, kicks %d", use, *kicks)
	}
	r.now = kickedAt.Add(retryAfter)
	if kick := early.record(); !kick {
		t.Error("the delayed plan did not request an upload after the hold")
	}
	if use := r.state("wt").Pending; use == nil || use.Version != early.version || use.Kicked != r.now.Format(time.RFC3339) {
		t.Errorf("the delayed plan did not stamp the current kick time: pending %+v, now %v", use, r.now)
	}
}

func TestDelayedFlushStartsTheRetryHoldAtReservation(t *testing.T) {
	r := newRig(t)
	countKicks(t)
	Start("wt", "1.2.3", nil).Wait()
	plannedAt := r.now
	hook.Now = func() time.Time {
		// The plan's clock sample predates reservation by more than a hold.
		r.now = plannedAt.Add(retryAfter + time.Minute)
		hook.Now = func() time.Time { return r.now }
		return plannedAt
	}
	post := func(ctx context.Context, endpoint, agent string, body []byte) (int, bool) {
		if got := flush(ctx); len(got) != 1 || got[0].Reason != ReasonRetryLater {
			t.Errorf("another flush during the attempt: %+v", got)
		}
		return testPost(ctx, endpoint, agent, body)
	}
	if got := (engine{}).Flush(context.Background(), post); len(got) != 1 || got[0].Outcome != Sent || r.collector.count() != 1 {
		t.Errorf("delayed flush: %+v, requests %d", got, r.collector.count())
	}
}

func TestDelayedRecordCanKickAfterTheAttemptHoldExpires(t *testing.T) {
	r := newRig(t)
	countKicks(t)
	Start("wt", "1.2.3", nil).Wait()
	r.collector.answer(http.StatusServiceUnavailable)
	ctx := context.Background()
	if got := flush(ctx); len(got) != 1 || got[0].Outcome != Failed {
		t.Fatalf("initial attempt: %+v", got)
	}
	delayed, reason := plan("wt", "1.2.4", nil)
	if reason != ReasonRetryLater {
		t.Fatalf("planned during the hold: %q", reason)
	}
	r.now = r.now.Add(retryAfter)
	if !delayed.record() {
		t.Error("an expired attempt still prevented the kick")
	}
	if use := r.state("wt").Pending; use == nil || use.Version != delayed.version || use.Kicked != r.now.Format(time.RFC3339) {
		t.Errorf("delayed recording: pending %+v, now %v", use, r.now)
	}
}

func TestAnUnansweredUploadIsTriedAgainLater(t *testing.T) {
	r := newRig(t)
	kicks := countKicks(t)
	r.collector.answer(http.StatusServiceUnavailable)
	Start("tu", "0.12.5", nil).Wait()
	if got := flush(context.Background()); len(got) != 1 || got[0].Outcome != Failed {
		t.Fatalf("flush against a failing collector: %+v", got)
	}
	if r.state("tu").Pending == nil || r.state("tu").Day != "" {
		t.Fatalf("state after a failed upload: %+v", r.state("tu"))
	}

	// Runs inside the hold start nothing; the first run after it does.
	before := *r.state("tu").Pending
	r.now = r.now.Add(5 * time.Minute)
	Start("tu", "0.12.5", nil).Wait()
	if use := r.state("tu").Pending; use == nil || *use != before {
		t.Errorf("inside the hold: pending %+v, want %+v", use, before)
	}
	if got := flush(context.Background()); *kicks != 1 || got[0].Reason != ReasonRetryLater {
		t.Errorf("inside the hold: %d kicks, flush %+v", *kicks, got)
	}
	r.collector.answer(http.StatusNoContent)
	r.now = r.now.Add(retryAfter)
	Start("tu", "0.12.5", nil).Wait()
	if *kicks != 2 {
		t.Fatalf("after the hold: %d kicks, want 2", *kicks)
	}
	if got := flush(context.Background()); len(got) != 1 || got[0].Outcome != Sent {
		t.Errorf("flush after the hold: %+v", got)
	}
	if r.collector.count() != 2 {
		t.Errorf("%d requests, want 2", r.collector.count())
	}
}

func TestSwitchesApplyWhenRecordingAndWhenUploading(t *testing.T) {
	t.Run("DO_NOT_TRACK in the tool's environment records nothing", func(t *testing.T) {
		r := newRig(t)
		kicks := countKicks(t)
		t.Setenv("DO_NOT_TRACK", "1")
		Start("wt", "0.1.8", nil).Wait()
		if r.state("wt").Pending != nil || *kicks != 0 {
			t.Errorf("recorded %+v, %d kicks", r.state("wt").Pending, *kicks)
		}
	})
	for _, env := range []string{"DO_NOT_TRACK", "CI"} {
		t.Run(env+" in the uploader's environment sends nothing", func(t *testing.T) {
			r := newRig(t)
			countKicks(t)
			Start("wt", "0.1.8", nil).Wait()
			t.Setenv(env, "1")
			if got := flush(context.Background()); len(got) != 1 || got[0].Outcome != Skipped {
				t.Errorf("flush: %+v", got)
			}
			if r.collector.count() != 0 {
				t.Errorf("%d requests", r.collector.count())
			}
		})
	}
	t.Run("turning telemetry off forgets a recorded use", func(t *testing.T) {
		r := newRig(t)
		countKicks(t)
		Start("wt", "0.1.8", nil).Wait()
		if err := Disable(); err != nil {
			t.Fatal(err)
		}
		if got := flush(context.Background()); len(got) != 0 || r.collector.count() != 0 {
			t.Errorf("flush after Disable: %+v, %d requests", got, r.collector.count())
		}
		Start("wt", "0.1.8", nil).Wait()
		if r.state("wt").Pending != nil {
			t.Error("a use was recorded while telemetry is off")
		}
	})
	t.Run("a development build records nothing", func(t *testing.T) {
		r := newRig(t)
		kicks := countKicks(t)
		Start("wt", "v0.1.8-2-gabc1234", nil).Wait()
		if r.state("wt").Pending != nil || *kicks != 0 {
			t.Errorf("recorded %+v, %d kicks", r.state("wt").Pending, *kicks)
		}
	})
	t.Run("a 410 stops the version from recording again", func(t *testing.T) {
		r := newRig(t)
		kicks := countKicks(t)
		r.collector.answer(http.StatusGone)
		Start("hop", "0.2.8", nil).Wait()
		if got := flush(context.Background()); len(got) != 1 || got[0].Outcome != Retired {
			t.Fatalf("flush: %+v", got)
		}
		r.now = r.now.Add(24 * time.Hour)
		Start("hop", "0.2.8", nil).Wait()
		if r.state("hop").Pending != nil || *kicks != 1 {
			t.Errorf("a retired version recorded again: %+v, %d kicks", r.state("hop"), *kicks)
		}
	})
}

// With nothing replacing it, a tool starts `shll telemetry flush` and does
// not wait for it.
func TestTheUploaderIsStartedInTheBackground(t *testing.T) {
	r := newRig(t)
	hook.Kick = nil
	bin := t.TempDir()
	out := filepath.Join(t.TempDir(), "argv")
	// A stand-in for shll: asked to detach, it starts the upload as a
	// process of its own and returns; the upload takes a moment and then
	// leaves its arguments behind.
	script := "#!/bin/sh\n" +
		"case \"$*\" in *--detach) /bin/sh -c '\"$0\" telemetry flush &' \"$0\"; exit 0;; esac\n" +
		"/bin/sleep 0.3\nprintf '%s ' \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, "shll"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	began := time.Now()
	Start("wt", "0.1.8", []string{"list"}).Wait()
	if waited := time.Since(began); waited > 150*time.Millisecond {
		t.Errorf("the tool waited %v for the uploader", waited)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(out); err == nil && len(data) > 0 {
			if got := strings.TrimSpace(string(data)); got != "telemetry flush" {
				t.Errorf("the uploader was started with %q", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the uploader was never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r.collector.count() != 0 {
		t.Errorf("the tool made %d requests itself", r.collector.count())
	}

	// No uploader on PATH: the use is recorded and nothing else happens.
	t.Setenv("PATH", t.TempDir())
	Start("hop", "0.2.8", nil).Wait()
	if r.state("hop").Pending == nil {
		t.Error("the use was not recorded when no uploader is installed")
	}
}

// An shll released before --detach refuses the flag. The tool then starts the
// upload itself, as it did before.
func TestAnUploaderThatCannotDetachIsStartedDirectly(t *testing.T) {
	newRig(t)
	hook.Kick = nil
	bin := t.TempDir()
	out := filepath.Join(t.TempDir(), "argv")
	script := "#!/bin/sh\n" +
		"case \"$*\" in *--detach) echo 'unknown flag: --detach' >&2; exit 2;; esac\n" +
		"printf '%s ' \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(bin, "shll"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	Start("wt", "0.1.8", []string{"list"}).Wait()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(out); err == nil && len(data) > 0 {
			if got := strings.TrimSpace(string(data)); got != "telemetry flush" {
				t.Errorf("the uploader was started with %q", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the uploader was never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The point of the split: a tool that imports this package links no network
// code. The upload package is the only one that may.
func TestThisPackageLinksNoNetworkCode(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list is not available: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		switch pkg {
		case "net", "net/http", "crypto/tls", "crypto/x509", "crypto/rand":
			t.Errorf("package telemetry depends on %s", pkg)
		}
	}
}
