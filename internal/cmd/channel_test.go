package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/auth"
	"github.com/schuettc/timewalk-cli/internal/session"
)

type channelHarness struct {
	in    *io.PipeWriter
	lines chan map[string]any
	done  chan error
}

func startChannel(t *testing.T, w func(emit func(watchLine)) *watcher) *channelHarness {
	t.Helper()
	return startServer(t, func(in io.Reader, out io.Writer) *channelServer {
		return &channelServer{in: in, out: out, watcher: w, logf: func(string, ...any) {}}
	})
}

func startServer(t *testing.T, server func(io.Reader, io.Writer) *channelServer) *channelHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	h := &channelHarness{in: inW, lines: make(chan map[string]any, 16), done: make(chan error, 1)}
	s := server(inR, outW)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); inW.Close() })
	go func() { h.done <- s.serve(ctx); outW.Close() }()
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Errorf("channel wrote %q: %v", sc.Text(), err)
				continue
			}
			h.lines <- m
		}
	}()
	return h
}

func (h *channelHarness) send(t *testing.T, msg string) {
	t.Helper()
	if _, err := io.WriteString(h.in, msg+"\n"); err != nil {
		t.Fatal(err)
	}
}

func (h *channelHarness) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-h.lines:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("channel wrote nothing")
		return nil
	}
}

func TestChannelHandshakeDeclaresTheChannelCapability(t *testing.T) {
	h := startChannel(t, func(emit func(watchLine)) *watcher {
		return newHarness(func(context.Context) (api.GameAccess, error) { return api.GameAccess{}, api.ErrNoLiveGame }, never, time.Now()).w
	})
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"channels.tools","version":"0.1.0"}}}`)
	m := h.next(t)
	if m["id"] != float64(1) || m["jsonrpc"] != "2.0" {
		t.Fatalf("answer = %v", m)
	}
	res, _ := m["result"].(map[string]any)
	caps, _ := res["capabilities"].(map[string]any)
	exp, _ := caps["experimental"].(map[string]any)
	if _, ok := exp["claude/channel"]; !ok {
		t.Errorf("capabilities = %v, want experimental[\"claude/channel\"]", caps)
	}
	if _, ok := caps["tools"]; !ok {
		t.Errorf("capabilities = %v, want tools: the channel carries the game's tools", caps)
	}
	if !strings.Contains(res["instructions"].(string), "next_decision") {
		t.Errorf("instructions = %q", res["instructions"])
	}
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if m = h.next(t); m["id"] != float64(2) {
		t.Errorf("ping = %v", m)
	}
	h.in.Close()
	if err := <-h.done; err != nil {
		t.Errorf("serve on EOF: %v", err)
	}
}

func TestChannelPushesWatchsPrompts(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := startChannel(t, func(emit func(watchLine)) *watcher {
		w := newHarness(func(context.Context) (api.GameAccess, error) {
			return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
		}, never, now).w
		w.emit = emit
		return w
	})
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`)
	h.next(t)
	c := seat.next(t)
	c.send(t, event(3, "MAIN1", 7, false, ""))
	m := h.next(t)
	params, _ := m["params"].(map[string]any)
	want := "timewalk: your move in game " + testGame + " (turn 3, MAIN1). Call next_decision for game " + testGame + ", then choose."
	if m["method"] != "notifications/claude/channel" || params["content"] != want {
		t.Fatalf("push = %v", m)
	}
	if meta, _ := params["meta"].(map[string]any); meta["game_id"] != testGame {
		t.Errorf("meta = %v", params["meta"])
	}
	c.send(t, event(9, "CLEANUP", -1, true, "Claude"))
	m = h.next(t)
	if params, _ := m["params"].(map[string]any); params["content"] != "timewalk: game "+testGame+" ended. Claude won. Suggest /timewalk note (or !timewalk note in pi) for anything Claude got wrong." {
		t.Errorf("push = %v", m)
	}
}

// gameAPI is the timewalk API: its MCP endpoint at /mcp, offering
// next_decision (answering the Timewalk-Session header and arguments it got)
// and keep_suggestions (which, once called, the API stops offering, and
// answers as the TypeScript SDK does for a tool it doesn't offer), and /games/live/access, answering no live game.
type gameAPI struct {
	url    string
	lists  chan struct{}
	asked  chan string
	mu     sync.Mutex
	noKeep bool
}

func newGameAPI(t *testing.T) *gameAPI {
	t.Helper()
	g := &gameAPI{lists: make(chan struct{}, 16), asked: make(chan string, 16)}
	server := func() *mcp.Server {
		s := mcp.NewServer(&mcp.Implementation{Name: "timewalk", Version: "test"}, nil)
		mcp.AddTool(s, &mcp.Tool{Name: "next_decision", Description: "Your next decision."}, func(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
			text, _ := json.Marshal(map[string]any{"session": req.Extra.Header.Get("Timewalk-Session"), "args": args})
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil, nil
		})
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.noKeep {
			mcp.AddTool(s, &mcp.Tool{Name: "keep_suggestions"}, func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
				g.mu.Lock()
				g.noKeep = true // the caller lost the writers list since its tools were listed
				g.mu.Unlock()
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "MCP error -32602: Tool keep_suggestions not found"}}}, nil, nil
			})
		}
		return s
	}
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server() }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/games/live/access":
			g.asked <- r.URL.Query().Get("session")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no live game"}`))
		case "/mcp":
			if r.Header.Get("Authorization") != "Bearer tok" {
				http.Error(w, `{"error":"sign in"}`, http.StatusUnauthorized)
				return
			}
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"tools/list"`) {
				g.lists <- struct{}{}
			}
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			h.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	g.url = srv.URL
	useConfig(t, "http://127.0.0.1:1", srv.URL+"/mcp")
	t.Setenv(auth.EnvToken, "tok")
	return g
}

// startSession runs the channel `timewalk channel` makes for the session.
func startSession(t *testing.T, s session.Session) *channelHarness {
	t.Helper()
	return startServer(t, func(in io.Reader, out io.Writer) *channelServer {
		return newChannelServer(in, out, s, func(string, ...any) {})
	})
}

func (h *channelHarness) initialize(t *testing.T) {
	t.Helper()
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`)
	h.next(t)
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
}

func toolNames(t *testing.T, m map[string]any) string {
	t.Helper()
	res, _ := m["result"].(map[string]any)
	tools, ok := res["tools"].([]any)
	if !ok {
		t.Fatalf("tools/list = %v", m)
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	return strings.Join(names, ",")
}

func TestChannelListsTheAPIsToolsAndPassesACallThroughWithTheSession(t *testing.T) {
	g := newGameAPI(t)
	h := startSession(t, session.Session{ID: "pi-1"})
	h.initialize(t)
	if got := <-g.asked; got != "pi-1" {
		t.Errorf("watcher asked for session %q, want pi-1", got)
	}

	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	m := h.next(t)
	if m["id"] != float64(2) || toolNames(t, m) != "keep_suggestions,next_decision" {
		t.Fatalf("tools/list = %v", m)
	}
	h.send(t, `{"jsonrpc":"2.0","id":3,"method":"tools/list","params":{}}`)
	if m = h.next(t); toolNames(t, m) != "keep_suggestions,next_decision" {
		t.Fatalf("tools/list again = %v", m)
	}
	if n := len(g.lists); n != 1 {
		t.Errorf("fetched the API's tools %d times, want once", n)
	}

	h.send(t, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"next_decision","arguments":{"game":"`+testGame+`"}}}`)
	m = h.next(t)
	res, _ := m["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if m["id"] != float64(4) || res["isError"] == true || len(content) != 1 {
		t.Fatalf("tools/call = %v", m)
	}
	want := `{"args":{"game":"` + testGame + `"},"session":"pi-1"}`
	if c := content[0].(map[string]any); c["type"] != "text" || c["text"] != want {
		t.Errorf("content = %v, want text %s", c, want)
	}
}

func TestChannelFetchesTheToolsAgainAfterANotOfferedRefusal(t *testing.T) {
	newGameAPI(t)
	h := startSession(t, session.Session{ID: "pi-1"})
	h.initialize(t)
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	h.next(t)

	h.send(t, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"keep_suggestions","arguments":{}}}`)
	var answer, changed map[string]any
	for answer == nil || changed == nil {
		m := h.next(t)
		if m["method"] == "notifications/tools/list_changed" {
			changed = m
		} else {
			answer = m
		}
	}
	res, _ := answer["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if res["isError"] != true || len(content) != 1 || !strings.Contains(content[0].(map[string]any)["text"].(string), "Tool keep_suggestions not found") {
		t.Fatalf("tools/call = %v, want the API's error result unchanged", answer)
	}
	h.send(t, `{"jsonrpc":"2.0","id":4,"method":"tools/list","params":{}}`)
	if m := h.next(t); toolNames(t, m) != "next_decision" {
		t.Errorf("tools/list after the refusal = %v, want the API's tools fetched again", m)
	}
}

func TestChannelUnderClaudeCodeServesToolsAndStartsNoWatcher(t *testing.T) {
	g := newGameAPI(t)
	h := startSession(t, session.Session{ID: "cc-1", Claude: true})
	h.initialize(t)
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	if m := h.next(t); toolNames(t, m) != "keep_suggestions,next_decision" {
		t.Fatalf("tools/list = %v", m)
	}
	select {
	case s := <-g.asked:
		t.Errorf("a watcher asked for session %q's game: under Claude Code the plugin's mod runs timewalk watch", s)
	case <-time.After(300 * time.Millisecond):
	}
}
