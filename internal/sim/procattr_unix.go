//go:build !windows

package sim

import (
	"os"
	"syscall"
)

// ownGroup starts a seat's claude in a process group of its own, so a Ctrl-C
// in the runner's terminal, which goes to the runner's group, never reaches it.
func ownGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

// signalGroup sends SIGTERM, or SIGKILL with kill, to p's whole process group:
// its claude and everything it started.
func signalGroup(p *os.Process, kill bool) {
	sig := syscall.SIGTERM
	if kill {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(-p.Pid, sig); err != nil {
		_ = p.Signal(sig)
	}
}
