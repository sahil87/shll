package telemetry

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

// Disable turns sending off for every shll tool on this machine and forgets
// the install ID and the sent days. Turning it back on starts a new ID.
func Disable() error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	ctx := context.Background()
	unlock, lockErr := lockFile(ctx, path, sharedDir, updateLockWait)
	if lockErr == nil {
		defer unlock()
	} else if err := writeJSON(ctx, path+optOutSuffix, config{Disabled: true}, sharedDir); err != nil {
		return err
	}
	if err := writeJSON(ctx, path, config{Disabled: true}, sharedDir); err != nil {
		return err
	}
	return forgetHistory()
}

// Enable turns sending back on. It keeps a readable install ID and replaces
// a telemetry file that cannot be read.
func Enable() error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	ctx := context.Background()
	unlock, err := lockFile(ctx, path, sharedDir, updateLockWait)
	if err != nil {
		return err
	}
	defer unlock()
	// A read error leaves an empty config for Enable to repair.
	cfg, sawOptOut, _ := readConfig(path)
	return writeEnabledConfig(ctx, path, cfg, sawOptOut)
}

func writeEnabledConfig(ctx context.Context, path string, cfg config, sawOptOut bool) error {
	cfg.Disabled = false
	if err := writeJSON(ctx, path, cfg, sharedDir); err != nil {
		return err
	}
	// A fallback marker created after the read belongs to an overlapping
	// Disable. Leave it in place so it continues to hide any old ID.
	if !sawOptOut {
		return nil
	}
	if err := os.Remove(path + optOutSuffix); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Machine is the state every shll tool on this machine shares.
type Machine struct {
	ConfigPath string
	StateDir   string
	// InstallID is empty until the first ping is due.
	InstallID string
	Disabled  bool
	// Problem is set when the telemetry file cannot be used; nothing is sent
	// while it is.
	Problem string
	// Env is ReasonDoNotTrack or ReasonCI when the environment of the calling
	// process turns sending off.
	Env Reason
	// NoticeShownAt is zero until the notice has been shown.
	NoticeShownAt time.Time
}

// ReadMachine reads the shared state without changing it.
func ReadMachine() Machine {
	m := Machine{Env: envReason()}
	m.ConfigPath, _ = ConfigPath()
	m.StateDir, _ = StateDir()
	cfg, _, err := readConfig(m.ConfigPath)
	if err != nil {
		m.Problem = err.Error()
	}
	m.InstallID, m.Disabled = cfg.InstallID, cfg.Disabled
	m.NoticeShownAt, _ = NoticeShownAt()
	return m
}

// Report is what one tool would send, and whether it sends at all.
type Report struct {
	Tool string
	// Version is the release version the ping carries, empty for a
	// development build.
	Version string
	// Off is the standing reason sending is off (build, environment, configuration,
	// retirement, or notice), or ReasonNone. It omits daily and retry limits.
	Off Reason
	// Body is the exact request body. Its install_id is empty until the ID
	// exists. Nil when the tool or the build never sends.
	Body []byte
	// LastDay is the last UTC day the collector answered for, if any.
	LastDay string
	// RecordedDay is the UTC day of a use the tool recorded that has not
	// been sent yet, if any.
	RecordedDay string
}

// Inspect reports what tool would send, without sending or changing
// anything. exe is the tool's binary, used for the install channel; an empty
// exe means the running binary. clients is the set a HexoKit ping would
// carry.
func Inspect(tool, version, exe string, clients []Client) Report {
	report := Report{Tool: tool}
	release, reason := buildReason(tool, version)
	if reason != ReasonNone {
		report.Off = reason
		return report
	}
	report.Version = release
	statePath, _ := toolStatePath(tool)
	state := readToolState(statePath)
	report.LastDay = state.Day
	if state.Pending != nil {
		report.RecordedDay = state.Pending.Day
	}
	configPath, _ := ConfigPath()
	cfg, _, err := readConfig(configPath)
	report.Body, _ = newPayload(tool, release, cfg.InstallID, Channel(exe), normalizeClients(clients)).body()
	if report.Off = envReason(); report.Off == ReasonNone {
		path, _ := noticePath()
		report.Off = standingReason(cfg, err, release, state, hook.Now().UTC(), path)
	}
	return report
}
