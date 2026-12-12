//go:build linux

package retention

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Same stable inode as Python's flock. Never unlink this lock file.
func sharedLock(root string) (func(), error) {
	if err := os.MkdirAll(root, 0750); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(filepath.Join(root, ".history-retention.lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0640)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "history-retention-lock")
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("unsafe retention lock")
	}
	for {
		err = syscall.Flock(fd, syscall.LOCK_SH)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
