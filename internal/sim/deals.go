package sim

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"time"
	_ "time/tzdata" // the calendar's time zone, on Windows too
)

// deals.go is the runner's deals, ported from timewalk-table's
// mcp/src/sim/deals.ts: with a calendar path in settings.json (the timewalk
// checkout's deals/calendar.json), the runner reads it every minute, and for
// each day still to drop in the window (the next day to drop, tomorrow in the
// calendar's time zone, and the deals_ahead days after it, default 2) that
// isn't in deals.json yet, puts two opus-medium jobs at the front of the queue:
// the par runs (3 games on the day's seed, Claude's deck in seat 1 and the
// player's in seat 2) and the other seeds (10 games of the same decks on fresh
// seeds). Then it records the day with the two job ids in deals.json, so a day
// is queued once. A day with a difficulty (easy, medium or hard) gets only the
// other-seeds job: `just deals add` rated it from its vetting games, which are
// already its par games. A day with a stack (a hand-built puzzle) gets no
// job: its par games are the stack vet's (`timewalk sim vet --stack`), and
// other seeds would deal other hands; it is recorded with no jobs, so it is
// logged once. A missing or unreadable calendar, or a malformed day,
// is logged and skipped.

const (
	parGames   = 3
	seedsGames = 10
	dealConfig = FillerConfig
)

var difficulties = []string{"easy", "medium", "hard"}

// dealDay is one day of deals/calendar.json, read loosely so a malformed
// day can be named.
type dealDay struct {
	Day        any `json:"day"`
	Snapshot   any `json:"snapshot"`
	PlayerDeck any `json:"playerDeck"`
	ClaudeDeck any `json:"claudeDeck"`
	Seed       any `json:"seed"`
	Difficulty any `json:"difficulty"`
	Stack      any `json:"stack"`
}

// queuedDay is a day's jobs in deals.json; a rated day has no par job, a
// stacked day none.
type queuedDay struct {
	Par   string `json:"par,omitempty"`
	Seeds string `json:"seeds,omitempty"`
}

// daysAhead are the days still to drop, as YYYY-MM-DD: the next one
// (tomorrow in the time zone, since today's has dropped) and ahead more.
func daysAhead(now time.Time, zone string, ahead int) ([]string, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	out := make([]string, 0, ahead+1)
	for i := 1; i <= ahead+1; i++ {
		out = append(out, today.AddDate(0, 0, i).Format("2006-01-02"))
	}
	return out, nil
}

// malformed says why a calendar day can't be queued, or "".
func (d dealDay) malformed() string {
	for _, f := range []struct {
		name string
		v    any
	}{{"snapshot", d.Snapshot}, {"playerDeck", d.PlayerDeck}, {"claudeDeck", d.ClaudeDeck}} {
		s, ok := f.v.(string)
		if !ok || !slug.MatchString(s) {
			return f.name + " is not a slug"
		}
	}
	n, ok := d.Seed.(float64)
	if !ok || n < 0 || n != math.Trunc(n) || n > 1<<53-1 {
		return "seed is not a whole number"
	}
	return ""
}

// QueueDeals queues the calendar's days in the window not recorded yet,
// earliest first, ahead of every job already in the queue, and records them;
// log says what it did and what it skipped. Only a failure to write is an error.
func (s State) QueueDeals(calendar string, ahead int, now time.Time, log func(string)) error {
	var cal struct {
		TimeZone any               `json:"timeZone"`
		Days     []json.RawMessage `json:"days"`
	}
	var window []string
	err := func() error {
		b, err := os.ReadFile(calendar)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &cal); err != nil {
			return err
		}
		zone, ok := cal.TimeZone.(string)
		if !ok || cal.Days == nil {
			return errors.New("it needs a timeZone and a list of days")
		}
		window, err = daysAhead(now, zone, ahead)
		return err
	}()
	if err != nil {
		log(fmt.Sprintf("no deals queued: %s could not be read: %v", calendar, err))
		return nil
	}
	days := make([]dealDay, 0, len(cal.Days))
	for _, raw := range cal.Days {
		var d dealDay
		_ = json.Unmarshal(raw, &d)
		days = append(days, d)
	}
	return s.withLock(func() error {
		queued := map[string]queuedDay{}
		if b, err := os.ReadFile(s.file("deals.json")); err == nil {
			if err := json.Unmarshal(b, &queued); err != nil {
				return fmt.Errorf("%s: %w", s.file("deals.json"), err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		var added []Job
		recorded := false
		for _, day := range window {
			if _, ok := queued[day]; ok {
				continue
			}
			i := slices.IndexFunc(days, func(d dealDay) bool { return d.Day == day })
			if i < 0 {
				continue
			}
			d := days[i]
			if stack, ok := d.Stack.(string); ok && stack != "" {
				queued[day] = queuedDay{}
				recorded = true
				log(fmt.Sprintf("deal %s queues no games: it is the stack %s, whose par games are its stack vet's", day, stack))
				continue
			}
			if why := d.malformed(); why != "" {
				log(fmt.Sprintf("deal %s not queued: in %s, %s", day, calendar, why))
				continue
			}
			snapshot, claude, player := d.Snapshot.(string), d.ClaudeDeck.(string), d.PlayerDeck.(string)
			seed := int64(d.Seed.(float64))
			mk := func(run string, seed *int64, games int) Job {
				return Job{ID: NewJobID(), Added: isoTime(now), Snapshot: snapshot, Decks: [2]string{claude, player}, Seed: seed,
					Games: games, Config: dealConfig, Deal: &Deal{Day: day, Run: run}}
			}
			seeds := mk("seeds", nil, seedsGames)
			if rated, ok := d.Difficulty.(string); ok && slices.Contains(difficulties, rated) {
				// Its vetting games are runner games on its seed with claudeDeck in seat 1 and playerDeck in seat 2: its par games.
				added = append(added, seeds)
				queued[day] = queuedDay{Seeds: seeds.ID}
				log(fmt.Sprintf("queued deal %s: %s against %s in %s, other seeds %s; no par job: rated %s, its vetting games on seed %d are its par games",
					day, claude, player, snapshot, seeds.ID, rated, seed))
				continue
			}
			par := mk("par", &seed, parGames)
			added = append(added, par, seeds)
			queued[day] = queuedDay{Par: par.ID, Seeds: seeds.ID}
			log(fmt.Sprintf("queued deal %s: %s against %s in %s, par %s on seed %d, other seeds %s", day, claude, player, snapshot, par.ID, seed, seeds.ID))
		}
		if len(added) == 0 {
			if recorded {
				return s.writeJSON("deals.json", queued)
			}
			return nil
		}
		jobs, err := s.Queue()
		if err != nil {
			return err
		}
		// The queue first, then the record: a runner that dies between them queues the day again rather than losing it.
		if err := s.writeQueue(append(added, jobs...)); err != nil {
			return err
		}
		return s.writeJSON("deals.json", queued)
	})
}
