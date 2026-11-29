package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/schuettc/timewalk-cli/internal/auth"
)

const (
	gameA    = "20261125T2215Z-7f3a2c"
	gameB    = "20261126T0900Z-0b0b0b"
	snapshot = "extended-oath-trix"
)

// reviewSetup is a store holding two finished games with no review, the fake
// API and S3 in front of it, and the fake claude as the reviewer.
type reviewSetup struct {
	api   *fakeGamesAPI
	s3    *fakeS3
	state string
	calls string
}

func newReviewSetup(t *testing.T, ids ...string) *reviewSetup {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	s3 := newFakeS3(t)
	a := newFakeGamesAPI(t, s3)
	useGamesAPI(t, a)
	game, err := os.ReadFile(filepath.Join("..", "review", "testdata", "local.game.json"))
	if err != nil {
		t.Fatal(err)
	}
	rows := []map[string]any{}
	for _, id := range ids {
		s3.objects["/stored/"+id+"/game.json"] = bytes.ReplaceAll(game, []byte(gameA), []byte(id))
		s3.objects["/stored/"+id+"/transcript-seat1.jsonl"] = []byte(`{"type":"result"}`)
		rows = append(rows, map[string]any{"game_id": id})
	}
	search, _ := json.Marshal(map[string]any{"columns": []string{"game_id"}, "rows": rows, "rowCount": len(rows), "truncated": false, "bytesScanned": 10})
	a.search = string(search)
	a.gameFiles = func(id string) string {
		files := []map[string]string{}
		for _, name := range []string{"game.json", "transcript-seat1.jsonl"} {
			files = append(files, map[string]string{"name": name, "url": s3.srv.URL + "/stored/" + id + "/" + name + "?X-Amz-Signature=get"})
		}
		b, _ := json.Marshal(map[string]any{"gameId": id, "snapshot": snapshot, "files": files})
		return string(b)
	}
	a.readGame = `{"game":{},"review":null,"notes":[{"seat":2,"decisionId":"s2-d5","turn":3,"text":"Keep a blocker back.","by":"user_jx","at":"2026-11-27T10:12:00Z"}],"files":"2 files"}`
	claude, err := filepath.Abs(filepath.Join("..", "..", "test", "fake", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	review, err := filepath.Abs(filepath.Join("..", "review", "testdata", "local.review.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := &reviewSetup{api: a, s3: s3, state: authConfig().Dir, calls: filepath.Join(t.TempDir(), "calls")}
	t.Setenv("CLAUDE_BIN", claude)
	t.Setenv("FAKE_REVIEW", review)
	t.Setenv("FAKE_CALLS", r.calls)
	return r
}

func (r *reviewSetup) reviews(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(r.calls)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "call\n")
}

func (r *reviewSetup) uploaded(id string) []byte {
	r.s3.mu.Lock()
	defer r.s3.mu.Unlock()
	return r.s3.objects["/games/"+snapshot+"/"+id+"/review.json"]
}

func TestReviewWithNoGamesWaitingSaysSo(t *testing.T) {
	r := newReviewSetup(t)
	var out bytes.Buffer
	if err := Run([]string{"games", "review"}, &out); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), "No finished game is waiting for a review.") {
		t.Errorf("output:\n%s", out.String())
	}
	// Only the games this account may fetch (game_files): hosted games, which a
	// runner fetches, and the games it recorded itself.
	for _, want := range []string{"finished = true", "seat2_label LIKE 'person:%'", "recorded_by = 'user_123'"} {
		if !strings.Contains(r.api.sql, want) {
			t.Errorf("searched %q: want %q in it", r.api.sql, want)
		}
	}
	if n := r.reviews(t); n != 0 {
		t.Errorf("%d reviews run", n)
	}
}

func TestReviewTwoGamesOneFailingUploadsTheOtherAndExits1(t *testing.T) {
	r := newReviewSetup(t, gameA, gameB)
	t.Setenv("FAKE_REVIEW_FAIL", gameA)
	var out bytes.Buffer
	err := Run([]string{"games", "review", "--max-budget-usd", "2"}, &out)
	if err == nil {
		t.Fatalf("want an error for the failed game; output:\n%s", out.String())
	}
	o := out.String()
	if !strings.Contains(o, gameA+": review failed: the reviewer returned no review (exit 1): Reached the budget") {
		t.Errorf("no failure line for %s:\n%s", gameA, o)
	}
	if !strings.Contains(o, gameB+": reviewed with 1 note and uploaded ($0.50)") {
		t.Errorf("no uploaded line for %s:\n%s", gameB, o)
	}
	if r.uploaded(gameA) != nil {
		t.Errorf("%s's review uploaded", gameA)
	}
	if r.uploaded(gameB) == nil {
		t.Errorf("%s's review not uploaded", gameB)
	}
	var g map[string]any
	r.s3.mu.Lock()
	_ = json.Unmarshal(r.s3.objects["/games/"+snapshot+"/"+gameB+"/game.json"], &g)
	r.s3.mu.Unlock()
	if g["reviewModel"] != "claude-fable-5-2" {
		t.Errorf("uploaded game.json's reviewModel = %v", g["reviewModel"])
	}
	if _, err := os.Stat(filepath.Join(r.state, "review", gameB)); !os.IsNotExist(err) {
		t.Errorf("%s's work folder kept after its upload", gameB)
	}
	if r.api.records != 1 {
		t.Errorf("%d games recorded, want 1", r.api.records)
	}
}

func TestReviewMadeButNotUploadedIsUploadedNextRunWithoutASecondReview(t *testing.T) {
	r := newReviewSetup(t, gameB)
	r.s3.failOnce["/games/"+snapshot+"/"+gameB+"/game.json"] = true
	var out bytes.Buffer
	if err := Run([]string{"games", "review"}, &out); err == nil {
		t.Fatalf("want an error while the review is not uploaded; output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), gameB+": reviewed, not uploaded (the next run uploads it)") {
		t.Errorf("first run:\n%s", out.String())
	}
	if r.uploaded(gameB) != nil || r.api.records != 0 {
		t.Error("recorded on the first run")
	}
	out.Reset()
	if err := Run([]string{"games", "review"}, &out); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), gameB+": uploaded the review an earlier run made") {
		t.Errorf("second run:\n%s", out.String())
	}
	if n := r.reviews(t); n != 1 {
		t.Errorf("%d reviews run, want 1", n)
	}
	if r.uploaded(gameB) == nil || r.api.records != 1 {
		t.Errorf("not uploaded on the second run (records %d)", r.api.records)
	}
}

func TestReviewStopsWhileAnotherRunHoldsTheLock(t *testing.T) {
	r := newReviewSetup(t, gameB)
	if err := os.MkdirAll(filepath.Join(r.state, "review"), 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := lockReview(r.state)
	if err != nil {
		t.Fatal(err)
	}
	defer held()
	var out bytes.Buffer
	err = Run([]string{"games", "review"}, &out)
	if err == nil || !strings.Contains(err.Error(), "another `timewalk games review` is running") {
		t.Fatalf("Run = %v; output:\n%s", err, out.String())
	}
	if len(r.api.calls) != 0 || r.reviews(t) != 0 {
		t.Errorf("a run under a held lock called %v and ran %d reviews", r.api.calls, r.reviews(t))
	}
}

func TestReviewFolderWritesTheReviewThereWithoutSignInOrUpload(t *testing.T) {
	r := newReviewSetup(t)
	t.Setenv(auth.EnvToken, "")
	dir := t.TempDir()
	r.s3.mu.Lock()
	game := r.s3.objects["/stored/"+gameA+"/game.json"]
	r.s3.mu.Unlock()
	if game == nil {
		b, _ := os.ReadFile(filepath.Join("..", "review", "testdata", "local.game.json"))
		game = b
	}
	if err := os.WriteFile(filepath.Join(dir, "game.json"), game, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run([]string{"games", "review", "--folder", dir, "--model", "claude-opus-5-5"}, &out); err != nil {
		t.Fatal(err, out.String())
	}
	md, err := os.ReadFile(filepath.Join(dir, "review.md"))
	if err != nil || !strings.Contains(string(md), "Written by claude-opus-5-5") {
		t.Errorf("review.md: %v %.80s", err, md)
	}
	if len(r.api.calls) != 0 {
		t.Errorf("--folder called the API: %v", r.api.calls)
	}
	if !strings.Contains(out.String(), "reviewed into "+dir+" ($0.50)") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestReviewHelpNeedsNoSignIn(t *testing.T) {
	useConfig(t, "http://127.0.0.1:1", "http://127.0.0.1:1")
	var out bytes.Buffer
	if err := Run([]string{"games", "review", "--help"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "timewalk games review [<id>...] [--folder <dir>]") {
		t.Errorf("help:\n%s", out.String())
	}
}
