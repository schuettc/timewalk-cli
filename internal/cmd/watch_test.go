package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
	wake  chan struct{}
	lines chan watchLine
	done  chan error
	stop  context.CancelFunc
}

func access(endpoint, token string, expires time.Time) api.GameAccess {
	return api.GameAccess{GameId: testGame, Endpoint: endpoint, Seat: 1, Token: token, ExpiresAt: expires, State: "running"}
}

func newHarness(fetch func(context.Context) (api.GameAccess, error), after func(time.Duration) <-chan time.Time, now time.Time) *watchHarness {
	h := &watchHarness{lines: make(chan watchLine, 16), done: make(chan error, 1), wake: make(chan struct{}, 1)}
	h.w = &watcher{
		access: fetch,
		wake:   h.wake,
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

// tell is the channel's signal: a game call of the session's succeeded.
func (h *watchHarness) tell() { h.wake <- struct{}{} }

// counted is an access that counts its calls and answers answer's.
type counted struct {
	mu     sync.Mutex
	n      int
	answer func() (api.GameAccess, error)
}

func (c *counted) access(context.Context) (api.GameAccess, error) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	return c.answer()
}

func (c *counted) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// waitCalls waits until access has been called n times, then a moment more
// for any call past n.
func (c *counted) waitCalls(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for c.calls() < n {
		if time.Now().After(deadline) {
			t.Fatalf("access called %d times, want %d", c.calls(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := c.calls(); got != n {
		t.Fatalf("access called %d times, want %d", got, n)
	}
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
	h.tell()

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

// startWatch follows testGame on a fake seat and returns its socket.
func startWatch(t *testing.T) (*watchHarness, *seatConn) {
	t.Helper()
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, never, now)
	h.start()
	t.Cleanup(h.stop)
	h.tell()
	return h, seat.next(t)
}

// Claude's seat answering a decision gets the next one at once: the move is
// still Claude's, so only the first is pushed.
func TestWatchPushesOncePerHandOver(t *testing.T) {
	h, c := startWatch(t)
	c.send(t, event(3, "MAIN1", 7, false, ""))
	if l := h.line(t); l.Report != testGame+".7" {
		t.Fatalf("line = %+v", l)
	}
	c.send(t, event(3, "MAIN1", 8, false, ""))
	c.send(t, event(3, "COMBAT", 9, false, ""))
	h.none(t)
}

// An event with no decision for Claude hands the move back: the next decision is pushed.
func TestWatchPushesAgainAfterTheMoveWasHandedBack(t *testing.T) {
	h, c := startWatch(t)
	c.send(t, event(3, "MAIN1", 7, false, ""))
	if l := h.line(t); l.Report != testGame+".7" {
		t.Fatalf("line = %+v", l)
	}
	c.send(t, event(3, "MAIN1", -1, false, ""))
	c.send(t, event(4, "MAIN1", 8, false, ""))
	if l := h.line(t); l.Report != testGame+".8" {
		t.Fatalf("line = %+v", l)
	}
	h.none(t)
}

// Once the game is over nothing more is pushed: one end line, and a late
// event, a decision or the end again, says nothing.
func TestWatchPushesNothingAfterTheEnd(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	a := access("http://seat.invalid", "mvm1", now.Add(time.Hour))
	h := newHarness(func(context.Context) (api.GameAccess, error) { return a, nil }, never, now)
	h.w.ended = map[string]bool{}
	ctx := context.Background()
	if err := h.w.handle(ctx, a, []byte(event(9, "CLEANUP", -1, true, "Court"))); !errors.Is(err, errEnded) {
		t.Fatalf("end: err = %v, want errEnded", err)
	}
	if l := h.line(t); l.Report != testGame+".end" {
		t.Fatalf("line = %+v", l)
	}
	for _, e := range []string{event(9, "CLEANUP", 12, false, ""), event(9, "CLEANUP", -1, true, "Court")} {
		if err := h.w.handle(ctx, a, []byte(e)); !errors.Is(err, errEnded) {
			t.Errorf("after the end: err = %v, want errEnded", err)
		}
	}
	h.none(t)
}

// A decision that arrives while Claude's next_decision or choose call for the
// game is in flight is Claude's already: that call returns it. Once the call
// is back, the next hand-over is told as usual.
func TestWatchPushesNothingWhileAGameCallIsInFlight(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	a := access("http://seat.invalid", "mvm1", now.Add(time.Hour))
	h := newHarness(func(context.Context) (api.GameAccess, error) { return a, nil }, never, now)
	var inFlight atomic.Bool
	h.w.busy = func(game string) bool { return game == testGame && inFlight.Load() }
	ctx := context.Background()
	send := func(e string) {
		t.Helper()
		if err := h.w.handle(ctx, a, []byte(e)); err != nil {
			t.Fatalf("handle: %v", err)
		}
	}

	inFlight.Store(true)
	send(event(3, "MAIN1", -1, false, "")) // the player's quick exchange
	send(event(3, "MAIN1", 7, false, ""))  // taken by the running next_decision
	h.none(t)
	if !h.w.holds[testGame] {
		t.Error("a decision during the call left the move with the player, want Claude holding it")
	}
	send(event(3, "MAIN1", -1, false, "")) // a sampling tick between answer and ask
	send(event(3, "MAIN1", 8, false, ""))
	h.none(t)

	inFlight.Store(false)
	send(event(3, "MAIN1", -1, false, ""))
	send(event(4, "MAIN1", 9, false, ""))
	if l := h.line(t); l.Report != testGame+".9" {
		t.Fatalf("line = %+v", l)
	}
	h.none(t)
}

// startIdleWatch is startWatch with the session's activity heard, working,
// and busy, if not nil, as the calls in flight.
func startIdleWatch(t *testing.T, busy func(string) bool) (*watchHarness, *seatConn, *sessionActivity) {
	t.Helper()
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, never, now)
	act := newSessionActivity()
	h.w.activity = act
	h.w.busy = busy
	h.start()
	t.Cleanup(h.stop)
	h.tell()
	c := seat.next(t)
	act.set(true)
	return h, c, act
}

// While the session works (a turn or a role agent running), a decision for
// Claude pushes nothing: Claude may be about to take it. When the session
// goes idle with the decision still waiting, it is told once.
func TestWatchPushesAWaitingDecisionOnceTheSessionIsIdle(t *testing.T) {
	h, c, act := startIdleWatch(t, nil)
	c.send(t, event(3, "MAIN1", 7, false, ""))
	c.send(t, event(3, "MAIN1", 8, false, ""))
	h.none(t)
	act.set(false)
	got := asJSON(t, h.line(t))
	want := `{"text":"timewalk: your move in game ` + testGame + ` (turn 3, MAIN1). Call next_decision for game ` + testGame + `, then choose.","report":"` + testGame + `.8"}`
	if got != want {
		t.Errorf("line = %s\nwant   %s", got, want)
	}
	act.set(true)
	act.set(false)
	h.none(t)
	c.send(t, event(3, "MAIN1", 9, false, "")) // Claude keeps the move
	h.none(t)
}

// Going idle after the move went back to the player tells nothing.
func TestWatchPushesNothingOnIdleOnceTheMoveWentBack(t *testing.T) {
	h, c, act := startIdleWatch(t, nil)
	c.send(t, event(3, "MAIN1", 7, false, ""))
	c.send(t, event(3, "MAIN1", -1, false, ""))
	h.none(t)
	act.set(false)
	h.none(t)
}

// A decision that arrives while Claude's next_decision call runs may come
// after the call already answered "not your move": the in-flight guard keeps
// it from being pushed then, but going idle with it still the latest tells it
// once, since a missed wake stalls the game.
func TestWatchPushesOnIdleADecisionThatArrivedDuringACall(t *testing.T) {
	var inFlight atomic.Bool
	h, c, act := startIdleWatch(t, func(game string) bool { return game == testGame && inFlight.Load() })
	inFlight.Store(true)
	c.send(t, event(3, "MAIN1", 8, false, "")) // during the running next_decision
	h.none(t)
	act.set(false) // idle while the call still runs: the guard holds
	h.none(t)
	inFlight.Store(false)
	act.set(true)
	act.set(false)
	if l := h.line(t); l.Report != testGame+".8" {
		t.Fatalf("line = %+v", l)
	}
	act.set(true)
	act.set(false)
	h.none(t)
}

// Going idle after the game ended tells nothing more than the end.
func TestWatchPushesNothingOnIdleAfterTheEnd(t *testing.T) {
	h, c, act := startIdleWatch(t, nil)
	c.send(t, event(9, "MAIN1", 7, false, ""))
	h.none(t)
	c.send(t, event(9, "CLEANUP", -1, true, "Court"))
	if l := h.line(t); l.Report != testGame+".end" {
		t.Fatalf("line = %+v", l)
	}
	act.set(false)
	h.none(t)
}

// With the activity heard of but no report yet, a decision is told at once, as before.
func TestWatchPushesAtOnceBeforeAnyActivityReport(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, never, now)
	h.w.activity = newSessionActivity()
	h.start()
	defer h.stop()
	h.tell()
	seat.next(t).send(t, event(3, "MAIN1", 7, false, ""))
	if l := h.line(t); l.Report != testGame+".7" {
		t.Fatalf("line = %+v", l)
	}
}

// The end line names who won from the seats, never a deck's name: the
// watched seat is Claude, the other the player.
func TestWatchSaysWhoWon(t *testing.T) {
	for _, tc := range []struct{ winner, want string }{
		{"Claude", " Claude won."},
		{"Court", " The player won."},
		{"", ""},
		{"Mono-Red Aggro", ""},
	} {
		e := seatEvent{}
		e.View.GameOver = true
		e.View.You.Name, e.View.Opponent.Name = "Claude", "Court"
		if tc.winner != "" {
			w := tc.winner
			e.View.Winner = &w
		}
		want := "timewalk: game " + testGame + " ended." + tc.want + " " + noteSuggestion
		if got := endText(testGame, e); got != want {
			t.Errorf("winner %q: %q\nwant %q", tc.winner, got, want)
		}
	}
}

func TestWatchSaysWhenTheGameEnds(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, never, now)
	h.start()
	defer h.stop()
	h.tell()

	seat.next(t).send(t, event(9, "CLEANUP", -1, true, "Court"))
	got := asJSON(t, h.line(t))
	want := `{"text":"timewalk: game ` + testGame + ` ended. The player won. Suggest /timewalk note (or !timewalk note in pi) for anything Claude got wrong.","report":"` + testGame + `.end"}`
	if got != want {
		t.Errorf("line = %s\nwant   %s", got, want)
	}
}

// Before a game the watch asks nothing, however long it waits: only the
// channel's signal sends it to the API, once per signal.
func TestWatchAsksOnlyWhenTold(t *testing.T) {
	c := &counted{answer: func() (api.GameAccess, error) { return api.GameAccess{}, api.ErrNoLiveGame }}
	var mu sync.Mutex
	var waits []time.Duration
	h := newHarness(c.access, func(d time.Duration) <-chan time.Time {
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- time.Time{} // any wait is over at once
		return ch
	}, time.Now())
	h.start()
	defer h.stop()

	c.waitCalls(t, 0)
	h.tell()
	c.waitCalls(t, 1)
	h.tell()
	c.waitCalls(t, 2)
	h.none(t)
	mu.Lock()
	defer mu.Unlock()
	if len(waits) != 0 {
		t.Errorf("waited %v with no game: want no timer at all", waits)
	}
}

// A signal while the watch follows a game asks nothing: it has its game.
func TestWatchToldWhileFollowingAsksNothing(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	c := &counted{answer: func() (api.GameAccess, error) { return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil }}
	h := newHarness(c.access, never, now)
	h.start()
	defer h.stop()
	h.tell()
	seat.next(t)
	c.waitCalls(t, 1)
	h.tell()
	c.waitCalls(t, 1)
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
	h.tell()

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

// After the socket is opened again, the first decision is pushed unless it is
// the one already pushed: the move may have gone to the player and back while
// the socket was down.
func TestWatchPushesANewDecisionAfterReconnecting(t *testing.T) {
	for _, tc := range []struct {
		name  string
		again int
		want  string // the Report pushed on reconnect; "" is none
	}{
		{"the same decision re-sent", 4, ""},
		{"a new decision", 6, testGame + ".6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seat := newFakeSeat(t)
			now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
			h := newHarness(func(context.Context) (api.GameAccess, error) {
				return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
			}, nil, now)
			renew := make(chan time.Time, 1)
			var mu sync.Mutex
			calls := 0
			h.w.after = func(time.Duration) <-chan time.Time {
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
			h.tell()

			first := seat.next(t)
			first.send(t, event(2, "MAIN1", 4, false, ""))
			if l := h.line(t); l.Report != testGame+".4" {
				t.Fatalf("line = %+v", l)
			}
			renew <- time.Time{}
			second := seat.next(t)
			second.send(t, event(3, "MAIN1", tc.again, false, ""))
			if tc.want != "" {
				if l := h.line(t); l.Report != tc.want {
					t.Fatalf("line = %+v, want %s", l, tc.want)
				}
			}
			second.send(t, event(3, "MAIN1", tc.again+1, false, "")) // Claude still holds the move
			h.none(t)
		})
	}
}

// Signed out, the watch logs it and waits: the next signal comes from a game
// call that succeeded, signed in.
func TestWatchWaitsWhenNotSignedIn(t *testing.T) {
	c := &counted{answer: func() (api.GameAccess, error) { return api.GameAccess{}, auth.ErrNotSignedIn }}
	h := newHarness(c.access, never, time.Now())
	logged := make(chan string, 4)
	h.w.logf = func(f string, a ...any) { logged <- fmt.Sprintf(f, a...) }
	h.start()
	defer h.stop()
	h.tell()
	select {
	case l := <-logged:
		if !strings.Contains(l, "timewalk login") {
			t.Errorf("logged %q", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("logged nothing")
	}
	h.none(t)
	h.tell()
	c.waitCalls(t, 2)
	select {
	case err := <-h.done:
		t.Fatalf("watch ended (%v): signed out, it waits", err)
	default:
	}
}

// liveAPI is the API's /games/live/access, refusing with 403; asked
// receives each ask's session.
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
	lines := make(chan watchLine, 4)
	var log strings.Builder
	w := liveWatcher(func(l watchLine) { lines <- l }, &log, "s1", woken())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.run(ctx) }()
	if got := <-asked; got != "s1" {
		t.Errorf("asked for session %q, want s1", got)
	}
	select {
	case l := <-lines:
		t.Errorf("line %+v: a refusal is logged, and the watch waits", l)
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "not on the writers list") {
		t.Errorf("logged %q", log.String())
	}
}

func TestWatchStopsWithNoSession(t *testing.T) {
	url, asked := liveAPI(t)
	useConfig(t, "http://127.0.0.1:1", url)
	t.Setenv(auth.EnvToken, "tok")
	var lines []watchLine
	if err := liveWatcher(func(l watchLine) { lines = append(lines, l) }, io.Discard, "", nil).run(context.Background()); err != nil {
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

// Another session took the game over while the socket stays open: the watch
// asks again before each move line, says the game moved, and waits to be told.
func TestWatchSaysWhenTheGameMovesToAnotherSession(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	moved := false
	c := &counted{answer: func() (api.GameAccess, error) {
		mu.Lock()
		defer mu.Unlock()
		if moved {
			return api.GameAccess{}, api.ErrNoLiveGame
		}
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}}
	h := newHarness(c.access, nil, now)
	waits := make(chan time.Duration, 8)
	h.w.after = func(d time.Duration) <-chan time.Time {
		waits <- d
		return nil
	}
	h.start()
	defer h.stop()
	h.tell()

	conn := seat.next(t)
	<-waits // the renewal timer
	conn.send(t, event(2, "MAIN1", 4, false, ""))
	if l := h.line(t); l.Report != testGame+".4" {
		t.Fatalf("line = %+v", l)
	}
	conn.send(t, event(2, "MAIN1", -1, false, "")) // the move goes back to the player
	mu.Lock()
	moved = true
	mu.Unlock()
	conn.send(t, event(3, "MAIN1", 5, false, ""))
	got := asJSON(t, h.line(t))
	want := `{"text":"timewalk: game ` + testGame + ` moved to another session: stop playing it.","report":"` + testGame + `.moved"}`
	if got != want {
		t.Errorf("line = %s\nwant   %s", got, want)
	}
	c.waitCalls(t, 3) // the access, the check before move 4 and the one before move 5
	h.none(t)
	select {
	case d := <-waits:
		t.Errorf("then waited %s: want it waiting to be told", d)
	default:
	}
}

// lifeEvent is a SeatEvent with both sides' life; Claude is "Claude", the
// player "Court".
func lifeEvent(turn, claudeLife, youLife, decision int, over bool, winner string) string {
	d := "null"
	if decision >= 0 {
		d = fmt.Sprintf(`{"id":%d,"kind":"PRIORITY","prompt":"Cast a spell?","options":[],"min":0,"max":1,"alone":[]}`, decision)
	}
	w := "null"
	if winner != "" {
		w = fmt.Sprintf("%q", winner)
	}
	return fmt.Sprintf(`{"view":{"turn":%d,"phase":"MAIN1","activePlayer":"Claude","priorityPlayer":"Claude","you":{"name":"Claude","life":%d},"opponent":{"name":"Court","life":%d},"stack":[],"log":[],"revealed":[],"gameOver":%t,"winner":%s,"cardText":{}},"decision":%s}`,
		turn, claudeLife, youLife, over, w, d)
}

// waitLive reads the live file until want accepts it.
func waitLive(t *testing.T, path string, want func(liveState) bool) liveState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s, err := readLive(path)
		if err == nil && want(s) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("live file never matched: %+v (%v)", s, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWatchKeepsTheLiveFileForTheBand(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		a := access(seat.srv.URL, "mvm1", now.Add(time.Hour))
		a.BoardUrl = "https://play.timewalk.gg/g/" + testGame
		return a, nil
	}, never, now)
	path := filepath.Join(t.TempDir(), "live", "cc-1.json")
	h.w.livePath = path
	h.w.info = func(_ context.Context, a api.GameAccess) (gameInfo, error) {
		if a.Token != "mvm1" {
			t.Errorf("info asked with token %q", a.Token)
		}
		return gameInfo{Snapshot: "extended-oath-trix", Decks: map[int]string{1: "oath-of-druids", 2: "sligh"}}, nil
	}
	h.start()
	defer h.stop()
	h.tell()

	c := seat.next(t)
	c.send(t, lifeEvent(1, 20, 20, -1, false, ""))
	s := waitLive(t, path, func(s liveState) bool { return s.Turn == 1 })
	want := liveState{
		GameID: testGame, Snapshot: "extended-oath-trix", BoardURL: "https://play.timewalk.gg/g/" + testGame,
		Claude: liveSide{Seat: 1, Deck: "oath-of-druids", Life: 20}, You: liveSide{Seat: 2, Deck: "sligh", Life: 20},
		Move: "you", Turn: 1, UpdatedAt: now,
	}
	if s != want {
		t.Errorf("live = %+v\nwant   %+v", s, want)
	}

	// A note kept meanwhile: watch keeps its count.
	s.Notes = 1
	if err := writeLive(path, s); err != nil {
		t.Fatal(err)
	}
	c.send(t, lifeEvent(4, 14, 20, 31, false, ""))
	h.line(t)
	s = waitLive(t, path, func(s liveState) bool { return s.Turn == 4 })
	if s.Move != "claude" || s.Claude.Life != 14 || s.You.Life != 20 || s.Notes != 1 {
		t.Errorf("live = %+v, want Claude's move at 14 - 20 with 1 note", s)
	}

	c.send(t, lifeEvent(9, 3, 0, -1, true, "Claude"))
	h.line(t)
	s = waitLive(t, path, func(s liveState) bool { return s.Over })
	if s.Winner != "claude" || s.Move != "" || s.Turn != 9 || s.Notes != 1 {
		t.Errorf("live = %+v, want Claude won on turn 9 with 1 note", s)
	}
}

// A new game replaces the file whole: the last game's notes don't carry over.
func TestWatchStartsTheLiveFileAfreshForANewGame(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	h := newHarness(func(context.Context) (api.GameAccess, error) {
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}, never, now)
	path := filepath.Join(t.TempDir(), "cc-1.json")
	if err := writeLive(path, liveState{GameID: "an-older-game", Notes: 2, Over: true}); err != nil {
		t.Fatal(err)
	}
	h.w.livePath = path
	h.w.info = func(context.Context, api.GameAccess) (gameInfo, error) { return gameInfo{}, fmt.Errorf("down") }
	h.start()
	defer h.stop()
	h.tell()
	seat.next(t).send(t, lifeEvent(1, 20, 20, -1, false, ""))
	s := waitLive(t, path, func(s liveState) bool { return s.GameID == testGame })
	if s.Notes != 0 || s.Over {
		t.Errorf("live = %+v, want a fresh file", s)
	}
}

// The game server's own routes give the band its snapshot and decks.
func TestGameInfoReadsTheRulesAndBothDecks(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("X-aws-proxy-auth"))
		switch r.URL.Path {
		case "/rules":
			_, _ = w.Write([]byte(`{"snapshot":"extended-oath-trix","window":"w"}`))
		case "/seats/1/deck":
			_, _ = w.Write([]byte(`{"deck":"oath-of-druids","deckMd":""}`))
		case "/seats/2/deck":
			_, _ = w.Write([]byte(`{"deck":"sligh","deckMd":""}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	got, err := httpGameInfo(context.Background(), api.GameAccess{Endpoint: srv.URL + "/", Token: "mvm1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Snapshot != "extended-oath-trix" || got.Decks[1] != "oath-of-druids" || got.Decks[2] != "sligh" {
		t.Errorf("info = %+v", got)
	}
	if strings.Join(auth, ",") != "mvm1,mvm1,mvm1" {
		t.Errorf("X-aws-proxy-auth = %v", auth)
	}
}

// timewalk watch hears its channel over the session's socket, and finds it
// again when the channel restarts.
func TestWatchHearsItsChannelsSocketAndReconnects(t *testing.T) {
	dir, err := os.MkdirTemp("", "tw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := signalPath(dir, "cc-1")
	wake := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		hearSignals(ctx, path, wake, func(time.Duration) <-chan time.Time { return time.After(10 * time.Millisecond) })
	}()
	defer func() { cancel(); <-done }()

	for round := 1; round <= 2; round++ {
		ch, err := listenSignals(path)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for ch.connected() == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("round %d: watch never connected", round)
			}
			time.Sleep(5 * time.Millisecond)
		}
		ch.send()
		select {
		case <-wake:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: watch heard no signal", round)
		}
		ch.Close() // the channel exits
	}
}

// Once the watch follows a game, the player's turn sends no signal: a lost
// socket and an API out of reach are retried for as long as it takes.
func TestWatchKeepsAFollowedGameThroughALongOutage(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	failing := 0
	c := &counted{answer: func() (api.GameAccess, error) {
		mu.Lock()
		defer mu.Unlock()
		if failing > 0 {
			failing--
			return api.GameAccess{}, fmt.Errorf("the API is out of reach")
		}
		return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil
	}}
	var waits []time.Duration
	h := newHarness(c.access, func(d time.Duration) <-chan time.Time {
		if d > lostMost {
			return nil // the renewal timer
		}
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch
	}, now)
	h.start()
	defer h.stop()
	h.tell()

	first := seat.next(t)
	mu.Lock()
	failing = 8
	mu.Unlock()
	first.ws.Close() // the socket is lost, and the API with it
	second := seat.next(t)
	second.send(t, event(4, "MAIN1", 9, false, ""))
	if l := h.line(t); l.Report != testGame+".9" {
		t.Fatalf("line = %+v", l)
	}
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(waits) != "[1s 2s 4s 8s 16s 30s 30s 30s 30s]" {
		t.Errorf("waited %v, want 1s doubling to 30s until the API answers", waits)
	}
}

// After a dial the next lost socket is retried after a second again.
func TestWatchRetriesSoonAfterADialThatWorked(t *testing.T) {
	seat := newFakeSeat(t)
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	c := &counted{answer: func() (api.GameAccess, error) { return access(seat.srv.URL, "mvm1", now.Add(time.Hour)), nil }}
	var mu sync.Mutex
	var waits []time.Duration
	h := newHarness(c.access, func(d time.Duration) <-chan time.Time {
		if d > lostMost {
			return nil
		}
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch
	}, now)
	h.start()
	defer h.stop()
	h.tell()
	for i := 0; i < 3; i++ {
		seat.next(t).ws.Close()
	}
	seat.next(t)
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(waits) != "[1s 1s 1s]" {
		t.Errorf("waited %v, want 1s after each socket that connected", waits)
	}
}
