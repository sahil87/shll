package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

// collector is a stand-in for the real one. It records every request and
// answers with whatever status the test sets.
type collector struct {
	*httptest.Server
	mu       sync.Mutex
	status   int
	delay    time.Duration
	requests []recorded
}

type recorded struct {
	method, path, contentType, userAgent string
	body                                 []byte
}

func newCollector(t *testing.T) *collector {
	t.Helper()
	c := &collector{status: http.StatusNoContent}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.requests = append(c.requests, recorded{r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("User-Agent"), body})
		status, delay := c.status, c.delay
		c.mu.Unlock()
		time.Sleep(delay)
		w.WriteHeader(status)
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *collector) answer(status int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = status
}

func (c *collector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.requests)
}

func (c *collector) last(t *testing.T) (recorded, map[string]any) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.requests) == 0 {
		t.Fatal("the collector received no request")
	}
	req := c.requests[len(c.requests)-1]
	var fields map[string]any
	if err := json.Unmarshal(req.body, &fields); err != nil {
		t.Fatalf("request body is not JSON: %v", err)
	}
	return req, fields
}

// rig gives a test a private home, a clock it can move, a collector, and a
// notice shown long enough ago for sending to be on.
type rig struct {
	t         *testing.T
	home      string
	collector *collector
	now       time.Time
	notice    *bytes.Buffer
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		t: t, home: t.TempDir(), collector: newCollector(t),
		now:    time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC),
		notice: &bytes.Buffer{},
	}
	t.Setenv("HOME", r.home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("CI", "")
	prevEndpoint, prevNow, prevOut, prevTerminal, prevKick := hook.Endpoint, hook.Now, noticeOut, stderrIsTerminal, hook.Kick
	ctx, cancelUploads := context.WithCancel(context.Background())
	var uploads sync.WaitGroup
	hook.Endpoint = r.collector.URL + "/v1/ping"
	hook.Kick = func() (<-chan struct{}, func()) { return kickInProcess(ctx, &uploads) }
	hook.Now = func() time.Time { return r.now }
	noticeOut = r.notice
	stderrIsTerminal = func() bool { return false }
	t.Cleanup(func() {
		cancelUploads()
		uploads.Wait()
		hook.Endpoint, hook.Now, noticeOut, stderrIsTerminal, hook.Kick = prevEndpoint, prevNow, prevOut, prevTerminal, prevKick
	})
	if err := MarkNoticeShown(r.now.Add(-2 * NoticeGrace)); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) send(tool, version string, clients ...Client) (Outcome, Reason) {
	r.t.Helper()
	return Send(context.Background(), tool, version, clients)
}

func (r *rig) expect(outcome Outcome, reason Reason, wantOutcome Outcome, wantReason Reason) {
	r.t.Helper()
	if outcome != wantOutcome || reason != wantReason {
		r.t.Fatalf("got outcome %d (%q), want %d (%q)", outcome, reason, wantOutcome, wantReason)
	}
}

func (r *rig) state(tool string) toolState {
	r.t.Helper()
	path, err := toolStatePath(tool)
	if err != nil {
		r.t.Fatal(err)
	}
	return readToolState(path)
}

func machineConfig() (config, error) {
	path, _ := ConfigPath()
	cfg, _, err := readConfig(path)
	return cfg, err
}

func TestFirstPingOfTheDay(t *testing.T) {
	r := newRig(t)
	outcome, reason := r.send("wt", "v0.1.8")
	r.expect(outcome, reason, Sent, ReasonNone)

	req, fields := r.collector.last(t)
	if req.method != http.MethodPost || req.path != "/v1/ping" || req.contentType != "application/json" || req.userAgent != "wt/0.1.8" {
		t.Errorf("request was %s %s, content type %q, user agent %q", req.method, req.path, req.contentType, req.userAgent)
	}
	for _, key := range []string{"schema", "tool", "install_id", "version", "os", "arch", "channel"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("payload has no %s: %s", key, req.body)
		}
	}
	if len(fields) != 7 {
		t.Errorf("payload has %d fields, want exactly the contract's 7: %s", len(fields), req.body)
	}
	if fields["tool"] != "wt" || fields["version"] != "0.1.8" || fields["schema"] != float64(1) {
		t.Errorf("payload: %s", req.body)
	}
	id, _ := fields["install_id"].(string)
	if !validInstallID(id) {
		t.Errorf("install_id %q is not a v4 UUID", id)
	}
	if cfg, err := machineConfig(); err != nil || cfg.InstallID != id || cfg.Disabled {
		t.Errorf("config after first ping: %+v, %v", cfg, err)
	}
	if got := r.state("wt"); got.Day != "2026-12-06" || got.Attempt != "" {
		t.Errorf("state after an accepted ping: %+v", got)
	}

	// A second run on the same day makes no request.
	outcome, reason = r.send("wt", "v0.1.8")
	r.expect(outcome, reason, Skipped, ReasonSentToday)
	if r.collector.count() != 1 {
		t.Errorf("%d requests on one day, want 1", r.collector.count())
	}

	// The next UTC day sends again, under the same ID.
	r.now = r.now.Add(24 * time.Hour)
	outcome, reason = r.send("wt", "v0.1.8")
	r.expect(outcome, reason, Sent, ReasonNone)
	if _, fields := r.collector.last(t); fields["install_id"] != id {
		t.Errorf("the install ID changed between days")
	}
}

func TestEveryToolSharesOneInstallID(t *testing.T) {
	r := newRig(t)
	ids := map[string]bool{}
	for _, tool := range Tools() {
		outcome, reason := r.send(tool, "1.2.3")
		r.expect(outcome, reason, Sent, ReasonNone)
		_, fields := r.collector.last(t)
		ids[fields["install_id"].(string)] = true
		if fields["tool"] != tool {
			t.Errorf("tool %s sent %v", tool, fields["tool"])
		}
	}
	if len(ids) != 1 {
		t.Errorf("%d install IDs across the tools on one machine, want 1", len(ids))
	}
	if r.collector.count() != len(Tools()) {
		t.Errorf("%d requests, want one per tool", r.collector.count())
	}
}

func TestNothingIsSent(t *testing.T) {
	cases := []struct {
		name          string
		tool, version string
		env           map[string]string
		setup         func(t *testing.T)
		want          Reason
	}{
		{name: "DO_NOT_TRACK=1", tool: "wt", version: "1.2.3", env: map[string]string{"DO_NOT_TRACK": "1"}, want: ReasonDoNotTrack},
		{name: "DO_NOT_TRACK=true", tool: "wt", version: "1.2.3", env: map[string]string{"DO_NOT_TRACK": "true"}, want: ReasonDoNotTrack},
		{name: "CI=1", tool: "wt", version: "1.2.3", env: map[string]string{"CI": "1"}, want: ReasonCI},
		{name: "CI=true", tool: "wt", version: "1.2.3", env: map[string]string{"CI": "true"}, want: ReasonCI},
		{name: "dev", tool: "wt", version: "dev", want: ReasonDevBuild},
		{name: "git describe build", tool: "wt", version: "v0.1.8-3-g1a2b3c4", want: ReasonDevBuild},
		{name: "two-part version", tool: "wt", version: "1.2", want: ReasonDevBuild},
		{name: "empty version", tool: "wt", version: "", want: ReasonDevBuild},
		{name: "unknown tool", tool: "rk-desktop", version: "1.2.3", want: ReasonUnknownTool},
		{name: "disabled", tool: "wt", version: "1.2.3", want: ReasonDisabled, setup: func(t *testing.T) {
			if err := Disable(); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "hand-written opt-out", tool: "wt", version: "1.2.3", want: ReasonDisabled, setup: func(t *testing.T) {
			writeConfigFile(t, `{"disabled": true}`)
		}},
		{name: "telemetry file is not JSON", tool: "wt", version: "1.2.3", want: ReasonConfig, setup: func(t *testing.T) {
			writeConfigFile(t, `{"disabled": tru`)
		}},
		{name: "malformed install ID", tool: "wt", version: "1.2.3", want: ReasonConfig, setup: func(t *testing.T) {
			writeConfigFile(t, `{"install_id": "not-an-id"}`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			if tc.setup != nil {
				tc.setup(t)
			}
			outcome, reason := r.send(tc.tool, tc.version)
			r.expect(outcome, reason, Skipped, tc.want)

			ping := Start(tc.tool, tc.version, nil)
			ping.Wait()
			if r.collector.count() != 0 {
				t.Errorf("%d requests were made", r.collector.count())
			}
			if r.notice.Len() != 0 {
				t.Errorf("something was printed: %q", r.notice.String())
			}
		})
	}
}

func TestDoNotTrackZeroAndEmptyStillSend(t *testing.T) {
	for _, value := range []string{"", "0"} {
		r := newRig(t)
		t.Setenv("DO_NOT_TRACK", value)
		outcome, reason := r.send("hop", "0.2.6")
		r.expect(outcome, reason, Sent, ReasonNone)
	}
}

func writeConfigFile(t *testing.T, content string) {
	t.Helper()
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResponses(t *testing.T) {
	t.Run("400 and 413 are dropped and not retried that day", func(t *testing.T) {
		for _, status := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusNotFound, http.StatusMethodNotAllowed} {
			r := newRig(t)
			r.collector.answer(status)
			outcome, reason := r.send("idea", "0.1.4")
			r.expect(outcome, reason, Rejected, ReasonNone)
			outcome, reason = r.send("idea", "0.1.4")
			r.expect(outcome, reason, Skipped, ReasonSentToday)
			if r.collector.count() != 1 {
				t.Errorf("status %d: %d requests, want 1", status, r.collector.count())
			}
		}
	})

	t.Run("429 and 5xx leave the day unsent and are retried later", func(t *testing.T) {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable} {
			r := newRig(t)
			r.collector.answer(status)
			outcome, reason := r.send("tu", "0.12.4")
			r.expect(outcome, reason, Failed, ReasonNone)
			if got := r.state("tu"); got.Day != "" {
				t.Errorf("status %d marked the day sent: %+v", status, got)
			}

			// The very next run does not hammer a collector that just failed.
			outcome, reason = r.send("tu", "0.12.4")
			r.expect(outcome, reason, Skipped, ReasonRetryLater)

			r.collector.answer(http.StatusNoContent)
			r.now = r.now.Add(retryAfter)
			outcome, reason = r.send("tu", "0.12.4")
			r.expect(outcome, reason, Sent, ReasonNone)
			if r.collector.count() != 2 {
				t.Errorf("status %d: %d requests, want 2", status, r.collector.count())
			}
		}
	})

	t.Run("a network error leaves the day unsent", func(t *testing.T) {
		r := newRig(t)
		r.collector.Close()
		outcome, reason := r.send("gig", "0.5.2")
		r.expect(outcome, reason, Failed, ReasonNone)
		if got := r.state("gig"); got.Day != "" || got.Attempt == "" {
			t.Errorf("state after a network error: %+v", got)
		}
	})

	t.Run("410 stops this version until the tool is upgraded", func(t *testing.T) {
		r := newRig(t)
		r.collector.answer(http.StatusGone)
		outcome, reason := r.send("fab-kit", "2.31.1")
		r.expect(outcome, reason, Retired, ReasonNone)

		r.collector.answer(http.StatusNoContent)
		r.now = r.now.Add(72 * time.Hour)
		outcome, reason = r.send("fab-kit", "2.31.1")
		r.expect(outcome, reason, Skipped, ReasonRetired)
		outcome, reason = r.send("fab-kit", "2.31.0")
		r.expect(outcome, reason, Skipped, ReasonRetired)
		if r.collector.count() != 1 {
			t.Errorf("%d requests after a 410, want 1", r.collector.count())
		}

		// Another tool is not affected, and an upgrade resumes sending.
		outcome, reason = r.send("wt", "0.1.8")
		r.expect(outcome, reason, Sent, ReasonNone)
		outcome, reason = r.send("fab-kit", "2.32.0")
		r.expect(outcome, reason, Sent, ReasonNone)
	})

	t.Run("a redirect is not followed", func(t *testing.T) {
		r := newRig(t)
		elsewhere := newCollector(t)
		redirect := httptest.NewServer(http.RedirectHandler(elsewhere.URL+"/v1/ping", http.StatusTemporaryRedirect))
		defer redirect.Close()
		hook.Endpoint = redirect.URL
		outcome, reason := r.send("hop", "0.2.6")
		r.expect(outcome, reason, Failed, ReasonNone)
		if elsewhere.count() != 0 {
			t.Error("the ping followed a redirect to another host")
		}
	})
}

func TestStartNeverHoldsTheToolPastTheExitWait(t *testing.T) {
	r := newRig(t)
	r.collector.mu.Lock()
	r.collector.delay = 2 * time.Second
	r.collector.mu.Unlock()

	ping := Start("wt", "0.1.8", []string{"create"})
	began := time.Now()
	ping.Wait()
	if waited := time.Since(began); waited > exitWait+200*time.Millisecond {
		t.Errorf("Wait held the tool for %v, over the %v limit", waited, exitWait)
	}
	if got := r.state("wt"); got.Day != "" {
		t.Errorf("an abandoned ping marked the day sent: %+v", got)
	}

	// The abandoned attempt keeps the next run from waiting again.
	began = time.Now()
	Start("wt", "0.1.8", []string{"list"}).Wait()
	if waited := time.Since(began); waited > 100*time.Millisecond {
		t.Errorf("the run after an abandoned ping waited %v", waited)
	}
}

func TestStartSendsAlongsideTheCommand(t *testing.T) {
	r := newRig(t)
	ping := Start("wt", "0.1.8", []string{"create", "feature"})
	ping.Wait()
	if r.collector.count() != 1 {
		t.Fatalf("%d requests, want 1", r.collector.count())
	}
	if got := r.state("wt"); got.Day != "2026-12-06" {
		t.Errorf("state after Start and Wait: %+v", got)
	}
	_, fields := r.collector.last(t)
	if _, ok := fields["clients"]; ok {
		t.Error("a command-line tool sent clients")
	}
	Start("wt", "0.1.8", []string{"list"}).Wait()
	if r.collector.count() != 1 {
		t.Errorf("%d requests on one day, want 1", r.collector.count())
	}
	if r.notice.Len() != 0 {
		t.Errorf("a ping printed: %q", r.notice.String())
	}

	var none *Run
	none.Wait() // a nil Run is safe to wait on
}

func TestHousekeeping(t *testing.T) {
	notUse := [][]string{
		{"shell-init", "zsh"}, {"completion", "bash"}, {"__complete", "cre"}, {"__completeNoDesc", ""},
		{"help-dump"}, {"help"}, {"help", "create"}, {"version"}, {"--version"}, {"update"},
		{"skill"}, {"skill", "topics"}, {"-v"},
		{"update", "--skip-brew-update"}, {"create", "--help"}, {"-h"}, {"list", "-h"},
	}
	for _, args := range notUse {
		if !Housekeeping(args) {
			t.Errorf("%v counts as use", args)
		}
	}
	use := [][]string{
		nil, {}, {"create"}, {"list", "--json"}, {"run", "--", "--help"}, {"status"}, {"updates"},
		{"list", "-v"}, {"skills"},
	}
	for _, args := range use {
		if Housekeeping(args) {
			t.Errorf("%v does not count as use", args)
		}
	}

	r := newRig(t)
	Start("hop", "0.2.6", []string{"shell-init", "zsh"}).Wait()
	if r.collector.count() != 0 {
		t.Error("a shell-init run sent a ping")
	}
}

func TestClients(t *testing.T) {
	r := newRig(t)
	chrome := Client{Surface: "browser", OS: "macos", Browser: "chrome", Form: "desktop"}
	phone := Client{Surface: "pwa", OS: "ios", Browser: "safari", Form: "mobile"}

	outcome, reason := r.send("hexokit", "3.28.3", chrome)
	r.expect(outcome, reason, Sent, ReasonNone)
	_, fields := r.collector.last(t)
	if got := fields["clients"].([]any); len(got) != 1 {
		t.Fatalf("first ping carried %d client kinds, want 1", len(got))
	}

	// The same kind again is nothing new.
	outcome, reason = r.send("hexokit", "3.28.3", chrome)
	r.expect(outcome, reason, Skipped, ReasonSentToday)

	// A new kind sends again, carrying everything seen today.
	outcome, reason = r.send("hexokit", "3.28.3", phone)
	r.expect(outcome, reason, Sent, ReasonNone)
	_, fields = r.collector.last(t)
	if got := fields["clients"].([]any); len(got) != 2 {
		t.Fatalf("second ping carried %d client kinds, want the cumulative 2", len(got))
	}
	if r.collector.count() != 2 {
		t.Errorf("%d requests, want 2", r.collector.count())
	}

	// The next day starts from what is connected then.
	r.now = r.now.Add(24 * time.Hour)
	outcome, reason = r.send("hexokit", "3.28.3", phone)
	r.expect(outcome, reason, Sent, ReasonNone)
	_, fields = r.collector.last(t)
	if got := fields["clients"].([]any); len(got) != 1 {
		t.Errorf("a new day carried %d client kinds, want 1", len(got))
	}
}

func TestClientValuesOutsideTheEnumsBecomeOther(t *testing.T) {
	r := newRig(t)
	raw := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)"
	outcome, reason := r.send("hexokit", "3.28.3", Client{Surface: "browser", OS: raw, Browser: "netscape", Form: ""})
	r.expect(outcome, reason, Sent, ReasonNone)
	req, fields := r.collector.last(t)
	if strings.Contains(string(req.body), "Mozilla") || strings.Contains(string(req.body), "netscape") {
		t.Errorf("free text left the machine: %s", req.body)
	}
	got := fields["clients"].([]any)[0].(map[string]any)
	want := map[string]any{"surface": "browser", "os": "other", "browser": "other", "form": "other"}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("clients[0].%s = %v, want %v", key, got[key], value)
		}
	}
}

func TestNotice(t *testing.T) {
	fresh := func(t *testing.T) *rig {
		r := newRig(t)
		path, err := noticePath()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return r
	}

	t.Run("shown once on a terminal, and that run sends nothing", func(t *testing.T) {
		r := fresh(t)
		stderrIsTerminal = func() bool { return true }
		Start("wt", "0.1.8", []string{"create"}).Wait()
		if r.notice.String() != Notice {
			t.Fatalf("first run printed %q, want the notice", r.notice.String())
		}
		if shown, ok := NoticeShownAt(); !ok || !shown.Equal(r.now) {
			t.Errorf("notice recorded at %v, %v", shown, ok)
		}

		r.notice.Reset()
		Start("wt", "0.1.8", []string{"list"}).Wait()
		Start("hop", "0.2.6", nil).Wait()
		if r.notice.Len() != 0 {
			t.Errorf("the notice was printed again: %q", r.notice.String())
		}
		if r.collector.count() != 0 {
			t.Errorf("%d pings were sent inside the grace period", r.collector.count())
		}
		if _, reason := r.send("wt", "0.1.8"); reason != ReasonGrace {
			t.Errorf("reason inside the grace period: %q", reason)
		}

		r.now = r.now.Add(NoticeGrace)
		Start("wt", "0.1.8", []string{"list"}).Wait()
		if r.collector.count() != 1 {
			t.Errorf("%d pings after the grace period, want 1", r.collector.count())
		}
	})

	t.Run("not shown, and nothing sent, when stderr is not a terminal", func(t *testing.T) {
		r := fresh(t)
		Start("fab-kit", "2.31.1", []string{"status"}).Wait()
		if r.notice.Len() != 0 || r.collector.count() != 0 {
			t.Errorf("printed %q, sent %d", r.notice.String(), r.collector.count())
		}
		if _, ok := NoticeShownAt(); ok {
			t.Error("the notice was recorded as shown without being shown")
		}
	})

	t.Run("not shown when sending is off anyway", func(t *testing.T) {
		r := fresh(t)
		stderrIsTerminal = func() bool { return true }
		t.Setenv("DO_NOT_TRACK", "1")
		Start("wt", "0.1.8", nil).Wait()
		t.Setenv("DO_NOT_TRACK", "")
		Start("wt", "dev", nil).Wait()
		if err := Disable(); err != nil {
			t.Fatal(err)
		}
		Start("wt", "0.1.8", nil).Wait()
		if r.notice.Len() != 0 {
			t.Errorf("printed %q", r.notice.String())
		}
	})

	t.Run("Send never prints it", func(t *testing.T) {
		r := fresh(t)
		stderrIsTerminal = func() bool { return true }
		outcome, reason := r.send("hexokit", "3.28.3", Client{Surface: "browser"})
		r.expect(outcome, reason, Skipped, ReasonNoNotice)
		if r.notice.Len() != 0 {
			t.Errorf("printed %q", r.notice.String())
		}

		// A notice shown elsewhere, such as in HexoKit's UI, opens the same gate.
		if err := MarkNoticeShown(r.now.Add(-NoticeGrace)); err != nil {
			t.Fatal(err)
		}
		outcome, reason = r.send("hexokit", "3.28.3", Client{Surface: "browser"})
		r.expect(outcome, reason, Sent, ReasonNone)
	})

	t.Run("MarkNoticeShown keeps the earliest time", func(t *testing.T) {
		r := fresh(t)
		early := r.now.Add(-48 * time.Hour)
		for _, at := range []time.Time{r.now, early, r.now.Add(-time.Hour), r.now.Add(time.Hour)} {
			if err := MarkNoticeShown(at); err != nil {
				t.Fatal(err)
			}
		}
		if shown, _ := NoticeShownAt(); !shown.Equal(early) {
			t.Errorf("notice time %v, want the earliest %v", shown, early)
		}
	})

	t.Run("the text names every tool, the dashboard and both ways out", func(t *testing.T) {
		for _, want := range append(Tools(), Dashboard, "shll telemetry disable", "DO_NOT_TRACK=1", "24 hours") {
			if !strings.Contains(Notice, want) {
				t.Errorf("the notice does not mention %q", want)
			}
		}
	})
}

func TestDisableForgetsAndEnableStartsOver(t *testing.T) {
	r := newRig(t)
	r.send("wt", "0.1.8")
	r.collector.answer(http.StatusGone)
	r.send("hop", "0.2.6")
	cfg, _ := machineConfig()
	first := cfg.InstallID
	if first == "" {
		t.Fatal("no install ID after the first ping")
	}

	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	cfg, err := machineConfig()
	if err != nil || !cfg.Disabled || cfg.InstallID != "" {
		t.Errorf("config after Disable: %+v, %v", cfg, err)
	}
	if got := r.state("wt"); got.Day != "" {
		t.Errorf("sent history survived Disable: %+v", got)
	}
	if got := r.state("hop"); got.Retired != "0.2.6" {
		t.Errorf("the retirement did not survive Disable: %+v", got)
	}

	if err := Enable(); err != nil {
		t.Fatal(err)
	}
	r.collector.answer(http.StatusNoContent)
	outcome, reason := r.send("wt", "0.1.8")
	r.expect(outcome, reason, Sent, ReasonNone)
	if _, fields := r.collector.last(t); fields["install_id"] == first {
		t.Error("re-enabling reused the forgotten install ID")
	}
	outcome, reason = r.send("hop", "0.2.6")
	r.expect(outcome, reason, Skipped, ReasonRetired)
}

func TestEnableRepairsAnUnreadableFile(t *testing.T) {
	r := newRig(t)
	writeConfigFile(t, `not json`)
	if err := Enable(); err != nil {
		t.Fatal(err)
	}
	outcome, reason := r.send("wt", "0.1.8")
	r.expect(outcome, reason, Sent, ReasonNone)
}

func TestPaths(t *testing.T) {
	r := newRig(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(r.home, "elsewhere"))
	path, err := ConfigPath()
	if want := filepath.Join(r.home, ".config", "shll", "telemetry.json"); err != nil || path != want {
		t.Errorf("ConfigPath = %q, %v; want %q whatever XDG_CONFIG_HOME says", path, err, want)
	}
	dir, err := StateDir()
	if want := filepath.Join(r.home, ".local", "state", "shll", "telemetry"); err != nil || dir != want {
		t.Errorf("StateDir = %q, %v; want %q", dir, err, want)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(r.home, "state"))
	if dir, _ := StateDir(); dir != filepath.Join(r.home, "state", "shll", "telemetry") {
		t.Errorf("StateDir = %q does not follow XDG_STATE_HOME", dir)
	}
	t.Setenv("XDG_STATE_HOME", "relative")
	if dir, _ := StateDir(); dir != filepath.Join(r.home, ".local", "state", "shll", "telemetry") {
		t.Errorf("StateDir = %q followed a relative XDG_STATE_HOME", dir)
	}

	t.Setenv("HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	if _, err := ConfigPath(); err == nil {
		t.Error("ConfigPath with no HOME returned no error")
	}
	outcome, reason := r.send("wt", "0.1.8")
	r.expect(outcome, reason, Skipped, ReasonNoHome)
}

func TestChannel(t *testing.T) {
	dir := t.TempDir()
	cellar := filepath.Join(dir, "Cellar", "wt", "0.1.8", "bin")
	if err := os.MkdirAll(cellar, 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(cellar, "wt")
	if err := os.WriteFile(real, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "bin-wt")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if got := Channel(link); got != "brew" {
		t.Errorf("Channel(symlink into a Cellar) = %q, want brew", got)
	}
	if got := Channel(filepath.Join(dir, "elsewhere", "wt")); got != "other" {
		t.Errorf("Channel(outside a Cellar) = %q, want other", got)
	}
	if got := Channel(""); got != "other" {
		t.Errorf("Channel(the test binary) = %q, want other", got)
	}
}

// Inspect is what `shll telemetry status` prints, so its body must be the
// bytes a ping carries.
func TestInspectShowsTheExactBody(t *testing.T) {
	r := newRig(t)
	before := Inspect("wt", "v0.1.8", "", nil)
	if before.Off != ReasonNone || !strings.Contains(string(before.Body), `"install_id":""`) {
		t.Errorf("Inspect before the first ping: off %q, body %s", before.Off, before.Body)
	}
	if r.collector.count() != 0 {
		t.Error("Inspect sent a ping")
	}
	if cfg, _ := machineConfig(); cfg.InstallID != "" {
		t.Error("Inspect created an install ID")
	}

	r.send("wt", "v0.1.8")
	req, _ := r.collector.last(t)
	after := Inspect("wt", "v0.1.8", "", nil)
	if !bytes.Equal(after.Body, req.body) {
		t.Errorf("Inspect body differs from the ping\n inspect: %s\n    sent: %s", after.Body, req.body)
	}
	if after.LastDay != "2026-12-06" || after.Version != "0.1.8" {
		t.Errorf("Inspect after a ping: %+v", after)
	}

	if got := Inspect("wt", "dev", "", nil); got.Off != ReasonDevBuild || got.Body != nil {
		t.Errorf("Inspect of a dev build: %+v", got)
	}
	t.Setenv("DO_NOT_TRACK", "1")
	if got := Inspect("wt", "0.1.8", "", nil); got.Off != ReasonDoNotTrack {
		t.Errorf("Inspect under DO_NOT_TRACK: off %q", got.Off)
	}
	if m := ReadMachine(); m.Env != ReasonDoNotTrack || m.InstallID == "" || m.Disabled || m.Problem != "" {
		t.Errorf("ReadMachine: %+v", m)
	}
}

func TestStateFilesArePrivate(t *testing.T) {
	r := newRig(t)
	r.send("wt", "0.1.8")
	config, _ := ConfigPath()
	state, _ := toolStatePath("wt")
	for _, path := range []string{config, state} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, want 0600", path, info.Mode().Perm())
		}
	}
}
