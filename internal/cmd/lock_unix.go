//go:build !windows

package cmd

import (
	"os"
	"syscall"
)

// tryLock takes an exclusive lock on f, or fails at once when another holds it.
func tryLock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func unlock(f *os.File) error  { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
