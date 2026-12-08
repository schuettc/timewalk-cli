package sim

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// 03:00 UTC on the 7th is 21:00 on the 6th in Chicago, so Chicago's today is the 6th.
var dealsNow = time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)

type dealsSetup struct {
	st       State
	calendar string
	lines    []string
}

func newDealsSetup(t *testing.T) *dealsSetup {
	d := &dealsSetup{st: State{Dir: filepath.Join(t.TempDir(), "sim")}, calendar: filepath.Join(t.TempDir(), "deals", "calendar.json")}
	return d
}

func (d *dealsSetup) log(l string) { d.lines = append(d.lines, l) }

func (d *dealsSetup) write(t *testing.T, v any) {
	t.Helper()
	b, ok := v.(string)
	if !ok {
		j, _ := json.Marshal(v)
		b = string(j)
	}
	_ = os.MkdirAll(filepath.Dir(d.calendar), 0o755)
	if err := os.WriteFile(d.calendar, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (d *dealsSetup) queue(t *testing.T) {
	t.Helper()
	if err := d.st.QueueDeals(d.calendar, 2, dealsNow, d.log); err != nil {
		t.Fatal(err)
	}
}

func (d *dealsSetup) jobs(t *testing.T) []Job {
	t.Helper()
	jobs, err := d.st.Queue()
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func (d *dealsSetup) queued(t *testing.T) map[string]map[string]string {
	t.Helper()
	var q map[string]map[string]string
	b, _ := os.ReadFile(filepath.Join(d.st.Dir, "deals.json"))
	_ = json.Unmarshal(b, &q)
	return q
}

func calendarDay(day string, seed int) map[string]any {
	return map[string]any{"day": day, "snapshot": "modern-2015-twin-bloom", "playerDeck": "burn", "claudeDeck": "twin", "seed": seed}
}

func TestTheDaysStillToDropCountFromTomorrowInTheCalendarsTimeZone(t *testing.T) {
	for _, c := range []struct {
		now   time.Time
		zone  string
		ahead int
		want  []string
	}{
		{dealsNow, "America/Chicago", 2, []string{"2026-12-07", "2026-12-08", "2026-12-09"}},
		{dealsNow, "UTC", 2, []string{"2026-12-08", "2026-12-09", "2026-12-10"}},
		{time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), "UTC", 2, []string{"2026-12-31", "2027-01-01", "2027-01-02"}},
		{dealsNow, "America/Chicago", 0, []string{"2026-12-07"}},
	} {
		got, err := daysAhead(c.now, c.zone, c.ahead)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("daysAhead(%s, %s, %d) = %v, %v", c.now, c.zone, c.ahead, got, err)
		}
	}
	if _, err := daysAhead(dealsNow, "Not/AZone", 2); err == nil {
		t.Error("an unknown time zone was taken")
	}
}

func TestEachDayToDropIsQueuedAtTheFrontOnceAsAParJobAndAnOtherSeedsJob(t *testing.T) {
	d := newDealsSetup(t)
	older := job("j-old000", [2]string{"affinity", "burn"})
	_ = d.st.Change(func(jobs *[]Job) error { *jobs = append(*jobs, older); return nil })
	d.write(t, map[string]any{"timeZone": "America/Chicago", "days": []any{calendarDay("2026-12-05", 1), calendarDay("2026-12-08", 8), calendarDay("2026-12-06", 6), calendarDay("2026-12-07", 7), calendarDay("2026-12-10", 10)}})
	d.queue(t)
	jobs := d.jobs(t)
	if len(jobs) != 5 || jobs[4].ID != "j-old000" {
		t.Fatalf("jobs = %+v", jobs)
	}
	want := []struct {
		day, run string
		seed     *int64
		games    int
	}{{"2026-12-07", "par", ptr(7), 3}, {"2026-12-07", "seeds", nil, 10}, {"2026-12-08", "par", ptr(8), 3}, {"2026-12-08", "seeds", nil, 10}}
	id := regexp.MustCompile(`^j-[0-9a-f]{6}$`)
	for i, w := range want {
		j := jobs[i]
		if j.Deal == nil || j.Deal.Day != w.day || j.Deal.Run != w.run || !samePtr(j.Seed, w.seed) || j.Games != w.games ||
			j.Decks != [2]string{"twin", "burn"} || j.Config != "opus-medium" || j.Review || !id.MatchString(j.ID) || j.Snapshot != "modern-2015-twin-bloom" {
			t.Errorf("job %d = %+v", i, j)
		}
	}
	q := d.queued(t)
	if len(q) != 2 || q["2026-12-07"]["par"] != jobs[0].ID || q["2026-12-07"]["seeds"] != jobs[1].ID || q["2026-12-08"]["par"] != jobs[2].ID {
		t.Errorf("deals.json = %v", q)
	}
	// queued once, even after its entry changes
	d.write(t, map[string]any{"timeZone": "America/Chicago", "days": []any{calendarDay("2026-12-07", 99), calendarDay("2026-12-09", 9)}})
	d.queue(t)
	again := d.jobs(t)
	if len(again) != 7 || again[0].Deal.Day != "2026-12-09" || again[2].ID != jobs[0].ID {
		t.Errorf("after a change: %d jobs, first %+v", len(again), again[0].Deal)
	}
}

func ptr(n int64) *int64 { return &n }

func samePtr(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func TestABadCalendarIsLoggedAndSkipped(t *testing.T) {
	d := newDealsSetup(t)
	d.queue(t) // missing
	d.write(t, "{ not json")
	d.queue(t)
	d.write(t, map[string]any{"timeZone": "Not/AZone", "days": []any{calendarDay("2026-12-07", 7)}})
	d.queue(t)
	d.write(t, map[string]any{"timeZone": "America/Chicago"})
	d.queue(t)
	if len(d.lines) != 4 {
		t.Fatalf("lines = %q", d.lines)
	}
	for _, l := range d.lines {
		if !strings.HasPrefix(l, "no deals queued: ") {
			t.Errorf("line = %q", l)
		}
	}
	if len(d.jobs(t)) != 0 {
		t.Error("a bad calendar queued jobs")
	}
}

func TestAMalformedDayIsLeftUnrecordedAndADayWithADifficultyGetsNoParJob(t *testing.T) {
	d := newDealsSetup(t)
	bad := calendarDay("2026-12-07", 7)
	bad["seed"] = "six"
	rated := calendarDay("2026-12-08", 8)
	rated["difficulty"] = "easy"
	d.write(t, map[string]any{"timeZone": "America/Chicago", "days": []any{bad, rated}})
	d.queue(t)
	if !strings.Contains(strings.Join(d.lines, "\n"), "deal 2026-12-07 not queued") {
		t.Errorf("lines = %q", d.lines)
	}
	jobs := d.jobs(t)
	if len(jobs) != 1 || jobs[0].Deal.Run != "seeds" || jobs[0].Seed != nil || jobs[0].Games != 10 {
		t.Fatalf("jobs = %+v", jobs)
	}
	if !strings.Contains(strings.Join(d.lines, "\n"), "no par job: rated easy, its vetting games on seed 8 are its par games") {
		t.Errorf("lines = %q", d.lines)
	}
	if q := d.queued(t); len(q) != 1 || q["2026-12-08"]["seeds"] != jobs[0].ID || q["2026-12-08"]["par"] != "" {
		t.Errorf("deals.json = %v", q)
	}
	d.write(t, map[string]any{"timeZone": "America/Chicago", "days": []any{calendarDay("2026-12-07", 7), rated}})
	d.queue(t)
	if len(d.jobs(t)) != 3 {
		t.Errorf("the fixed day was not queued: %d jobs", len(d.jobs(t)))
	}
}

func TestAStackedDayQueuesNothingAndIsRecordedOnce(t *testing.T) {
	d := newDealsSetup(t)
	stacked := calendarDay("2026-12-07", 7)
	stacked["stack"], stacked["difficulty"] = "twin-puzzle", "hard"
	d.write(t, map[string]any{"timeZone": "America/Chicago", "days": []any{stacked}})
	d.queue(t)
	if jobs := d.jobs(t); len(jobs) != 0 {
		t.Fatalf("jobs = %+v", jobs)
	}
	if !strings.Contains(strings.Join(d.lines, "\n"), "deal 2026-12-07 queues no games: it is the stack twin-puzzle") {
		t.Errorf("lines = %q", d.lines)
	}
	if _, ok := d.queued(t)["2026-12-07"]; !ok {
		t.Errorf("deals.json = %v", d.queued(t))
	}
	d.lines = nil
	d.queue(t)
	if len(d.lines) != 0 || len(d.jobs(t)) != 0 {
		t.Errorf("queued again: %q", d.lines)
	}
}
