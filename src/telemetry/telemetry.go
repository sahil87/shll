// Package telemetry is the one sender every shll tool uses to report that it
// was used on a UTC day. The payload and the collector's answers are fixed by
// contract-v1.md, which sits beside this file.
//
// A command-line tool calls Start first thing and Wait last thing:
//
//	ping := telemetry.Start("wt", version, os.Args[1:])
//	code := run()
//	ping.Wait()
//	os.Exit(code)
//
// HexoKit's daemon calls Send when a UI client connects.
//
// The package never prints, except for the one-time notice, and never
// returns an error to the caller: a tool behaves the same whether or not its
// ping went out.
package telemetry

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sahil87/shll/src/telemetry/internal/hook"
)

const (
	// Endpoint is where pings are posted. It is compiled in: no flag, file or
	// environment variable can change it.
	Endpoint = "https://telemetry.shll.ai/v1/ping"

	// Dashboard is the public page built from the pings.
	Dashboard = "https://telemetry.hexokit.com"

	// exitWait is the longest Wait holds a tool open for its ping.
	exitWait = 300 * time.Millisecond

	// requestTimeout bounds one request when the caller's context does not.
	requestTimeout = 5 * time.Second

	// retryAfter is how long a request with no answer keeps the next one
	// away, so an unreachable collector costs a tool one wait, not one per run.
	retryAfter = 15 * time.Minute

	// NoticeGrace is the time between the notice first appearing on a machine
	// and the first ping, so there is a chance to opt out before anything is
	// sent.
	NoticeGrace = 24 * time.Hour
)

// Reason says why a tool sends nothing right now.
type Reason string

const (
	ReasonNone        Reason = ""
	ReasonUnknownTool Reason = "not a shll tool"
	ReasonDevBuild    Reason = "development build"
	ReasonDoNotTrack  Reason = "DO_NOT_TRACK is set"
	ReasonCI          Reason = "CI is set"
	ReasonNoHome      Reason = "$HOME is not set"
	ReasonConfig      Reason = "the telemetry file cannot be read"
	ReasonDisabled    Reason = "turned off"
	ReasonRetired     Reason = "the collector asked this version to stop"
	ReasonNoNotice    Reason = "the notice has not been shown yet"
	ReasonGrace       Reason = "the notice was shown less than 24 hours ago"
	ReasonSentToday   Reason = "already sent today"
	ReasonRetryLater  Reason = "the last attempt was less than 15 minutes ago"
)

// Outcome is what one attempt came to.
type Outcome int

const (
	// Skipped: nothing was due or sending is off. No request was made.
	Skipped Outcome = iota
	// Sent: the collector accepted the ping (204).
	Sent
	// Rejected: the collector will never accept this payload (400, 404, 405,
	// 413). The day counts as sent so the payload is not retried.
	Rejected
	// Retired: the collector answered 410. This version stops sending.
	Retired
	// Failed: no usable answer (429, 5xx, a network error, a timeout). The
	// day stays unsent.
	Failed
)

func outcomeFor(status int) Outcome {
	switch status {
	case http.StatusNoContent:
		return Sent
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed,
		http.StatusRequestEntityTooLarge:
		return Rejected
	case http.StatusGone:
		return Retired
	default:
		return Failed
	}
}

// housekeepingVerbs are first arguments that mean another program is asking
// the tool about itself, not a person or an agent using it. shll runs most of
// them against every tool: shell-init in every new shell, the version probe,
// and update.
var housekeepingVerbs = []string{
	"shell-init", "completion", "__complete", "__completeNoDesc",
	"help-dump", "help", "version", "update",
}

var housekeepingFlags = []string{"--help", "-h", "--version"}

// Housekeeping reports whether args (os.Args[1:]) is an invocation that does
// not count as use.
func Housekeeping(args []string) bool {
	if len(args) > 0 && contains(housekeepingVerbs, args[0]) {
		return true
	}
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if contains(housekeepingFlags, arg) {
			return true
		}
	}
	return false
}

// Run is a ping in flight for a command-line tool.
type Run struct {
	worker *runWorker
}

type runWorker struct {
	done   chan struct{}
	cancel context.CancelFunc
}

// Start begins this tool's ping for the day, if one is due, and returns at
// once. args is os.Args[1:]; a Housekeeping invocation sends nothing. Pass nil
// when the caller has already decided the invocation counts.
//
// The first eligible run on a machine prints the notice to stderr instead of
// sending, and only when stderr is a terminal.
func Start(tool, version string, args []string) *Run {
	run := &Run{}
	defer func() { _ = recover() }()
	if Housekeeping(args) {
		return run
	}
	job, reason := plan(tool, version, nil)
	if reason == ReasonNoNotice {
		showNotice(job.noticePath)
		return run
	}
	if reason != ReasonNone {
		return run
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker := &runWorker{done: make(chan struct{}), cancel: cancel}
	run.worker = worker
	go func() {
		defer close(worker.done)
		defer cancel()
		defer func() { _ = recover() }()
		job.run(ctx)
	}()
	return run
}

// Wait gives the ping up to 300 ms to finish. A ping that has not finished is
// abandoned, and the day stays unsent. Wait on a nil Run returns at once.
func (r *Run) Wait() {
	if r == nil || r.worker == nil {
		return
	}
	timer := time.NewTimer(exitWait)
	defer timer.Stop()
	select {
	case <-r.worker.done:
	case <-timer.C:
		r.worker.cancel()
	}
}

// Send reports clients for a long-running tool and blocks until the collector
// answers or ctx ends. It sends when the tool has not been answered for today,
// or when clients holds a kind today's pings have not carried; each ping
// carries every kind reported so far today. Send never prints the notice: the
// caller shows its own and records it with MarkNoticeShown.
func Send(ctx context.Context, tool, version string, clients []Client) (outcome Outcome, reason Reason) {
	defer func() {
		if recover() != nil {
			outcome, reason = Skipped, ReasonNone
		}
	}()
	job, reason := plan(tool, version, clients)
	if reason != ReasonNone {
		return Skipped, reason
	}
	return job.run(ctx)
}

type job struct {
	tool           string
	version        string
	day            string
	started        time.Time
	clients        []Client
	configPath     string
	statePath      string
	noticePath     string
	endpoint       string
	plannedAttempt string
}

// plan decides, from local files only, whether a request is due.
func plan(tool, version string, clients []Client) (*job, Reason) {
	release, reason := buildReason(tool, version)
	if reason != ReasonNone {
		return nil, reason
	}
	if reason := envReason(); reason != ReasonNone {
		return nil, reason
	}
	dir, err := StateDir()
	if err != nil {
		return nil, ReasonNoHome
	}
	configPath, _ := ConfigPath()
	now := hook.Now().UTC()
	j := &job{
		tool: tool, version: release, day: now.Format(dayLayout), started: now,
		clients: normalizeClients(clients), configPath: configPath, endpoint: hook.Endpoint,
		statePath: filepath.Join(dir, tool+stateFileSuffix), noticePath: filepath.Join(dir, noticeFileName),
	}
	cfg, _, err := readConfig(j.configPath)
	state := readToolState(j.statePath)
	j.plannedAttempt = state.AttemptID
	_, reason = j.due(cfg, err, state)
	return j, reason
}

func (j *job) due(cfg config, configErr error, state toolState) ([]Client, Reason) {
	want := j.clients
	if state.Day == j.day {
		acked := normalizeClients(state.Clients)
		want = unionClients(acked, j.clients)
		if len(want) == len(acked) {
			return nil, ReasonSentToday
		}
	}
	if reason := standingReason(cfg, configErr, j.version, state, j.started, j.noticePath); reason != ReasonNone {
		return nil, reason
	}
	if attempt, err := time.Parse(time.RFC3339, state.Attempt); err == nil {
		// A different reservation may have started after this job was planned.
		since := j.started.Sub(attempt)
		if (since >= 0 && since < retryAfter) || (since < 0 && state.AttemptID != j.plannedAttempt) {
			return nil, ReasonRetryLater
		}
	}
	return want, ReasonNone
}

func buildReason(tool, version string) (string, Reason) {
	if !knownTool(tool) {
		return "", ReasonUnknownTool
	}
	release, ok := releaseVersion(version)
	if !ok {
		return "", ReasonDevBuild
	}
	return release, ReasonNone
}

func envReason() Reason {
	if v := os.Getenv("DO_NOT_TRACK"); v != "" && v != "0" {
		return ReasonDoNotTrack
	}
	if os.Getenv("CI") != "" {
		return ReasonCI
	}
	return ReasonNone
}

// standingReason covers what does not change from one run to the next: the
// opt-out, a retirement, and the notice.
func standingReason(cfg config, err error, release string, state toolState, now time.Time, noticePath string) Reason {
	switch {
	case err == errNoHome:
		return ReasonNoHome
	case err != nil:
		return ReasonConfig
	case cfg.Disabled:
		return ReasonDisabled
	}
	if _, ok := versionParts(state.Retired); ok && !versionAfter(release, state.Retired) {
		return ReasonRetired
	}
	shown, ok := readNotice(noticePath)
	if !ok {
		return ReasonNoNotice
	}
	if now.Before(shown.Add(NoticeGrace)) {
		return ReasonGrace
	}
	return ReasonNone
}

// lockState takes the machine lock before the tool lock, in the same order as
// Disable. Neither lock is held during the request.
func (j *job) lockState(ctx context.Context, wait time.Duration) (func(), error) {
	unlockConfig, err := lockFile(ctx, j.configPath, sharedDir, wait)
	if err != nil {
		return nil, err
	}
	unlockTool, err := lockFile(ctx, j.statePath, privateDir, wait)
	if err != nil {
		unlockConfig()
		return nil, err
	}
	return func() {
		unlockTool()
		unlockConfig()
	}, nil
}

// reserve rechecks eligibility before recording an attempt. An unanswered
// attempt still holds the next run off, including when Wait cancels the job.
func (j *job) reserve(ctx context.Context, channel string) (payload, string, Reason, error) {
	unlock, err := j.lockState(ctx, shortLockWait)
	if err != nil {
		return payload{}, "", ReasonNone, err
	}
	defer unlock()
	cfg, _, err := readConfig(j.configPath)
	state := readToolState(j.statePath)
	clients, reason := j.due(cfg, err, state)
	if reason != ReasonNone {
		return payload{}, "", reason, nil
	}
	if cfg.InstallID == "" {
		cfg.InstallID, err = newInstallID()
		if err != nil {
			return payload{}, "", ReasonNone, err
		}
		if err := writeJSON(ctx, j.configPath, cfg, sharedDir); err != nil {
			return payload{}, "", ReasonNone, err
		}
		if current, _, _ := readConfig(j.configPath); current.Disabled {
			// Disable can publish its opt-out while a writer holds this lock.
			// Remove the ID if its creation raced that fallback.
			return payload{}, "", ReasonDisabled, writeJSON(ctx, j.configPath, config{Disabled: true}, sharedDir)
		}
	}
	state.Attempt = j.started.Format(time.RFC3339Nano)
	state.AttemptID, err = newInstallID()
	if err != nil {
		return payload{}, "", ReasonNone, err
	}
	err = writeJSON(ctx, j.statePath, state, privateDir)
	return newPayload(j.tool, j.version, cfg.InstallID, channel, clients), state.AttemptID, ReasonNone, err
}

func (j *job) run(ctx context.Context) (Outcome, Reason) {
	p, attemptID, reason, err := j.reserve(ctx, Channel(""))
	if err != nil || reason != ReasonNone {
		return Skipped, reason
	}
	body, err := p.body()
	if err != nil || len(body) > maxBodyBytes || !j.currentInstall(p.InstallID) {
		return Skipped, ReasonNone
	}
	outcome := post(ctx, j.endpoint, j.tool+"/"+j.version, body)
	if outcome != Failed {
		j.complete(ctx, p, attemptID, outcome)
	}
	return outcome, ReasonNone
}

func (j *job) currentInstall(id string) bool {
	cfg, _, err := readConfig(j.configPath)
	return err == nil && !cfg.Disabled && cfg.InstallID == id
}

func (j *job) complete(ctx context.Context, p payload, attemptID string, outcome Outcome) {
	unlock, err := j.lockState(ctx, updateLockWait)
	if err != nil {
		return
	}
	defer unlock()
	state := readToolState(j.statePath)
	if state.AttemptID != attemptID || !j.currentInstall(p.InstallID) {
		return
	}
	switch outcome {
	case Sent, Rejected:
		state.Day, state.Clients = j.day, p.Clients
	case Retired:
		if state.Retired == "" || versionAfter(j.version, state.Retired) {
			state.Retired = j.version
		}
	default:
		return
	}
	state.Attempt, state.AttemptID = "", ""
	_ = writeJSON(ctx, j.statePath, state, privateDir)
}

var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func post(ctx context.Context, endpoint, userAgent string, body []byte) Outcome {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return Failed
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return Failed
	}
	defer resp.Body.Close()
	// The collector's answer is entirely in the status code.
	return outcomeFor(resp.StatusCode)
}
