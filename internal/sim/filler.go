package sim

import (
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/schuettc/timewalk-cli/internal/api"
)

// filler.go is the filler, ported from timewalk-table's mcp/src/sim/filler.ts:
// with no queued game to start, the runner plays the pairing with the fewest
// finished runner games at opus-medium in the store, across every hosted
// season's pairs of different decks (/seasons). Either seat order is the same
// pairing. Ties go to the snapshot with the fewest such games, then at
// random; a pairing a running game is playing is skipped, so the games at
// once are different pairings.

// FillerConfig is the configuration filler games play, and the deals' and
// vet's jobs: opus-all with every effort at medium, for less of the week's
// Claude usage per game.
const FillerConfig = "opus-medium"

// FillerJob is the job a filler game counts on: none, so its ran_by is runner:filler.
const FillerJob = "filler"

// Pairing is a snapshot and two different decks, in alphabetical order.
type Pairing struct {
	Snapshot string
	Decks    [2]string
}

// pairKey is a pairing's key, the decks in alphabetical order.
func pairKey(snapshot, a, b string) string {
	if b < a {
		a, b = b, a
	}
	return snapshot + " " + a + " " + b
}

// Pairings are every hosted season's pairs of different decks.
func Pairings(seasons []api.Season) []Pairing {
	var out []Pairing
	for _, s := range seasons {
		var decks []string
		for _, d := range s.Decks {
			decks = append(decks, d.Slug)
		}
		sort.Strings(decks)
		for i := range decks {
			for j := i + 1; j < len(decks); j++ {
				if decks[i] != decks[j] {
					out = append(out, Pairing{Snapshot: s.Snapshot, Decks: [2]string{decks[i], decks[j]}})
				}
			}
		}
	}
	return out
}

// FillerSQL is the store's count of finished runner games at FillerConfig,
// per snapshot and pairing (a, b in alphabetical order), most played first,
// so a result cut at 200 rows leaves out the least played, which count as 0.
// A game just match played names its seats' configuration; a hosted
// simulated game names none, and counts when both seats are labelled with
// FillerConfig's model. A label carries the model and no effort, so a hosted
// game at opus-all counts as well as one at opus-medium.
func FillerSQL() string {
	model := "claude-opus-5-5"
	if c, err := LoadConfig(FillerConfig); err == nil {
		model = c.SeatModel().Model
	}
	label := "claude:" + model
	return "select snapshot, least(seat1_deck, seat2_deck) a, greatest(seat1_deck, seat2_deck) b, count(*) n from games " +
		"where finished and ran_by like 'runner:%' " +
		fmt.Sprintf("and ((json_extract_scalar(seats, '$[0].config') = '%s' and json_extract_scalar(seats, '$[1].config') = '%s') ", FillerConfig, FillerConfig) +
		"or (json_extract_scalar(seats, '$[0].config') is null and json_extract_scalar(seats, '$[1].config') is null " +
		fmt.Sprintf("and seat1_label = '%s' and seat2_label = '%s')) ", label, label) +
		"group by 1, 2, 3 order by n desc"
}

// Pick is the pairing to play next, with its count so far.
type Pick struct {
	Pairing
	Played int
}

// PickFiller is the pairing to play next from FillerSQL's rows, skipping the
// pairings in busy (by pairKey); nil when every pairing is busy. random is in [0, 1).
func PickFiller(all []Pairing, rows []map[string]*string, busy map[string]bool, random func() float64) *Pick {
	byPair := map[string]int{}
	bySnapshot := map[string]int{}
	val := func(r map[string]*string, k string) string {
		if p := r[k]; p != nil {
			return *p
		}
		return ""
	}
	for _, r := range rows {
		n, err := strconv.ParseFloat(val(r, "n"), 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			continue
		}
		snapshot, a, b := val(r, "snapshot"), val(r, "a"), val(r, "b")
		bySnapshot[snapshot] += int(n)
		if a != b {
			byPair[pairKey(snapshot, a, b)] = int(n)
		}
	}
	type open struct {
		Pick
		snapshotPlayed int
	}
	var opens []open
	for _, p := range all {
		k := pairKey(p.Snapshot, p.Decks[0], p.Decks[1])
		if busy[k] {
			continue
		}
		opens = append(opens, open{Pick{p, byPair[k]}, bySnapshot[p.Snapshot]})
	}
	if len(opens) == 0 {
		return nil
	}
	least := opens[0].Played
	for _, o := range opens {
		least = min(least, o.Played)
	}
	var fewest []open
	leastSnapshot := math.MaxInt
	for _, o := range opens {
		if o.Played == least {
			fewest = append(fewest, o)
			leastSnapshot = min(leastSnapshot, o.snapshotPlayed)
		}
	}
	var tied []open
	for _, o := range fewest {
		if o.snapshotPlayed == leastSnapshot {
			tied = append(tied, o)
		}
	}
	p := tied[min(len(tied)-1, int(random()*float64(len(tied))))].Pick
	return &p
}
