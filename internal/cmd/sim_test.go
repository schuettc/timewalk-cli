package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/schuettc/timewalk-cli/internal/auth"
	"github.com/schuettc/timewalk-cli/internal/sim"
)

// useSeasons points the CLI at a fake API whose /seasons hosts
// extended-oath-trix with oath, trix and sligh, and answers the sim state.
func useSeasons(t *testing.T) sim.State {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/seasons" {
			http.Error(w, "no route", http.StatusTeapot)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"seasons":[{"snapshot":"extended-oath-trix","name":null,"title":"t","format":"extended","site":"s","reference":"r","tagline":null,"start":"2001-10-01","decks":[{"slug":"oath","title":"Oath"},{"slug":"trix","title":"Trix"},{"slug":"sligh","title":"Sligh"}]}]}`))
	}))
	t.Cleanup(srv.Close)
	c := useConfig(t, "http://127.0.0.1:1", srv.URL+"/mcp")
	return sim.State{Dir: filepath.Join(c.Dir, "sim")}
}

func simRun(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := Run(append([]string{"sim"}, args...), &out)
	return out.String(), err
}

func queued(t *testing.T, st sim.State) []sim.Job {
	t.Helper()
	jobs, err := st.Queue()
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestSimAddQueuesAJobCheckedAgainstTheHostedSeasons(t *testing.T) {
	st := useSeasons(t)
	out, err := simRun(t, "add", "extended-oath-trix", "oath", "trix")
	if err != nil {
		t.Fatal(err)
	}
	jobs := queued(t, st)
	if len(jobs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	j := jobs[0]
	if !regexp.MustCompile(`^j-[0-9a-f]{6}$`).MatchString(j.ID) || j.Decks != [2]string{"oath", "trix"} || j.Seed != nil || j.Games != 1 ||
		j.Config != "opus-all" || j.Review || j.Done {
		t.Errorf("job = %+v", j)
	}
	if out != "queued "+sim.JobLine(j)+"\n" {
		t.Errorf("out = %q", out)
	}
	if _, err := simRun(t, "add", "extended-oath-trix", "trix", "sligh", "--seed", "8", "--games", "3", "--config", "baseline", "--review"); err != nil {
		t.Fatal(err)
	}
	j = queued(t, st)[1]
	if j.Seed == nil || *j.Seed != 8 || j.Games != 3 || j.Config != "baseline" || !j.Review {
		t.Errorf("job = %+v", j)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"add", "extended-oath-trix", "oath", "burn"}, "burn is not a deck of extended-oath-trix"},
		{[]string{"add", "modern-2015-twin-bloom", "oath", "trix"}, "modern-2015-twin-bloom is not hosted"},
		{[]string{"add", "extended-oath-trix", "oath", "trix", "--config", "nope"}, "no configuration nope"},
		{[]string{"add", "extended-oath-trix", "oath"}, "add takes a snapshot and two decks"},
		{[]string{"add", "extended-oath-trix", "oath", "trix", "--games", "0"}, "--games needs a whole number, 1 or more"},
		{[]string{"add", "extended-oath-trix", "oath", "trix", "--fast"}, "unknown flag --fast"},
		{[]string{"add", "extended-oath-trix", "Oath", "trix"}, "deck Oath"},
	} {
		if _, err := simRun(t, c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
	if len(queued(t, st)) != 2 {
		t.Error("a refused add queued a job")
	}
}

func TestSimListRemoveAndResume(t *testing.T) {
	st := useSeasons(t)
	if out, _ := simRun(t, "list"); out != "No jobs to play.\n" {
		t.Errorf("empty list = %q", out)
	}
	_, _ = simRun(t, "add", "extended-oath-trix", "oath", "trix")
	_, _ = simRun(t, "add", "extended-oath-trix", "trix", "sligh")
	jobs := queued(t, st)
	_ = st.Change(func(q *[]sim.Job) error { (*q)[0].Done = true; return nil })
	out, err := simRun(t, "list")
	if err != nil || strings.Contains(out, jobs[0].ID) || !strings.HasPrefix(out, jobs[1].ID) {
		t.Errorf("list = %q, %v", out, err)
	}
	out, _ = simRun(t, "list", "--all")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 2 || !strings.HasSuffix(lines[0], "done") {
		t.Errorf("list --all = %q", out)
	}
	_ = st.WritePause(sim.Pause{Reason: "seat 2: five_hour usage rejected", ResetsAt: "2099-01-01T00:00:00.000Z"})
	if out, _ := simRun(t, "list"); !strings.HasPrefix(out, "paused until 2099-01-01T00:00:00.000Z: seat 2: five_hour usage rejected (timewalk sim resume clears it)\n") {
		t.Errorf("list under a pause = %q", out)
	}
	if out, _ := simRun(t, "resume"); out != "pause cleared\n" {
		t.Errorf("resume = %q", out)
	}
	if out, _ := simRun(t, "resume"); out != "no pause stands\n" {
		t.Errorf("resume again = %q", out)
	}
	out, err = simRun(t, "remove", jobs[1].ID)
	if err != nil || out != "removed "+sim.JobLine(jobs[1])+"\n" || len(queued(t, st)) != 1 {
		t.Errorf("remove = %q, %v", out, err)
	}
	if _, err := simRun(t, "remove", jobs[1].ID); err == nil || !strings.Contains(err.Error(), "no job "+jobs[1].ID) {
		t.Errorf("remove again = %v", err)
	}
	if _, err := simRun(t, "list", "--every"); err == nil {
		t.Error("list took --every")
	}
}

func TestSimVetQueuesTwoJobsPerFreshSeedAtTheFront(t *testing.T) {
	st := useSeasons(t)
	_, _ = simRun(t, "add", "extended-oath-trix", "oath", "trix")
	older := queued(t, st)[0]
	out, err := simRun(t, "vet", "extended-oath-trix", "oath", "trix", "--seeds", "3")
	if err != nil {
		t.Fatal(err)
	}
	jobs := queued(t, st)
	if len(jobs) != 7 || jobs[6].ID != older.ID {
		t.Fatalf("jobs = %d, last %s", len(jobs), jobs[len(jobs)-1].ID)
	}
	seen := map[int64]bool{}
	for i := 0; i < 3; i++ {
		a, b := jobs[2*i], jobs[2*i+1]
		if a.Seed == nil || b.Seed == nil || *a.Seed != *b.Seed || *a.Seed < 1 || *a.Seed > 1<<31-1 || seen[*a.Seed] {
			t.Fatalf("seeds %v %v", a.Seed, b.Seed)
		}
		seen[*a.Seed] = true
		if a.Decks != [2]string{"oath", "trix"} || b.Decks != [2]string{"trix", "oath"} {
			t.Errorf("decks %v %v", a.Decks, b.Decks)
		}
		for _, j := range []sim.Job{a, b} {
			if j.Games != 3 || j.Config != "opus-medium" || j.Review || j.Vet == nil || j.Vet.Seed != *a.Seed || j.Deal != nil {
				t.Errorf("vet job = %+v", j)
			}
		}
		if want := fmt.Sprintf("seed %d: %s trix in seat 2, %s oath in seat 2\n", *a.Seed, a.ID, b.ID); !strings.Contains(out, want) {
			t.Errorf("out = %q, want %q", out, want)
		}
	}
	_ = st.Change(func(q *[]sim.Job) error { *q = nil; return nil })
	if _, err := simRun(t, "vet", "extended-oath-trix", "oath", "trix"); err != nil || len(queued(t, st)) != 4 {
		t.Errorf("vet queues 2 seeds by default: %d jobs, %v", len(queued(t, st)), err)
	}
	_ = st.Change(func(q *[]sim.Job) error { *q = nil; return nil })
	if _, err := simRun(t, "vet", "extended-oath-trix", "oath", "burn"); err == nil || len(queued(t, st)) != 0 {
		t.Errorf("vet of a deck not hosted: %v", err)
	}
}

func TestSimRunRefusesWhileAnotherRunnerHoldsTheLock(t *testing.T) {
	st := useSeasons(t)
	if err := os.MkdirAll(st.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(st.Dir, "run.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := tryLock(f); err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("4242\n")
	t.Setenv(auth.EnvToken, fakeJWT())
	// The runner checks for claude before its lock: any program that exists will do here.
	t.Setenv("CLAUDE_BIN", os.Args[0])
	_, err = simRun(t, "run")
	if err == nil || !strings.Contains(err.Error(), "pid 4242") {
		t.Fatalf("run = %v", err)
	}
}

func TestSimSettingsAreReadWhereTheRunnerKeepsThem(t *testing.T) {
	st := useSeasons(t)
	_ = os.MkdirAll(st.Dir, 0o755)
	b, _ := json.Marshal(map[string]any{"max_games": 1})
	_ = os.WriteFile(filepath.Join(st.Dir, "settings.json"), b, 0o644)
	if s, err := st.Settings(); err != nil || s.MaxGames != 1 {
		t.Errorf("settings = %+v, %v", s, err)
	}
	if _, err := simRun(t); err == nil || !strings.Contains(err.Error(), "timewalk sim run") {
		t.Errorf("sim with no command = %v", err)
	}
}

func TestSimRunRefusesWhenClaudeIsMissingBeforeTakingTheLock(t *testing.T) {
	st := useSeasons(t)
	t.Setenv(auth.EnvToken, fakeJWT())
	missing := filepath.Join(t.TempDir(), "no-claude")
	t.Setenv("CLAUDE_BIN", missing)
	done := make(chan error, 1)
	go func() { _, err := simRun(t, "run"); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), missing) || !strings.Contains(err.Error(), "Claude Code") {
			t.Errorf("run = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run started with no claude to start")
	}
	if _, err := os.Stat(filepath.Join(st.Dir, "run.lock")); err == nil {
		t.Error("run took its lock before checking for claude")
	}
}

func TestSimVetWithAStackQueuesOneStackJobAtTheFront(t *testing.T) {
	st := useSeasons(t)
	_, _ = simRun(t, "add", "extended-oath-trix", "oath", "trix")
	older := queued(t, st)[0]
	out, err := simRun(t, "vet", "extended-oath-trix", "sligh", "trix", "--seed", "48213977", "--stack", "twin-puzzle")
	if err != nil {
		t.Fatal(err)
	}
	jobs := queued(t, st)
	if len(jobs) != 2 || jobs[1].ID != older.ID {
		t.Fatalf("jobs = %+v", jobs)
	}
	j := jobs[0]
	if j.Snapshot != "extended-oath-trix" || j.Decks != [2]string{"sligh", "trix"} || j.Seed == nil || *j.Seed != 48213977 ||
		j.Games != 3 || j.Config != "opus-medium" || j.Review || j.Deal != nil || j.Vet == nil || *j.Vet != (sim.Vet{Seed: 48213977, Stack: "twin-puzzle"}) {
		t.Errorf("stack vet job = %+v", j)
	}
	if want := fmt.Sprintf("stack twin-puzzle: %s, 3 games on seed 48213977, sligh in seat 1, trix in seat 2\n", j.ID); out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
	for _, bad := range [][]string{
		{"vet", "extended-oath-trix", "sligh", "trix", "--stack", "twin-puzzle"},
		{"vet", "extended-oath-trix", "sligh", "trix", "--seed", "1", "--stack", "twin-puzzle", "--seeds", "2"},
		{"vet", "extended-oath-trix", "sligh", "trix", "--seed", "1", "--stack", "Twin_Puzzle"},
		{"vet", "extended-oath-trix", "sligh", "trix", "--seed", "1"},
		{"vet", "extended-oath-trix", "sligh", "burn", "--seed", "1", "--stack", "twin-puzzle"},
	} {
		if _, err := simRun(t, bad...); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if n := len(queued(t, st)); n != 2 {
		t.Errorf("a refused vet queued: %d jobs", n)
	}
}
