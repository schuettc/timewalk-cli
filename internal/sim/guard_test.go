package sim

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func transcript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTheGuardPausesUntilTheLatestResetAtOrAbovePauseAt(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	low := transcript(t, dir, "transcript-seat1.jsonl",
		`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1765200000,"rateLimitType":"five_hour","utilization":0.95}}`+"\n"+
			`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1765200000,"rateLimitType":"five_hour","utilization":0.4}}`+"\n")
	high := transcript(t, dir, "transcript-seat2.jsonl",
		`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1765213200,"rateLimitType":"seven_day","utilization":0.92}}`+"\n")
	p, refused := Guard([]string{low, high}, 0.9, now)
	if refused || p == nil || p.ResetsAt != "2025-12-08T17:00:00.000Z" || p.Reason != "seat 2: seven_day utilization 0.92, at or above 0.9" || p.At != "2026-12-08T10:00:00.000Z" {
		t.Fatalf("pause = %+v, refused %t", p, refused)
	}
	if p, refused := Guard([]string{low}, 0.9, now); p != nil || refused {
		t.Errorf("the last event decides: %+v", p)
	}
	rejected := transcript(t, dir, "transcript-seat1b.jsonl", `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1765200000}}`+"\n")
	p, refused = Guard([]string{rejected}, 0.9, now)
	if !refused || p == nil || p.Reason != "seat 1: usage usage rejected" {
		t.Errorf("rejected: %+v, %t", p, refused)
	}
}

// Claude Code 2.1.346 names no utilization of its own: each window carries its own.
func TestTheGuardReadsAWindowsUtilization(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 23, 0, 15, 0, 0, time.UTC)
	at := func(week string) []string {
		return []string{transcript(t, dir, "transcript-seat1.jsonl",
			`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1798009200,"rateLimitType":"seven_day","unifiedWindows":{"seven_day":{"utilization":`+week+`,"resetsAt":1798009200,"status":"allowed"}}}}`+"\n")}
	}
	p, refused := Guard(at("0.71"), 0.7, now)
	if refused || p == nil || p.ResetsAt != "2026-12-23T07:00:00.000Z" || p.Reason != "seat 1: seven_day utilization 0.71, at or above 0.7" {
		t.Fatalf("pause = %+v, refused %t", p, refused)
	}
	if p, _ := Guard(at("0.69"), 0.7, now); p != nil {
		t.Errorf("below pause_at: %+v", p)
	}
}

func TestAPauseStandsUntilItsResetOrResume(t *testing.T) {
	st := State{Dir: t.TempDir()}
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	if p, _ := st.StandingPause(now); p != nil {
		t.Fatal("no pause stands")
	}
	if err := st.WritePause(Pause{Reason: "r", ResetsAt: "2026-12-08T11:00:00.000Z", At: "x"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.StandingPause(now); p == nil || p.Reason != "r" {
		t.Fatalf("pause = %+v", p)
	}
	if p, _ := st.StandingPause(now.Add(2 * time.Hour)); p != nil {
		t.Fatal("a pause past its reset stands")
	}
	if _, err := os.Stat(filepath.Join(st.Dir, "pause.json")); err == nil {
		t.Error("a pause past its reset is not removed")
	}
	_ = st.WritePause(Pause{Reason: "r", ResetsAt: Never})
	if had, _ := st.ClearPause(); !had {
		t.Error("resume found no pause")
	}
	if had, _ := st.ClearPause(); had {
		t.Error("resume cleared a pause twice")
	}
}
