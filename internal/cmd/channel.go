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

	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

// `timewalk channel` is a channels.tools channel server for pi: newline-
// delimited JSON-RPC 2.0 over stdio, declaring
// capabilities.experimental["claude/channel"] and pushing each line watch
// would print as notifications/claude/channel. It offers no tools: the
// timewalk connector holds them.

const channelInstructions = "timewalk events arrive here: one when it is Claude's move in the player's live " +
	"timewalk game, and one when the game ends. On a move, call the timewalk connector's next_decision tool for " +
	"the game the event names, then choose. On a game's end, tell the player."

// channelStdin is what `timewalk channel` reads; tests swap it.
var channelStdin io.Reader = os.Stdin

type channelServer struct {
	in  io.Reader
	out io.Writer
	// watcher makes the watcher whose lines are pushed, once the client has initialized.
	watcher func(emit func(watchLine)) *watcher
	logf    func(string, ...any)

	mu sync.Mutex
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
	var watching sync.WaitGroup
	defer watching.Wait()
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
				"capabilities":    map[string]any{"experimental": map[string]any{"claude/channel": map[string]any{}}},
				"serverInfo":      map[string]any{"name": "timewalk", "version": buildinfo.Version},
				"instructions":    channelInstructions,
			}})
			if !started {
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
			s.write(map[string]any{"id": m.ID, "result": map[string]any{"tools": []any{}}})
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
	s := &channelServer{
		in:      channelStdin,
		out:     out,
		watcher: func(emit func(watchLine)) *watcher { return liveWatcher(emit, os.Stderr) },
		logf:    logf,
	}
	return s.serve(context.Background())
}
