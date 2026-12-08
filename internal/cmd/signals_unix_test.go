//go:build !windows

package cmd

import (
	"os"
	"slices"
	"syscall"
	"testing"
)

// A closed terminal or tmux window sends SIGHUP: the runner stops its games
// through the API, as for SIGTERM, rather than dying with its Claudes playing on.
func TestTheRunnerStopsItsGamesOnSIGHUP(t *testing.T) {
	if !slices.Contains(runnerSignals, os.Signal(syscall.SIGHUP)) {
		t.Errorf("runnerSignals = %v: SIGHUP kills the runner and leaves its Claudes playing", runnerSignals)
	}
}
