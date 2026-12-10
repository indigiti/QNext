//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package history

import (
	"errors"
	"os"
	"syscall"
)

// Closing the descriptor releases its lock, including after process death.
// Do not hold the lock across unrelated files or provider operations.
func lockHistoryFile(file *os.File, exclusive bool) error {
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	for {
		err := syscall.Flock(int(file.Fd()), mode)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
