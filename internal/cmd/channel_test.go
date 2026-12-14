package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
		w.wake = woken()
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

func newGameAPI(t *testing.T, extraEchoTools ...string) *gameAPI {
	t.Helper()
	g := &gameAPI{lists: make(chan struct{}, 16), asked: make(chan string, 16)}
	server := func() *mcp.Server {
		s := mcp.NewServer(&mcp.Implementation{Name: "timewalk", Version: "test"}, nil)
		echo := func(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
			text, _ := json.Marshal(map[string]any{"session": req.Extra.Header.Get("Timewalk-Session"), "args": args})
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil, nil
		}
		mcp.AddTool(s, &mcp.Tool{Name: "next_decision", Description: "Your next decision."}, echo)
		for _, name := range extraEchoTools {
			mcp.AddTool(s, &mcp.Tool{Name: name}, echo)
		}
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
	select {
	case s := <-g.asked:
		t.Errorf("the watcher asked for session %q's game before any call", s)
	case <-time.After(200 * time.Millisecond):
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
	select {
	case got := <-g.asked:
		if got != "pi-1" {
			t.Errorf("watcher asked for session %q, want pi-1", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the successful call did not send the watcher to ask for its game")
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

// callResult sends one tools/call and answers its result, skipping the
// notifications the channel writes meanwhile.
func (h *channelHarness) call(t *testing.T, id int, params string) map[string]any {
	t.Helper()
	h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`, id, params))
	for {
		m := h.next(t)
		if m["id"] == float64(id) {
			res, _ := m["result"].(map[string]any)
			return res
		}
	}
}

func TestChannelSignalsItsWatcherAfterASuccessfulCallOnly(t *testing.T) {
	newGameAPI(t)
	var c *channelServer
	h := startServer(t, func(in io.Reader, out io.Writer) *channelServer {
		c = newChannelServer(in, out, session.Session{ID: "pi-1"}, func(string, ...any) {})
		c.watcher = nil // the test reads the watcher's signals itself
		return c
	})
	h.initialize(t)
	if c.wake == nil {
		t.Fatal("a pi channel has no signals for its watcher")
	}

	if res := h.call(t, 2, `{"name":"keep_suggestions","arguments":{}}`); res["isError"] != true {
		t.Fatalf("keep_suggestions = %v, want the API's refusal", res)
	}
	select {
	case <-c.wake:
		t.Fatal("a refused call signalled the watcher")
	default:
	}

	if res := h.call(t, 3, `{"name":"next_decision","arguments":{}}`); res["isError"] == true {
		t.Fatalf("next_decision = %v", res)
	}
	select {
	case <-c.wake:
	case <-time.After(5 * time.Second):
		t.Fatal("a successful call did not signal the watcher")
	}
}

// heldAPI answers each call once the test releases it.
type heldAPI struct {
	started chan string
	release chan struct{}
}

func (a heldAPI) ListTools(context.Context) ([]*mcp.Tool, error) { return nil, nil }

func (a heldAPI) Call(_ context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	a.started <- p.Name
	<-a.release
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
}

// The pi watcher hears which game Claude's next_decision and choose calls are
// for while they are in flight; a call with no game is for the session's
// live game, the one the watcher follows.
func TestChannelTellsItsWatcherOfGameCallsInFlight(t *testing.T) {
	newGameAPI(t)
	held := heldAPI{started: make(chan string, 4), release: make(chan struct{})}
	var c *channelServer
	h := startServer(t, func(in io.Reader, out io.Writer) *channelServer {
		c = newChannelServer(in, out, session.Session{ID: "pi-1"}, func(string, ...any) {})
		c.api = held
		return c
	})
	w := c.watcher(func(watchLine) {})
	if w.busy == nil {
		t.Fatal("the pi watcher hears no game calls")
	}
	c.watcher = nil
	h.initialize(t)

	for _, tc := range []struct{ call, args, game, other string }{
		{"next_decision", `{"game":"` + testGame + `","wait_seconds":20}`, testGame, "20261127T0900Z-000000"},
		{"choose", `{"options":[1],"reason":"attack"}`, testGame, ""},
	} {
		h.send(t, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"`+tc.call+`","arguments":`+tc.args+`}}`)
		<-held.started
		if !w.busy(tc.game) {
			t.Errorf("%s in flight: busy(%s) = false", tc.call, tc.game)
		}
		if tc.other != "" && w.busy(tc.other) {
			t.Errorf("%s for %s in flight: busy(%s) = true", tc.call, tc.game, tc.other)
		}
		held.release <- struct{}{}
		h.next(t)
		if w.busy(tc.game) {
			t.Errorf("%s returned: busy(%s) still true", tc.call, tc.game)
		}
	}

	h.send(t, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"find_option","arguments":{"text":"Bolt"}}}`)
	<-held.started
	if w.busy(testGame) {
		t.Error("find_option in flight: busy, want only next_decision and choose")
	}
	held.release <- struct{}{}
	h.next(t)
}

// The pi watcher hears channels.tools' activity report: whether the session
// is working, sent on each change and on connect.
func TestChannelTellsItsWatcherWhetherTheSessionWorks(t *testing.T) {
	var c *channelServer
	h := startServer(t, func(in io.Reader, out io.Writer) *channelServer {
		c = newChannelServer(in, out, session.Session{ID: "pi-1"}, func(string, ...any) {})
		return c
	})
	w := c.watcher(func(watchLine) {})
	if w.activity == nil {
		t.Fatal("the pi watcher hears no activity")
	}
	c.watcher = nil
	h.initialize(t)
	if w.activity.working() {
		t.Error("before any report: working, want not working")
	}
	for _, working := range []bool{true, false, true} {
		h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/channels/report","params":{"event":"activity","working":%t}}`, working))
		deadline := time.Now().Add(5 * time.Second)
		for w.activity.working() != working {
			if time.Now().After(deadline) {
				t.Fatalf("after a report of working %t: working = %t", working, !working)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/channels/report","params":{"event":"landed","report":"x.7"}}`)
	h.send(t, `{"jsonrpc":"2.0","id":9,"method":"ping"}`)
	h.next(t)
	if !w.activity.working() {
		t.Error("a landed report changed the activity")
	}
}

// shortConfigDir points ~/.timewalk at a short temporary directory, so its
// sockets fit macOS's 104-byte limit.
func shortConfigDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	c := authConfig()
	c.Dir = dir
	orig := authConfig
	authConfig = func() auth.Config { return c }
	t.Cleanup(func() { authConfig = orig })
	return dir
}

func TestChannelUnderClaudeCodeSignalsOverItsSocket(t *testing.T) {
	newGameAPI(t)
	dir := shortConfigDir(t)
	path := filepath.Join(dir, "run", "cc-1.sock")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil { // a dead channel's socket file
		t.Fatal(err)
	}
	h := startSession(t, session.Session{ID: "cc-1", Claude: true})
	h.initialize(t)

	var conn net.Conn
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		if conn, err = net.Dial("unix", path); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the channel never listened on %s: %v", path, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer conn.Close()
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("run dir = %v (%v), want 0700", fi.Mode().Perm(), err)
	}
	// the channel accepts beside its loop: a call answered after the accept
	time.Sleep(200 * time.Millisecond)

	if res := h.call(t, 2, `{"name":"keep_suggestions","arguments":{}}`); res["isError"] != true {
		t.Fatalf("keep_suggestions = %v", res)
	}
	if res := h.call(t, 3, `{"name":"next_decision","arguments":{}}`); res["isError"] == true {
		t.Fatalf("next_decision = %v", res)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || line != "game\n" {
		t.Fatalf("watch read %q (%v), want one game line for the successful call only", line, err)
	}

	h.in.Close()
	<-h.done
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("socket file after exit: %v, want it removed", err)
	}
}

// A stop line (timewalk logout, a 401) ends the watching only: the tools
// keep working.
func TestChannelServesToolsAfterItsWatcherStops(t *testing.T) {
	newGameAPI(t)
	stopped := make(chan struct{})
	h := startServer(t, func(in io.Reader, out io.Writer) *channelServer {
		return &channelServer{in: in, out: out, api: signedInAPI{session: "pi-1"}, logf: func(string, ...any) {},
			watcher: func(emit func(watchLine)) *watcher {
				return &watcher{access: func(context.Context) (api.GameAccess, error) {
					emit(watchLine{Stop: "timewalk is not signed in"})
					close(stopped)
					return api.GameAccess{}, api.ErrNoLiveGame
				}, wake: woken(), emit: emit, now: time.Now, after: never, logf: func(string, ...any) {}}
			}}
	})
	h.initialize(t)
	<-stopped
	res := h.call(t, 2, `{"name":"next_decision","arguments":{}}`)
	content, _ := res["content"].([]any)
	if res["isError"] == true || len(content) != 1 || !strings.Contains(content[0].(map[string]any)["text"].(string), `"session":"pi-1"`) {
		t.Fatalf("tools/call after the stop = %v, want the API's answer", res)
	}
}

// shortSocket is a socket path short enough for macOS.
func shortSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return signalPath(dir, "cc-1")
}

// A call that succeeds before its watch connects is told once it does.
func TestSignalSocketKeepsASignalForTheNextWatch(t *testing.T) {
	path := shortSocket(t)
	s, err := listenSignals(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.send()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)
	if line, err := r.ReadString('\n'); line != "game\n" {
		t.Fatalf("watch read %q (%v), want the signal sent before it connected", line, err)
	}
	// delivered once: a second watch hears nothing
	conn2, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn2.Close()
	_ = conn2.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if line, err := bufio.NewReader(conn2).ReadString('\n'); err == nil {
		t.Errorf("second watch read %q", line)
	}
}

// The channel Claude Code now talks to takes the socket over from one that
// still answers, and keeps it when the old one closes.
func TestSignalSocketTakesOverFromALiveChannel(t *testing.T) {
	orig := takeOverAfter
	takeOverAfter = 300 * time.Millisecond
	t.Cleanup(func() { takeOverAfter = orig })
	path := shortSocket(t)
	old, err := listenSignals(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := listenSignals(path)
	if err != nil {
		t.Fatalf("the new channel did not listen: %v", err)
	}
	defer s.Close()
	old.Close()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("after the old channel closed: %v", err)
	}
	defer conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	for s.connected() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the watch did not reach the new channel")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestChannelInstructionsNameHostedDefault pins what every session sees, skill
// opened or not: read the skill before starting a game, and start it hosted
// unless the player asked to play here.
func TestChannelInstructionsNameHostedDefault(t *testing.T) {
	for _, want := range []string{
		"read the playing-timewalk skill",
		"new_game with hosted: true",
		"unless the player asked to play here",
		"omit provider",
		"never on a resume or round",
		"stop on refusal",
		"belongs to it: another session takes it over only with take_game",
	} {
		if !strings.Contains(channelInstructions, want) {
			t.Errorf("channelInstructions lacks %q:\n%s", want, channelInstructions)
		}
	}
}

func TestChannelPreservesHostedOpponentChoices(t *testing.T) {
	newGameAPI(t, "new_game", "start_tournament")
	h := startSession(t, session.Session{ID: "cc-1", Claude: true})
	h.initialize(t)
	for i, tc := range []struct{ tool, args string }{
		{"new_game", `{"deal":"today","hosted":true}`},
		{"new_game", `{"deal":"today","hosted":true,"provider":"openai"}`},
		{"start_tournament", `{"code":"K7QF2M9X","provider":"claude"}`},
		{"new_game", `{"hosted":true,"tournament":"run-1"}`},
	} {
		res := h.call(t, i+2, `{"name":"`+tc.tool+`","arguments":`+tc.args+`}`)
		content, _ := res["content"].([]any)
		want := `{"args":` + tc.args + `,"session":"cc-1"}`
		if len(content) != 1 || content[0].(map[string]any)["text"] != want {
			t.Errorf("%s = %v, want %s", tc.tool, res, want)
		}
	}
}
