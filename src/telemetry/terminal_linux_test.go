package telemetry

import (
	"os"
	"testing"
)

func TestCharacterDeviceIsNotNecessarilyATerminal(t *testing.T) {
	file, err := os.OpenFile("/dev/zero", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if isTerminal(file) {
		t.Error("/dev/zero was accepted as a terminal")
	}
}
