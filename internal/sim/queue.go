package sim

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// queue.go is the runner's queue, ported from timewalk-table's
// mcp/src/sim/queue.ts: queue.jsonl in ~/.timewalk/sim/, one job per line,
// oldest first. It is always written whole, through a temp file and a
// rename, and every change to it is made under queue.lock, so a `timewalk
// sim add` while the runner counts a game never loses a job.

// Job is n games of a pairing on a configuration, its counts so far, and
// done once they reach n.
type Job struct {
	// ID is j- and six hex characters.
	ID string `json:"id"`
	// Added is when it was added, as an ISO time.
	Added    string `json:"added"`
	Snapshot string `json:"snapshot"`
	// Decks are seat 1's and seat 2's; a seedless job swaps them from game to
	// game, a seeded one never does.
	Decks [2]string `json:"decks"`
	// Seed is every game's seed, or nil for a fresh one per game.
	Seed *int64 `json:"seed"`
	// Games is how many games it plays.
	Games int `json:"games"`
	// Config is the configuration both seats play.
	Config string `json:"config"`
	// Review says whether its finished games are reviewed.
	Review bool `json:"review"`
	// Finished counts its finished games.
	Finished int `json:"finished"`
	// Played counts its games that ended unfinished for any reason but a
	// refusal: they count toward its end, not its record.
	Played int `json:"played"`
	// Done is set once Finished and Played reach Games.
	Done bool `json:"done"`
	// Deal is set on a job the runner queued for a day of the deals calendar.
	Deal *Deal `json:"deal,omitempty"`
	// Vet is set on a job `timewalk sim vet` queued: the seed it vets, played
	// from the side whose deck is in seat 2; or, with its stack, the
	// hand-built puzzle whose games it plays.
	Vet *Vet `json:"vet,omitempty"`
}

// Deal is a deal job's day and which of its two runs: par or seeds.
type Deal struct {
	Day string `json:"day"`
	Run string `json:"run"`
}

// Vet is the seed a vetting job vets. Stack is set on a stack vet (`timewalk
// sim vet --stack`): every game of the job is started on that stack, Claude's
// deck in seat 1 and the player's in seat 2. A queue written before stacks
// has none and reads, and is written, as it was.
type Vet struct {
	Seed  int64  `json:"seed"`
	Stack string `json:"stack,omitempty"`
}

// stack is the stack a job's games are dealt on: a stack vet's, else "".
func (j Job) stack() string {
	if j.Vet == nil {
		return ""
	}
	return j.Vet.Stack
}

// isDone says whether a job's finished and unfinished games reach its count.
func (j Job) isDone() bool { return j.Finished+j.Played >= j.Games }

// NewJobID is j- and six random hex characters.
func NewJobID() string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return "j-" + hex.EncodeToString(b[:])
}

// JobLine is one line of `timewalk sim list`.
func JobLine(j Job) string {
	counted := j.Finished + j.Played
	seed := "random seed"
	if j.Seed != nil {
		seed = fmt.Sprintf("seed %d", *j.Seed)
	}
	added := strings.Replace(j.Added, "T", " ", 1)
	if len(added) > 16 {
		added = added[:16]
	}
	count := fmt.Sprintf("%d of %d played, %d to go", counted, j.Games, max(0, j.Games-counted))
	if j.Played > 0 {
		count += fmt.Sprintf(" (%d unfinished)", j.Played)
	}
	parts := []string{j.ID, added, j.Snapshot, j.Decks[0] + " vs " + j.Decks[1], seed, j.Config, count}
	if j.Review {
		parts = append(parts, "review")
	}
	if j.Deal != nil {
		run := "other seeds"
		if j.Deal.Run == "par" {
			run = "par"
		}
		parts = append(parts, "deal "+j.Deal.Day+" "+run)
	}
	if j.Vet != nil && j.Vet.Stack != "" {
		parts = append(parts, "stack vet "+j.Vet.Stack)
	} else if j.Vet != nil {
		parts = append(parts, fmt.Sprintf("vet %d %s in seat 2", j.Vet.Seed, j.Decks[1]))
	}
	if j.Done {
		parts = append(parts, "done")
	}
	return strings.Join(parts, "  ")
}

// seatOrder is the decks in seat order for a pairing's next game. Seedless,
// they are as given for its even-numbered games (from 0) and swapped for its
// odd ones. With a seed they are always as given: the seed deals the same
// hands only with the same deck in the same seat.
func seatOrder(decks [2]string, sofar int, seed *int64) [2]string {
	if seed != nil || sofar%2 == 0 {
		return decks
	}
	return [2]string{decks[1], decks[0]}
}

// State is the runner's folder, ~/.timewalk/sim: the queue, its lock, the
// settings, the pause, the deals queued and each game's folder.
type State struct{ Dir string }

func (s State) file(name string) string { return filepath.Join(s.Dir, name) }

// GamesDir holds each game's folder: its transcripts, stderr and sim.log.
func (s State) GamesDir() string { return s.file("games") }

// Queue is the jobs in the file's order; none when there is no file.
func (s State) Queue() ([]Job, error) {
	b, err := os.ReadFile(s.file("queue.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var jobs []Job
	for i, line := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var j Job
		if err := json.Unmarshal(line, &j); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", s.file("queue.jsonl"), i+1, err)
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

// writeQueue writes the whole queue. Call it under the lock.
func (s State) writeQueue(jobs []Job) error {
	var b bytes.Buffer
	for _, j := range jobs {
		line, err := json.Marshal(j)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return s.writeFile("queue.jsonl", b.Bytes())
}

// writeFile writes one of the runner's files whole, through a temp file and a rename.
func (s State) writeFile(name string, data []byte) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, name+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), s.file(name)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func (s State) writeJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFile(name, append(b, '\n'))
}

// withLock runs f holding queue.lock, waiting for it.
func (s State) withLock(f func() error) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.file("queue.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockFile(lock, true); err != nil {
		return fmt.Errorf("could not take %s: %w", lock.Name(), err)
	}
	defer func() { _ = unlockFile(lock) }()
	return f()
}

// Change changes the queue under the lock: f gets the jobs and changes them
// in place; the queue is written whole unless f fails.
func (s State) Change(f func(jobs *[]Job) error) error {
	return s.withLock(func() error {
		jobs, err := s.Queue()
		if err != nil {
			return err
		}
		if err := f(&jobs); err != nil {
			return err
		}
		return s.writeQueue(jobs)
	})
}

// Settings are settings.json: what the owner of the machine sets; any left
// out takes its default.
type Settings struct {
	// MaxGames is how many games may run at once.
	MaxGames int `json:"max_games"`
	// PauseAt is the utilization at or above which the guard pauses the runner.
	PauseAt float64 `json:"pause_at"`
	// Calendar is the Daily Shuffle's deals/calendar.json, whose days are
	// queued as par games; "" queues none.
	Calendar string `json:"calendar"`
	// DealsAhead is how many days after the next one to drop are queued too.
	DealsAhead int `json:"deals_ahead"`
	// Filler false: an empty queue starts nothing, rather than filler games.
	Filler bool `json:"filler"`
}

// DefaultSettings are the settings with no settings.json.
var DefaultSettings = Settings{MaxGames: 3, PauseAt: 0.9, DealsAhead: 2, Filler: true}

// Settings reads settings.json over the defaults.
func (s State) Settings() (Settings, error) {
	out := DefaultSettings
	b, err := os.ReadFile(s.file("settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return DefaultSettings, fmt.Errorf("%s: %w", s.file("settings.json"), err)
	}
	return out, nil
}
