package sim

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func job(id string, decks [2]string) Job {
	return Job{ID: id, Added: "2026-12-01T10:00:00.000Z", Snapshot: "extended-oath-trix", Decks: decks, Games: 4, Config: "opus-all"}
}

func TestTheQueueIsWrittenWholeAndEveryChangeIsKept(t *testing.T) {
	st := State{Dir: t.TempDir()}
	if jobs, err := st.Queue(); err != nil || len(jobs) != 0 {
		t.Fatalf("no file: %v, %v", jobs, err)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.Change(func(jobs *[]Job) error {
				*jobs = append(*jobs, job(NewJobID(), [2]string{"oath", "trix"}))
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	jobs, err := st.Queue()
	if err != nil || len(jobs) != 12 {
		t.Fatalf("%d jobs after 12 adds at once, %v", len(jobs), err)
	}
	b, _ := os.ReadFile(filepath.Join(st.Dir, "queue.jsonl"))
	if lines := strings.Count(string(b), "\n"); lines != 12 || !regexp.MustCompile(`^\{"id":"j-[0-9a-f]{6}","added":`).Match(b) {
		t.Errorf("queue.jsonl = %s", b)
	}
	entries, _ := os.ReadDir(st.Dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Errorf("a temp file was left: %s", e.Name())
		}
	}
}

func TestAJobLineSaysWhatItPlaysAndWhereItStands(t *testing.T) {
	seed := int64(8)
	j := job("j-abc123", [2]string{"oath", "trix"})
	j.Finished, j.Played = 1, 1
	if got := JobLine(j); got != "j-abc123  2026-12-01 10:00  extended-oath-trix  oath vs trix  random seed  opus-all  2 of 4 played, 2 to go (1 unfinished)" {
		t.Errorf("line = %q", got)
	}
	j.Seed, j.Review, j.Done, j.Deal = &seed, true, true, &Deal{Day: "2026-12-08", Run: "seeds"}
	if got := JobLine(j); !strings.HasSuffix(got, "seed 8  opus-all  2 of 4 played, 2 to go (1 unfinished)  review  deal 2026-12-08 other seeds  done") {
		t.Errorf("line = %q", got)
	}
	j.Deal, j.Vet = nil, &Vet{Seed: 8}
	if got := JobLine(j); !strings.Contains(got, "vet 8 trix in seat 2") {
		t.Errorf("line = %q", got)
	}
}

func TestSettingsTakeTheirDefaultsForWhatTheFileLeavesOut(t *testing.T) {
	st := State{Dir: t.TempDir()}
	s, err := st.Settings()
	if err != nil || s != (Settings{MaxGames: 3, PauseAt: 0.9, DealsAhead: 2, Filler: true}) {
		t.Fatalf("defaults = %+v, %v", s, err)
	}
	_ = os.WriteFile(filepath.Join(st.Dir, "settings.json"), []byte(`{"max_games": 1, "calendar": "/t/deals/calendar.json", "filler": false}`), 0o644)
	s, err = st.Settings()
	if err != nil || s != (Settings{MaxGames: 1, PauseAt: 0.9, Calendar: "/t/deals/calendar.json", DealsAhead: 2}) {
		t.Fatalf("settings = %+v, %v", s, err)
	}
	_ = os.WriteFile(filepath.Join(st.Dir, "settings.json"), []byte(`{"max_games": "three"}`), 0o644)
	if _, err := st.Settings(); err == nil || !strings.Contains(err.Error(), "settings.json") {
		t.Errorf("a bad settings.json: %v", err)
	}
}

func TestSeatOrderSwapsASeedlessJobsDecksAndKeepsASeededOnes(t *testing.T) {
	seed := int64(5)
	d := [2]string{"oath", "trix"}
	if seatOrder(d, 0, nil) != d || seatOrder(d, 1, nil) != [2]string{"trix", "oath"} || seatOrder(d, 2, nil) != d {
		t.Error("a seedless job swaps seats from game to game")
	}
	if seatOrder(d, 1, &seed) != d {
		t.Error("a seeded job keeps its first deck in seat 1")
	}
}

func TestAStackVetsLineNamesItsStack(t *testing.T) {
	seed := int64(8)
	j := job("j-abc123", [2]string{"oath", "trix"})
	j.Seed, j.Games, j.Vet = &seed, 3, &Vet{Seed: 8, Stack: "twin-puzzle"}
	if got := JobLine(j); !strings.HasSuffix(got, "seed 8  opus-all  0 of 3 played, 3 to go  stack vet twin-puzzle") {
		t.Errorf("line = %q", got)
	}
}

func TestAQueueWrittenBeforeStacksReadsAndWritesUnchanged(t *testing.T) {
	st := State{Dir: t.TempDir()}
	old := `{"id":"j-0a1b2c","added":"2026-12-07T10:00:00.000Z","snapshot":"extended-oath-trix","decks":["oath","trix"],"seed":9,"games":3,"config":"opus-all","review":false,"finished":1,"played":0,"done":false,"vet":{"seed":9}}` + "\n" +
		`{"id":"j-3d4e5f","added":"2026-12-07T10:00:00.000Z","snapshot":"extended-oath-trix","decks":["sligh","trix"],"seed":null,"games":10,"config":"opus-all","review":false,"finished":0,"played":0,"done":false,"deal":{"day":"2026-12-08","run":"seeds"}}` + "\n"
	_ = os.MkdirAll(st.Dir, 0o755)
	if err := os.WriteFile(filepath.Join(st.Dir, "queue.jsonl"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.Change(func(*[]Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	jobs, _ := st.Queue()
	if b, _ := os.ReadFile(filepath.Join(st.Dir, "queue.jsonl")); string(b) != old || jobs[0].Vet.Stack != "" {
		t.Errorf("queue.jsonl = %s", b)
	}
}
