package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/schuettc/timewalk-cli/internal/api"
)

type channelHarness struct {
	in    *io.PipeWriter
	lines chan map[string]any
	done  chan error
}

func startChannel(t *testing.T, w func(emit func(watchLine)) *watcher) *channelHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	h := &channelHarness{in: inW, lines: make(chan map[string]any, 16), done: make(chan error, 1)}
	s := &channelServer{in: inR, out: outW, watcher: w, logf: func(string, ...any) {}}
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
	if _, ok := caps["tools"]; ok {
		t.Errorf("capabilities = %v: the channel offers no tools (the connector holds them)", caps)
	}
	if !strings.Contains(res["instructions"].(string), "next_decision") {
		t.Errorf("instructions = %q", res["instructions"])
	}
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	h.send(t, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	m = h.next(t)
	if tools, ok := m["result"].(map[string]any)["tools"].([]any); m["id"] != float64(2) || !ok || len(tools) != 0 {
		t.Errorf("tools/list = %v", m)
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
	if params, _ := m["params"].(map[string]any); params["content"] != "timewalk: game "+testGame+" ended. Claude won." {
		t.Errorf("push = %v", m)
	}
}
