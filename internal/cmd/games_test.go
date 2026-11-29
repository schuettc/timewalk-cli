package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/schuettc/timewalk-cli/internal/auth"
)

// fakeS3 takes presigned PUTs: every key's bytes, and a key in failOnce fails its first PUT.
type fakeS3 struct {
	mu       sync.Mutex
	objects  map[string][]byte
	failOnce map[string]bool
	authSeen bool
	srv      *httptest.Server
}

func newFakeS3(t *testing.T) *fakeS3 {
	s := &fakeS3{objects: map[string][]byte{}, failOnce: map[string]bool{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Method == http.MethodGet && r.URL.Query().Get("X-Amz-Signature") != "" {
			body, ok := s.objects[r.URL.Path]
			if !ok {
				http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", http.StatusNotFound)
				return
			}
			_, _ = w.Write(body)
			return
		}
		if r.Method != http.MethodPut || r.URL.Query().Get("X-Amz-Signature") == "" {
			http.Error(w, "not a presigned PUT", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Authorization") != "" {
			s.authSeen = true
		}
		if s.failOnce[r.URL.Path] {
			delete(s.failOnce, r.URL.Path)
			http.Error(w, "<Error><Code>InternalError</Code></Error>", http.StatusInternalServerError)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.objects[r.URL.Path] = body
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// fakeGamesAPI is a stateless MCP server with the games tools, shaped as
// timewalk-table's cloud/src/tools answer them (JSON text content).
type fakeGamesAPI struct {
	mu      sync.Mutex
	records int
	calls   []string
	// status, when set, refuses every request with it, as the Lambda does a
	// bad token (401) or a user on neither list (403).
	status   int
	writer   bool
	readGame string
	// keep is the last keep_suggestions call's arguments.
	keep map[string]any
	// note is the last leave_note call's arguments and Timewalk-Session
	// header; noteAnswer is its answer as text, noteError an error result.
	note        map[string]any
	noteSession string
	noteAnswer  string
	noteError   string
	// files is game_files's answer as text; gameFiles, when set, answers
	// for the game asked instead.
	files     string
	gameFiles func(game string) string
	// search, when set, is search_games's answer as text; sql is the last
	// statement it was asked.
	search string
	sql    string
	srv    *httptest.Server
}

func textResult(v any) *mcp.CallToolResult {
	text, ok := v.(string)
	if !ok {
		b, _ := json.Marshal(v)
		text = string(b)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func newFakeGamesAPI(t *testing.T, s3 *fakeS3) *fakeGamesAPI {
	f := &fakeGamesAPI{writer: true}
	type gameArgs struct {
		ID       string   `json:"id"`
		Snapshot string   `json:"snapshot"`
		Files    []string `json:"files,omitempty"`
	}
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		server := mcp.NewServer(&mcp.Implementation{Name: "timewalk", Version: "test"}, nil)
		note := func(name string) {
			f.mu.Lock()
			f.calls = append(f.calls, name)
			f.mu.Unlock()
		}
		mcp.AddTool(server, &mcp.Tool{Name: "search_games"}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			SQL string `json:"sql"`
		}) (*mcp.CallToolResult, any, error) {
			note("search_games")
			f.mu.Lock()
			f.sql = in.SQL
			f.mu.Unlock()
			if f.search != "" {
				return textResult(f.search), nil, nil
			}
			return textResult(map[string]any{
				"columns":      []string{"game_id", "winner"},
				"rows":         []map[string]any{{"game_id": "20261125T2244Z-55cd14", "winner": "Ada"}, {"game_id": "20261125T2303Z-b6ecbc", "winner": nil}},
				"rowCount":     2,
				"truncated":    false,
				"bytesScanned": 1536,
			}), nil, nil
		})
		mcp.AddTool(server, &mcp.Tool{Name: "read_game"}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			ID string `json:"id"`
		}) (*mcp.CallToolResult, any, error) {
			note("read_game")
			return textResult(f.readGame), nil, nil
		})
		if !f.writer {
			// The API registers writers' tools only for writers; the TypeScript SDK
			// (1.32, server/mcp.js) answers any other name with this error result.
			mcp.AddTool(server, &mcp.Tool{Name: "presign_game_upload"}, func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
				note("presign_game_upload")
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "MCP error -32602: Tool presign_game_upload not found"}}}, nil, nil
			})
			return server
		}
		mcp.AddTool(server, &mcp.Tool{Name: "presign_game_upload"}, func(_ context.Context, _ *mcp.CallToolRequest, in gameArgs) (*mcp.CallToolResult, any, error) {
			note("presign_game_upload")
			files := in.Files
			if len(files) == 0 {
				files = []string{"game.json", "review.json"}
			}
			folder := fmt.Sprintf("games/%s/%s/", in.Snapshot, in.ID)
			urls := map[string]string{}
			for _, name := range files {
				urls[name] = s3.srv.URL + "/" + folder + name + "?X-Amz-Signature=abc&X-Amz-Expires=900"
			}
			return textResult(map[string]any{"urls": urls, "expiresInSeconds": 900, "folder": folder}), nil, nil
		})
		mcp.AddTool(server, &mcp.Tool{Name: "keep_suggestions"}, func(_ context.Context, _ *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
			note("keep_suggestions")
			f.mu.Lock()
			f.keep = in
			f.mu.Unlock()
			return textResult(map[string]any{
				"id": in["id"], "kept": in["suggestions"], "keptBy": "user_runner",
				"approvedBy": in["approvedBy"], "keptAt": "2026-11-26T10:00:00.000Z",
			}), nil, nil
		})
		mcp.AddTool(server, &mcp.Tool{Name: "leave_note"}, func(_ context.Context, req *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
			note("leave_note")
			f.mu.Lock()
			f.note, f.noteSession = in, req.Extra.Header.Get("Timewalk-Session")
			f.mu.Unlock()
			if f.noteError != "" {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: f.noteError}}}, nil, nil
			}
			return textResult(f.noteAnswer), nil, nil
		})
		mcp.AddTool(server, &mcp.Tool{Name: "game_files"}, func(_ context.Context, _ *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
			note("game_files")
			if f.gameFiles != nil {
				game, _ := in["game"].(string)
				return textResult(f.gameFiles(game)), nil, nil
			}
			return textResult(f.files), nil, nil
		})
		mcp.AddTool(server, &mcp.Tool{Name: "record_game"}, func(_ context.Context, _ *mcp.CallToolRequest, in gameArgs) (*mcp.CallToolResult, any, error) {
			note("record_game")
			s3.mu.Lock()
			_, ok := s3.objects["/games/"+in.Snapshot+"/"+in.ID+"/game.json"]
			s3.mu.Unlock()
			if !ok {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "no game.json: upload it first"}}}, nil, nil
			}
			f.mu.Lock()
			f.records++
			f.mu.Unlock()
			return textResult(map[string]any{"id": in.ID, "snapshot": in.Snapshot, "rows": map[string]int{"games": 1, "decisions": 40, "events": 300, "reviews": 3}, "bytesScanned": 2048}), nil, nil
		})
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.status == http.StatusUnauthorized {
			http.Error(w, `{"error":"invalid token"}`, http.StatusUnauthorized)
			return
		}
		if f.status == http.StatusForbidden {
			http.Error(w, `{"error":"user_123 is not on the timewalk allowlist"}`, http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// fakeJWT is an unsigned token for user_123; the CLI only reads its claims.
func fakeJWT() string {
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(`{"alg":"none"}`)) + "." + enc.EncodeToString([]byte(`{"sub":"user_123"}`)) + ".sig"
}

func useGamesAPI(t *testing.T, api *fakeGamesAPI) {
	t.Helper()
	useConfig(t, "http://127.0.0.1:1", api.srv.URL)
	t.Setenv(auth.EnvToken, fakeJWT())
}

func gameFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "20261125T2244Z-55cd14")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.json", `{"id":"20261125T2244Z-55cd14","snapshot":"extended-oath-trix","turns":9}`)
	write("review.json", `{"summary":"Oath landed on turn 3.","turningPoints":[],"suggestions":[]}`)
	write("match.log", "the runner's log")
	write("transcript-seat1.jsonl", `{"turn":1}`)
	write(".DS_Store", "Finder's, not the game's")
	if err := os.Mkdir(filepath.Join(dir, "scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUploadPutsEveryFileThenRecords(t *testing.T) {
	s3 := newFakeS3(t)
	api := newFakeGamesAPI(t, s3)
	useGamesAPI(t, api)
	dir := gameFolder(t)

	var out bytes.Buffer
	if err := Run([]string{"games", "upload", dir}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, name := range []string{"game.json", "review.json", "match.log", "transcript-seat1.jsonl"} {
		want, _ := os.ReadFile(filepath.Join(dir, name))
		got, ok := s3.objects["/games/extended-oath-trix/20261125T2244Z-55cd14/"+name]
		if !ok || !bytes.Equal(got, want) {
			t.Errorf("%s in S3 = %q, want %q", name, got, want)
		}
	}
	if _, ok := s3.objects["/games/extended-oath-trix/20261125T2244Z-55cd14/.DS_Store"]; ok {
		t.Error("a dotfile was uploaded; the server refuses dotfile names")
	}
	if s3.authSeen {
		t.Error("the bearer token was sent to S3")
	}
	if got := strings.Join(api.calls, ","); got != "presign_game_upload,record_game" {
		t.Errorf("calls = %s", got)
	}
	if !strings.Contains(out.String(), "20261125T2244Z-55cd14") {
		t.Errorf("upload printed %q", out.String())
	}
}

func TestUploadThatFailsPartwayRecordsOnceWhenRepeated(t *testing.T) {
	s3 := newFakeS3(t)
	s3.failOnce["/games/extended-oath-trix/20261125T2244Z-55cd14/review.json"] = true
	api := newFakeGamesAPI(t, s3)
	useGamesAPI(t, api)
	dir := gameFolder(t)

	if err := Run([]string{"games", "upload", dir}, &bytes.Buffer{}); err == nil {
		t.Fatal("upload succeeded with a failing PUT")
	}
	if api.records != 0 {
		t.Fatalf("recorded %d times after a failed PUT", api.records)
	}
	var out bytes.Buffer
	if err := Run([]string{"games", "upload", dir}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if api.records != 1 {
		t.Errorf("recorded %d times, want 1", api.records)
	}
}

func TestRefusalSaysWhoAndWhat(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		writer bool
		args   []string
		want   []string
	}{
		{"401", http.StatusUnauthorized, true, []string{"games", "search", "select 1"}, []string{"Signed in as user_123", "search_games", "401", "invalid token"}},
		{"403", http.StatusForbidden, true, []string{"games", "search", "select 1"}, []string{"Signed in as user_123", "search_games", "403", "not on the timewalk allowlist"}},
		{"reader uploads", 0, false, []string{"games", "upload", ""}, []string{"Signed in as user_123", "presign_game_upload", "writers"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s3 := newFakeS3(t)
			api := newFakeGamesAPI(t, s3)
			api.status, api.writer = tc.status, tc.writer
			useGamesAPI(t, api)
			if tc.args[1] == "upload" {
				tc.args[2] = gameFolder(t)
			}
			var out bytes.Buffer
			err := Run(tc.args, &out)
			if err == nil {
				t.Fatalf("refused call succeeded:\n%s", out.String())
			}
			all := out.String() + err.Error()
			for _, w := range tc.want {
				if !strings.Contains(all, w) {
					t.Errorf("printed %q, missing %q", all, w)
				}
			}
		})
	}
}

func TestSearchPrintsRowsAndBytesScanned(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	useGamesAPI(t, api)
	var out bytes.Buffer
	if err := Run([]string{"games", "search", "select game_id, winner from games"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	lines := strings.Split(out.String(), "\n")
	if len(lines) < 4 || !strings.Contains(lines[0], "game_id") || !strings.Contains(lines[0], "winner") {
		t.Fatalf("search printed:\n%s", out.String())
	}
	for _, want := range []string{"20261125T2244Z-55cd14  Ada", "20261125T2303Z-b6ecbc  NULL", "2 rows", "1536 bytes"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("search printed:\n%s\nmissing %q", out.String(), want)
		}
	}
}

func TestShowJSONPassesTheToolsJSONThrough(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	// Key order, spacing and a big number a float would round: all kept.
	api.readGame = `{"game":{"game_id":"20261125T2244Z-55cd14","seed":"9007199254740993"},  "review":{"summary":"s","n":9007199254740993},"files":"games/extended-oath-trix/20261125T2244Z-55cd14/"}`
	useGamesAPI(t, api)
	var out bytes.Buffer
	if err := Run([]string{"games", "show", "20261125T2244Z-55cd14", "--json"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := strings.TrimSuffix(out.String(), "\n"); got != api.readGame {
		t.Errorf("show --json printed\n%s\nwant\n%s", got, api.readGame)
	}
}

func TestKeepSendsByAsTheApprover(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	useGamesAPI(t, api)
	var out bytes.Buffer
	if err := Run([]string{"games", "keep", "20261125T2244Z-55cd14", "1,3", "--by", "schuettc"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	got, _ := json.Marshal(api.keep)
	if want := `{"approvedBy":"schuettc","id":"20261125T2244Z-55cd14","suggestions":[1,3]}`; string(got) != want {
		t.Errorf("keep_suggestions got %s, want %s", got, want)
	}
	for _, want := range []string{"Kept suggestion 1, 3 of 20261125T2244Z-55cd14", "approved by schuettc", "kept by user_runner"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("keep printed %q, missing %q", out.String(), want)
		}
	}
	if strings.Contains(out.String(), "records who kept them") {
		t.Errorf("keep still prints the kept_by note: %q", out.String())
	}
}

func TestKeepWithoutByIsRefusedLocally(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	useGamesAPI(t, api)
	for _, args := range [][]string{
		{"games", "keep", "20261125T2244Z-55cd14", "1"},
		{"games", "keep", "20261125T2244Z-55cd14", "1", "--by", ""},
	} {
		err := Run(args, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "--by <login>") {
			t.Errorf("%v: err = %v, want the usage naming --by", args, err)
		}
	}
	if len(api.calls) != 0 {
		t.Errorf("keep without --by called the API: %v", api.calls)
	}
}

func TestShowPrintsWhoApprovedBesideWhoKept(t *testing.T) {
	api := newFakeGamesAPI(t, newFakeS3(t))
	api.readGame = `{"game":{"game_id":"20261125T2244Z-55cd14","snapshot":"extended-oath-trix"},` +
		`"review":{"summary":"s","turningPoints":[],"suggestions":[` +
		`{"deck":"sligh","section":"Mulligans","kind":"mistake","whatHappened":"w1","proposedWording":"p1"},` +
		`{"deck":"sligh","section":"Combat","kind":"mistake","whatHappened":"w2","proposedWording":"p2"},` +
		`{"deck":"oath","section":"Oath","kind":"playbook-silent","whatHappened":"w3","proposedWording":"p3"}]},` +
		`"kept":[{"suggestion":1,"keptBy":"user_runner","approvedBy":"schuettc","keptAt":"2026-11-26T10:00:00.000Z"},` +
		`{"suggestion":3,"keptBy":"user_old","approvedBy":null,"keptAt":"2026-11-25T09:00:00.000Z"}],` +
		`"files":"games/extended-oath-trix/20261125T2244Z-55cd14/"}`
	useGamesAPI(t, api)
	var out bytes.Buffer
	if err := Run([]string{"games", "show", "20261125T2244Z-55cd14"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"Kept: approved by schuettc, kept by user_runner at 2026-11-26T10:00:00.000Z",
		"Kept: approved by -, kept by user_old at 2026-11-25T09:00:00.000Z",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("show printed\n%s\nmissing %q", got, want)
		}
	}
	if strings.Count(got, "Kept:") != 2 {
		t.Errorf("show marked %d suggestions kept, want 2:\n%s", strings.Count(got, "Kept:"), got)
	}
	// Suggestion 2 isn't kept: its block has no Kept line before suggestion 3's.
	two := got[strings.Index(got, "  2. "):strings.Index(got, "  3. ")]
	if strings.Contains(two, "Kept:") {
		t.Errorf("suggestion 2 shows as kept:\n%s", two)
	}
}
