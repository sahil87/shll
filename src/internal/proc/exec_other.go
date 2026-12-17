//go:build !unix

package proc

// ExecSelf is unsupported on non-Unix platforms and returns ErrExecUnsupported
// so callers can print an explicit re-run instruction.
func ExecSelf(argv0 string, argv []string, envv []string) error {
	return ErrExecUnsupported
}
