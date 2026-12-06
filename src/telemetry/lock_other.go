//go:build !unix || aix || solaris

package telemetry

import (
	"context"
	"io/fs"
	"time"
)

// Platforms without flock use atomic file replacement alone.
func lockFile(ctx context.Context, _ string, _ fs.FileMode, _ time.Duration) (func(), error) {
	return func() {}, ctx.Err()
}
