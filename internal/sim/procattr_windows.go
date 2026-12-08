//go:build windows

package sim

import (
	"os"
	"syscall"
)

// ownGroup starts a seat's claude in a process group of its own, so a Ctrl-C
// in the runner's console never reaches it.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// signalGroup kills p: Windows has no SIGTERM to send.
func signalGroup(p *os.Process, _ bool) { _ = p.Kill() }
