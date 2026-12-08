package cmd

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/review"
	"github.com/schuettc/timewalk-cli/internal/sim"
)

// `timewalk sim` runs Claude against Claude: simulated games on the hosted
// game servers, both seats headless Claude on this machine's login, from a
// queue kept in ~/.timewalk/sim/ (internal/sim). It is timewalk-table's
// `just sim`, ported: add, vet, list, remove and resume change the queue,
// checking a snapshot and its decks against the API's /seasons; run is the
// runner, in the user's own terminal.

const simUsage = `usage:
  timewalk sim add <snapshot> <deck> <deck> [--seed <n>] [--games <n>] [--config <name>] [--review]
  timewalk sim vet <snapshot> <deck> <deck> [--seeds <n>]
  timewalk sim vet <snapshot> <claude-deck> <player-deck> --seed <n> --stack <name>
  timewalk sim list [--all]
  timewalk sim remove <id>
  timewalk sim resume
  timewalk sim run`

func simDetail() string {
	return simUsage + `

Each game is a hosted game whose two seats are both Claude: the API starts
its game server, and this machine starts one headless claude per seat (claude
from the PATH, or CLAUDE_BIN), each playing its seat through timewalk channel.
It needs a writer's sign-in (timewalk login) and Claude Code signed in here.

add queues a job: its games (default 1), one seed for every game or a fresh
one per game (a seedless job swaps the decks' seats from game to game), the
seat configuration both seats play (default opus-all; there are
` + strings.Join(sim.ConfigNames(), ", ") + `),
and whether its finished games are reviewed. vet vets a matchup for the
Daily Shuffle: for each of --seeds fresh seeds (default 2) it puts two
3-game opus-medium jobs at the front of the queue, one with each deck in
seat 2. vet --stack vets a hand-built puzzle: one 3-game opus-medium job at
the front of the queue on the stack's snapshot, decks and seed (as its file
in timewalk's deals/stacks/ has them), Claude's deck in seat 1 and the
player's in seat 2, each game dealt the stack; the API refuses a stack
whose snapshot, decks or seed aren't these.
list shows the jobs not done (--all: every job) and the pause if one stands;
remove drops a job; resume clears the usage guard's pause.

run keeps up to max_games games going (default 3), the queue's front first,
else filler games: the least-played pairing of the hosted seasons at
opus-medium (opus-all with every effort at medium), which the Daily
Shuffle's par games play too. It prints a line as each game starts and ends, and checks the
queue every 5 seconds when it has nothing to start. Ctrl-C starts nothing
more and waits for the running games to end and count; a second Ctrl-C stops
them. One run at a time on a machine.

~/.timewalk/sim/ holds queue.jsonl, settings.json ({"max_games": 3,
"pause_at": 0.9, "calendar": "<timewalk>/deals/calendar.json"}; any left out
takes its default, and no calendar queues no par games), pause.json,
deals.json and games/<id>/, each game's transcripts and sim.log.`
}

func runSim(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(simUsage)
	}
	st := simState()
	sub, rest := args[0], args[1:]
	switch sub {
	case "add":
		j, err := parseSimAdd(rest)
		if err != nil {
			return err
		}
		if err := st.Change(func(jobs *[]sim.Job) error { *jobs = append(*jobs, j); return nil }); err != nil {
			return err
		}
		fmt.Fprintf(out, "queued %s\n", sim.JobLine(j))
		return nil
	case "vet":
		vet, err := parseSimVet(rest)
		if err != nil {
			return err
		}
		if err := st.Change(func(jobs *[]sim.Job) error { *jobs = append(vet, *jobs...); return nil }); err != nil {
			return err
		}
		if len(vet) == 1 && vet[0].Vet.Stack != "" {
			j := vet[0]
			fmt.Fprintf(out, "stack %s: %s, %d games on seed %d, %s in seat 1, %s in seat 2\n", j.Vet.Stack, j.ID, j.Games, *j.Seed, j.Decks[0], j.Decks[1])
			return nil
		}
		for i := 0; i+1 < len(vet); i += 2 {
			fmt.Fprintf(out, "seed %d: %s %s in seat 2, %s %s in seat 2\n", vet[i].Vet.Seed, vet[i].ID, vet[i].Decks[1], vet[i+1].ID, vet[i+1].Decks[1])
		}
		return nil
	case "list":
		if len(rest) > 1 || (len(rest) == 1 && rest[0] != "--all") {
			return fmt.Errorf("list takes only --all\n%s", simUsage)
		}
		all := len(rest) == 1
		jobs, err := st.Queue()
		if err != nil {
			return err
		}
		if p, err := st.StandingPause(time.Now()); err != nil {
			return err
		} else if p != nil {
			fmt.Fprintf(out, "paused until %s: %s (timewalk sim resume clears it)\n", p.ResetsAt, p.Reason)
		}
		n := 0
		for _, j := range jobs {
			if all || !j.Done {
				fmt.Fprintln(out, sim.JobLine(j))
				n++
			}
		}
		if n == 0 {
			if all {
				fmt.Fprintln(out, "No jobs.")
			} else {
				fmt.Fprintln(out, "No jobs to play.")
			}
		}
		return nil
	case "remove":
		if len(rest) != 1 {
			return fmt.Errorf("remove takes one job id\n%s", simUsage)
		}
		var removed *sim.Job
		err := st.Change(func(jobs *[]sim.Job) error {
			i := slices.IndexFunc(*jobs, func(j sim.Job) bool { return j.ID == rest[0] })
			if i < 0 {
				return fmt.Errorf("no job %s in the queue", rest[0])
			}
			j := (*jobs)[i]
			removed = &j
			*jobs = slices.Delete(*jobs, i, i+1)
			return nil
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "removed %s\n", sim.JobLine(*removed))
		return nil
	case "resume":
		if len(rest) > 0 {
			return fmt.Errorf("resume takes nothing\n%s", simUsage)
		}
		had, err := st.ClearPause()
		if err != nil {
			return err
		}
		if had {
			fmt.Fprintln(out, "pause cleared")
		} else {
			fmt.Fprintln(out, "no pause stands")
		}
		return nil
	case "run":
		if len(rest) > 0 {
			return fmt.Errorf("run takes nothing\n%s", simUsage)
		}
		return simRunner(st, out)
	default:
		return fmt.Errorf("unknown sim command %q\n%s", sub, simUsage)
	}
}

func simState() sim.State { return sim.State{Dir: filepath.Join(authConfig().Dir, "sim")} }

// simRemote is the API with the CLI's sign-in, read again on every call.
func simRemote() sim.Remote {
	return sim.Remote{URL: accessURL(), MCPURL: apiURL(), Token: authConfig().AccessToken}
}

type simFlags struct {
	positional []string
	seed       *int64
	games      int
	config     string
	review     bool
	seeds      int
	seedsSet   bool
	stack      string
}

// parseSimFlags reads the positional arguments and the flags allowed.
func parseSimFlags(args []string, allowed ...string) (simFlags, error) {
	f := simFlags{games: 1, config: addConfig, seeds: vetSeeds}
	whole := func(flag string, i *int, min int64) (int64, error) {
		*i++
		if *i >= len(args) {
			return 0, fmt.Errorf("%s needs a whole number\n%s", flag, simUsage)
		}
		n, err := strconv.ParseInt(args[*i], 10, 64)
		if err != nil || n < min || strings.HasPrefix(args[*i], "+") {
			more := ""
			if min > 0 {
				more = fmt.Sprintf(", %d or more", min)
			}
			return 0, fmt.Errorf("%s needs a whole number%s\n%s", flag, more, simUsage)
		}
		return n, nil
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "--") && !slices.Contains(allowed, a) {
			return f, fmt.Errorf("unknown flag %s\n%s", a, simUsage)
		}
		var err error
		var n int64
		switch a {
		case "--seed":
			if n, err = whole(a, &i, 0); err == nil {
				f.seed = &n
			}
		case "--games":
			if n, err = whole(a, &i, 1); err == nil {
				f.games = int(n)
			}
		case "--seeds":
			if n, err = whole(a, &i, 1); err == nil {
				f.seeds, f.seedsSet = int(n), true
			}
		case "--config":
			i++
			if i >= len(args) {
				return f, fmt.Errorf("--config needs a configuration's name\n%s", simUsage)
			}
			f.config = args[i]
		case "--stack":
			i++
			if i >= len(args) {
				return f, fmt.Errorf("--stack needs a stack's name\n%s", simUsage)
			}
			f.stack = args[i]
		case "--review":
			f.review = true
		default:
			f.positional = append(f.positional, a)
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}

// checkPairing refuses a snapshot the API doesn't host, a deck not in it,
// and a configuration timewalk doesn't carry.
func checkPairing(snapshot, deck1, deck2, config string) error {
	for _, c := range []struct{ what, v string }{{"snapshot", snapshot}, {"deck", deck1}, {"deck", deck2}, {"config", config}} {
		if !simSlug(c.v) {
			return fmt.Errorf("%s %s is not lower-case letters, digits and hyphens", c.what, c.v)
		}
	}
	if _, err := sim.LoadConfig(config); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	seasons, err := simRemote().Seasons(ctx)
	if err != nil {
		return fmt.Errorf("the hosted seasons could not be read: %w", err)
	}
	i := slices.IndexFunc(seasons, func(s api.Season) bool { return s.Snapshot == snapshot })
	if i < 0 {
		var hosted []string
		for _, s := range seasons {
			hosted = append(hosted, s.Snapshot)
		}
		return fmt.Errorf("%s is not hosted; hosted: %s", snapshot, strings.Join(hosted, ", "))
	}
	decks := map[string]bool{}
	for _, d := range seasons[i].Decks {
		decks[d.Slug] = true
	}
	for _, deck := range []string{deck1, deck2} {
		if !decks[deck] {
			return fmt.Errorf("%s is not a deck of %s", deck, snapshot)
		}
	}
	return nil
}

func simSlug(s string) bool {
	if s == "" || s[0] == '-' {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func parseSimAdd(args []string) (sim.Job, error) {
	f, err := parseSimFlags(args, "--seed", "--games", "--config", "--review")
	if err != nil {
		return sim.Job{}, err
	}
	if len(f.positional) != 3 {
		return sim.Job{}, fmt.Errorf("add takes a snapshot and two decks\n%s", simUsage)
	}
	p := f.positional
	if err := checkPairing(p[0], p[1], p[2], f.config); err != nil {
		return sim.Job{}, err
	}
	return sim.Job{
		ID: sim.NewJobID(), Added: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Snapshot: p[0], Decks: [2]string{p[1], p[2]},
		Seed: f.seed, Games: f.games, Config: f.config, Review: f.review,
	}, nil
}

// add's configuration when it is given no --config; vet's fresh seeds when
// it is given no --seeds, the games each side of a vetted seed plays, and the
// configuration vet's jobs play.
const (
	addConfig = "opus-all"
	vetSeeds  = 2
	vetGames  = 3
	vetConfig = sim.FillerConfig
)

// parseSimVet is the jobs vet queues, in queue order: for each fresh seed
// (1 to 2^31-1), one job with the first deck in seat 1 and one the other
// way round, each 3 games on that seed with opus-medium. With --stack, one job:
// 3 games on the stack's seed (--seed), the first deck (Claude's) in seat 1,
// each dealt the stack.
func parseSimVet(args []string) ([]sim.Job, error) {
	f, err := parseSimFlags(args, "--seeds", "--seed", "--stack")
	if err != nil {
		return nil, err
	}
	if len(f.positional) != 3 {
		return nil, fmt.Errorf("vet takes a snapshot and two decks\n%s", simUsage)
	}
	if f.stack == "" && f.seed != nil {
		return nil, fmt.Errorf("--seed is the stack's seed, with --stack; vet picks its own seeds otherwise\n%s", simUsage)
	}
	if f.stack != "" {
		if f.seed == nil || f.seedsSet {
			return nil, fmt.Errorf("vet --stack takes the stack's seed with --seed, and no --seeds\n%s", simUsage)
		}
		if !simSlug(f.stack) {
			return nil, fmt.Errorf("stack %s is not lower-case letters, digits and hyphens", f.stack)
		}
	}
	p := f.positional
	if err := checkPairing(p[0], p[1], p[2], vetConfig); err != nil {
		return nil, err
	}
	if f.stack != "" {
		return []sim.Job{{
			ID: sim.NewJobID(), Added: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Snapshot: p[0], Decks: [2]string{p[1], p[2]},
			Seed: f.seed, Games: vetGames, Config: vetConfig, Vet: &sim.Vet{Seed: *f.seed, Stack: f.stack},
		}}, nil
	}
	var seeds []int64
	for len(seeds) < f.seeds {
		n, err := rand.Int(rand.Reader, big.NewInt(1<<31-1))
		if err != nil {
			return nil, err
		}
		if s := n.Int64() + 1; !slices.Contains(seeds, s) {
			seeds = append(seeds, s)
		}
	}
	added := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	var jobs []sim.Job
	for _, seed := range seeds {
		for _, decks := range [][2]string{{p[1], p[2]}, {p[2], p[1]}} {
			s := seed
			jobs = append(jobs, sim.Job{
				ID: sim.NewJobID(), Added: added, Snapshot: p[0], Decks: decks, Seed: &s, Games: vetGames, Config: vetConfig,
				Vet: &sim.Vet{Seed: seed},
			})
		}
	}
	return jobs, nil
}

// simRunner is `timewalk sim run`: the first Ctrl-C starts nothing more, the
// second (or a SIGTERM) stops the running games.
func simRunner(st sim.State, out io.Writer) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := authConfig().AccessToken(ctx); err != nil {
		return fmt.Errorf("the runner plays as you on the timewalk API: %w", err)
	}
	// A claude that can't start would fail every game: refuse before the lock.
	if _, err := exec.LookPath(claudeBin()); err != nil {
		return fmt.Errorf("the runner starts Claude Code for each seat, and %q can't be run (%v): install Claude Code, or set CLAUDE_BIN", claudeBin(), err)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	stop := make(chan struct{})
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, runnerSignals...)
	defer signal.Stop(sigs)
	go func() {
		first := <-sigs
		if first == os.Interrupt {
			close(stop)
			select {
			case <-sigs:
			case <-ctx.Done():
				return
			}
		}
		cancel()
	}()
	remote := simRemote()
	r := &sim.Runner{
		State: st, Out: out,
		Options: sim.Options{ClaudeBin: claudeBin(), Exe: exe, API: remote, Review: simReview()},
	}
	return r.Run(ctx, stop)
}

// simReview reviews a finished game as `timewalk games review <id>` does,
// one at a time; when another review run holds the lock, the game is left
// for the next `timewalk games review`.
func simReview() func(ctx context.Context, id string) (string, error) {
	var mu sync.Mutex
	return func(ctx context.Context, id string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		state := authConfig().Dir
		release, err := lockReview(state)
		if err != nil {
			return "", fmt.Errorf("%w; timewalk games review reviews it later", err)
		}
		defer release()
		token, err := authConfig().AccessToken(ctx)
		if err != nil {
			return "", err
		}
		c := api.Client{URL: apiURL(), Token: token}
		line, ok := reviewOne(ctx, c, reviewArgs{model: review.DefaultModel}, filepath.Join(state, "review", id), id)
		if !ok {
			return "", errors.New(line)
		}
		return line, nil
	}
}
