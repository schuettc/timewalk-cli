package sim

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"time"
)

// guard.go is the usage guard, ported from timewalk-table's
// mcp/src/sim/guard.ts: after each game the runner reads the last
// rate_limit_event in each seat's transcript. One that says rejected, or
// whose utilization, or one of its windows' own, is at or above pause_at, stops the runner until the
// event's reset: pause.json holds the reason and resetsAt, the runner starts
// nothing while it stands, and it clears itself once resetsAt has passed
// (`timewalk sim resume` clears it by hand).

// Pause is pause.json.
type Pause struct {
	Reason string `json:"reason"`
	// ResetsAt is when it clears itself, as an ISO time.
	ResetsAt string `json:"resetsAt"`
	// At is when it was written.
	At string `json:"at"`
}

// Never is a pause's reset that never comes: only resume ends it.
const Never = "9999-12-31T23:59:59.000Z"

// isoTime writes t as JavaScript's toISOString does.
func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

var seatInName = regexp.MustCompile(`seat(\d+)`)

// Guard says what the transcripts call for: a pause (nil when none does),
// and refused, true when any seat was refused outright.
func Guard(transcripts []string, pauseAt float64, now time.Time) (*Pause, bool) {
	var pause *Pause
	refused := false
	for _, t := range transcripts {
		info := lastRateLimit(t)
		if info == nil {
			continue
		}
		seat := "?"
		if m := seatInName.FindStringSubmatch(t); m != nil {
			seat = m[1]
		}
		kind := info.RateLimitType
		if kind == "" {
			kind = "usage"
		}
		call := func(reason string, resetsAt int64) {
			if resetsAt <= 0 {
				return
			}
			resets := isoTime(time.Unix(resetsAt, 0))
			if pause == nil || resets > pause.ResetsAt {
				pause = &Pause{Reason: reason, ResetsAt: resets, At: isoTime(now)}
			}
		}
		used := func(kind string, utilization *float64, resetsAt int64) {
			if utilization != nil && *utilization >= pauseAt {
				call(fmt.Sprintf("seat %s: %s utilization %s, at or above %s", seat, kind,
					strconv.FormatFloat(*utilization, 'f', -1, 64), strconv.FormatFloat(pauseAt, 'f', -1, 64)), resetsAt)
			}
		}
		if info.Status == "rejected" {
			refused = true
			call(fmt.Sprintf("seat %s: %s usage rejected", seat, kind), info.ResetsAt)
			continue
		}
		used(kind, info.Utilization, info.ResetsAt)
		for name, window := range info.UnifiedWindows {
			used(name, window.Utilization, window.ResetsAt)
		}
	}
	return pause, refused
}

// StandingPause is the pause that stands at now, or nil; one whose reset has
// passed is removed.
func (s State) StandingPause(now time.Time) (*Pause, error) {
	b, err := os.ReadFile(s.file("pause.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Pause
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", s.file("pause.json"), err)
	}
	if resets, err := time.Parse(time.RFC3339, p.ResetsAt); err == nil && !resets.After(now) {
		_ = os.Remove(s.file("pause.json"))
		return nil, nil
	}
	return &p, nil
}

// WritePause writes pause.json.
func (s State) WritePause(p Pause) error { return s.writeJSON("pause.json", p) }

// ClearPause removes the pause; true when there was one.
func (s State) ClearPause() (bool, error) {
	err := os.Remove(s.file("pause.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
