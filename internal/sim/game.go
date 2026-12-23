package sim

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/schuettc/timewalk-cli/internal/api"
)

// game.go plays one simulated game, ported from timewalk-table's
// mcp/src/match.ts: it makes two session ids, asks the API for the game
// (POST /sim/games), then starts one headless `claude -p` per seat whose one
// MCP server is `timewalk channel` on that seat's session, with the seat's
// configuration (seat.go). Each seat's transcript and stderr go to the game's
// folder, <Dir>/<game id>/, beside its sim.log. It waits on GET
// /sim/games/{id} until the game is over, gives each Claude WindUp to wind
// up, then stops it. A Claude that exits while the game is on ends it through
// the API (end_game, on its session), and the result names that seat and its
// last error.

// Defaults for Options left zero.
const (
	DefaultWindUp    = 3 * time.Minute
	DefaultKillAfter = 10 * time.Second
	DefaultPoll      = 5 * time.Second
	// DefaultSettle is how long a seat's exit waits for the game to read over
	// before it counts as stopping early.
	DefaultSettle = 15 * time.Second
	// DefaultEndWait is how long a game ended through the API may take to read
	// over: the API's claim on a game goes stale after ten minutes, and its
	// sweep records the game within five more.
	DefaultEndWait = 20 * time.Minute
	// DefaultEarlyExit is how long a seat must run for its exit not to count
	// as stopping at once.
	DefaultEarlyExit = time.Minute
)

// API is what a game and the runner need of the timewalk API.
type API interface {
	StartSimGame(ctx context.Context, in api.SimGameInput) (string, error)
	SimGame(ctx context.Context, id string) (api.SimGame, error)
	Playbook(ctx context.Context, snapshot, deck string) (string, error)
	// EndGame ends the simulated game whose seat session holds (end_game).
	EndGame(ctx context.Context, session string) error
	Seasons(ctx context.Context) ([]api.Season, error)
	SearchGames(ctx context.Context, sql string) (api.SearchResult, error)
}

// Remote is the timewalk API: its routes at URL (https://mcp.timewalk.gg)
// and its MCP tools at MCPURL (URL/mcp when empty), with a token read afresh
// on every call, since a runner outlives one.
type Remote struct {
	URL    string
	MCPURL string
	Token  func(context.Context) (string, error)
}

func (r Remote) sim(ctx context.Context) (api.SimClient, error) {
	token, err := r.Token(ctx)
	return api.SimClient{URL: r.URL, Token: token}, err
}

func (r Remote) mcp(ctx context.Context, session string) (api.Client, error) {
	token, err := r.Token(ctx)
	url := r.MCPURL
	if url == "" {
		url = strings.TrimSuffix(r.URL, "/") + "/mcp"
	}
	return api.Client{URL: url, Token: token, Session: session}, err
}

func (r Remote) StartSimGame(ctx context.Context, in api.SimGameInput) (string, error) {
	c, err := r.sim(ctx)
	if err != nil {
		return "", err
	}
	return c.StartSimGame(ctx, in)
}

func (r Remote) SimGame(ctx context.Context, id string) (api.SimGame, error) {
	c, err := r.sim(ctx)
	if err != nil {
		return api.SimGame{}, err
	}
	return c.SimGame(ctx, id)
}

func (r Remote) Playbook(ctx context.Context, snapshot, deck string) (string, error) {
	c, err := r.sim(ctx)
	if err != nil {
		return "", err
	}
	return c.Playbook(ctx, snapshot, deck)
}

// Seasons needs no sign-in.
func (r Remote) Seasons(ctx context.Context) ([]api.Season, error) {
	return api.SimClient{URL: r.URL}.Seasons(ctx)
}

func (r Remote) EndGame(ctx context.Context, session string) error {
	c, err := r.mcp(ctx, session)
	if err != nil {
		return err
	}
	_, err = c.CallTool(ctx, "end_game", nil)
	return err
}

func (r Remote) SearchGames(ctx context.Context, sql string) (api.SearchResult, error) {
	c, err := r.mcp(ctx, "")
	if err != nil {
		return api.SearchResult{}, err
	}
	res, _, err := c.SearchGames(ctx, sql)
	return res, err
}

// Game is one game to play: its job (its record's ran_by is runner:<Job>),
// the decks in seat order, its seed or none, the configuration both seats
// play, whether a finished game is reviewed, and the hand-built puzzle's
// stack it is dealt on, or "" for a seeded game.
type Game struct {
	Job      string
	Snapshot string
	Decks    [2]string
	Seed     *int64
	Config   string
	Review   bool
	Stack    string
}

// Options are how a game is played.
type Options struct {
	// Dir holds each game's folder: ~/.timewalk/sim/games.
	Dir string
	// ClaudeBin is the claude a seat runs (CLAUDE_BIN, else claude).
	ClaudeBin string
	// Exe is the timewalk binary each seat's `timewalk channel` runs.
	Exe string
	API API
	// Review reviews a finished game and says how it went; nil reviews none.
	Review func(ctx context.Context, id string) (string, error)
	// Started is told the game's id and folder once the API has started it.
	Started func(id, dir string)
	// Log takes the game's lines as they are written to its sim.log.
	Log func(string)

	WindUp, KillAfter, Poll, Settle, EndWait time.Duration
	// EarlyExit is how long a seat must have run for its exit not to count as
	// stopping at once (60 s).
	EarlyExit time.Duration
}

// Outcome is how a game counts on its job.
type Outcome string

const (
	// Finished counts toward the job's record.
	Finished Outcome = "finished"
	// Unfinished counts toward the job's end, not its record.
	Unfinished Outcome = "unfinished"
	// Refused doesn't count: the game goes back on its job.
	Refused Outcome = "refused"
)

// Refusal is why a game was refused.
type Refusal string

const (
	// RefusedQuota: every game server was in use; nothing started.
	RefusedQuota Refusal = "quota"
	// RefusedStart: the game could not be started for a reason that may pass
	// (the API unreachable, a playbook unread).
	RefusedStart Refusal = "start"
	// RefusedTimewalk: the API refused the runner (signed out, not a writer).
	RefusedTimewalk Refusal = "timewalk"
	// RefusedUsage: a seat's usage was rejected.
	RefusedUsage Refusal = "usage"
	// RefusedSignedOut: a seat's Claude isn't signed in here.
	RefusedSignedOut Refusal = "signed-out"
	// RefusedStopped: the runner stopped it (a second Ctrl-C).
	RefusedStopped Refusal = "stopped"
	// RefusedSeat: a seat's claude could not start, or stopped at once (before
	// it answered a decision, or within EarlyExit): every game would fail the
	// same way, so the runner pauses until resume.
	RefusedSeat Refusal = "seat"
)

// Stop is a seat whose Claude exited while the game was on.
type Stop struct {
	Seat  int
	Error string
}

// RateLimit is a rate_limit_event's rate_limit_info.
type RateLimit struct {
	Status        string   `json:"status"`
	ResetsAt      int64    `json:"resetsAt"`
	RateLimitType string   `json:"rateLimitType"`
	Utilization   *float64 `json:"utilization"`
	// UnifiedWindows are the windows the account is measured in, by name
	// (seven_day), each with its own use and reset.
	UnifiedWindows map[string]struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    int64    `json:"resetsAt"`
	} `json:"unifiedWindows"`
}

// Result is how a game went.
type Result struct {
	// ID and Dir are empty when the API started no game.
	ID, Dir string
	Outcome Outcome
	Refusal Refusal
	// Winner is the winning seat, 0 for none.
	Winner int
	// Why says why a game is unfinished or refused.
	Why     string
	Stopped *Stop
	// RateLimits are each seat's last rate_limit_event, nil when it had none.
	RateLimits [2]*RateLimit
	// Transcripts are the seats' transcripts, seat 1's first.
	Transcripts []string
	// Review is how the review went, when there was one.
	Review string
}

// signedOut is Claude Code's error when it has no login it can use.
const signedOut = "Not logged in"

func (o *Options) defaults() {
	if o.WindUp == 0 {
		o.WindUp = DefaultWindUp
	}
	if o.KillAfter == 0 {
		o.KillAfter = DefaultKillAfter
	}
	if o.Poll == 0 {
		o.Poll = DefaultPoll
	}
	if o.Settle == 0 {
		o.Settle = DefaultSettle
	}
	if o.EndWait == 0 {
		o.EndWait = DefaultEndWait
	}
	if o.EarlyExit == 0 {
		o.EarlyExit = DefaultEarlyExit
	}
	if o.Log == nil {
		o.Log = func(string) {}
	}
	if o.ClaudeBin == "" {
		o.ClaudeBin = "claude"
	}
}

// newSession is a random (version 4) UUID, as claude's --session-id takes.
func newSession() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type seatRun struct {
	n          int
	session    string
	cmd        *exec.Cmd
	transcript string
	errFile    string
	exited     chan struct{}
	code       int
	// started and stoppedAt are when its claude started and exited.
	started, stoppedAt time.Time
}

// Play plays one game. Cancelling ctx stops it: the game is ended through
// the API and both Claudes stopped, and it is refused (it goes back on its job).
func Play(ctx context.Context, o Options, g Game) Result {
	o.defaults()
	cfg, err := LoadConfig(g.Config)
	if err != nil {
		return Result{Outcome: Unfinished, Why: err.Error()}
	}
	// The role agents carry the deck's playbook, from the hosted content.
	var playbooks [2]*string
	if !cfg.Single() {
		for i, deck := range g.Decks {
			p, err := o.API.Playbook(ctx, g.Snapshot, deck)
			if err != nil {
				return Result{Outcome: Refused, Refusal: RefusedStart, Why: fmt.Sprintf("the playbook of %s could not be read: %v", deck, err)}
			}
			playbooks[i] = &p
		}
	}
	sessions := []string{newSession(), newSession()}
	model := cfg.SeatModel().Model
	models := []string{model, model}
	var seed *int
	if g.Seed != nil {
		s := int(*g.Seed)
		seed = &s
	}
	var stack *string
	if g.Stack != "" {
		stack = &g.Stack
	}
	id, err := o.API.StartSimGame(ctx, api.SimGameInput{
		Snapshot: g.Snapshot, ClaudeDeck: g.Decks[0], PlayerDeck: g.Decks[1], Seed: seed,
		RanBy: "runner:" + g.Job, Sessions: sessions, Models: &models, Stack: stack,
	})
	if err != nil {
		return startFailed(err)
	}
	dir := filepath.Join(o.Dir, id)
	r := Result{ID: id, Dir: dir}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_ = o.API.EndGame(context.WithoutCancel(ctx), sessions[0])
		return Result{ID: id, Outcome: Unfinished, Why: err.Error()}
	}
	logFile, _ := os.OpenFile(filepath.Join(dir, "sim.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if logFile != nil {
		defer logFile.Close()
	}
	var logMu sync.Mutex
	log := func(format string, a ...any) {
		line := fmt.Sprintf(format, a...)
		logMu.Lock()
		defer logMu.Unlock()
		if logFile != nil {
			fmt.Fprintf(logFile, "%s %s\n", time.Now().UTC().Format(time.RFC3339), line)
		}
		o.Log(line)
	}
	log("game %s (%s): %s against %s in %s, configuration %s, in %s", id, g.Job, g.Decks[0], g.Decks[1], g.Snapshot, cfg.Name, dir)
	if o.Started != nil {
		o.Started(id, dir)
	}

	seats := make([]*seatRun, 2)
	for i := range seats {
		s, err := startSeat(o, cfg, g, dir, i+1, sessions[i], playbooks[i])
		if err != nil {
			log("seat %d's claude could not start: %v", i+1, err)
			for _, started := range seats[:i] {
				terminate(started, o.KillAfter)
			}
			_ = o.API.EndGame(context.WithoutCancel(ctx), sessions[0])
			// Every game would fail the same way: it goes back on its job, and the runner pauses.
			r.Outcome, r.Refusal, r.Why = Refused, RefusedSeat, fmt.Sprintf("seat %d's claude could not start: %v", i+1, err)
			return r
		}
		seats[i] = s
		r.Transcripts = append(r.Transcripts, s.transcript)
	}

	state, stopped := follow(ctx, o, id, seats, log)
	if ctx.Err() != nil {
		log("stopped by the runner: ending the game and stopping both Claudes")
		if err := o.API.EndGame(context.WithoutCancel(ctx), sessions[0]); err != nil {
			log("end_game failed: %v", err)
		}
		for _, s := range seats {
			terminate(s, o.KillAfter)
		}
		r.Outcome, r.Refusal, r.Why = Refused, RefusedStopped, "the runner stopped it"
		r.RateLimits = rateLimits(seats)
		return r
	}
	windUp(o, seats, log)
	r.RateLimits = rateLimits(seats)
	r.Stopped = stopped

	switch {
	case state != nil && state.State == "over" && state.Finished != nil && *state.Finished:
		r.Outcome = Finished
		if state.Winner != nil {
			r.Winner = int(*state.Winner)
		}
	default:
		r.Outcome = Unfinished
		switch {
		case stopped != nil:
			r.Why = fmt.Sprintf("seat %d's Claude stopped before the game was over: %s", stopped.Seat, stopped.Error)
		case state == nil:
			r.Why = "the game never read over"
		default:
			r.Why = "the game ended unfinished"
		}
		// A seat refused for usage, or not signed in, puts the game back on its job.
		for i, rl := range r.RateLimits {
			if rl != nil && rl.Status == "rejected" {
				r.Outcome, r.Refusal = Refused, RefusedUsage
				r.Why = fmt.Sprintf("seat %d's usage was rejected (%s); %s", i+1, rl.RateLimitType, r.Why)
			}
		}
		if stopped != nil && strings.HasPrefix(stopped.Error, signedOut) {
			r.Outcome, r.Refusal = Refused, RefusedSignedOut
		}
		// A seat that stopped at once (before it answered a decision, or within
		// EarlyExit) would stop every game the same way.
		if stopped != nil && r.Outcome != Refused {
			s := seats[stopped.Seat-1]
			if ran := s.stoppedAt.Sub(s.started); ran < o.EarlyExit || !answered(s.transcript) {
				r.Outcome, r.Refusal = Refused, RefusedSeat
				r.Why = fmt.Sprintf("seat %d's claude stopped at once (after %s, before answering a decision or within %s): %s",
					stopped.Seat, ran.Round(time.Second), o.EarlyExit, stopped.Error)
			}
		}
	}
	switch r.Outcome {
	case Finished:
		if r.Winner == 0 {
			log("finished: a draw")
		} else {
			log("finished: seat %d won", r.Winner)
		}
	default:
		log("%s: %s", r.Outcome, r.Why)
	}
	if r.Outcome == Finished && g.Review && o.Review != nil {
		line, err := o.Review(ctx, id)
		if err != nil {
			line = "no review: " + err.Error()
		}
		r.Review = line
		log("review: %s", line)
	}
	return r
}

// startFailed is the result of a game the API didn't start.
func startFailed(err error) Result {
	var quota *api.QuotaFull
	var bad *api.SimRefused
	switch {
	case errors.As(err, &quota):
		return Result{Outcome: Refused, Refusal: RefusedQuota, Why: err.Error()}
	case errors.As(err, &bad):
		return Result{Outcome: Unfinished, Why: err.Error()}
	}
	if r, ok := api.IsRefused(err); ok {
		return Result{Outcome: Refused, Refusal: RefusedTimewalk, Why: r.Error()}
	}
	return Result{Outcome: Refused, Refusal: RefusedStart, Why: "the game could not be started: " + err.Error()}
}

// startSeat writes the seat's MCP config (and, orchestrated, its --agents)
// and starts its claude in dir.
func startSeat(o Options, cfg SeatConfig, g Game, dir string, n int, session string, playbook *string) (*seatRun, error) {
	files := SeatFiles{MCPConfig: filepath.Join(dir, fmt.Sprintf("mcp-seat%d.json", n))}
	if err := os.WriteFile(files.MCPConfig, MCPConfig(o.Exe, session), 0o644); err != nil {
		return nil, err
	}
	deck, opponent := g.Decks[n-1], g.Decks[2-n]
	var prompt string
	var err error
	if cfg.Single() {
		prompt, err = SeatPrompt(n, deck, opponent, g.Snapshot, "another Claude")
	} else {
		prompt, err = OrchestratorPrompt(n, deck, opponent, g.Snapshot, "another Claude")
		if err == nil {
			var agents map[string]AgentDefinition
			if agents, err = SeatAgents(cfg, playbook); err == nil {
				files.Agents = filepath.Join(dir, fmt.Sprintf("agents-seat%d.json", n))
				b, _ := json.MarshalIndent(agents, "", "  ")
				err = os.WriteFile(files.Agents, append(b, '\n'), 0o644)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	args, err := SeatArgs(prompt, cfg, files, session)
	if err != nil {
		return nil, err
	}
	s := &seatRun{
		n: n, session: session, exited: make(chan struct{}),
		transcript: filepath.Join(dir, fmt.Sprintf("transcript-seat%d.jsonl", n)),
		errFile:    filepath.Join(dir, fmt.Sprintf("claude-seat%d.err", n)),
	}
	out, err := os.Create(s.transcript)
	if err != nil {
		return nil, err
	}
	errOut, err := os.Create(s.errFile)
	if err != nil {
		out.Close()
		return nil, err
	}
	cmd := exec.Command(o.ClaudeBin, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.Env = seatEnv(os.Environ())
	cmd.SysProcAttr = ownGroup()
	if err := cmd.Start(); err != nil {
		out.Close()
		errOut.Close()
		return nil, err
	}
	s.cmd = cmd
	s.started = time.Now()
	go func() {
		err := cmd.Wait()
		s.stoppedAt = time.Now()
		out.Close()
		errOut.Close()
		s.code = cmd.ProcessState.ExitCode()
		if err != nil && cmd.ProcessState == nil {
			s.code = -1
		}
		close(s.exited)
	}()
	return s, nil
}

// seatEnv is the runner's environment without the harness session it may
// run in: each seat's claude is a session of its own, named by --session-id.
func seatEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "CLAUDE_CODE_SESSION_ID", "AGENT_SESSION_ID", "AGENT_SESSION_CHILD", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT":
			continue
		}
		out = append(out, kv)
	}
	return out
}

// follow waits on the game until it reads over (its state then), ctx is
// cancelled, or it never reads over within EndWait of being ended. A seat
// that exits while the game is on, and the game still on Settle later, ends
// it through the API on its session: the first such seat is stopped.
func follow(ctx context.Context, o Options, id string, seats []*seatRun, log func(string, ...any)) (*api.SimGame, *Stop) {
	var stopped *Stop
	var endedAt time.Time
	exits := make(chan *seatRun, len(seats))
	for _, s := range seats {
		go func() {
			<-s.exited
			exits <- s
		}()
	}
	// settle is when an exited seat's grace ends, for the seat waiting on it.
	var settling *seatRun
	var settleBy time.Time
	tick := time.NewTicker(o.Poll)
	defer tick.Stop()
	poll := func() (*api.SimGame, bool) {
		g, err := o.API.SimGame(ctx, id)
		switch {
		case errors.Is(err, api.ErrNoSimGame):
			log("the API has no game %s any more: it ended unrecorded", id)
			return nil, true
		case err != nil:
			if ctx.Err() == nil {
				log("GET /sim/games/%s: %v", id, err)
			}
			return nil, false
		case g.State == "over":
			return &g, true
		}
		return nil, false
	}
	for {
		select {
		case <-ctx.Done():
			return nil, stopped
		case s := <-exits:
			log("seat %d's claude exited (%d)", s.n, s.code)
			if stopped == nil && settling == nil {
				settling, settleBy = s, time.Now().Add(o.Settle)
			}
		case <-tick.C:
		}
		if g, done := poll(); done {
			return g, stopped
		}
		if settling != nil && time.Now().After(settleBy) {
			stopped = &Stop{Seat: settling.n, Error: lastError(settling.transcript, settling.errFile, settling.code)}
			log("seat %d stopped before the game was over (%s): ending the game", stopped.Seat, stopped.Error)
			if err := o.API.EndGame(ctx, settling.session); err != nil {
				log("end_game failed: %v", err)
			}
			settling, endedAt = nil, time.Now()
		}
		if !endedAt.IsZero() && time.Since(endedAt) > o.EndWait {
			log("the game did not read over within %s of being ended", o.EndWait)
			return nil, stopped
		}
	}
}

// windUp gives each Claude still running WindUp to exit, then stops it.
func windUp(o Options, seats []*seatRun, log func(string, ...any)) {
	var wg sync.WaitGroup
	for _, s := range seats {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-s.exited:
			case <-time.After(o.WindUp):
				log("seat %d's claude is still running %s after the game: stopping it", s.n, o.WindUp)
				terminate(s, o.KillAfter)
			}
		}()
	}
	wg.Wait()
}

// terminate sends the seat's process group SIGTERM (on Windows, kills its
// claude at once), then SIGKILL if its claude is still running killAfter
// later; it returns once it has exited.
func terminate(s *seatRun, killAfter time.Duration) {
	select {
	case <-s.exited:
		return
	default:
	}
	signalGroup(s.cmd.Process, false)
	select {
	case <-s.exited:
	case <-time.After(killAfter):
		signalGroup(s.cmd.Process, true)
		<-s.exited
	}
}

func rateLimits(seats []*seatRun) [2]*RateLimit {
	var out [2]*RateLimit
	for i, s := range seats {
		out[i] = lastRateLimit(s.transcript)
	}
	return out
}

// transcriptLines are a transcript's JSON objects, skipping any other line.
func transcriptLines(file string) []map[string]any {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil && m != nil {
			out = append(out, m)
		}
	}
	return out
}

func lastOf(file, kind string) map[string]any {
	lines := transcriptLines(file)
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i]["type"] == kind {
			return lines[i]
		}
	}
	return nil
}

// lastRateLimit is a transcript's last rate_limit_event's info, or nil.
func lastRateLimit(file string) *RateLimit {
	e := lastOf(file, "rate_limit_event")
	if e == nil || e["rate_limit_info"] == nil {
		return nil
	}
	b, _ := json.Marshal(e["rate_limit_info"])
	var rl RateLimit
	if json.Unmarshal(b, &rl) != nil {
		return nil
	}
	return &rl
}

// lastError is why a Claude stopped: its result line's error, else the end
// of its stderr, else its exit code.
func lastError(transcript, errFile string, code int) string {
	if r := lastOf(transcript, "result"); r != nil && (r["is_error"] == true || r["subtype"] != "success") {
		var errs []string
		if list, ok := r["errors"].([]any); ok {
			for _, e := range list {
				errs = append(errs, fmt.Sprint(e))
			}
		}
		text, _ := r["result"].(string)
		if text == "" {
			text = strings.Join(errs, "; ")
		}
		if text == "" {
			text = fmt.Sprint(r["subtype"])
		}
		return text
	}
	if b, err := os.ReadFile(errFile); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if s := strings.TrimSpace(strings.Join(lines[max(0, len(lines)-3):], " ")); s != "" {
			return s
		}
	}
	return fmt.Sprintf("claude exited with code %d", code)
}

// answered says whether a seat's transcript shows it calling choose: it
// answered a decision (the orchestrator's own pass, or a role subagent's
// answer forwarded into it).
func answered(transcript string) bool {
	b, err := os.ReadFile(transcript)
	return err == nil && strings.Contains(string(b), "mcp__"+MCPServer+"__choose")
}
