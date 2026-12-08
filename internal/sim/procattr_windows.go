//go:build windows

package sim

import "syscall"

// ownGroup starts a seat's claude in a process group of its own, so a Ctrl-C
// in the runner's console never reaches it.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
