//go:build !unix

package telemetry

import "syscall"

// ownSession has no equivalent here; the child is started as it is.
func ownSession() *syscall.SysProcAttr { return nil }
