//go:build !windows

package sim

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A Ctrl-C in the runner's terminal goes to its process group: each seat's
// claude is in a group of its own, so it plays on while the runner stops
// starting games.
func TestEachSeatRunsInAProcessGroupOfItsOwn(t *testing.T) {
	s := newGameSetup(t)
	s.api.overAfter = 3
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Finished {
		t.Fatalf("result = %+v", r)
	}
	for _, seat := range []string{"1", "2"} {
		b, err := os.ReadFile(filepath.Join(s.out, "seat"+seat+".pgid"))
		if err != nil {
			t.Fatal(err)
		}
		pgid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if pgid == 0 || pgid == syscall.Getpgrp() {
			t.Errorf("seat %s's claude is in the runner's process group (%d)", seat, pgid)
		}
	}
}

// Stopping a seat stops everything its claude started (its MCP server, a
// tool's process): the whole process group is signalled.
func TestStoppingASeatStopsItsWholeProcessGroup(t *testing.T) {
	s := newGameSetup(t)
	s.api.overAfter = 3
	s.opts.WindUp = 200 * time.Millisecond
	t.Setenv("FAKE_MODE2", "family")
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Finished {
		t.Fatalf("result = %+v", r)
	}
	b, err := os.ReadFile(filepath.Join(s.out, "seat2.child"))
	if err != nil {
		t.Fatal(err)
	}
	child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	defer syscall.Kill(child, syscall.SIGKILL)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(child, 0) != nil {
			return
		}
	}
	t.Errorf("seat 2's child %d still runs after its claude was stopped", child)
}
