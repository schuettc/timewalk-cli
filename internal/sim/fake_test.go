package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeAPI is the timewalk API's sim routes, its seasons and its end_game
// tool, in memory. A game reads playing until over is called (or end_game
// ends it unfinished); over also writes ./over into the game's folder under
// gamesDir, which the fake claude waits for.
type fakeAPI struct {
	t        *testing.T
	srv      *httptest.Server
	gamesDir string

	mu sync.Mutex
	// starts is every POST /sim/games body, in order.
	starts []map[string]any
	// startStatus, when set, answers POST /sim/games with it and startError.
	startStatus int
	startError  string
	// games is each game's state: its body for GET /sim/games/{id}.
	games map[string]map[string]any
	// ended is the Timewalk-Session of each end_game call.
	ended []string
	// overAfter, when set, makes a game read over (finished, that seat the
	// winner) on its nth GET.
	overAfter int
	winner    int
	gets      map[string]int
	// seasons is GET /seasons's answer.
	seasons string
	// searches is every search_games statement; searchAnswer its answer.
	searches     []string
	searchAnswer string
	n            int
}

func newFakeAPI(t *testing.T, gamesDir string) *fakeAPI {
	f := &fakeAPI{t: t, gamesDir: gamesDir, games: map[string]map[string]any{}, gets: map[string]int{}, winner: 2,
		seasons:      `{"seasons":[{"snapshot":"extended-oath-trix","name":null,"title":"t","format":"extended","site":"s","reference":"r","tagline":null,"start":"2001-10-01","decks":[{"slug":"oath","title":"Oath"},{"slug":"trix","title":"Trix"},{"slug":"sligh","title":"Sligh"}]}]}`,
		searchAnswer: `{"columns":[],"rows":[],"rowCount":0,"truncated":false,"bytesScanned":0}`,
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "timewalk", Version: "test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "end_game"}, func(_ context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.ended = append(f.ended, req.Extra.Header.Get("Timewalk-Session"))
		for id, g := range f.games {
			if g["state"] != "over" {
				f.overLocked(id, false, 0)
			}
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Game ended."}}}, nil, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "search_games"}, func(_ context.Context, _ *mcp.CallToolRequest, in struct {
		SQL string `json:"sql"`
	}) (*mcp.CallToolResult, any, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.searches = append(f.searches, in.SQL)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: f.searchAnswer}}}, nil, nil
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/seasons" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(f.seasons))
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, `{"error":"sign in"}`, http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/mcp" {
			mcpHandler.ServeHTTP(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/sim/games":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.starts = append(f.starts, body)
			if f.startStatus != 0 {
				w.WriteHeader(f.startStatus)
				fmt.Fprintf(w, `{"error":%q}`, f.startError)
				return
			}
			f.n++
			id := fmt.Sprintf("20261208T1000Z-%06d", f.n)
			f.games[id] = map[string]any{"gameId": id, "state": "starting", "finished": nil, "winner": nil}
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"gameId":%q}`, id)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/sim/games/"):
			id := strings.TrimPrefix(r.URL.Path, "/sim/games/")
			g, ok := f.games[id]
			if !ok {
				w.WriteHeader(404)
				fmt.Fprintf(w, `{"error":"no sim game %s"}`, id)
				return
			}
			f.gets[id]++
			if g["state"] == "starting" {
				g["state"] = "playing"
			}
			if f.overAfter > 0 && f.gets[id] >= f.overAfter && g["state"] != "over" {
				f.overLocked(id, true, f.winner)
			}
			_ = json.NewEncoder(w).Encode(g)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/seasons/"):
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/seasons/"), "/")
			fmt.Fprintf(w, `{"season":{"snapshot":%q,"name":null,"title":"t","format":"f","site":"s","reference":"r","tagline":null,"start":"s"},"slug":%q,"title":"T","role":null,"source":null,"decklist":null,"prose":null,"playbook":"# %s playbook","you":{"handle":null,"waiting":null,"writer":true}}`, parts[0], parts[1], parts[1])
		default:
			http.Error(w, "no route "+r.Method+" "+r.URL.Path, http.StatusTeapot)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// over marks game id over, finished with winner or not, and writes ./over in its folder.
func (f *fakeAPI) over(id string, finished bool, winner int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.overLocked(id, finished, winner)
}

func (f *fakeAPI) overLocked(id string, finished bool, winner int) {
	g := f.games[id]
	g["state"] = "over"
	g["finished"] = finished
	if finished && winner != 0 {
		g["winner"] = winner
	}
	_ = os.MkdirAll(filepath.Join(f.gamesDir, id), 0o755)
	_ = os.WriteFile(filepath.Join(f.gamesDir, id, "over"), nil, 0o644)
}

func (f *fakeAPI) remote() Remote {
	return Remote{URL: f.srv.URL, Token: func(context.Context) (string, error) { return "tok", nil }}
}

// fakeClaude is the fake seat claude, with its records in out.
func fakeClaude(t *testing.T) (bin, out string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bin, err := filepath.Abs(filepath.Join("testdata", "fake-claude"))
	if err != nil {
		t.Fatal(err)
	}
	out = t.TempDir()
	t.Setenv("FAKE_OUT", out)
	return bin, out
}
