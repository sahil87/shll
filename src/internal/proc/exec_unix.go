//go:build unix

package proc

import "syscall"

// ExecSelf replaces the current process image with argv0 using argv and envv.
// On success it never returns. Used by `shll update` to hand off to a newly
// swapped `shll` binary (with SHLL_REEXEC=1) so newly shipped updater logic
// executes within the same invocation (Constitution I: all process execution
// routes through internal/proc).
func ExecSelf(argv0 string, argv []string, envv []string) error {
	return syscall.Exec(argv0, argv, envv)
}
