package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoteLeavesItOnTheSessionsLiveGame(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.noteAnswer = `{"gameId":"20261128T1402Z-a91c","turn":4,"decision":"31","count":1}`
	useGamesAPI(t, api)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "cc-1")
	t.Setenv("AGENT_SESSION_ID", "")

	var out bytes.Buffer
	if err := Run([]string{"note", "Claude should have held Oath back a turn:", "I had no creatures"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got, want := out.String(), "Note kept on game 20261128T1402Z-a91c, turn 4, decision 31.\n"; got != want {
		t.Errorf("note printed %q, want %q", got, want)
	}
	got, _ := json.Marshal(api.note)
	if want := `{"text":"Claude should have held Oath back a turn: I had no creatures"}`; string(got) != want {
		t.Errorf("leave_note got %s, want %s", got, want)
	}
	if api.noteSession != "cc-1" {
		t.Errorf("Timewalk-Session = %q, want cc-1", api.noteSession)
	}
}

func TestNoteOnANamedGameAfterItEnded(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.noteAnswer = `{"gameId":"20261128T1402Z-a91c","turn":9,"decision":null,"count":2}`
	useGamesAPI(t, api)

	var out bytes.Buffer
	if err := Run([]string{"note", "--game", "20261128T1402Z-a91c", "it", "mulled", "badly"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got, want := out.String(), "Note kept on game 20261128T1402Z-a91c, turn 9.\n"; got != want {
		t.Errorf("note printed %q, want %q", got, want)
	}
	got, _ := json.Marshal(api.note)
	if want := `{"game":"20261128T1402Z-a91c","text":"it mulled badly"}`; string(got) != want {
		t.Errorf("leave_note got %s, want %s", got, want)
	}
}

func TestNoteSaysTheAPIsReason(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.noteError = "no live game for this session: name one with --game"
	useGamesAPI(t, api)
	err := Run([]string{"note", "hello"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "no live game for this session") {
		t.Errorf("err = %v, want the API's reason", err)
	}
}

func TestNoteWithNoTextIsRefusedLocally(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	useGamesAPI(t, api)
	for _, args := range [][]string{{"note"}, {"note", "  "}, {"note", "--game", "x"}, {"note", "--game"}} {
		err := Run(args, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "usage: timewalk note") {
			t.Errorf("%v: err = %v, want the usage", args, err)
		}
	}
	if len(api.calls) != 0 {
		t.Errorf("called the API: %v", api.calls)
	}
}

// The band's note count follows the note: the session's live file, when it
// is this game's, takes the API's count.
func TestNoteUpdatesTheLiveFilesNoteCount(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.noteAnswer = `{"gameId":"20261128T1402Z-a91c","turn":4,"decision":"31","count":3}`
	c := useConfig(t, "http://127.0.0.1:1", api.srv.URL)
	t.Setenv("TIMEWALK_TOKEN", fakeJWT())
	t.Setenv("CLAUDE_CODE_SESSION_ID", "cc-1")
	path := filepath.Join(c.Dir, "live", "cc-1.json")
	if err := writeLive(path, liveState{GameID: "20261128T1402Z-a91c", Turn: 4, Move: "you"}); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"note", "hi"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	got, err := readLive(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Notes != 3 || got.Turn != 4 || got.Move != "you" {
		t.Errorf("live = %+v, want notes 3 and the rest kept", got)
	}
}

func TestShowPrintsTheNotes(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.readGame = `{"game":{"game_id":"20261128T1402Z-a91c","snapshot":"extended-oath-trix"},"review":null,` +
		`"notes":[{"seat":2,"decisionId":"31","turn":4,"text":"held Oath too long","by":"user_123","at":"2026-11-28T14:20:00.000Z"},` +
		`{"seat":2,"decisionId":null,"turn":9,"text":"good game","by":"user_123","at":"2026-11-28T14:40:00.000Z"}],` +
		`"files":"games/extended-oath-trix/20261128T1402Z-a91c/"}`
	useGamesAPI(t, api)
	var out bytes.Buffer
	if err := Run([]string{"games", "show", "20261128T1402Z-a91c"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{
		"\nNotes\n",
		"  Turn 4, decision 31 (seat 2, user_123 at 2026-11-28T14:20:00.000Z): held Oath too long\n",
		"  Turn 9 (seat 2, user_123 at 2026-11-28T14:40:00.000Z): good game\n",
		"No review.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("show printed\n%s\nmissing %q", out.String(), want)
		}
	}
}

func TestFetchDownloadsEveryFileIntoTheFolder(t *testing.T) {
	var authSeen bool
	objects := map[string]string{"/g/game.json": `{"id":"20261128T1402Z-a91c"}`, "/g/match.log": "the log"}
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			authSeen = true
		}
		body, ok := objects[r.URL.Path]
		if r.Method != http.MethodGet || !ok || r.URL.Query().Get("X-Amz-Signature") == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s3.Close)
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.files = `{"gameId":"20261128T1402Z-a91c","snapshot":"extended-oath-trix","files":[` +
		`{"name":"game.json","url":"` + s3.URL + `/g/game.json?X-Amz-Signature=a"},` +
		`{"name":"match.log","url":"` + s3.URL + `/g/match.log?X-Amz-Signature=b"}]}`
	useGamesAPI(t, api)
	dir := filepath.Join(t.TempDir(), "scratch", "a91c")

	var out bytes.Buffer
	if err := Run([]string{"games", "fetch", "20261128T1402Z-a91c", dir}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for name, want := range map[string]string{"game.json": objects["/g/game.json"], "match.log": "the log"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q (%v), want %q", name, got, err, want)
		}
	}
	if authSeen {
		t.Error("the bearer token was sent to S3")
	}
	if !strings.Contains(out.String(), "Fetched 2 files of game 20261128T1402Z-a91c (extended-oath-trix) into "+dir) {
		t.Errorf("fetch printed %q", out.String())
	}
}

func TestFetchRefusesAFileNameOutsideTheFolder(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.files = `{"gameId":"g","snapshot":"s","files":[{"name":"../evil","url":"http://127.0.0.1:1/x"}]}`
	useGamesAPI(t, api)
	dir := t.TempDir()
	err := Run([]string{"games", "fetch", "g", dir}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "../evil") {
		t.Errorf("err = %v, want a refusal naming ../evil", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil")); err == nil {
		t.Error("wrote outside the folder")
	}
}
