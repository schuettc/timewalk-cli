package sim

import (
	"fmt"
	"strings"
	"testing"

	"github.com/schuettc/timewalk-cli/internal/api"
)

func season(snapshot string, decks ...string) api.Season {
	s := api.Season{Snapshot: snapshot}
	for _, d := range decks {
		s.Decks = append(s.Decks, struct {
			Slug  string `json:"slug"`
			Title string `json:"title"`
		}{Slug: d, Title: d})
	}
	return s
}

func str(s string) *string { return &s }

func TestTheFillerPicksTheLeastPlayedPairingSkippingThoseBeingPlayed(t *testing.T) {
	all := Pairings([]api.Season{season("s1", "b", "a", "c"), season("s2", "x", "y"), season("s3", "p", "q"), season("s4", "solo")})
	var keys []string
	for _, p := range all {
		keys = append(keys, pairKey(p.Snapshot, p.Decks[0], p.Decks[1]))
	}
	if got := strings.Join(keys, ","); got != "s1 a b,s1 a c,s1 b c,s2 x y,s3 p q" {
		t.Fatalf("pairings = %s", got)
	}
	// as the store answers: every value a string
	row := func(s, a, b, n string) map[string]*string {
		return map[string]*string{"snapshot": str(s), "a": str(a), "b": str(b), "n": str(n)}
	}
	rows := []map[string]*string{row("s1", "a", "b", "3"), row("s1", "a", "c", "1"), row("s1", "b", "c", "1"), row("s1", "a", "a", "0"), row("s3", "p", "q", "1")}
	zero := func() float64 { return 0 }
	p := PickFiller(all, rows, map[string]bool{"s2 x y": true}, zero)
	if p == nil || p.Snapshot != "s3" || p.Decks != [2]string{"p", "q"} || p.Played != 1 {
		t.Errorf("pick = %+v", p)
	}
	if p := PickFiller(all, rows, nil, zero); p == nil || p.Snapshot != "s2" {
		t.Errorf("pick = %+v", p)
	}
	busy := map[string]bool{}
	for _, k := range keys {
		busy[k] = true
	}
	if p := PickFiller(all, rows, busy, zero); p != nil {
		t.Errorf("every pairing busy, picked %+v", p)
	}
}

func TestTheFillerCountsOpusMediumRunnerGamesLocalAndHosted(t *testing.T) {
	sql := FillerSQL()
	for _, want := range []string{
		"finished and ran_by like 'runner:%'",
		"json_extract_scalar(seats, '$[0].config') = 'opus-medium' and json_extract_scalar(seats, '$[1].config') = 'opus-medium'",
		fmt.Sprintf("seat1_label = 'claude:%s' and seat2_label = 'claude:%s'", "claude-opus-5-5", "claude-opus-5-5"),
		"group by 1, 2, 3 order by n desc",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("the filler's search has no %q:\n%s", want, sql)
		}
	}
}
