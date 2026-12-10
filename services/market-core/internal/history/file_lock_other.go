//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package history

import (
	"errors"
	"os"
)

// QNext deployment targets Linux. Fail closed rather than truncate a
// partially written file without a supported cross-process locking contract.
func lockHistoryFile(_ *os.File, _ bool) error {
	return errors.New("canonical history requires supported POSIX file locking")
}
