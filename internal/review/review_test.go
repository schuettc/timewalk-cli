package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The golden files in testdata were made by timewalk-table's TypeScript
// reviewer (mcp/src/review.ts) from the same inputs: the Go port must give the
// same prompt, review.md and --json-schema argument byte for byte.

func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func record(t *testing.T, name string) *Game {
	t.Helper()
	r, err := ParseRecord(golden(t, name+".game.json"))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func notes(t *testing.T, name string) []Note {
	t.Helper()
	var ns []Note
	if err := json.Unmarshal(golden(t, name+".notes.json"), &ns); err != nil {
		t.Fatal(err)
	}
	return ns
}

func TestPromptIsTheTypeScriptsPrompt(t *testing.T) {
	cases := []struct{ game, notes, want string }{
		{"local", "local", "local.prompt.txt"},
		{"hosted", "hosted", "hosted.prompt.txt"},
		{"hosted", "local", "hosted-no-notes.prompt.txt"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			got, err := Prompt(record(t, c.game), notes(t, c.notes))
			if err != nil {
				t.Fatal(err)
			}
			if want := string(golden(t, c.want)); got != want {
				t.Errorf("prompt differs from %s:\n%s", c.want, firstDiff(got, want))
			}
		})
	}
}

func TestMarkdownIsTheTypeScriptsReviewMd(t *testing.T) {
	for _, name := range []string{"local", "hosted"} {
		t.Run(name, func(t *testing.T) {
			rv, err := Check(golden(t, name+".review.json"))
			if err != nil {
				t.Fatal(err)
			}
			got := Markdown(record(t, name), rv, "claude-fable-5-2", notes(t, name))
			if want := string(golden(t, name+".review.md")); got != want {
				t.Errorf("review.md differs:\n%s", firstDiff(got, want))
			}
		})
	}
}

func TestJSONSchemaArgIsTheSchemaWithoutItsDraft(t *testing.T) {
	got, err := JSONSchemaArg()
	if err != nil {
		t.Fatal(err)
	}
	if want := golden(t, "json-schema.arg"); !bytes.Equal(got, want) {
		t.Errorf("--json-schema differs:\n%s", firstDiff(string(got), string(want)))
	}
}

func TestCheckRefusesAReviewThatDoesNotFitCitingTheField(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal(golden(t, "local.review.json"), &v); err != nil {
		t.Fatal(err)
	}
	v["suggestions"].([]any)[0].(map[string]any)["decisions"] = []any{"decision 12"}
	bad, _ := json.Marshal(v)
	_, err := Check(bad)
	if err == nil || !strings.Contains(err.Error(), "/suggestions/0/decisions/0") {
		t.Fatalf("Check = %v, want an error naming /suggestions/0/decisions/0", err)
	}
}

func fakeClaude(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	p, err := filepath.Abs(filepath.Join("..", "..", "test", "fake", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// gameDir is a game's folder holding the golden game.json as game.json.
func gameDir(t *testing.T, name string) (string, []byte) {
	t.Helper()
	dir := t.TempDir()
	data := golden(t, name+".game.json")
	if err := os.WriteFile(filepath.Join(dir, "game.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, data
}

func TestRunWritesTheReviewAndSetsReviewModelKeepingTheRestOfGameJSON(t *testing.T) {
	claude := fakeClaude(t)
	dir, before := gameDir(t, "hosted")
	t.Setenv("FAKE_REVIEW", filepath.Join(mustAbs(t, "testdata"), "hosted.review.json"))
	t.Setenv("FAKE_PROMPT_OUT", filepath.Join(dir, "prompt.txt"))
	t.Setenv("FAKE_ARGS_OUT", filepath.Join(dir, "args.txt"))
	budget := 2.5
	var logged []string
	res, err := Run(context.Background(), Options{
		Dir: dir, ClaudeBin: claude, Model: "claude-fable-5-2", MaxBudgetUSD: &budget,
		Notes: notes(t, "hosted"), Log: func(l string) { logged = append(logged, l) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.CostUSD == nil || *res.CostUSD != 0.5 {
		t.Errorf("cost = %v, want 0.5", res.CostUSD)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got, want := read("review.json"), string(golden(t, "hosted.review.json")); got != want {
		t.Errorf("review.json:\n%s", firstDiff(got, want))
	}
	if got, want := read("review.md"), string(golden(t, "hosted.review.md")); got != want {
		t.Errorf("review.md:\n%s", firstDiff(got, want))
	}
	if got, want := read("prompt.txt"), string(golden(t, "hosted.prompt.txt")); got != want {
		t.Errorf("the prompt on stdin:\n%s", firstDiff(got, want))
	}
	if !strings.Contains(read("review-result.json"), `"structured_output"`) {
		t.Error("review-result.json does not hold claude's answer")
	}
	if _, err := os.Stat(filepath.Join(dir, "claude-review.err")); err != nil {
		t.Error("claude-review.err not written:", err)
	}
	want := string(before[:len(before)-1]) + `,"reviewModel":"claude-fable-5-2"}`
	if got := read("game.json"); got != want {
		t.Errorf("game.json:\n%s", firstDiff(got, want))
	}
	args := strings.Split(strings.TrimSuffix(read("args.txt"), "\n"), "\n")
	schema, _ := JSONSchemaArg()
	wantArgs := []string{"-p", "--output-format", "json", "--json-schema", string(schema), "--model", "claude-fable-5-2", "--tools", "", "--strict-mcp-config", "--max-budget-usd", "2.5"}
	if strings.Join(args, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Errorf("claude's arguments = %q\nwant %q", args, wantArgs)
	}
	if strings.Join(logged, "|") != "reviewing with claude-fable-5-2|review written ($0.50)" {
		t.Errorf("logged %q", logged)
	}
}

// review.json is what marks a folder reviewed (games review uploads a folder that
// has one without a second review), so it is written only once review.md and
// game.json's reviewModel are in place.
func TestRunWritesNoReviewJSONWhenGameJSONCannotBeUpdated(t *testing.T) {
	claude := fakeClaude(t)
	dir, _ := gameDir(t, "hosted")
	t.Setenv("FAKE_REVIEW", filepath.Join(mustAbs(t, "testdata"), "hosted.review.json"))
	// game.json.tmp as a folder makes the update of game.json fail
	if err := os.Mkdir(filepath.Join(dir, "game.json.tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), Options{Dir: dir, ClaudeBin: claude, Model: "claude-fable-5-2", Notes: notes(t, "hosted"), Log: func(string) {}})
	if err == nil {
		t.Fatal("Run succeeded with game.json not updated")
	}
	if _, err := os.Stat(filepath.Join(dir, "review.json")); !os.IsNotExist(err) {
		t.Errorf("review.json written though game.json was not updated (stat err %v)", err)
	}
}

func TestSetReviewModelReplacesTheValueInPlace(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"id":"x","reviewModel":null,"turns":3}`, `{"id":"x","reviewModel":"m","turns":3}`},
		{"{\n \"id\": \"x\",\n \"reviewModel\": \"old\"\n}", "{\n \"id\": \"x\",\n \"reviewModel\": \"m\"\n}"},
		{`{"id":"x","seats":[{"reviewModel":1}]}`, `{"id":"x","seats":[{"reviewModel":1}],"reviewModel":"m"}`},
		{`{}`, `{"reviewModel":"m"}`},
	}
	for _, c := range cases {
		got, err := setReviewModel([]byte(c.in), "m")
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("setReviewModel(%s) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestRunGivesAnUnfinishedGameNoReview(t *testing.T) {
	dir := t.TempDir()
	var g map[string]any
	if err := json.Unmarshal(golden(t, "local.game.json"), &g); err != nil {
		t.Fatal(err)
	}
	g["finished"], g["winner"] = false, nil
	g["unfinished"] = map[string]any{"why": "seat 2's Claude stopped", "seat": 2, "error": "usage limit"}
	data, _ := json.Marshal(g)
	if err := os.WriteFile(filepath.Join(dir, "game.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), Options{Dir: dir, ClaudeBin: "/nonexistent/claude", Model: "m", Log: func(string) {}})
	if !errors.Is(err, ErrUnfinished) {
		t.Fatalf("Run = %v, want ErrUnfinished", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("an unfinished game's folder holds %d files, want game.json alone", len(entries))
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "game.json")); !bytes.Equal(after, data) {
		t.Error("game.json changed")
	}
}

func TestRunFailsWhenTheReviewerGivesNoStructuredOutput(t *testing.T) {
	claude := fakeClaude(t)
	dir, before := gameDir(t, "local")
	t.Setenv("FAKE_REVIEW_NONE", "1")
	_, err := Run(context.Background(), Options{Dir: dir, ClaudeBin: claude, Model: "m", Log: func(string) {}})
	if err == nil || err.Error() != "the reviewer returned no review (exit 1): Reached the budget" {
		t.Fatalf("Run = %v", err)
	}
	assertNoReview(t, dir, before)
}

func TestRunStopsAReviewerThatNeverAnswersAtItsTimeout(t *testing.T) {
	claude := fakeClaude(t)
	dir, before := gameDir(t, "local")
	pids := t.TempDir()
	t.Setenv("FAKE_REVIEW_HANG", "1")
	t.Setenv("FAKE_CLAUDE_PID_DIR", pids)
	start := time.Now()
	_, err := Run(context.Background(), Options{Dir: dir, ClaudeBin: claude, Model: "m", Log: func(string) {}, Timeout: time.Second, KillAfter: time.Second})
	if err == nil || err.Error() != "the reviewer took longer than 1 s: stopped it, no review" {
		t.Fatalf("Run = %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s to stop it", took)
	}
	b, err := os.ReadFile(filepath.Join(pids, "review.pid"))
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Sscan(strings.TrimSpace(string(b)), &pid); err != nil {
		t.Fatal(err)
	}
	if p, err := os.FindProcess(pid); err == nil && p.Signal(syscall.Signal(0)) == nil {
		t.Errorf("the reviewer %d still runs", pid)
	}
	assertNoReview(t, dir, before)
	if _, err := os.Stat(filepath.Join(dir, "review-result.json")); err == nil {
		t.Error("review-result.json written for a reviewer that was stopped")
	}
}

func assertNoReview(t *testing.T, dir string, before []byte) {
	t.Helper()
	for _, f := range []string{"review.json", "review.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s written", f)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "game.json")); !bytes.Equal(after, before) {
		t.Error("game.json changed")
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// firstDiff shows where two texts first part.
func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	lo := max(0, i-80)
	return "at byte " + strconv.Itoa(i) + "\n got: …" + clip(got, lo, i+80) + "\nwant: …" + clip(want, lo, i+80)
}

func clip(s string, lo, hi int) string {
	return s[min(lo, len(s)):min(hi, len(s))]
}
