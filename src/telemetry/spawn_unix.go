//go:build unix

package telemetry

import "syscall"

// ownSession puts a child in a session of its own, so it is not stopped by a
// Ctrl-C meant for the tool.
func ownSession() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
