package history

import (
	"errors"
	"fmt"
	"io"
	"os"
)

var ErrIncompleteHistoryTail = errors.New("canonical history has an unterminated record; offline recovery required")

// appendHistoryRecords owns the file lock until the caller closes file.
// All canonical writers must use this contract; never mix an old writer
// with the new implementation. Maintenance still requires stopped writers.
// An unacknowledged partial write is rolled back only to the verified
// previous byte boundary. A pre-existing torn tail is never silently erased.
func appendHistoryRecords(file *os.File, data []byte, write func([]byte) (int, error)) error {
	if len(data) == 0 || data[len(data)-1] != '\n' {
		return errors.New("history append requires complete newline-terminated records")
	}
	if err := lockHistoryFile(file, true); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("history append requires a regular file")
	}
	before := info.Size()
	if before > 0 {
		var tail [1]byte
		if _, err := file.ReadAt(tail[:], before-1); err != nil {
			return err
		}
		if tail[0] != '\n' {
			return ErrIncompleteHistoryTail
		}
	}
	n, err := write(data)
	if err == nil && n == len(data) {
		// A failed fsync does not acknowledge the records; the existing
		// retry path may append a complete duplicate, never a torn record.
		return file.Sync()
	}
	if err == nil {
		err = io.ErrShortWrite
	}
	if n < 0 || n > len(data) {
		return fmt.Errorf("invalid history write count %d: %w", n, err)
	}
	if n == 0 || n == len(data) {
		return err
	}
	after, statErr := file.Stat()
	if statErr != nil {
		return errors.Join(err, statErr)
	}
	if after.Size() != before+int64(n) {
		return errors.Join(err, errors.New("history append boundary changed; refusing rollback"))
	}
	if rollbackErr := file.Truncate(before); rollbackErr != nil {
		return errors.Join(err, fmt.Errorf("history partial append rollback: %w", rollbackErr))
	}
	if rollbackErr := file.Sync(); rollbackErr != nil {
		return errors.Join(err, fmt.Errorf("history rollback sync: %w", rollbackErr))
	}
	return err
}
