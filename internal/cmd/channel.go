package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/buildinfo"
	"github.com/schuettc/timewalk-cli/internal/session"
)

// `timewalk channel` is a channels.tools channel server for pi and the
// plugin's MCP server for Claude Code: newline-delimited JSON-RPC 2.0 over
// stdio. It carries the API's tools, listing them and passing each call to
// the API with the CLI's sign-in and the session's Timewalk-Session header,
// which makes the game that session's. Under pi it also declares
// capabilities.experimental["claude/channel"] and pushes each line watch
// would print, for its own session's game, as notifications/claude/channel;
// under Claude Code the plugin's mod runs `timewalk watch` instead, since two
// takers in one session would split its events.

const channelInstructions = "timewalk's game tools (new_game, next_decision, choose and the rest) are this " +
	"channel's: calling them makes the game this session's. timewalk events arrive here only for the game this " +
	"session plays: one when it is Claude's move, and one when the game ends. On a move, call next_decision for " +
	"the game the event names, then choose. On a game's end, tell the player."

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
	if !s.Claude {
		c.watcher = func(emit func(watchLine)) *watcher { return liveWatcher(emit, os.Stderr, s.ID) }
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
	return map[string]any{"result": res}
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

// serve answers the client until its stdin closes or ctx is done.
func (s *channelServer) serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var watching, calls sync.WaitGroup
	defer watching.Wait()
	defer calls.Wait()
	started := false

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
				w := s.watcher(s.push(cancel))
				watching.Add(1)
				go func() {
					defer watching.Done()
					if err := w.run(ctx); err != nil {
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
		}
		// notifications (notifications/initialized, ...) and answers need nothing
	}
	cancel()
	return sc.Err()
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
