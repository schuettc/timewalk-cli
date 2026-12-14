package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/buildinfo"
	"github.com/schuettc/timewalk-cli/internal/session"
)

// `timewalk channel` is a channels.tools channel server for pi and the
// plugin's MCP server for Claude Code: newline-delimited JSON-RPC 2.0 over
// stdio. It carries the API's tools, listing them and passing each call to
// the API with the CLI's sign-in and the session's Timewalk-Session header,
// by which the API answers only the session that owns the game. Under pi it also declares
// capabilities.experimental["claude/channel"] and pushes each line watch
// would print, for its own session's game, as notifications/claude/channel;
// under Claude Code the plugin's mod runs `timewalk watch` instead, since two
// takers in one session would split its events. Either way the channel tells
// the watching when one of its session's calls succeeds: the pi watcher in the
// process, `timewalk watch` over ~/.timewalk/run/<session>.sock.

const channelInstructions = "timewalk's game tools (new_game, next_decision, choose and the rest) are this " +
	"channel's. When the player asks for a game, first read the playing-timewalk skill, then start it with " +
	"new_game with hosted: true unless the player asked to play here (in this session). For local play and by default omit provider. " +
	"Only for an explicit choice, pass claude or openai (ChatGPT, designated tester only) as provider on a new " +
	"hosted game, shuffle, best of three or hosted run creation (start_tournament), never on a resume or round. Show the reason and " +
	"stop on refusal; never switch plans or retry here. A game this session plays (one it started without hosted, or took over) belongs to it: another " +
	"session takes it over only with take_game, and only when the player asks. A hosted game (new_game with hosted) " +
	"is played by the selected opponent on timewalk's server, in no session of the player's, so no event for it arrives " +
	"here. timewalk events arrive here only for the game this session plays: one when it is Claude's move, one " +
	"when the game ends, and one if the game moves to another session. On a move, call next_decision for the " +
	"game the event names, then choose. On a game's end, tell the player. On a move to another session, stop " +
	"playing that game."

// reportNotification is channels.tools' report to its servers; its activity
// event says whether the pi session is working.
const reportNotification = "notifications/channels/report"

// channelStdin is what `timewalk channel` reads; tests swap it.
var channelStdin io.Reader = os.Stdin

// toolsAPI is the API's MCP endpoint as the channel calls it.
type toolsAPI interface {
	ListTools(context.Context) ([]*mcp.Tool, error)
	Call(context.Context, *mcp.CallToolParams) (*mcp.CallToolResult, error)
}

// signedInAPI calls the API with the CLI's sign-in, read again on each call
// since it is refreshed, and the session's header.
type signedInAPI struct{ session string }

func (a signedInAPI) client(ctx context.Context) (api.Client, error) {
	token, err := authConfig().AccessToken(ctx)
	if err != nil {
		return api.Client{}, err
	}
	return api.Client{URL: apiURL(), Token: token, Session: a.session}, nil
}

func (a signedInAPI) ListTools(ctx context.Context) ([]*mcp.Tool, error) {
	c, err := a.client(ctx)
	if err != nil {
		return nil, err
	}
	return c.ListTools(ctx)
}

func (a signedInAPI) Call(ctx context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	c, err := a.client(ctx)
	if err != nil {
		return nil, err
	}
	return c.Call(ctx, p)
}

type channelServer struct {
	in  io.Reader
	out io.Writer
	// watcher makes the watcher whose lines are pushed, once the client has
	// initialized; nil starts none.
	watcher func(emit func(watchLine)) *watcher
	// api answers tools/list and tools/call; nil lists none.
	api  toolsAPI
	logf func(string, ...any)
	// wake is the pi watcher's signals: one after each successful call.
	wake chan struct{}
	// socket, under Claude Code, is where the session's `timewalk watch`
	// connects for the same signals; "" listens on nothing.
	socket  string
	signals *signalSocket
	// playing, under pi, is Claude's next_decision and choose calls in
	// flight, which the watcher reads.
	playing *gameCalls
	// activity, under pi, is whether the session is working, from
	// channels.tools' activity report, which the watcher reads.
	activity *sessionActivity

	mu sync.Mutex

	// tools is the API's tools, fetched once and again after a call the API
	// says it doesn't offer.
	toolsMu sync.Mutex
	tools   []*mcp.Tool
}

// newChannelServer is the channel for the harness session s: under Claude
// Code it serves the tools only.
func newChannelServer(in io.Reader, out io.Writer, s session.Session, logf func(string, ...any)) *channelServer {
	c := &channelServer{in: in, out: out, api: signedInAPI{session: s.ID}, logf: logf}
	switch {
	case !s.Claude:
		c.wake = make(chan struct{}, 1)
		c.playing = &gameCalls{n: map[string]int{}}
		c.activity = newSessionActivity()
		c.watcher = func(emit func(watchLine)) *watcher {
			w := liveWatcher(emit, os.Stderr, s.ID, c.wake)
			w.busy = c.playing.busy
			w.activity = c.activity
			return w
		}
	case s.ID != "":
		c.socket = signalPath(authConfig().Dir, s.ID)
	}
	return c
}

// listTools answers the API's tools, fetching them when there are none yet.
func (s *channelServer) listTools(ctx context.Context) ([]*mcp.Tool, error) {
	s.toolsMu.Lock()
	defer s.toolsMu.Unlock()
	if s.tools != nil || s.api == nil {
		return s.tools, nil
	}
	tools, err := s.api.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	if tools == nil {
		tools = []*mcp.Tool{}
	}
	s.tools = tools
	return tools, nil
}

// callTool passes one call to the API and answers its result as it sent
// it. A call the API couldn't answer at all is an error result saying why.
// One the API says it doesn't offer drops the tools, so the next list
// fetches them again, and tells the client the list changed.
func (s *channelServer) callTool(ctx context.Context, raw json.RawMessage) map[string]any {
	var p mcp.CallToolParams
	if err := json.Unmarshal(raw, &p); err != nil || p.Name == "" {
		return map[string]any{"error": map[string]any{"code": -32602, "message": "tools/call needs a tool name"}}
	}
	if s.api == nil {
		return map[string]any{"error": map[string]any{"code": -32602, "message": "unknown tool: " + p.Name}}
	}
	if s.playing != nil && (p.Name == "next_decision" || p.Name == "choose") {
		defer s.playing.begin(gameArg(p.Arguments))()
	}
	res, err := s.api.Call(ctx, &p)
	r, refused := api.IsRefused(err)
	if (refused && r.Status == 0) || (err == nil && api.NotOffered(p.Name, res)) {
		s.toolsMu.Lock()
		s.tools = nil
		s.toolsMu.Unlock()
		s.write(map[string]any{"method": "notifications/tools/list_changed"})
	}
	if err != nil {
		res = &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
	}
	if res.Content == nil {
		res.Content = []mcp.Content{}
	}
	if err == nil && !res.IsError {
		s.signal()
	}
	return map[string]any{"result": res}
}

// gameCalls counts the game calls in flight per game; "" is a call that
// names no game, which is for the session's live game.
type gameCalls struct {
	mu sync.Mutex
	n  map[string]int
}

// begin counts one call for game in flight, until the func it answers is called.
func (g *gameCalls) begin(game string) func() {
	g.mu.Lock()
	g.n[game]++
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		g.n[game]--
		g.mu.Unlock()
	}
}

// busy is whether a call for game is in flight. The watcher follows only the
// session's live game, so a call naming no game is for it too.
func (g *gameCalls) busy(game string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.n[game] > 0 || g.n[""] > 0
}

// gameArg is a call's game argument, "" when it names none.
func gameArg(args any) string {
	var a struct {
		Game string `json:"game"`
	}
	if data, err := json.Marshal(args); err == nil {
		_ = json.Unmarshal(data, &a)
	}
	return a.Game
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (s *channelServer) write(msg map[string]any) {
	msg["jsonrpc"] = "2.0"
	data, err := json.Marshal(msg)
	if err != nil {
		s.logf("timewalk channel: %v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.out.Write(append(data, '\n')); err != nil {
		s.logf("timewalk channel: %v", err)
	}
}

// signal tells the session's watch that a game call succeeded: the pi
// watcher in the process, or each `timewalk watch` on the socket.
func (s *channelServer) signal() {
	if s.wake != nil {
		select {
		case s.wake <- struct{}{}:
		default: // one waiting signal is as good as two
		}
	}
	if s.signals != nil {
		s.signals.send()
	}
}

// serve answers the client until its stdin closes or ctx is done.
func (s *channelServer) serve(ctx context.Context) error {
	// The watcher's context is its own: a stop line ends the watching, never the tools.
	watchCtx, stopWatching := context.WithCancel(ctx)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var watching, calls sync.WaitGroup
	defer watching.Wait()
	defer stopWatching()
	defer calls.Wait()
	started := false
	if s.socket != "" {
		signals, err := listenSignals(s.socket)
		if err != nil {
			s.logf("timewalk channel: no signals for timewalk watch: %v", err)
		} else {
			s.signals = signals
			defer signals.Close()
		}
	}

	sc := bufio.NewScanner(s.in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var m rpcMessage
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			s.logf("timewalk channel: not JSON-RPC: %.200s", line)
			continue
		}
		request := len(m.ID) > 0 && string(m.ID) != "null"
		switch {
		case m.Method == "initialize" && request:
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2025-06-18"
			}
			s.write(map[string]any{"id": m.ID, "result": map[string]any{
				"protocolVersion": p.ProtocolVersion,
				"capabilities": map[string]any{
					"experimental": map[string]any{"claude/channel": map[string]any{}},
					"tools":        map[string]any{"listChanged": true},
				},
				"serverInfo":   map[string]any{"name": "timewalk", "version": buildinfo.Version},
				"instructions": channelInstructions,
			}})
			if !started && s.watcher != nil {
				started = true
				w := s.watcher(s.push(stopWatching))
				watching.Add(1)
				go func() {
					defer watching.Done()
					if err := w.run(watchCtx); err != nil {
						s.logf("timewalk channel: %v", err)
					}
				}()
			}
		case m.Method == "tools/list" && request:
			// the API's answers take seconds (next_decision waits up to 20): answer beside the loop
			calls.Add(1)
			go func(id json.RawMessage) {
				defer calls.Done()
				tools, err := s.listTools(ctx)
				if err != nil {
					s.write(map[string]any{"id": id, "error": map[string]any{"code": -32603, "message": "timewalk could not list the API's tools: " + err.Error()}})
					return
				}
				s.write(map[string]any{"id": id, "result": map[string]any{"tools": tools}})
			}(m.ID)
		case m.Method == "tools/call" && request:
			calls.Add(1)
			go func(id, params json.RawMessage) {
				defer calls.Done()
				answer := s.callTool(ctx, params)
				answer["id"] = id
				s.write(answer)
			}(m.ID, m.Params)
		case m.Method == "ping" && request:
			s.write(map[string]any{"id": m.ID, "result": map[string]any{}})
		case request && m.Method != "":
			s.write(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "method not found: " + m.Method}})
		case m.Method == reportNotification && s.activity != nil:
			var r struct {
				Event   string `json:"event"`
				Working *bool  `json:"working"`
			}
			if json.Unmarshal(m.Params, &r) == nil && r.Event == "activity" && r.Working != nil {
				s.activity.set(*r.Working)
			}
		}
		// other notifications (notifications/initialized, ...) and answers need nothing
	}
	cancel()
	stopWatching()
	return sc.Err()
}

// signalPath is the session's signal socket under dir (~/.timewalk).
func signalPath(dir, session string) string {
	return filepath.Join(dir, "run", session+".sock")
}

// signalSocket is the channel's end of the session's signal socket: each
// connected `timewalk watch` reads one line, game, per successful call.
type signalSocket struct {
	ln    net.Listener
	path  string
	file  os.FileInfo
	mu    sync.Mutex
	conns map[net.Conn]bool
	// pending is a call that succeeded with no watch to tell: the next watch
	// to connect is told.
	pending bool
	done    chan struct{}
}

// takeOverAfter is how long a channel waits for one still answering on its
// session's socket (Claude Code reconnecting its MCP server) to close before
// taking the socket over.
var takeOverAfter = 3 * time.Second

// listenSignals listens on path, in a directory only the player reads. A
// socket file no channel answers on is removed; one a channel still answers
// on is taken over after takeOverAfter, since this channel is the one the
// session now talks to.
func listenSignals(path string) (*signalSocket, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	for until := time.Now().Add(takeOverAfter); time.Now().Before(until); time.Sleep(takeOverAfter / 10) {
		c, err := net.DialTimeout("unix", path, time.Second)
		if err != nil {
			break
		}
		c.Close()
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Close removes the file only while it is still this channel's.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	file, err := os.Stat(path)
	if err != nil {
		ln.Close()
		return nil, err
	}
	s := &signalSocket{ln: ln, path: path, file: file, conns: map[net.Conn]bool{}, done: make(chan struct{})}
	go s.accept()
	return s, nil
}

func (s *signalSocket) accept() {
	defer close(s.done)
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns[c] = true
		if s.pending && s.tell(c) {
			s.pending = false
		}
		s.mu.Unlock()
	}
}

// tell writes one game line to c, dropping it when it is gone; s.mu is held.
func (s *signalSocket) tell(c net.Conn) bool {
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(c, "game\n"); err != nil {
		c.Close()
		delete(s.conns, c)
		return false
	}
	return true
}

// send writes one game line to every connected watch, dropping the ones
// gone, or keeps it for the next watch to connect when none heard it.
func (s *signalSocket) send() {
	s.mu.Lock()
	defer s.mu.Unlock()
	told := false
	for c := range s.conns {
		if s.tell(c) {
			told = true
		}
	}
	if !told {
		s.pending = true
	}
}

// Close stops listening, removes the socket file and closes each watch's connection.
func (s *signalSocket) Close() error {
	err := s.ln.Close()
	<-s.done
	if fi, statErr := os.Stat(s.path); statErr == nil && os.SameFile(fi, s.file) {
		os.Remove(s.path)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		c.Close()
		delete(s.conns, c)
	}
	return err
}

// push turns watch's lines into channel events; a stop line is logged and
// ends the watching, as it ends watch.
func (s *channelServer) push(stop context.CancelFunc) func(watchLine) {
	return func(l watchLine) {
		if l.Stop != "" {
			s.logf("timewalk channel: %s", l.Stop)
			stop()
			return
		}
		meta := map[string]any{"source": "timewalk"}
		if game, _, ok := strings.Cut(l.Report, "."); ok {
			meta["game_id"] = game
		}
		s.write(map[string]any{"method": "notifications/claude/channel", "params": map[string]any{"content": l.Text, "meta": meta}})
	}
}

func runChannel(args []string, out io.Writer) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown argument %q\nusage: timewalk channel", args[0])
	}
	// SIGTERM, pi's way to end the server, ends the process as it is: no trap.
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	return newChannelServer(channelStdin, out, session.FromEnv(), logf).serve(context.Background())
}

// connected is how many watches are connected.
func (s *signalSocket) connected() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}
