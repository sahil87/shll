//go:build unix && !aix && !solaris

package telemetry

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func holdConfigLock(t *testing.T, path string) func() {
	t.Helper()
	unlock, err := lockFile(context.Background(), path, sharedDir, updateLockWait)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(unlock) }
	t.Cleanup(release)
	return release
}

func TestDisableWithConfigLockHeld(t *testing.T) {
	r := newRig(t)
	path, _ := ConfigPath()
	ctx := context.Background()
	release := holdConfigLock(t, path)
	outcome, reason := r.send("wt", "1.2.3")
	r.expect(outcome, reason, Skipped, ReasonNone)
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	// Model a lock holder publishing a config it began before the opt-out.
	staleID, err := newInstallID()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(ctx, path, config{InstallID: staleID}, sharedDir); err != nil {
		t.Fatal(err)
	}
	release()
	if cfg, err := machineConfig(); err != nil || !cfg.Disabled || cfg.InstallID != "" {
		t.Fatalf("contended Disable did not take effect: %+v, %v", cfg, err)
	}
	outcome, reason = r.send("wt", "1.2.3")
	r.expect(outcome, reason, Skipped, ReasonDisabled)
	if count := r.collector.count(); count != 0 {
		t.Fatalf("collector received %d requests with sending held off", count)
	}
	if err := Enable(); err != nil {
		t.Fatal(err)
	}
	if cfg, err := machineConfig(); err != nil || cfg.Disabled || cfg.InstallID != "" {
		t.Errorf("Enable did not discard the stale ID: %+v, %v", cfg, err)
	}
}

func TestEnablePreservesOptOutPublishedAfterRead(t *testing.T) {
	r := newRig(t)
	outcome, reason := r.send("wt", "1.2.3")
	r.expect(outcome, reason, Sent, ReasonNone)
	path, _ := ConfigPath()
	release := holdConfigLock(t, path)

	// Pause Enable after its read while Disable falls back to the marker.
	cfg, sawOptOut, err := readConfig(path)
	if err != nil || sawOptOut || !validInstallID(cfg.InstallID) {
		t.Fatalf("initial config: %+v, marker %t, err %v", cfg, sawOptOut, err)
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if err := writeEnabledConfig(context.Background(), path, cfg, sawOptOut); err != nil {
		t.Fatal(err)
	}
	release()

	if after, marker, err := readConfig(path); err != nil || !marker || !after.Disabled || after.InstallID != "" {
		t.Fatalf("overlapping Enable changed the opt-out: %+v, marker %t, err %v", after, marker, err)
	}
	if machine := ReadMachine(); !machine.Disabled || machine.InstallID != "" {
		t.Errorf("ReadMachine exposed the old install ID: %+v", machine)
	}
	report := Inspect("wt", "1.2.3", "", nil)
	var body payload
	if err := json.Unmarshal(report.Body, &body); err != nil || body.InstallID != "" || report.Off != ReasonDisabled {
		t.Errorf("Inspect exposed the old install ID or missed the opt-out: %+v, %s, %v", report, report.Body, err)
	}
	outcome, reason = r.send("wt", "1.2.3")
	r.expect(outcome, reason, Skipped, ReasonDisabled)
	if count := r.collector.count(); count != 1 {
		t.Fatalf("collector received %d requests, want one before the opt-out", count)
	}

	if err := Enable(); err != nil {
		t.Fatal(err)
	}
	if after, marker, err := readConfig(path); err != nil || marker || after.Disabled || after.InstallID != "" {
		t.Fatalf("following Enable did not start fresh: %+v, marker %t, err %v", after, marker, err)
	}
	outcome, reason = r.send("wt", "1.2.3")
	r.expect(outcome, reason, Sent, ReasonNone)
	if _, fields := r.collector.last(t); fields["install_id"] == cfg.InstallID {
		t.Error("the first request after Enable reused the old install ID")
	}
}

func TestRetirementSurvivesConfigLockContention(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	j, reason := plan("wt", "1.2.3", nil)
	if reason != ReasonNone {
		t.Fatal(reason)
	}
	p, attemptID, reason, err := j.reserve(ctx, other)
	if reason != ReasonNone || err != nil {
		t.Fatalf("reservation: %q, %v", reason, err)
	}
	release := holdConfigLock(t, j.configPath)
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		j.complete(ctx, p, attemptID, Retired)
	}()
	t.Cleanup(func() {
		release()
		<-done
	})
	await(t, started)
	select {
	case <-done:
		t.Fatal("completion gave up while the config lock was held")
	case <-time.After(4 * shortLockWait):
	}
	release()
	await(t, done)
	if got := r.state("wt"); got.Retired != "1.2.3" || got.Attempt != "" {
		t.Fatalf("retirement was not recorded: %+v", got)
	}
	r.now = r.now.Add(retryAfter)
	outcome, reason := r.send("wt", "1.2.3")
	r.expect(outcome, reason, Skipped, ReasonRetired)
}

func TestConcurrentFirstReservations(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	jobs := make([]*job, 0, 3)
	for _, tool := range []string{"wt", "wt", "hop"} {
		j, reason := plan(tool, "1.2.3", nil)
		if reason != ReasonNone {
			t.Fatal(reason)
		}
		jobs = append(jobs, j)
	}
	start := make(chan struct{})
	var group sync.WaitGroup
	for _, j := range jobs {
		group.Add(1)
		go func(j *job) {
			defer group.Done()
			<-start
			j.run(ctx, testPost)
		}(j)
	}
	close(start)
	group.Wait()
	if r.collector.count() != 2 {
		t.Fatalf("collector received %d requests, want one each from wt and hop", r.collector.count())
	}
	cfg, err := machineConfig()
	if err != nil || !validInstallID(cfg.InstallID) {
		t.Fatalf("machine config after first requests: %+v, %v", cfg, err)
	}
	r.collector.mu.Lock()
	defer r.collector.mu.Unlock()
	for _, req := range r.collector.requests {
		var p payload
		if err := json.Unmarshal(req.body, &p); err != nil || p.InstallID != cfg.InstallID {
			t.Errorf("request from %s did not use the shared install ID: %s", req.userAgent, req.body)
		}
	}
}

type blockingNoticeWriter struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (w *blockingNoticeWriter) Write(p []byte) (int, error) {
	if w.calls.Add(1) == 1 {
		close(w.started)
		<-w.release
	}
	return len(p), nil
}

func TestConcurrentToolsDeliverNoticeOnce(t *testing.T) {
	r := newRig(t)
	path, _ := noticePath()
	if err := os.WriteFile(path, nil, privateFile); err != nil {
		t.Fatal(err)
	}
	stderrIsTerminal = func() bool { return true }
	writer := &blockingNoticeWriter{started: make(chan struct{}), release: make(chan struct{})}
	noticeOut = writer
	done := make(chan struct{})
	go func() {
		defer close(done)
		Start("wt", "1.2.3", nil).Wait()
	}()
	var once sync.Once
	release := func() { once.Do(func() { close(writer.release) }) }
	t.Cleanup(func() {
		release()
		<-done
	})
	await(t, writer.started)
	if _, ok := NoticeShownAt(); ok {
		t.Error("notice marker became readable before delivery")
	}
	Start("hop", "1.2.3", nil).Wait()
	release()
	await(t, done)
	if shown, ok := NoticeShownAt(); !ok || !shown.Equal(r.now) {
		t.Errorf("notice was not recorded after delivery: %v, %v", shown, ok)
	}
	if got := writer.calls.Load(); got != 1 {
		t.Errorf("concurrent tools printed %d notices, want one", got)
	}
}
