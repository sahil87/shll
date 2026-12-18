package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

const (
	configDirName   = "shll"
	configFileName  = "telemetry.json"
	stateSubdir     = "telemetry"
	noticeFileName  = "notice.json"
	stateFileSuffix = ".json"
	privateFile     = 0o600
	sharedDir       = 0o755
	privateDir      = 0o700
	dayLayout       = "2006-01-02"
	shortLockWait   = 25 * time.Millisecond
	updateLockWait  = 2 * time.Second
)

var errNoHome = errors.New("$HOME is not set; cannot locate the telemetry files")

// config is ~/.config/shll/telemetry.json: the one install ID every shll tool
// on this machine shares, and the opt-out. The file is meant to be edited by
// hand, so it holds nothing else.
type config struct {
	InstallID string `json:"install_id,omitempty"`
	Disabled  bool   `json:"disabled"`
}

// toolState is one tool's file in the state directory. Deleting it costs at
// most one repeated ping, so nothing here is authoritative.
type toolState struct {
	Day       string   `json:"day,omitempty"`        // last UTC day the collector answered for
	Clients   []Client `json:"clients,omitempty"`    // client kinds answered for on Day
	Attempt   string   `json:"attempt,omitempty"`    // RFC 3339 start of a request with no answer yet
	AttemptID string   `json:"attempt_id,omitempty"` // identifies the run that reserved the attempt
	Retired   string   `json:"retired,omitempty"`    // release the collector answered 410 to
	// Pending is a use a command-line tool recorded and the uploader has not
	// been answered for yet.
	Pending *pendingUse `json:"pending,omitempty"`
}

// pendingUse is what a tool writes instead of sending. It holds nothing the
// ping would not: the version and the install channel of the tool that ran,
// and the UTC day, which is never sent and only decides whether the use is
// still today's.
type pendingUse struct {
	Day     string `json:"day"`
	Version string `json:"version"`
	Channel string `json:"channel"`
	Kicked  string `json:"kicked,omitempty"` // RFC 3339 time the uploader was last started for it
}

type noticeState struct {
	ShownAt string `json:"shown_at"`
}

func home() (string, error) {
	dir := os.Getenv("HOME")
	if dir == "" {
		return "", errNoHome
	}
	return dir, nil
}

// ConfigPath is $HOME/.config/shll/telemetry.json. The path is fixed: no
// environment variable other than HOME can move it, so a daemon, a shell and
// an agent on one machine always read the same opt-out and the same ID.
func ConfigPath() (string, error) {
	dir, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".config", configDirName, configFileName), nil
}

// StateDir is $XDG_STATE_HOME/shll/telemetry, or ~/.local/state/shll/telemetry
// when XDG_STATE_HOME is unset or relative.
func StateDir() (string, error) {
	if base := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(base) {
		return filepath.Join(base, configDirName, stateSubdir), nil
	}
	dir, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".local", "state", configDirName, stateSubdir), nil
}

func toolStatePath(tool string) (string, error) {
	dir, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, tool+stateFileSuffix), nil
}

// A Disable that cannot take the config lock leaves a marker a concurrent
// config writer cannot overwrite. Enable clears it under the lock.
const optOutSuffix = ".disabled"

// readConfig reports whether it observed an opt-out marker alongside the
// config. The marker hides the install ID. A missing config is the zero value.
func readConfig(path string) (config, bool, error) {
	if path == "" {
		return config{}, false, errNoHome
	}
	if disabled, err := hasOptOutMarker(path); disabled || err != nil {
		return config{Disabled: disabled}, disabled, err
	}
	data, readErr := os.ReadFile(path)
	// Disable can publish the marker while the config file is being read.
	if disabled, err := hasOptOutMarker(path); disabled || err != nil {
		return config{Disabled: disabled}, disabled, err
	}
	if errors.Is(readErr, fs.ErrNotExist) {
		return config{}, false, nil
	}
	if readErr != nil {
		return config{}, false, readErr
	}
	var cfg config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return config{}, false, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	if cfg.InstallID != "" && !validInstallID(cfg.InstallID) {
		return config{}, false, fmt.Errorf("%s holds a malformed install_id", path)
	}
	return cfg, false, nil
}

func hasOptOutMarker(path string) (bool, error) {
	_, err := os.Stat(path + optOutSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// newInstallID asks the uploading side for a random ID. Only an upload needs
// one, and keeping the random source out of this package keeps it out of
// every tool's binary.
func newInstallID() (string, error) {
	if hook.NewID == nil {
		return "", errors.New("no source of random IDs: the upload package is not linked")
	}
	return hook.NewID()
}

// readToolState returns the zero state for a missing or unreadable file.
func readToolState(path string) toolState {
	data, err := os.ReadFile(path)
	if err != nil {
		return toolState{}
	}
	var st toolState
	if json.Unmarshal(data, &st) != nil {
		return toolState{}
	}
	return st
}

// forgetHistory removes every tool's sent days. A retirement survives, so a
// version the collector stopped stays stopped after an opt-out.
func forgetHistory() error {
	dir, err := StateDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed error
	for _, entry := range entries {
		name := entry.Name()
		tool := strings.TrimSuffix(name, stateFileSuffix)
		if entry.IsDir() || name == noticeFileName || tool == name || !knownTool(tool) {
			continue
		}
		err = forgetToolHistory(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) && failed == nil {
			failed = err
		}
	}
	return failed
}

func forgetToolHistory(path string) error {
	ctx := context.Background()
	unlock, err := lockFile(ctx, path, privateDir, updateLockWait)
	if err != nil {
		return err
	}
	defer unlock()
	if retired := readToolState(path).Retired; retired != "" {
		return writeJSON(ctx, path, toolState{Retired: retired}, privateDir)
	}
	return os.Remove(path)
}

func noticePath() (string, error) {
	dir, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, noticeFileName), nil
}

// NoticeShownAt reports when the telemetry notice was first shown on this
// machine, by a tool on stderr or by HexoKit in its UI.
func NoticeShownAt() (time.Time, bool) {
	path, err := noticePath()
	if err != nil {
		return time.Time{}, false
	}
	return readNotice(path)
}

func readNotice(path string) (time.Time, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, false
	}
	var st noticeState
	if json.Unmarshal(data, &st) != nil {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, st.ShownAt)
	if err != nil {
		return time.Time{}, false
	}
	return at, true
}

// writeJSON replaces path with value through a temporary file and a rename,
// so a reader never sees a partial file.
func writeJSON(ctx context.Context, path string, value any, dirMode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(append(data, '\n'))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), privateFile)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
