//go:build !unix

package proc

import "os/exec"

// StartDetached starts name with args with the null device for its input and
// output, and returns without waiting for it. See the unix build for the
// rule it is the exception to.
func StartDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
