//go:build unix

package proc

import (
	"os/exec"
	"syscall"
)

// StartDetached starts name with args in a session of its own, with the null
// device for its input and output, and returns without waiting for it. The
// child outlives this process and is collected by the system, not by a caller.
//
// It is the one sanctioned start without a context or deadline (Constitution
// I): a detached child cannot carry its starter's deadline, so it must bound
// itself. Its only caller is `shll telemetry flush --detach`.
func StartDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
