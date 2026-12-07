package telemetry

import (
	"os/exec"
	"time"
)

// detachFlag asks the uploader to move itself into the background and return.
const detachFlag = "--detach"

// detachWait is the longest a tool waits for the uploader to detach itself.
// It normally takes a few milliseconds: one process start.
const detachWait = 250 * time.Millisecond

// startUploader starts the uploader so that it outlives the tool and leaves
// nothing behind for the tool to collect. Its input and output are the null
// device. Nothing is reported: a machine without the uploader on PATH, or
// with one too old to know the command, records uses that are never sent.
func startUploader() {
	path, err := exec.LookPath(uploader[0])
	if err != nil {
		return
	}
	if detachUploader(path) {
		return
	}
	// An uploader that does not know --detach: start the upload itself as a
	// child in its own session, and collect it if this process is still alive
	// when it ends.
	cmd := exec.Command(path, uploader[1:]...)
	cmd.SysProcAttr = ownSession()
	if cmd.Start() != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}

// detachUploader asks the uploader to put itself in the background and waits
// for that short step to return. Waiting collects the child, so the upload
// that carries on is no longer this process's to collect. That matters for a
// tool that replaces itself with another program straight afterwards (gig
// starting an agent): a finished child nobody collects would sit in the
// process table, under that program, until it exits.
//
// It reports false when the uploader refused, which is what one that predates
// the flag does.
func detachUploader(path string) bool {
	args := append(append([]string{}, uploader[1:]...), detachFlag)
	cmd := exec.Command(path, args...)
	if cmd.Start() != nil {
		return false
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(detachWait)
	defer timer.Stop()
	select {
	case err := <-done:
		return err == nil
	case <-timer.C:
		// Still starting. It is not started a second time, and it is
		// collected when it ends if this process is still alive.
		return true
	}
}
