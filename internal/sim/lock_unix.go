//go:build !windows

package sim

import (
	"os"
	"syscall"
)

// lockFile takes an exclusive lock on f, waiting for it when wait is set and
// failing at once when another holds it otherwise.
func lockFile(f *os.File, wait bool) error {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	return syscall.Flock(int(f.Fd()), how)
}

func unlockFile(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
