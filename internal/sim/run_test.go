package sim

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// stubGames stands in for Play: each game waits for the test to end it.
type stubGames struct {
	calls chan *stubCall
	n     int
	mu    sync.Mutex
}

type stubCall struct {
	id  string
	g   Game
	ctx context.Context
	res chan Result
}

func (s *stubGames) play(ctx context.Context, o Options, g Game) Result {
	s.mu.Lock()
	s.n++
	id := fmt.Sprintf("20261208T1000Z-%06d", s.n)
	s.mu.Unlock()
	c := &stubCall{id: id, g: g, ctx: ctx, res: make(chan Result, 1)}
	o.Started(id, filepath.Join(o.Dir, id))
	s.calls <- c
	select {
	case r := <-c.res:
		r.ID = id
		return r
	case <-ctx.Done():
		return Result{ID: id, Outcome: Refused, Refusal: RefusedStopped, Why: "the runner stopped it"}
	}
}

type runSetup struct {
	t     *testing.T
	st    State
	api   *fakeAPI
	games *stubGames
	r     *Runner
	out   *syncBuffer
	stop  chan struct{}
	ctx   context.Context
	hard  context.CancelFunc
	done  chan error
	ended chan struct{}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newRunSetup(t *testing.T, settings string) *runSetup {
	t.Helper()
	st := State{Dir: filepath.Join(t.TempDir(), "sim")}
	if settings != "" {
		_ = os.MkdirAll(st.Dir, 0o755)
		_ = os.WriteFile(filepath.Join(st.Dir, "settings.json"), []byte(settings), 0o644)
	}
	s := &runSetup{t: t, st: st, games: &stubGames{calls: make(chan *stubCall, 16)}, out: &syncBuffer{}, stop: make(chan struct{})}
	s.api = newFakeAPI(t, st.GamesDir())
	s.r = &Runner{
		State: st, Options: Options{API: s.api.remote()}, Out: s.out, Play: s.games.play,
		Check: 10 * time.Millisecond, CalendarEvery: 20 * time.Millisecond, Hold: 150 * time.Millisecond, FillerHold: time.Hour,
		Random: func() float64 { return 0 },
	}
	return s
}

func (s *runSetup) add(jobs ...Job) {
	_ = s.st.Change(func(q *[]Job) error { *q = append(*q, jobs...); return nil })
}

func (s *runSetup) start() {
	s.ctx, s.hard = context.WithCancel(context.Background())
	s.done = make(chan error, 1)
	s.ended = make(chan struct{})
	go func() {
		err := s.r.Run(s.ctx, s.stop)
		close(s.ended)
		s.done <- err
	}()
	s.t.Cleanup(func() {
		s.hard()
		select {
		case <-s.ended:
		case <-time.After(5 * time.Second):
		}
	})
}

// next is the next game started, within a second.
func (s *runSetup) next() *stubCall {
	s.t.Helper()
	select {
	case c := <-s.games.calls:
		return c
	case <-time.After(2 * time.Second):
		s.t.Fatalf("no game started; output:\n%s", s.out.String())
		return nil
	}
}

// none says no game starts within d.
func (s *runSetup) none(d time.Duration) {
	s.t.Helper()
	select {
	case c := <-s.games.calls:
		s.t.Fatalf("a game started: %+v\noutput:\n%s", c.g, s.out.String())
	case <-time.After(d):
	}
}

func (s *runSetup) waitFor(what string, ok func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	s.t.Fatalf("never: %s\noutput:\n%s", what, s.out.String())
}

func (s *runSetup) job(id string) Job {
	jobs, _ := s.st.Queue()
	for _, j := range jobs {
		if j.ID == id {
			return j
		}
	}
	s.t.Fatalf("no job %s", id)
	return Job{}
}

func TestTheRunnerKeepsMaxGamesGoingFromTheFrontOfTheQueue(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 2}`)
	first := job("j-first0", [2]string{"oath", "trix"})
	first.Games = 3
	second := job("j-secnd0", [2]string{"sligh", "oath"})
	second.Games = 1
	s.add(first, second)
	s.start()
	a, b := s.next(), s.next()
	if a.g.Decks[0] == "trix" { // the two start at once, in either order
		a, b = b, a
	}
	if a.g.Job != "j-first0" || b.g.Job != "j-first0" || a.g.Decks != [2]string{"oath", "trix"} || b.g.Decks != [2]string{"trix", "oath"} ||
		a.g.Config != "opus-all" || a.g.Snapshot != "extended-oath-trix" {
		t.Fatalf("started %+v and %+v", a.g, b.g)
	}
	s.none(100 * time.Millisecond)
	a.res <- Result{Outcome: Finished, Winner: 2}
	c := s.next()
	if c.g.Job != "j-first0" || c.g.Decks != [2]string{"oath", "trix"} {
		t.Fatalf("third game %+v", c.g)
	}
	s.waitFor("the finished game counted", func() bool { return s.job("j-first0").Finished == 1 })
	b.res <- Result{Outcome: Unfinished, Why: "seat 1's Claude stopped"}
	d := s.next()
	if d.g.Job != "j-secnd0" {
		t.Fatalf("the next job's game: %+v", d.g)
	}
	c.res <- Result{Outcome: Finished}
	s.waitFor("the first job done", func() bool { j := s.job("j-first0"); return j.Done && j.Finished == 2 && j.Played == 1 })
	out := s.out.String()
	for _, want := range []string{
		"started " + a.id + " (j-first0): oath against trix in extended-oath-trix, folder " + filepath.Join(s.st.Dir, "games", a.id),
		"ended " + a.id + " (j-first0): finished, seat 2 (trix) won",
		"ended " + b.id + " (j-first0): unfinished: seat 1's Claude stopped",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output has no %q:\n%s", want, out)
		}
	}
}

func TestARefusedGameGoesBackOnItsJobAndTheGuardPausesTheRunner(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 1}`)
	j := job("j-abc123", [2]string{"oath", "trix"})
	j.Games = 2
	s.add(j)
	s.start()
	g := s.next()
	dir := t.TempDir()
	resets := time.Now().Add(time.Hour).Unix()
	tr := transcript(t, dir, "transcript-seat2.jsonl", fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d,"rateLimitType":"five_hour"}}`+"\n", resets))
	g.res <- Result{Outcome: Refused, Refusal: RefusedUsage, Why: "seat 2's usage was rejected", Transcripts: []string{tr}}
	s.waitFor("the pause", func() bool { p, _ := s.st.StandingPause(time.Now()); return p != nil })
	s.none(100 * time.Millisecond)
	if got := s.job("j-abc123"); got.Finished+got.Played != 0 {
		t.Errorf("a refused game counted: %+v", got)
	}
	if out := s.out.String(); !strings.Contains(out, "refused, back on its job: seat 2's usage was rejected") || !strings.Contains(out, "paused until ") {
		t.Errorf("output:\n%s", out)
	}
	// resume: the same game is played again
	_, _ = s.st.ClearPause()
	if again := s.next(); again.g.Job != "j-abc123" || again.g.Decks != [2]string{"oath", "trix"} {
		t.Errorf("after resume: %+v", again.g)
	}
}

func TestAClaudeNotSignedInPausesTheRunnerUntilResume(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 1}`)
	s.add(job("j-abc123", [2]string{"oath", "trix"}))
	s.start()
	s.next().res <- Result{Outcome: Refused, Refusal: RefusedSignedOut, Why: "Not logged in · Please run /login", Stopped: &Stop{Seat: 1, Error: "Not logged in · Please run /login"}}
	s.waitFor("the pause", func() bool {
		p, _ := s.st.StandingPause(time.Now())
		return p != nil && p.ResetsAt == Never && strings.Contains(p.Reason, "timewalk sim resume")
	})
	s.none(100 * time.Millisecond)
}

func TestAFullQuotaHoldsTheNextStartAWhile(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 1}`)
	s.add(job("j-abc123", [2]string{"oath", "trix"}))
	s.start()
	s.next().res <- Result{Outcome: Refused, Refusal: RefusedQuota, Why: "no game server free"}
	at := time.Now()
	s.next()
	if waited := time.Since(at); waited < 100*time.Millisecond {
		t.Errorf("the next start came %s after a full quota", waited)
	}
}

func TestWithNothingQueuedTheRunnerPlaysTheLeastPlayedPairing(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 2}`)
	s.api.searchAnswer = `{"columns":["snapshot","a","b","n"],"rows":[{"snapshot":"extended-oath-trix","a":"oath","b":"trix","n":"4"},{"snapshot":"extended-oath-trix","a":"oath","b":"sligh","n":"1"}],"rowCount":2,"truncated":false,"bytesScanned":1}`
	s.start()
	a, b := s.next(), s.next()
	if a.g.Decks[1] == "oath" { // the two start at once, in either order
		a, b = b, a
	}
	if a.g.Job != FillerJob || a.g.Config != "opus-medium" || a.g.Seed != nil || a.g.Decks != [2]string{"sligh", "trix"} {
		t.Errorf("first filler %+v", a.g)
	}
	if b.g.Decks != [2]string{"sligh", "oath"} {
		t.Errorf("the second filler is a different pairing, played once so swapped: %+v", b.g)
	}
	if len(s.api.searches) == 0 || s.api.searches[0] != FillerSQL() {
		t.Errorf("searches = %v", s.api.searches)
	}
	// a queued job comes before filler
	s.add(job("j-abc123", [2]string{"oath", "trix"}))
	a.res <- Result{Outcome: Finished}
	if c := s.next(); c.g.Job != "j-abc123" {
		t.Errorf("after a filler game: %+v", c.g)
	}
}

func TestWithFillerOffAnEmptyQueueStartsNothing(t *testing.T) {
	s := newRunSetup(t, `{"filler": false}`)
	s.start()
	s.none(100 * time.Millisecond)
	s.add(job("j-abc123", [2]string{"oath", "trix"}))
	if g := s.next(); g.g.Job != "j-abc123" {
		t.Errorf("a game queued while it runs: %+v", g.g)
	}
}

func TestASecondRunnerIsRefusedNamingThePid(t *testing.T) {
	s := newRunSetup(t, `{"filler": false}`)
	s.start()
	s.waitFor("the lock", func() bool { _, err := os.Stat(filepath.Join(s.st.Dir, "run.lock")); return err == nil })
	time.Sleep(20 * time.Millisecond)
	other := &Runner{State: s.st, Options: s.r.Options, Out: &bytes.Buffer{}}
	err := other.Run(context.Background(), make(chan struct{}))
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("pid %d", os.Getpid())) {
		t.Fatalf("second runner: %v", err)
	}
}

func TestCtrlCStartsNothingMoreAndASecondStopsTheGames(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 2, "filler": false}`)
	j := job("j-abc123", [2]string{"oath", "trix"})
	j.Games = 5
	s.add(j)
	s.start()
	a, b := s.next(), s.next()
	close(s.stop)
	s.waitFor("the stopping line", func() bool { return strings.Contains(s.out.String(), "Ctrl-C again") })
	a.res <- Result{Outcome: Finished}
	s.none(100 * time.Millisecond)
	select {
	case err := <-s.done:
		t.Fatalf("returned with a game running: %v", err)
	default:
	}
	if s.job("j-abc123").Finished != 1 {
		t.Error("a game that ended after Ctrl-C did not count")
	}
	s.hard()
	select {
	case err := <-s.done:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a second Ctrl-C did not stop the runner")
	}
	if b.ctx.Err() == nil {
		t.Error("the running game was not stopped")
	}
	if got := s.job("j-abc123"); got.Finished != 1 || got.Played != 0 {
		t.Errorf("a stopped game counted: %+v", got)
	}
}

func TestWithACalendarItsDaysArePlayedFirst(t *testing.T) {
	cal := filepath.Join(t.TempDir(), "calendar.json")
	s := newRunSetup(t, fmt.Sprintf(`{"max_games": 1, "calendar": %q, "filler": false}`, cal))
	s.add(job("j-old000", [2]string{"oath", "trix"}))
	tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	_ = os.WriteFile(cal, []byte(fmt.Sprintf(`{"timeZone":"UTC","days":[{"day":%q,"snapshot":"extended-oath-trix","playerDeck":"trix","claudeDeck":"sligh","seed":77}]}`, tomorrow)), 0o644)
	s.start()
	g := s.next()
	if g.g.Seed == nil || *g.g.Seed != 77 || g.g.Decks != [2]string{"sligh", "trix"} {
		t.Errorf("first game %+v, want the par run", g.g)
	}
}

func TestASeatThatStopsAtOnceStopsTheRunnerUntilResume(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 1}`)
	j := job("j-abc123", [2]string{"oath", "trix"})
	j.Games = 3
	s.add(j)
	s.start()
	s.next().res <- Result{Outcome: Refused, Refusal: RefusedSeat, Why: "seat 1's claude stopped at once: MCP server failed", Stopped: &Stop{Seat: 1, Error: "MCP server failed"}}
	s.waitFor("the pause", func() bool {
		p, _ := s.st.StandingPause(time.Now())
		return p != nil && p.ResetsAt == Never && strings.Contains(p.Reason, "MCP server failed") && strings.Contains(p.Reason, "timewalk sim resume")
	})
	s.none(150 * time.Millisecond)
	if got := s.job("j-abc123"); got.Finished+got.Played != 0 {
		t.Errorf("the game counted: %+v", got)
	}
}

func TestAUsageRefusalWithNoResetHoldsTheNextStart(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 1}`)
	s.add(job("j-abc123", [2]string{"oath", "trix"}))
	s.start()
	s.next().res <- Result{Outcome: Refused, Refusal: RefusedUsage, Why: "seat 2's usage was rejected"}
	at := time.Now()
	s.next()
	if waited := time.Since(at); waited < 100*time.Millisecond {
		t.Errorf("the next start came %s after a usage refusal", waited)
	}
}

func TestAStackVetsGamesStartOnItsStack(t *testing.T) {
	s := newRunSetup(t, `{"max_games": 1, "filler": false}`)
	seed := int64(9)
	j := job("j-stack0", [2]string{"oath", "trix"})
	j.Seed, j.Games, j.Vet = &seed, 3, &Vet{Seed: 9, Stack: "twin-puzzle"}
	s.add(j)
	s.start()
	if g := s.next().g; g.Stack != "twin-puzzle" || g.Decks != [2]string{"oath", "trix"} || g.Seed == nil || *g.Seed != 9 {
		t.Errorf("started %+v", g)
	}
}
