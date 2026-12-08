//go:build windows

package cmd

import (
	"os"
	"syscall"
)

// runnerSignals are what stop `timewalk sim run`: the first Ctrl-C starts
// nothing more; any other, or a second Ctrl-C, stops the running games.
var runnerSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}
