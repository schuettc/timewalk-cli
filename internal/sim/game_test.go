package sim

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type gameSetup struct {
	api   *fakeAPI
	out   string
	opts  Options
	mu    sync.Mutex
	lines []string
}

func newGameSetup(t *testing.T) *gameSetup {
	t.Helper()
	bin, out := fakeClaude(t)
	dir := filepath.Join(t.TempDir(), "games")
	s := &gameSetup{api: newFakeAPI(t, dir), out: out}
	s.opts = Options{
		Dir: dir, ClaudeBin: bin, Exe: "/bin/timewalk", API: s.api.remote(),
		Poll: 20 * time.Millisecond, Settle: 200 * time.Millisecond, WindUp: 2 * time.Second, KillAfter: 200 * time.Millisecond,
		EndWait: 5 * time.Second,
		Log: func(l string) {
			s.mu.Lock()
			s.lines = append(s.lines, l)
			s.mu.Unlock()
		},
	}
	t.Setenv("AGENT_SESSION_CHILD", "1")
	t.Setenv("AGENT_SESSION_ID", "the-runners-pi-session")
	return s
}

func (s *gameSetup) args(t *testing.T, seat string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.out, "seat"+seat+".args"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func after(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestAGamePlaysToItsEndWithOneClaudePerSeat(t *testing.T) {
	s := newGameSetup(t)
	s.api.overAfter = 5
	t.Setenv("FAKE_RATE_LIMIT1", `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1765200000,"rateLimitType":"five_hour","utilization":0.5}}`)
	seed := int64(42)
	var started string
	s.opts.Started = func(id, dir string) { started = id + " " + dir }
	r := Play(context.Background(), s.opts, Game{Job: "j-abc123", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Seed: &seed, Config: "opus-all"})
	if r.Outcome != Finished || r.Winner != 2 || r.ID != "20261208T1000Z-000001" {
		t.Fatalf("result = %+v", r)
	}
	if started != r.ID+" "+filepath.Join(s.opts.Dir, r.ID) || r.Dir != filepath.Join(s.opts.Dir, r.ID) {
		t.Errorf("started %q, dir %q", started, r.Dir)
	}
	body := s.api.starts[0]
	sessions := body["sessions"].([]any)
	if body["snapshot"] != "extended-oath-trix" || body["claudeDeck"] != "oath" || body["playerDeck"] != "trix" || body["seed"] != 42.0 ||
		body["ranBy"] != "runner:j-abc123" || len(sessions) != 2 || sessions[0] == sessions[1] {
		t.Fatalf("POST /sim/games = %v", body)
	}
	if m := body["models"].([]any); len(m) != 2 || m[0] != "claude-opus-5-5" || m[1] != "claude-opus-5-5" {
		t.Errorf("models = %v", body["models"])
	}
	if body["stack"] != nil {
		t.Errorf("a seeded game's stack = %v", body["stack"])
	}
	for i, seat := range []string{"1", "2"} {
		args := s.args(t, seat)
		session := sessions[i].(string)
		if !uuid.MatchString(session) || after(args, "--session-id") != session {
			t.Errorf("seat %s: session %q, args %q", seat, session, args)
		}
		if after(args, "--output-format") != "stream-json" || !slices.Contains(args, "--strict-mcp-config") ||
			after(args, "--mcp-config") != filepath.Join(r.Dir, "mcp-seat"+seat+".json") ||
			after(args, "--agents") != filepath.Join(r.Dir, "agents-seat"+seat+".json") || after(args, "--model") != "claude-opus-5-5" {
			t.Errorf("seat %s args = %q", seat, args)
		}
		deck, opp := "oath", "trix"
		if seat == "2" {
			deck, opp = opp, deck
		}
		if p := after(args, "-p"); !strings.HasPrefix(p, "You are playing seat "+seat+" of a game of Magic in the extended-oath-trix snapshot: you play "+deck+" against "+opp+",") {
			t.Errorf("seat %s prompt = %.200q", seat, p)
		}
		agents, _ := os.ReadFile(filepath.Join(r.Dir, "agents-seat"+seat+".json"))
		if !strings.Contains(string(agents), "# "+deck+" playbook") {
			t.Errorf("seat %s's agents carry no playbook of %s", seat, deck)
		}
		mcp, _ := os.ReadFile(filepath.Join(r.Dir, "mcp-seat"+seat+".json"))
		if !strings.Contains(string(mcp), session) {
			t.Errorf("seat %s's MCP config names no session: %s", seat, mcp)
		}
		env, _ := os.ReadFile(filepath.Join(s.out, "seat"+seat+".env"))
		if string(env) != "CLAUDE_CODE_SESSION_ID= AGENT_SESSION_CHILD=\n" {
			t.Errorf("seat %s's claude was started inside the runner's session: %s", seat, env)
		}
		tr, _ := os.ReadFile(filepath.Join(r.Dir, "transcript-seat"+seat+".jsonl"))
		if !strings.Contains(string(tr), `"subtype":"success"`) || r.Transcripts[i] != filepath.Join(r.Dir, "transcript-seat"+seat+".jsonl") {
			t.Errorf("seat %s's transcript: %s", seat, tr)
		}
	}
	if rl := r.RateLimits[0]; rl == nil || rl.Status != "allowed_warning" || rl.Utilization == nil || *rl.Utilization != 0.5 || rl.ResetsAt != 1765200000 {
		t.Errorf("seat 1's rate limit = %+v", rl)
	}
	if r.RateLimits[1] != nil {
		t.Errorf("seat 2 had no rate-limit event: %+v", r.RateLimits[1])
	}
	if len(s.api.ended) != 0 {
		t.Errorf("a game played to its end was ended: %v", s.api.ended)
	}
	if log, _ := os.ReadFile(filepath.Join(r.Dir, "sim.log")); !strings.Contains(string(log), "seat 2 won") {
		t.Errorf("sim.log = %s", log)
	}
}

func TestAClaudeThatExitsEarlyEndsTheGameThroughTheAPI(t *testing.T) {
	s := newGameSetup(t)
	t.Setenv("FAKE_MODE1", "exit")
	t.Setenv("FAKE_ERROR1", "API Error: 500 overloaded")
	t.Setenv("FAKE_CHOSE1", "1") // it answered a decision
	s.opts.EarlyExit = time.Millisecond
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Unfinished || r.Stopped == nil || r.Stopped.Seat != 1 || r.Stopped.Error != "API Error: 500 overloaded" {
		t.Fatalf("result = %+v", r)
	}
	sessions := s.api.starts[0]["sessions"].([]any)
	if !slices.Equal(s.api.ended, []string{sessions[0].(string)}) {
		t.Errorf("end_game calls = %v, want one with seat 1's session", s.api.ended)
	}
	if !strings.Contains(r.Why, "seat 1's Claude stopped before the game was over") {
		t.Errorf("why = %q", r.Why)
	}
}

func TestAClaudeStillRunningAfterTheWindUpIsStopped(t *testing.T) {
	s := newGameSetup(t)
	s.api.overAfter = 3
	s.opts.WindUp = 300 * time.Millisecond
	t.Setenv("FAKE_MODE2", "linger")
	t.Setenv("FAKE_MODE1", "hang")
	start := time.Now()
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Finished {
		t.Fatalf("result = %+v", r)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("took %s: the lingering seats were not stopped", took)
	}
	if e, _ := os.ReadFile(filepath.Join(r.Dir, "claude-seat2.err")); !strings.Contains(string(e), "stopped") {
		t.Errorf("seat 2 was not sent SIGTERM: %s", e)
	}
	if len(s.api.ended) != 0 {
		t.Errorf("a game over was ended: %v", s.api.ended)
	}
}

func TestAFullQuotaStartsNothingAndIsRefused(t *testing.T) {
	s := newGameSetup(t)
	s.api.startStatus = 409
	s.api.startError = "all game servers are in use; try again in a few minutes"
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "opus-all"})
	if r.Outcome != Refused || r.Refusal != RefusedQuota || !strings.Contains(r.Why, "all game servers are in use") {
		t.Fatalf("result = %+v", r)
	}
	if _, err := os.Stat(filepath.Join(s.out, "seat1.args")); err == nil {
		t.Error("a claude was started for a game that never started")
	}
}

func TestAGameTheAPIRefusesCountsAsUnfinished(t *testing.T) {
	s := newGameSetup(t)
	s.api.startStatus = 400
	s.api.startError = "playerDeck burn is not a deck of extended-oath-trix"
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "burn"}, Config: "baseline"})
	if r.Outcome != Unfinished || !strings.Contains(r.Why, "burn is not a deck") {
		t.Fatalf("result = %+v", r)
	}
	s.api.startStatus = 403
	s.api.startError = "only a contributor on the writers list may run simulated games"
	r = Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Refused || r.Refusal != RefusedTimewalk || !strings.Contains(r.Why, "writers list") {
		t.Fatalf("a 403: %+v", r)
	}
}

func TestASeatRefusedForUsageOrSignedOutIsRefused(t *testing.T) {
	s := newGameSetup(t)
	t.Setenv("FAKE_MODE2", "exit")
	t.Setenv("FAKE_ERROR2", "Claude usage limit reached")
	t.Setenv("FAKE_RATE_LIMIT2", `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1765200000,"rateLimitType":"five_hour"}}`)
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Refused || r.Refusal != RefusedUsage || r.RateLimits[1] == nil || r.RateLimits[1].Status != "rejected" {
		t.Fatalf("usage: %+v", r)
	}
	t.Setenv("FAKE_RATE_LIMIT2", "")
	t.Setenv("FAKE_ERROR2", "Not logged in · Please run /login")
	r = Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Refused || r.Refusal != RefusedSignedOut || !strings.Contains(r.Why, "Not logged in") {
		t.Fatalf("signed out: %+v", r)
	}
}

func TestAFinishedGameIsReviewedWhenTheJobAsks(t *testing.T) {
	s := newGameSetup(t)
	s.api.overAfter = 3
	var reviewed []string
	s.opts.Review = func(_ context.Context, id string) (string, error) {
		reviewed = append(reviewed, id)
		return "reviewed with 0 notes and uploaded", nil
	}
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline", Review: true})
	if r.Outcome != Finished || !slices.Equal(reviewed, []string{r.ID}) || r.Review != "reviewed with 0 notes and uploaded" {
		t.Fatalf("result = %+v, reviewed %v", r, reviewed)
	}
	r = Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if len(reviewed) != 1 {
		t.Errorf("a job with no review was reviewed: %v", reviewed)
	}
}

func TestStoppingAGameEndsItAndStopsBothClaudes(t *testing.T) {
	s := newGameSetup(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.opts.Started = func(string, string) {
		go func() {
			time.Sleep(300 * time.Millisecond)
			cancel()
		}()
	}
	r := Play(ctx, s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Refused || r.Refusal != RefusedStopped {
		t.Fatalf("result = %+v", r)
	}
	if len(s.api.ended) != 1 {
		t.Errorf("end_game calls = %v", s.api.ended)
	}
}

func TestLastErrorAndRateLimitReadTheTranscript(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "t.jsonl")
	errFile := filepath.Join(dir, "e.err")
	_ = os.WriteFile(tr, []byte("not json\n"+`{"type":"result","subtype":"error_max_turns","is_error":true,"errors":["a","b"]}`+"\n"), 0o644)
	if got := lastError(tr, errFile, 1); got != "a; b" {
		t.Errorf("lastError = %q", got)
	}
	_ = os.WriteFile(tr, []byte(`{"type":"system"}`+"\n"), 0o644)
	_ = os.WriteFile(errFile, []byte("one\ntwo\nthree\nfour\n"), 0o644)
	if got := lastError(tr, errFile, 1); got != "two three four" {
		t.Errorf("lastError from stderr = %q", got)
	}
	_ = os.WriteFile(errFile, nil, 0o644)
	if got := lastError(tr, errFile, 3); got != "claude exited with code 3" {
		t.Errorf("lastError with nothing = %q", got)
	}
	if rl := lastRateLimit(tr); rl != nil {
		t.Errorf("no event, got %+v", rl)
	}
}

func TestASeatThatStopsAtOnceIsRefusedNamingItsError(t *testing.T) {
	s := newGameSetup(t)
	t.Setenv("FAKE_MODE2", "exit")
	t.Setenv("FAKE_ERROR2", "MCP server timewalk-table failed to start")
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Refused || r.Refusal != RefusedSeat || !strings.Contains(r.Why, "MCP server timewalk-table failed to start") || !strings.Contains(r.Why, "seat 2") {
		t.Fatalf("result = %+v", r)
	}
	if len(s.api.ended) != 1 {
		t.Errorf("end_game calls = %v", s.api.ended)
	}
	// one that answered a decision but stopped within EarlyExit stops at once too
	t.Setenv("FAKE_CHOSE2", "1")
	r = Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Refused || r.Refusal != RefusedSeat {
		t.Fatalf("within EarlyExit: %+v", r)
	}
}

func TestASeatWhoseClaudeCannotStartIsRefused(t *testing.T) {
	s := newGameSetup(t)
	s.opts.ClaudeBin = filepath.Join(t.TempDir(), "no-claude")
	r := Play(context.Background(), s.opts, Game{Job: "j-1", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Config: "baseline"})
	if r.Outcome != Refused || r.Refusal != RefusedSeat || !strings.Contains(r.Why, "no-claude") {
		t.Fatalf("result = %+v", r)
	}
	if len(s.api.ended) != 1 {
		t.Errorf("the started game was not ended: %v", s.api.ended)
	}
}

func TestEndWaitOutlastsTheAPIsStaleClaimAndItsSweep(t *testing.T) {
	if DefaultEndWait < 20*time.Minute {
		t.Errorf("DefaultEndWait = %s: the API's 10-minute stale claim and 5-minute sweep can take longer", DefaultEndWait)
	}
}

func TestAGameOnAStackStartsWithIt(t *testing.T) {
	s := newGameSetup(t)
	s.api.overAfter = 1
	seed := int64(42)
	r := Play(context.Background(), s.opts, Game{Job: "j-stack0", Snapshot: "extended-oath-trix", Decks: [2]string{"oath", "trix"}, Seed: &seed, Config: "opus-all", Stack: "twin-puzzle"})
	if r.ID == "" {
		t.Fatalf("result = %+v", r)
	}
	if body := s.api.starts[0]; body["stack"] != "twin-puzzle" || body["seed"] != 42.0 {
		t.Errorf("POST /sim/games = %v", body)
	}
}
