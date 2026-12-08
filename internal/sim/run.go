package sim

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// run.go is `timewalk sim run`, the runner, in place of timewalk-table's tick
// (mcp/src/sim/tick.ts): one long-running command in the user's terminal. It
// takes run.lock or refuses, naming the runner that holds it. It keeps up to
// max_games games going (Play), starting the next as one ends: the queue's
// next games, front first, else filler games (filler.go) unless the settings
// say filler false. It looks at the queue every Check when it has nothing to
// start, so a game `timewalk sim add` queues starts within seconds. After
// each game it counts it on its job under the queue's lock (a finished game
// toward the record; a refused one not at all, so it goes back on the job;
// any other toward the job's end only) and runs the usage guard. With a
// calendar in the settings it queues the calendar's deals every
// CalendarEvery (deals.go). It prints one line per game started and ended.
// Closing stop (the first Ctrl-C) starts nothing more and returns once its
// games end; cancelling ctx (the second) stops them.

// Runner is one `timewalk sim run`.
type Runner struct {
	State State
	// Options are each game's: Dir is set to the state's games folder, and
	// Started to print the game's line.
	Options Options
	Out     io.Writer
	// Play plays a game; nil plays it for real.
	Play func(ctx context.Context, o Options, g Game) Result
	// Check is how often the queue is looked at with nothing to start (5 s).
	Check time.Duration
	// CalendarEvery is how often the calendar is read (1 min).
	CalendarEvery time.Duration
	// Hold is how long a game the API couldn't start (a full quota) holds
	// the next start, when no game of the runner's ends first (1 min).
	Hold time.Duration
	// FillerHold is how long the runner waits to look for filler again once
	// none could be had (5 min).
	FillerHold time.Duration
	// Random picks among tied filler pairings, in [0, 1).
	Random func() float64

	mu sync.Mutex
}

// running is a game the runner has going.
type running struct {
	job      string
	snapshot string
	decks    [2]string
}

type ended struct {
	run *running
	res Result
}

func (r *Runner) defaults() {
	if r.Check == 0 {
		r.Check = 5 * time.Second
	}
	if r.CalendarEvery == 0 {
		r.CalendarEvery = time.Minute
	}
	if r.Hold == 0 {
		r.Hold = time.Minute
	}
	if r.FillerHold == 0 {
		r.FillerHold = 5 * time.Minute
	}
	if r.Random == nil {
		r.Random = rand.Float64
	}
	if r.Play == nil {
		r.Play = Play
	}
}

func (r *Runner) say(format string, a ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Fprintf(r.Out, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}

// lock takes run.lock for as long as the runner runs, writing its pid in it,
// or says which runner holds it.
func (r *Runner) lock() (func(), error) {
	if err := os.MkdirAll(r.State.Dir, 0o755); err != nil {
		return nil, err
	}
	path := r.State.file("run.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f, false); err != nil {
		f.Close()
		b, _ := os.ReadFile(path)
		pid := strings.TrimSpace(string(b))
		if pid == "" {
			pid = "unknown"
		}
		return nil, fmt.Errorf("another timewalk sim run is running on this machine (pid %s): it holds %s", pid, path)
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	return func() {
		_ = f.Truncate(0)
		_ = unlockFile(f)
		f.Close()
	}, nil
}

// Run runs the runner until stop is closed and its games have ended, or ctx
// is cancelled and they have stopped.
func (r *Runner) Run(ctx context.Context, stop <-chan struct{}) error {
	r.defaults()
	release, err := r.lock()
	if err != nil {
		return err
	}
	defer release()
	r.Options.Dir = r.State.GamesDir()
	settings, err := r.State.Settings()
	if err != nil {
		return err
	}
	r.say("running up to %d games at once from %s; Ctrl-C stops starting games", settings.MaxGames, r.State.Dir)

	var games []*running
	done := make(chan ended)
	stopping, hardStop := false, false
	hardDone := ctx.Done()
	var calendarAt, holdUntil, fillerUntil time.Time
	lastPause := ""
	for {
		now := time.Now()
		if s, err := r.State.Settings(); err != nil {
			r.say("%v: keeping the settings it had", err)
		} else {
			settings = s
		}
		if settings.Calendar != "" && now.Sub(calendarAt) >= r.CalendarEvery {
			calendarAt = now
			if err := r.State.QueueDeals(settings.Calendar, settings.DealsAhead, now, func(l string) { r.say("%s", l) }); err != nil {
				r.say("deals: %v", err)
			}
		}
		if !stopping && !hardStop {
			pause, err := r.State.StandingPause(now)
			switch {
			case err != nil:
				r.say("%v", err)
			case pause != nil:
				if line := pause.ResetsAt + pause.Reason; line != lastPause {
					lastPause = line
					until := pause.ResetsAt
					if until == Never {
						until = "timewalk sim resume"
					}
					r.say("paused until %s: %s (timewalk sim resume clears it)", until, pause.Reason)
				}
			case now.Before(holdUntil):
			default:
				lastPause = ""
				games = r.start(ctx, settings, games, done, &fillerUntil)
			}
		}
		if (stopping || hardStop) && len(games) == 0 {
			return nil
		}
		select {
		case <-stop:
			stop = nil
			stopping = true
			if len(games) == 0 {
				return nil
			}
			r.say("stopping: %d running %s finish and count; Ctrl-C again stops them", len(games), plural(len(games), "game", "games"))
		case <-hardDone:
			hardDone = nil
			hardStop = true
			if len(games) > 0 {
				r.say("stopping the %d running %s", len(games), plural(len(games), "game", "games"))
			}
		case e := <-done:
			for i, g := range games {
				if g == e.run {
					games = append(games[:i], games[i+1:]...)
					break
				}
			}
			if hold := r.ended(e, settings); hold {
				holdUntil = time.Now().Add(r.Hold)
			} else {
				holdUntil = time.Time{}
			}
		case <-time.After(r.Check):
		}
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// start starts games until max_games run: the queue's next games, front
// first, then filler games.
func (r *Runner) start(ctx context.Context, settings Settings, games []*running, done chan ended, fillerUntil *time.Time) []*running {
	slots := settings.MaxGames - len(games)
	if slots <= 0 {
		return games
	}
	jobs, err := r.State.Queue()
	if err != nil {
		r.say("the queue could not be read: %v", err)
		return games
	}
	runningOf := func(job string) int {
		n := 0
		for _, g := range games {
			if g.job == job {
				n++
			}
		}
		return n
	}
	for _, j := range jobs {
		for !j.Done && slots > 0 {
			sofar := j.Finished + j.Played + runningOf(j.ID)
			if sofar >= j.Games {
				break
			}
			games = append(games, r.launch(ctx, done, j.ID, Game{Job: j.ID, Snapshot: j.Snapshot, Decks: seatOrder(j.Decks, sofar, j.Seed), Seed: j.Seed, Config: j.Config, Review: j.Review, Stack: j.stack()}))
			slots--
		}
	}
	if slots == 0 || !settings.Filler || time.Now().Before(*fillerUntil) {
		return games
	}
	picks, err := r.fillers(ctx, games, slots)
	if err != nil {
		r.say("no filler games: %v", err)
	}
	if len(picks) == 0 {
		*fillerUntil = time.Now().Add(r.FillerHold)
	}
	for _, p := range picks {
		games = append(games, r.launch(ctx, done, FillerJob, Game{Job: FillerJob, Snapshot: p.Snapshot, Decks: seatOrder(p.Decks, p.Played, nil), Config: FillerConfig}))
	}
	return games
}

// fillers picks up to slots filler pairings, none of them being played.
func (r *Runner) fillers(ctx context.Context, games []*running, slots int) ([]Pick, error) {
	seasons, err := r.Options.API.Seasons(ctx)
	if err != nil {
		return nil, fmt.Errorf("the hosted seasons could not be read: %w", err)
	}
	res, err := r.Options.API.SearchGames(ctx, FillerSQL())
	if err != nil {
		return nil, fmt.Errorf("the store's counts could not be read: %w", err)
	}
	all := Pairings(seasons)
	busy := map[string]bool{}
	for _, g := range games {
		busy[pairKey(g.snapshot, g.decks[0], g.decks[1])] = true
	}
	var picks []Pick
	for ; slots > 0; slots-- {
		p := PickFiller(all, res.Rows, busy, r.Random)
		if p == nil {
			break
		}
		busy[pairKey(p.Snapshot, p.Decks[0], p.Decks[1])] = true
		picks = append(picks, *p)
	}
	return picks, nil
}

// launch plays g in the background, sending its end to done.
func (r *Runner) launch(ctx context.Context, done chan ended, job string, g Game) *running {
	run := &running{job: job, snapshot: g.Snapshot, decks: g.Decks}
	o := r.Options
	seed := ""
	if g.Seed != nil {
		seed = fmt.Sprintf(", seed %d", *g.Seed)
	}
	o.Started = func(id, dir string) {
		r.say("started %s (%s): %s against %s in %s%s, folder %s", id, job, g.Decks[0], g.Decks[1], g.Snapshot, seed, dir)
	}
	go func() {
		res := r.Play(ctx, o, g)
		done <- ended{run: run, res: res}
	}()
	return run
}

// ended counts a game on its job, prints its line and runs the guard; it
// says whether the next start should be held (the API couldn't start it, or
// a seat's usage was refused with no reset to pause until).
func (r *Runner) ended(e ended, settings Settings) bool {
	res, job := e.res, e.run.job
	name := res.ID
	if name == "" {
		name = "a game"
	}
	switch res.Outcome {
	case Finished:
		if res.Winner == 0 {
			r.say("ended %s (%s): finished, a draw", name, job)
		} else {
			r.say("ended %s (%s): finished, seat %d (%s) won", name, job, res.Winner, e.run.decks[res.Winner-1])
		}
	case Unfinished:
		if res.ID == "" {
			r.say("not started (%s): %s against %s in %s: %s; it counts as unfinished", job, e.run.decks[0], e.run.decks[1], e.run.snapshot, res.Why)
		} else {
			r.say("ended %s (%s): unfinished: %s", name, job, res.Why)
		}
	default:
		if res.ID == "" {
			r.say("not started (%s): %s against %s in %s: %s; it stays on its job", job, e.run.decks[0], e.run.decks[1], e.run.snapshot, res.Why)
		} else {
			r.say("ended %s (%s): refused, back on its job: %s", name, job, res.Why)
		}
	}
	if res.Review != "" {
		r.say("review of %s: %s", name, res.Review)
	}
	if job != FillerJob && (res.Outcome == Finished || res.Outcome == Unfinished) {
		err := r.State.Change(func(jobs *[]Job) error {
			for i := range *jobs {
				j := &(*jobs)[i]
				if j.ID != job {
					continue
				}
				if res.Outcome == Finished {
					j.Finished++
				} else {
					j.Played++
				}
				j.Done = j.isDone()
			}
			return nil
		})
		if err != nil {
			r.say("%s could not be counted on %s: %v", name, job, err)
		}
	}
	now := time.Now()
	pause, _ := Guard(res.Transcripts, settings.PauseAt, now)
	switch res.Refusal {
	case RefusedSignedOut:
		pause = &Pause{Reason: fmt.Sprintf("Claude isn't signed in where the runner runs (%q): sign it in, then timewalk sim resume", stoppedError(res)), ResetsAt: Never, At: isoTime(now)}
	case RefusedSeat:
		pause = &Pause{Reason: fmt.Sprintf("%s: fix it, then timewalk sim resume", res.Why), ResetsAt: Never, At: isoTime(now)}
	case RefusedTimewalk:
		pause = &Pause{Reason: fmt.Sprintf("timewalk refused the runner (%s): sign in with timewalk login, or ask to be on the writers list, then timewalk sim resume", res.Why), ResetsAt: Never, At: isoTime(now)}
	}
	if pause != nil {
		standing, err := r.State.StandingPause(now)
		if err == nil && (standing == nil || standing.ResetsAt < pause.ResetsAt) {
			if err := r.State.WritePause(*pause); err != nil {
				r.say("the pause could not be written: %v", err)
			}
		}
	}
	return res.Refusal == RefusedQuota || res.Refusal == RefusedStart || res.Refusal == RefusedUsage
}

func stoppedError(res Result) string {
	if res.Stopped != nil {
		return res.Stopped.Error
	}
	return res.Why
}
