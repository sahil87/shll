//go:build unix && !aix && !solaris

package telemetry

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const lockPoll = 2 * time.Millisecond

// Lock a separate file so replacing the JSON never changes the locked inode.
// The lock file must be left in place even when the JSON is removed.
func lockFile(ctx context.Context, path string, dirMode fs.FileMode, wait time.Duration) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, privateFile)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil && ctx.Err() == nil {
			return func() { _ = file.Close() }, nil
		}
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(lockPoll):
		}
	}
	_ = file.Close()
	return nil, err
}
