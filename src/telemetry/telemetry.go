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
// Start does not talk to the network. It records the use in a small local
// file and starts `shll telemetry flush` in the background, which sends the
// ping. The HexoKit daemon sends recorded uses too, and its own ping, through
// the upload package. Only upload links network code, so a tool that imports
// this package alone stays small.
//
// The package never prints, except for the one-time notice, and never
// returns an error to the caller: a tool behaves the same whether or not its
// use was recorded or sent.
package telemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

const (
	// Endpoint is where pings are posted. It is compiled in: no flag, file or
	// environment variable can change it.
	Endpoint = "https://telemetry.shll.ai/v1/ping"

	// Dashboard is the public page built from the pings.
	Dashboard = "https://telemetry.hexokit.com"

	// exitWait is the longest Wait holds a tool open. A tool's own upload
	// runs in another process, so outside tests Wait returns at once.
	exitWait = 300 * time.Millisecond

	// requestTimeout bounds one request when the caller's context does not.
	requestTimeout = 5 * time.Second

	// retryAfter is how long a request with no answer keeps the next one
	// away, and how long a tool waits before starting the uploader again for
	// a use that has not been sent.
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
	ReasonStale       Reason = "recorded on an earlier day"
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

// The collector's answers (contract-v1.md). They are spelled out here so this
// package does not link the HTTP client.
const (
	statusAccepted         = 204
	statusBadRequest       = 400
	statusNotFound         = 404
	statusMethodNotAllowed = 405
	statusRetired          = 410
	statusTooLarge         = 413
)

func outcomeFor(status int) Outcome {
	switch status {
	case statusAccepted:
		return Sent
	case statusBadRequest, statusNotFound, statusMethodNotAllowed, statusTooLarge:
		return Rejected
	case statusRetired:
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
	"help-dump", "help", "version", "update", "skill",
}

var housekeepingFlags = []string{"--help", "-h", "--version"}

// versionShorthand is the short form of --version the toolkit's tools give
// their root command. It counts only as the first argument: after a verb, -v
// can be that verb's own flag.
const versionShorthand = "-v"

// Housekeeping reports whether args (os.Args[1:]) is an invocation that does
// not count as use: a tool describing itself (help, version, its skill
// bundle, its help tree), shell plumbing, or an update.
func Housekeeping(args []string) bool {
	if len(args) > 0 && (contains(housekeepingVerbs, args[0]) || args[0] == versionShorthand) {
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

// Run is one invocation's telemetry. It exists so a tool has one thing to
// wait on before it exits.
type Run struct {
	worker *runWorker
}

type runWorker struct {
	done   <-chan struct{}
	cancel func()
}

// Start records that tool was used today, if that is not recorded yet, and
// starts the uploader in the background. It returns at once and makes no
// network request. args is os.Args[1:]; a Housekeeping invocation records
// nothing. Pass nil when the caller has already decided the invocation counts.
//
// The first eligible run on a machine prints the notice to stderr instead of
// recording, and only when stderr is a terminal.
func Start(tool, version string, args []string) *Run {
	return StartFrom(tool, version, "", args)
}

// StartFrom is Start for a tool whose running binary is not the one that was
// installed: exe is the installed entry point, and the install channel is
// read from its path. fab-kit's runtime lives in a cache and is started by a
// router Homebrew installed; it passes the router's path. An empty exe means
// the running binary.
func StartFrom(tool, version, exe string, args []string) *Run {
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
	if reason != ReasonNone && reason != ReasonRetryLater {
		return run
	}
	job.channel = Channel(exe)
	if job.record() {
		run.worker = kick()
	}
	return run
}

// Wait returns once the tool may exit. The upload runs in another process, so
// outside tests there is nothing to wait for. Under telemetrytest the upload
// runs in this process and Wait gives it up to 300 ms. Wait on a nil Run
// returns at once.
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

// kick starts an upload of what was just recorded.
func kick() *runWorker {
	if hook.Kick != nil {
		done, cancel := hook.Kick()
		return &runWorker{done: done, cancel: cancel}
	}
	startUploader()
	return nil
}

// engine is what the upload package drives. It is handed over through
// internal/hook, so only this module can reach it, and it never names an HTTP
// client: the caller supplies the function that posts.
type engine struct{}

func init() { hook.Engine = engine{} }

// Send reports clients for a long-running tool and blocks until the collector
// answers or ctx ends. See upload.Send.
func (engine) Send(ctx context.Context, post hook.Post, tool, version string, clients []Client) (outcome Outcome, reason Reason) {
	defer func() {
		if recover() != nil {
			outcome, reason = Skipped, ReasonNone
		}
	}()
	job, reason := plan(tool, version, clients)
	if reason != ReasonNone {
		return Skipped, reason
	}
	outcome, reason, _ = job.run(ctx, post)
	return outcome, reason
}

// Flushed is what Flush did for one tool with a recorded use.
type Flushed struct {
	Tool    string
	Outcome Outcome
	// Reason says why nothing was sent when Outcome is Skipped.
	Reason Reason
}

// Flush sends the ping for every tool that recorded a use today and has not
// been answered. See upload.Flush.
func (engine) Flush(ctx context.Context, post hook.Post) (flushed []Flushed) {
	defer func() { _ = recover() }()
	dir, err := StateDir()
	if err != nil {
		return nil
	}
	for _, tool := range toolNames {
		path := filepath.Join(dir, tool+stateFileSuffix)
		use := readToolState(path).Pending
		if use == nil {
			continue
		}
		outcome, reason, err := flushUse(ctx, post, tool, use)
		if err == errPendingChanged {
			current := readToolState(path).Pending
			if current != nil && current.Day == use.Day && *current != *use {
				outcome, reason, _ = flushUse(ctx, post, tool, current)
			}
		}
		flushed = append(flushed, Flushed{Tool: tool, Outcome: outcome, Reason: reason})
	}
	return flushed
}

func flushUse(ctx context.Context, post hook.Post, tool string, use *pendingUse) (Outcome, Reason, error) {
	job, reason := plan(tool, use.Version, nil)
	if job != nil && use.Day != job.day {
		job.dropPending(ctx, use)
		return Skipped, ReasonStale, nil
	}
	outcome := Skipped
	var err error
	if reason == ReasonNone {
		job.channel, job.recorded = use.Channel, use
		outcome, reason, err = job.run(ctx, post)
	}
	if reason == ReasonSentToday || reason == ReasonRetired {
		job.dropPending(ctx, use)
	}
	return outcome, reason, err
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
	// channel is the install channel the ping carries. Empty means the
	// running binary's; an upload on a tool's behalf sets the recorded one.
	channel string
	// recorded is the pending use a flush planned to send.
	recorded *pendingUse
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
	_, reason = j.due(cfg, err, state, now)
	return j, reason
}

func (j *job) due(cfg config, configErr error, state toolState, now time.Time) ([]Client, Reason) {
	want := j.clients
	if state.Day == j.day {
		acked := normalizeClients(state.Clients)
		want = unionClients(acked, j.clients)
		if len(want) == len(acked) {
			return nil, ReasonSentToday
		}
	}
	if reason := standingReason(cfg, configErr, j.version, state, now, j.noticePath); reason != ReasonNone {
		return nil, reason
	}
	if attempt, err := time.Parse(time.RFC3339, state.Attempt); err == nil {
		// A different reservation may have started after this job was planned.
		since := now.Sub(attempt)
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

var (
	errPendingChanged = errors.New("another use was recorded for the same day")
	errPendingGone    = errors.New("the recorded use is gone")
)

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
	attemptAt := j.started
	if j.recorded != nil {
		if state.Pending == nil || state.Pending.Day != j.recorded.Day {
			return payload{}, "", ReasonNone, errPendingGone
		}
		attemptAt = hook.Now().UTC()
		if attemptAt.Format(dayLayout) != j.recorded.Day {
			return payload{}, "", ReasonStale, nil
		}
		if *state.Pending != *j.recorded {
			return payload{}, "", ReasonNone, errPendingChanged
		}
	}
	clients, reason := j.due(cfg, err, state, attemptAt)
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
	state.Attempt = attemptAt.Format(time.RFC3339Nano)
	state.AttemptID, err = newInstallID()
	if err != nil {
		return payload{}, "", ReasonNone, err
	}
	err = writeJSON(ctx, j.statePath, state, privateDir)
	return newPayload(j.tool, j.version, cfg.InstallID, channel, clients), state.AttemptID, ReasonNone, err
}

func (j *job) run(ctx context.Context, post hook.Post) (Outcome, Reason, error) {
	channel := j.channel
	if channel == "" {
		channel = Channel("")
	}
	p, attemptID, reason, err := j.reserve(ctx, channel)
	if err != nil || reason != ReasonNone {
		return Skipped, reason, err
	}
	body, err := p.body()
	if err != nil || len(body) > maxBodyBytes {
		return Skipped, ReasonNone, nil
	}
	if j.recorded != nil && hook.Now().UTC().Format(dayLayout) != j.recorded.Day {
		return Skipped, ReasonStale, nil
	}
	if !j.currentInstall(p.InstallID) {
		return Skipped, ReasonNone, nil
	}
	outcome := request(ctx, post, j.endpoint, j.tool+"/"+j.version, body)
	if outcome != Failed {
		j.complete(ctx, p, attemptID, outcome)
	}
	return outcome, ReasonNone, nil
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
		if state.Pending != nil && state.Pending.Day == j.day {
			state.Pending = nil
		}
	case Retired:
		if state.Retired == "" || versionAfter(j.version, state.Retired) {
			state.Retired = j.version
		}
		if state.Pending != nil && !versionAfter(state.Pending.Version, j.version) {
			state.Pending = nil
		}
	default:
		return
	}
	state.Attempt, state.AttemptID = "", ""
	_ = writeJSON(ctx, j.statePath, state, privateDir)
}

// request makes one bounded request through post and maps the answer.
func request(ctx context.Context, post hook.Post, endpoint, userAgent string, body []byte) Outcome {
	if post == nil {
		return Failed
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	status, ok := post(ctx, endpoint, userAgent, body)
	if !ok {
		return Failed
	}
	return outcomeFor(status)
}

// kickedLately checks the recorded kick for today within retryAfter.
// A small backwards clock change still holds the kick.
func kickedLately(stamp string, now time.Time) bool {
	kicked, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return false
	}
	since := now.Sub(kicked)
	return since > -retryAfter && since < retryAfter
}

// record writes today's use into the tool's state file and reports whether
// the uploader should be started. The file is the whole record: the tool's
// name is the file's, and the uploader adds the machine's ID.
func (j *job) record() bool {
	ctx := context.Background()
	unlock, err := j.lockState(ctx, shortLockWait)
	if err != nil {
		return false
	}
	defer unlock()
	cfg, _, err := readConfig(j.configPath)
	state := readToolState(j.statePath)
	now := hook.Now().UTC()
	if now.Format(dayLayout) != j.day {
		return false
	}
	_, reason := j.due(cfg, err, state, now)
	if reason != ReasonNone && reason != ReasonRetryLater {
		return false
	}
	previous := state.Pending
	use := pendingUse{Day: j.day, Version: j.version, Channel: j.channel}
	if previous != nil && previous.Day == j.day {
		use.Kicked = previous.Kicked
	}
	shouldKick := reason == ReasonNone && !kickedLately(use.Kicked, now)
	if shouldKick {
		use.Kicked = now.Format(time.RFC3339)
	}
	if previous != nil && *previous == use {
		return false
	}
	state.Pending = &use
	if err := writeJSON(ctx, j.statePath, state, privateDir); err != nil {
		return false
	}
	return shouldKick
}

// dropPending removes a recorded use that will never be sent: it is from an
// earlier day, the day was answered already, or the version is retired.
func (j *job) dropPending(ctx context.Context, use *pendingUse) {
	unlock, err := lockFile(ctx, j.statePath, privateDir, shortLockWait)
	if err != nil {
		return
	}
	defer unlock()
	state := readToolState(j.statePath)
	if state.Pending == nil || *state.Pending != *use {
		return
	}
	now := hook.Now().UTC()
	if use.Day == now.Format(dayLayout) {
		if use.Day != j.day {
			return
		}
		cfg, _, err := readConfig(j.configPath)
		if _, reason := j.due(cfg, err, state, now); reason != ReasonSentToday && reason != ReasonRetired {
			return
		}
	}
	state.Pending = nil
	_ = writeJSON(ctx, j.statePath, state, privateDir)
}

// uploader is the command a tool starts to have its recorded use sent.
var uploader = []string{"shll", "telemetry", "flush"}

// UploaderCommand is the command line tools start in the background after
// recording a use, for documentation and status output.
func UploaderCommand() string { return strings.Join(uploader, " ") }
