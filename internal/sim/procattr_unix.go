//go:build !windows

package sim

import "syscall"

// ownGroup starts a seat's claude in a process group of its own, so a Ctrl-C
// in the runner's terminal, which goes to the runner's group, never reaches it.
func ownGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
