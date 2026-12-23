//go:build !windows

package layout

import (
	"os"
	"syscall"
)

// lockFile waits for the lock on f, which ends when f is closed.
func lockFile(f *os.File) error {
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != syscall.EINTR {
			return err
		}
	}
}
