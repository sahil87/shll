package telemetry

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/shllai/shll-cli/src/telemetry/internal/hook"
)

// Notice is the text shown once per machine before any tool sends. HexoKit
// shows the same facts in its UI.
const Notice = `shll tools (shll, hexokit, fab-kit, gig, wt, idea, tu, hop) send anonymous usage pings.
Sending starts 24 hours from now. On each day you use a tool it reports, once: its
name and version, this machine's OS and CPU type, how it was installed, and a
random ID shared by the shll tools on this machine. No names, paths, commands or
content.
  Details and public numbers: ` + Dashboard + `
  Turn it off: shll telemetry disable   (or set DO_NOT_TRACK=1)
`

var (
	noticeOut        io.Writer
	stderrIsTerminal = func() bool { return isTerminal(os.Stderr) }
)

// showNotice prints the notice when a person can see it and records it only
// after stderr accepts the full text.
func showNotice(path string) {
	if !stderrIsTerminal() {
		return
	}
	out := noticeOut
	if out == nil {
		out = os.Stderr
	}
	_ = markNotice(path, hook.Now(), func() error {
		n, err := io.WriteString(out, Notice)
		if err == nil && n != len(Notice) {
			return io.ErrShortWrite
		}
		return err
	})
}

// MarkNoticeShown records that the notice was shown at the given time by a
// surface other than stderr. An earlier record is kept.
func MarkNoticeShown(at time.Time) error {
	path, err := noticePath()
	if err != nil {
		return err
	}
	return markNotice(path, at, nil)
}

func markNotice(path string, at time.Time, deliver func() error) error {
	if now := hook.Now(); at.After(now) {
		at = now
	}
	ctx := context.Background()
	unlock, err := lockFile(ctx, path, privateDir, shortLockWait)
	if err != nil {
		return err
	}
	defer unlock()
	if shown, ok := readNotice(path); ok && (deliver != nil || !at.Before(shown)) {
		return nil
	}
	if deliver != nil {
		if err := deliver(); err != nil {
			return err
		}
		at = hook.Now()
	}
	return writeJSON(ctx, path, noticeState{ShownAt: at.UTC().Format(time.RFC3339Nano)}, privateDir)
}
