//go:build unix

package telemetry

import (
	"os/exec"
	"syscall"
)

// startUploader starts the uploader in its own session, so it outlives the
// tool and is not stopped by a Ctrl-C meant for it. Its input and output are
// the null device. Nothing is reported: a machine without the uploader on
// PATH, or with one too old to know the command, records uses that are never
// sent.
func startUploader() {
	path, err := exec.LookPath(uploader[0])
	if err != nil {
		return
	}
	cmd := exec.Command(path, uploader[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.Start() != nil {
		return
	}
	// Reap the child if this process is still alive when it ends.
	go func() { _ = cmd.Wait() }()
}
