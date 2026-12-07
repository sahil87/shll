//go:build !unix

package telemetry

import "os/exec"

// startUploader starts the uploader in the background with the null device
// for its input and output.
func startUploader() {
	path, err := exec.LookPath(uploader[0])
	if err != nil {
		return
	}
	cmd := exec.Command(path, uploader[1:]...)
	if cmd.Start() != nil {
		return
	}
	go func() { _ = cmd.Wait() }()
}
