package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/auth"
)

const testGame = "20261127T1000Z-55cd14"

// fakeSeat is the MicroVM endpoint's events WebSocket: each connection is
// handed to the test, which sends the events.
type fakeSeat struct {
	srv   *httptest.Server
	conns chan *seatConn
}

type seatConn struct {
	ws        *websocket.Conn
	path      string
	protocols string
}

func (c *seatConn) send(t *testing.T, event string) {
	t.Helper()
	if err := c.ws.WriteMessage(websocket.TextMessage, []byte(event)); err != nil {
		t.Fatal(err)
	}
}

func newFakeSeat(t *testing.T) *fakeSeat {
	t.Helper()
	f := &fakeSeat{conns: make(chan *seatConn, 8)}
	up := websocket.Upgrader{} // echoes no subprotocol, as Lambda's proxy may not
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protocols := r.Header.Get("Sec-WebSocket-Protocol")
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		f.conns <- &seatConn{ws: ws, path: r.URL.Path, protocols: protocols}
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSeat) next(t *testing.T) *seatConn {
	t.Helper()
	select {
	case c := <-f.conns:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("watch never connected to the seat's events")
		return nil
	}
}

// event is one SeatEvent as SeatEvents.java sends it; decision < 0 is none.
func event(turn int, phase string, decision int, over bool, winner string) string {
	d := "null"
	if decision >= 0 {
		d = fmt.Sprintf(`{"id":%d,"kind":"PRIORITY","prompt":"Cast a spell?","options":[],"min":0,"max":1,"alone":[]}`, decision)
	}
	w := "null"
	if winner != "" {
		w = fmt.Sprintf("%q", winner)
	}
	return fmt.Sprintf(`{"view":{"turn":%d,"phase":%q,"activePlayer":"Claude","priorityPlayer":"Claude","you":{"name":"Claude"},"opponent":{"name":"Court"},"stack":[],"log":[],"revealed":[],"gameOver":%t,"winner":%s,"cardText":{}},"decision":%s}`,
		turn, phase, over, w, d)
}

type watchHarness struct {
	w     *watcher
	lines chan watchLine
	done  chan error
	stop  context.CancelFunc
}

func access(endpoint, token string, expires time.Time) api.GameAccess {
	return api.GameAccess{GameId: testGame, Endpoint: endpoint, Seat: 1, Token: token, ExpiresAt: expires, State: "running"}
}

func newHarness(fetch func(context.Context) (api.GameAccess, error), after func(time.Duration) <-chan time.Time, now time.Time) *watchHarness {
	h := &watchHarness{lines: make(chan watchLine, 16), done: make(chan error, 1)}
	h.w = &watcher{
		access: fetch,
		emit:   func(l watchLine) { h.lines <- l },
		now:    func() time.Time { return now },
		after:  after,
		logf:   func(string, ...any) {},
	}
	return h
}

func (h *watchHarness) start() {
	ctx, cancel := context.WithCancel(context.Background())
	h.stop = cancel
	go func() { h.done <- h.w.run(ctx) }()
}

func (h *watchHarness) line(t *testing.T) watchLine {
	t.Helper()
	select {
	case l := <-h.lines:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("watch printed nothing")
		return watchLine{}
	}
}

func (h *watchHarness) none(t *testing.T) {
	t.Helper()
	select {
	case l := <-h.lines:
		t.Fatalf("watch printed %+v", l)
	case <-time.After(200 * time.Millisecond):
	}
}

func never(time.Duration) <-chan time.Time { return nil }

func asJSON(t *testing.T, l watchLine) string {
	t.Helper()
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWatchPromptsWhenTheSeatsDecisionArrives(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, never, now)
	h.start()
	defer h.stop()

	c := seat.next(t)
	if c.path != "/seats/1/events" {
		t.Errorf("path = %q", c.path)
	}
	if c.protocols != "lambda-microvms, lambda-microvms.authentication.mvm1, lambda-microvms.port.8080" {
		t.Errorf("subprotocols = %q", c.protocols)
	}
	c.send(t, event(3, "MAIN1", -1, false, ""))
	h.none(t)
	c.send(t, event(3, "MAIN1", 7, false, ""))
	got := asJSON(t, h.line(t))
	want := `{"text":"timewalk: your move in game ` + testGame + ` (turn 3, MAIN1). Call next_decision for game ` + testGame + `, then choose.","report":"` + testGame + `.7"}`
	if got != want {
		t.Errorf("line = %s\nwant   %s", got, want)
	}
	c.send(t, event(3, "MAIN1", 7, false, "")) // the same decision, a new view
	h.none(t)
}

func TestWatchSaysWhenTheGameEnds(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, never, now)
	h.start()
	defer h.stop()

	seat.next(t).send(t, event(9, "CLEANUP", -1, true, "Court"))
	got := asJSON(t, h.line(t))
	want := `{"text":"timewalk: game ` + testGame + ` ended. Court won.","report":"` + testGame + `.end"}`
	if got != want {
		t.Errorf("line = %s\nwant   %s", got, want)
	}
}

func TestWatchWithNoLiveGamePrintsNothingAndChecksEvery30Seconds(t *testing.T) {
	var mu sync.Mutex
	var waits []time.Duration
	asked := 0
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		mu.Lock()
		asked++
		mu.Unlock()
		return api.GameAccess{}, api.ErrNoLiveGame
	}, nil, time.Now())
	h.w.after = func(d time.Duration) <-chan time.Time {
		mu.Lock()
		defer mu.Unlock()
		waits = append(waits, d)
		if len(waits) == 3 {
			h.stop()
			return nil
		}
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch
	}
	h.start()
	if err := <-h.done; err != nil {
		t.Fatal(err)
	}
	h.none(t)
	mu.Lock()
	defer mu.Unlock()
	if asked != 3 || fmt.Sprint(waits) != "[30s 30s 30s]" {
		t.Errorf("asked %d times, waited %v", asked, waits)
	}
}

func TestWatchRenewsAccessBeforeItRunsOut(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	tokens := []string{"mvm1", "mvm2"}
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		mu.Lock()
		defer mu.Unlock()
		tok := tokens[0]
		if len(tokens) > 1 {
			tokens = tokens[1:]
		}
		return access(seat.srv.URL, tok, now.Add(60*time.Minute)), nil
	}, nil, now)
	renew := make(chan time.Time, 1)
	waits := make(chan time.Duration, 4)
	calls := 0
	h.w.after = func(d time.Duration) <-chan time.Time {
		waits <- d
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return renew
		}
		return nil
	}
	h.start()
	defer h.stop()

	first := seat.next(t)
	first.send(t, event(2, "MAIN1", 4, false, ""))
	if l := h.line(t); l.Report != testGame+".4" {
		t.Fatalf("line = %+v", l)
	}
	if d := <-waits; d != 55*time.Minute {
		t.Fatalf("renews after %s, want 55m (five minutes before expiresAt)", d)
	}
	renew <- time.Time{}
	second := seat.next(t)
	if !strings.Contains(second.protocols, "lambda-microvms.authentication.mvm2") {
		t.Fatalf("reconnected with %q, want the renewed token", second.protocols)
	}
	second.send(t, event(2, "MAIN1", 4, false, "")) // the same decision, sent on connect
	h.none(t)
}

func TestWatchStopsWhenNotSignedIn(t *testing.T) {
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return api.GameAccess{}, auth.ErrNotSignedIn
	}, never, time.Now())
	h.start()
	if err := <-h.done; err != nil {
		t.Fatal(err)
	}
	if l := h.line(t); !strings.Contains(l.Stop, "timewalk login") || l.Text != "" {
		t.Errorf("line = %+v", l)
	}
}

// liveAPI is the API's /games/live/access, refusing with 403 so the watcher
// stops after one ask; asked receives each ask's session.
func liveAPI(t *testing.T) (url string, asked chan string) {
	t.Helper()
	asked = make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/games/live/access" {
			http.NotFound(w, r)
			return
		}
		asked <- r.URL.Query().Get("session")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"not on the writers list"}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/mcp", asked
}

func TestWatchAsksForItsSessionsGame(t *testing.T) {
	url, asked := liveAPI(t)
	useConfig(t, "http://127.0.0.1:1", url)
	t.Setenv(auth.EnvToken, "tok")
	var lines []watchLine
	if err := liveWatcher(func(l watchLine) { lines = append(lines, l) }, io.Discard, "s1").run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := <-asked; got != "s1" {
		t.Errorf("asked for session %q, want s1", got)
	}
	if len(lines) != 1 || !strings.Contains(lines[0].Stop, "not on the writers list") {
		t.Errorf("lines = %+v", lines)
	}
}

func TestWatchStopsWithNoSession(t *testing.T) {
	url, asked := liveAPI(t)
	useConfig(t, "http://127.0.0.1:1", url)
	t.Setenv(auth.EnvToken, "tok")
	var lines []watchLine
	if err := liveWatcher(func(l watchLine) { lines = append(lines, l) }, io.Discard, "").run(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := watchLine{Stop: "timewalk watch needs a pi or Claude Code session: run it from one"}
	if len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %+v, want %+v", lines, want)
	}
	select {
	case s := <-asked:
		t.Errorf("asked the API (session %q) with no session", s)
	default:
	}
}

// Another session took the game over while the socket stays open: the watcher
// asks again before each move line, emits nothing and goes back to waiting
// for a game of its own.
func TestWatchStopsDeliveringOnceTheGameMovesToAnotherSession(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	moved := false
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		mu.Lock()
		defer mu.Unlock()
		if moved {
			return api.GameAccess{}, api.ErrNoLiveGame
		}
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, nil, now)
	waits := make(chan time.Duration, 8)
	h.w.after = func(d time.Duration) <-chan time.Time {
		waits <- d
		return nil
	}
	h.start()
	defer h.stop()

	c := seat.next(t)
	<-waits // the renewal timer
	c.send(t, event(2, "MAIN1", 4, false, ""))
	if l := h.line(t); l.Report != testGame+".4" {
		t.Fatalf("line = %+v", l)
	}
	mu.Lock()
	moved = true
	mu.Unlock()
	c.send(t, event(2, "MAIN1", 5, false, ""))
	h.none(t)
	select {
	case d := <-waits:
		if d != noGameEvery {
			t.Errorf("then waited %s, want %s (no game of its own)", d, noGameEvery)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("watch kept the socket open after the game moved")
	}
}
