package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/auth"
	"github.com/schuettc/timewalk-cli/internal/session"
)

// `timewalk watch` speaks the generated Claude Code mod's protocol: one JSON
// object per line, {"text": ..., "report": <token>} to start a turn with the
// text, or {"stop": ...} to end watch for good. `timewalk channel` pushes the
// same lines to pi. Both follow the signed-in player's live game on Claude's
// seat's events WebSocket on the game's MicroVM, for the game the harness
// session they run in owns (internal/session); run by hand, they stop.
// Neither asks the API while there is no game: each waits for `timewalk
// channel` to tell it that one of its session's calls succeeded (in pi in
// the process, for `timewalk watch` over ~/.timewalk/run/<session>.sock).

const (
	// renewBefore is how long before the endpoint token's expiresAt watch
	// asks for a new one and reconnects with it.
	renewBefore = 5 * time.Minute
	// renewAtLeast keeps a token that is already close to running out from
	// being renewed in a tight loop.
	renewAtLeast = time.Minute
	// lostFirst and lostMost bound the wait before reconnecting a lost socket,
	// asking again after an error, or finding the channel's signal socket.
	lostFirst = time.Second
	lostMost  = 30 * time.Second
)

// watchLine is one line of watch's output.
type watchLine struct {
	Text   string `json:"text,omitempty"`
	Report string `json:"report,omitempty"`
	Stop   string `json:"stop,omitempty"`
}

// seatEvent is the part of a SeatEvent (timewalk-table's api/openapi.yaml)
// watch reads: whether the game is over, and the seat's pending decision.
type seatEvent struct {
	View struct {
		Turn     int     `json:"turn"`
		Phase    string  `json:"phase"`
		GameOver bool    `json:"gameOver"`
		Winner   *string `json:"winner"`
		// You is the watched (Claude's) seat's side, Opponent the player's.
		You      eventSide `json:"you"`
		Opponent eventSide `json:"opponent"`
	} `json:"view"`
	Decision *struct {
		ID int `json:"id"`
	} `json:"decision"`
}

// eventSide is the part of a SeatView side the band shows.
type eventSide struct {
	Name string `json:"name"`
	Life int    `json:"life"`
}

// gameInfo is what the game server says of the game once: its snapshot, and
// each seat's deck slug.
type gameInfo struct {
	Snapshot string
	Decks    map[int]string
}

// eventConn is one events WebSocket: each Next is one message.
type eventConn interface {
	Next() ([]byte, error)
	Close() error
}

type watcher struct {
	access func(context.Context) (api.GameAccess, error)
	wake   <-chan struct{}
	// dial opens the seat's events socket; nil dials the MicroVM endpoint.
	dial  func(context.Context, api.GameAccess) (eventConn, error)
	emit  func(watchLine)
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	logf  func(string, ...any)
	// livePath, when set, is the session's live file, rewritten on each
	// event for the plugin's band; info reads the game's snapshot and decks
	// for it (nil asks the game server).
	livePath string
	info     func(context.Context, api.GameAccess) (gameInfo, error)
	infos    map[string]gameInfo
	// busy, when set, is whether a next_decision or choose call for the game
	// is in flight: a decision seen meanwhile is the one that call takes.
	busy func(game string) bool
	// activity, when set, is whether the pi session is working, as
	// channels.tools reports it: while it works a decision for Claude is
	// held back, and told once the session goes idle if it still waits.
	activity *sessionActivity

	// holds is the games where Claude holds the move, told "your move" once
	// for it; pushed the last decision told per game; reopened the games
	// whose socket opened again and has sent no decision since; ended the
	// games whose end was told; latest each game's latest event on its open
	// socket; told the last decision per game a "your move" was pushed for
	// (pushed also counts one an in-flight call took).
	holds    map[string]bool
	pushed   map[string]int
	reopened map[string]bool
	ended    map[string]bool
	latest   map[string]seatEvent
	told     map[string]int
}

// sessionActivity is whether the pi session is working (a turn or a
// background agent running), as channels.tools' activity report says, and a
// signal on each report. Before the first report it reads not working.
type sessionActivity struct {
	mu      sync.Mutex
	on      bool
	changed chan struct{}
}

func newSessionActivity() *sessionActivity {
	return &sessionActivity{changed: make(chan struct{}, 1)}
}

// set records one report and signals it.
func (a *sessionActivity) set(working bool) {
	a.mu.Lock()
	a.on = working
	a.mu.Unlock()
	select {
	case a.changed <- struct{}{}:
	default: // the watcher reads the state, not the count
	}
}

// working is the latest report; false before any.
func (a *sessionActivity) working() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.on
}

// keep makes the watcher's per-game maps.
func (w *watcher) keep() {
	if w.holds == nil {
		w.holds = map[string]bool{}
		w.pushed = map[string]int{}
		w.reopened = map[string]bool{}
		w.latest = map[string]seatEvent{}
		w.told = map[string]int{}
	}
	if w.ended == nil {
		w.ended = map[string]bool{}
	}
}

var (
	// errNoSession is a watcher run outside pi and Claude Code: no session owns a game it could follow.
	errNoSession = errors.New("no harness session")
	errRenew     = errors.New("token due for renewal")
	errEnded     = errors.New("game ended")
	// errMoved is the game no longer being this session's: another session took it over.
	errMoved = errors.New("game moved to another session")
)

// run waits to be told that one of its session's game calls succeeded, then
// asks for the session's game and follows it until it ends or moves, and
// waits again, until ctx is done or watch must stop. It asks the API nothing
// while it waits.
func (w *watcher) run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-w.wake:
		}
		if w.watch(ctx) {
			return nil
		}
	}
}

// watch asks for the session's live game and follows it, through renewals
// and lost sockets, until the game ends or moves or there is none; stop is
// true when ctx is done or watch must stop.
func (w *watcher) watch(ctx context.Context) (stop bool) {
	lost := lostFirst
	// followed is whether this wake has opened its game's socket: from then on
	// the player's turn sends no signal, so errors are retried until they pass.
	followed := false
	for {
		a, err := w.access(ctx)
		if ctx.Err() != nil {
			return true
		}
		var starting *api.GameStarting
		var wait time.Duration
		switch r, refused := api.IsRefused(err); {
		case err == nil:
		case errors.Is(err, errNoSession):
			w.emit(watchLine{Stop: "timewalk watch needs a pi or Claude Code session: run it from one"})
			return true
		case errors.Is(err, auth.ErrNotSignedIn):
			// A game call succeeds only signed in: the next signal finds the player signed in.
			w.logf("timewalk watch: %v", err)
			return false
		case refused && (r.Status == http.StatusUnauthorized || r.Status == http.StatusForbidden):
			w.logf("timewalk watch: %v", r)
			return false
		case errors.Is(err, api.ErrNoLiveGame):
			return false
		case errors.As(err, &starting):
			wait = starting.RetryAfter
		default:
			// A token that won't refresh, or the API out of reach: before a
			// game, asked again a few times, then left to the next signal.
			w.logf("timewalk watch: %v", err)
			if !followed && lost >= lostMost {
				return false
			}
			wait = lost
			lost = min(2*lost, lostMost)
		}
		if err == nil && a.State == "ended" {
			return false
		}
		if wait == 0 {
			var dialed bool
			dialed, err = w.follow(ctx, a)
			if dialed {
				followed = true
				lost = lostFirst
			}
			switch {
			case ctx.Err() != nil:
				return true
			case errors.Is(err, errRenew):
				lost = lostFirst
				continue
			case errors.Is(err, errEnded):
				return false
			case errors.Is(err, errMoved):
				w.emit(watchLine{
					Text:   fmt.Sprintf("timewalk: game %s moved to another session: stop playing it.", a.GameId),
					Report: a.GameId + ".moved",
				})
				return false
			default:
				w.logf("timewalk watch: game %s: %v", a.GameId, err)
				wait = lost
				lost = min(2*lost, lostMost)
			}
		}
		select {
		case <-ctx.Done():
			return true
		case <-w.after(wait):
		}
	}
}

// follow holds the seat's events socket until the game ends, the token is
// due for renewal, or the socket is lost; dialed is whether the socket opened.
func (w *watcher) follow(ctx context.Context, a api.GameAccess) (dialed bool, err error) {
	if w.ended[a.GameId] {
		return false, errEnded
	}
	dial := w.dial
	if dial == nil {
		dial = dialEvents
	}
	conn, err := dial(ctx, a)
	if err != nil {
		return false, err
	}
	w.keep()
	w.reopened[a.GameId] = true
	// what the last socket said is no guide to the game now
	delete(w.latest, a.GameId)
	return true, w.hold(ctx, a, conn)
}

// hold reads the opened socket until the game ends, the token is due for
// renewal, or the socket is lost.
func (w *watcher) hold(ctx context.Context, a api.GameAccess, conn eventConn) error {
	type message struct {
		data []byte
		err  error
	}
	messages := make(chan message)
	done := make(chan struct{})
	defer conn.Close()
	defer close(done)
	go func() {
		for {
			data, err := conn.Next()
			select {
			case messages <- message{data, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	renew := w.after(max(a.ExpiresAt.Sub(w.now())-renewBefore, renewAtLeast))
	var activity <-chan struct{}
	if w.activity != nil {
		activity = w.activity.changed
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-renew:
			return errRenew
		case <-activity:
			if err := w.idle(ctx, a); err != nil {
				return err
			}
		case m := <-messages:
			if m.err != nil {
				return m.err
			}
			if err := w.handle(ctx, a, m.data); err != nil {
				return err
			}
		}
	}
}

// handle prints what one event says, if anything: "your move" once per
// hand-over to Claude's seat, errEnded once the game ended, errMoved when the
// game is no longer this session's.
func (w *watcher) handle(ctx context.Context, a api.GameAccess, data []byte) error {
	game := a.GameId
	w.keep()
	if w.ended[game] {
		return errEnded
	}
	var e seatEvent
	if err := json.Unmarshal(data, &e); err != nil {
		w.logf("timewalk watch: game %s sent %.200s: %v", game, data, err)
		return nil
	}
	w.keepLive(ctx, a, e)
	w.latest[game] = e
	if e.View.GameOver {
		w.ended[game] = true
		w.emit(watchLine{Text: endText(game, e), Report: game + ".end"})
		return errEnded
	}
	// Claude's seat answering one decision gets the next at once while the
	// move stays Claude's: only an event with no decision hands it back.
	if e.Decision == nil {
		w.holds[game] = false
		return nil
	}
	// Claude's running next_decision or choose call takes this decision:
	// Claude has it, and a push would come after the turn, stale.
	if w.busy != nil && w.busy(game) {
		w.holds[game] = true
		w.pushed[game] = e.Decision.ID
		w.reopened[game] = false
		return nil
	}
	// The move may have gone to the player and back while the socket was
	// down: the first decision on a reopened socket is told unless it is the
	// one already told (re-sent after a renewal).
	if w.reopened[game] {
		w.reopened[game] = false
		if last, ok := w.pushed[game]; ok && last == e.Decision.ID {
			w.holds[game] = true
			return nil
		}
	} else if w.holds[game] {
		return nil
	}
	// While the pi session works, Claude may be about to take this decision:
	// the move is Claude's, and idle tells it if it still waits by then.
	if w.activity != nil && w.activity.working() {
		w.holds[game] = true
		return nil
	}
	return w.tell(ctx, game, e)
}

// idle tells the decision the game's latest event holds for Claude, once the
// pi session has gone idle, unless it was the last one told, the game is over,
// or Claude's call for it is still in flight. A decision an in-flight call
// seemed to take is told too: the call may have answered "not your move"
// before it arrived, and a missed wake stalls the game.
func (w *watcher) idle(ctx context.Context, a api.GameAccess) error {
	game := a.GameId
	w.keep()
	if w.activity.working() || w.ended[game] || (w.busy != nil && w.busy(game)) {
		return nil
	}
	e, ok := w.latest[game]
	if !ok || e.View.GameOver || e.Decision == nil {
		return nil
	}
	if last, told := w.told[game]; told && last == e.Decision.ID {
		return nil
	}
	return w.tell(ctx, game, e)
}

// tell pushes "your move" for e's decision, once access says the game is
// still this session's.
func (w *watcher) tell(ctx context.Context, game string, e seatEvent) error {
	// The socket's access was checked when it opened; another session may
	// have taken the game over since, so ask again before telling a move.
	switch a, err := w.access(ctx); {
	case errors.Is(err, api.ErrNoLiveGame), err == nil && a.GameId != game:
		return errMoved
	case err != nil:
		return err
	}
	w.holds[game] = true
	w.pushed[game] = e.Decision.ID
	w.told[game] = e.Decision.ID
	w.emit(watchLine{
		Text:   fmt.Sprintf("timewalk: your move in game %s (%s). Call next_decision for game %s, then choose.", game, where(e), game),
		Report: fmt.Sprintf("%s.%d", game, e.Decision.ID),
	})
	return nil
}

// keepLive rewrites the live file from one event, keeping the note count
// `timewalk note` wrote for this game.
func (w *watcher) keepLive(ctx context.Context, a api.GameAccess, e seatEvent) {
	if w.livePath == "" {
		return
	}
	if w.infos == nil {
		w.infos = map[string]gameInfo{}
	}
	info, ok := w.infos[a.GameId]
	if !ok {
		read := w.info
		if read == nil {
			read = httpGameInfo
		}
		var err error
		if info, err = read(ctx, a); err != nil {
			w.logf("timewalk watch: game %s: the band goes without its snapshot and decks: %v", a.GameId, err)
		}
		// Asked once per game either way: the band can do without them.
		w.infos[a.GameId] = info
	}
	claude, you := int(a.Seat), 3-int(a.Seat)
	s := liveState{
		GameID:    a.GameId,
		Snapshot:  info.Snapshot,
		BoardURL:  a.BoardUrl,
		Claude:    liveSide{Seat: claude, Deck: info.Decks[claude], Life: e.View.You.Life},
		You:       liveSide{Seat: you, Deck: info.Decks[you], Life: e.View.Opponent.Life},
		Turn:      e.View.Turn,
		Over:      e.View.GameOver,
		UpdatedAt: w.now(),
	}
	switch {
	case e.View.GameOver && e.View.Winner != nil && *e.View.Winner != "" && *e.View.Winner == e.View.You.Name:
		s.Winner = "claude"
	case e.View.GameOver && e.View.Winner != nil && *e.View.Winner != "" && *e.View.Winner == e.View.Opponent.Name:
		s.Winner = "you"
	case e.View.GameOver:
	case e.Decision != nil:
		s.Move = "claude"
	default:
		s.Move = "you"
	}
	if old, err := readLive(w.livePath); err == nil && old.GameID == a.GameId {
		s.Notes = old.Notes
	}
	if err := writeLive(w.livePath, s); err != nil {
		w.logf("timewalk watch: %v", err)
	}
}

// httpGameInfo asks the game's server for its rules (the snapshot) and both
// seats' decks, with the endpoint's token.
func httpGameInfo(ctx context.Context, a api.GameAccess) (gameInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	base := strings.TrimSuffix(a.Endpoint, "/")
	get := func(path string, into any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-aws-proxy-auth", a.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("GET %s answered %s", path, resp.Status)
		}
		return json.NewDecoder(resp.Body).Decode(into)
	}
	info := gameInfo{Decks: map[int]string{}}
	var rules struct {
		Snapshot string `json:"snapshot"`
	}
	if err := get("/rules", &rules); err != nil {
		return info, err
	}
	info.Snapshot = rules.Snapshot
	for _, seat := range []int{1, 2} {
		var d struct {
			Deck string `json:"deck"`
		}
		if err := get(fmt.Sprintf("/seats/%d/deck", seat), &d); err != nil {
			return info, err
		}
		info.Decks[seat] = d.Deck
	}
	return info, nil
}

// where is the game's position in a few words: turn 3, MAIN1.
func where(e seatEvent) string {
	if e.View.Phase == "" {
		return fmt.Sprintf("turn %d", e.View.Turn)
	}
	return fmt.Sprintf("turn %d, %s", e.View.Turn, e.View.Phase)
}

// noteSuggestion ends the game-end line: the notes are what the game's
// review reads of the player's view.
const noteSuggestion = "Suggest /timewalk note (or !timewalk note in pi) for anything Claude got wrong."

// endText is the game-end line. It names the winner by seat, never by the
// seat's name (a deck's, in a tournament): the watched seat is Claude, the
// other the player. A winner that is neither seat goes unnamed.
func endText(game string, e seatEvent) string {
	text := fmt.Sprintf("timewalk: game %s ended.", game)
	if e.View.Winner != nil && *e.View.Winner != "" {
		switch *e.View.Winner {
		case e.View.You.Name:
			text += " Claude won."
		case e.View.Opponent.Name:
			text += " The player won."
		}
	}
	return text + " " + noteSuggestion
}

// dialEvents opens wss://<endpoint>/seats/<seat>/events with the MicroVM
// endpoint's token in the subprotocols. Lambda's proxy may echo none back,
// which gorilla accepts.
func dialEvents(ctx context.Context, a api.GameAccess) (eventConn, error) {
	u := strings.TrimSuffix(a.Endpoint, "/")
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	u = fmt.Sprintf("%s/seats/%d/events", u, a.Seat)
	d := websocket.Dialer{
		// a suspended MicroVM wakes on the first call through its endpoint
		HandshakeTimeout: time.Minute,
		Subprotocols:     []string{"lambda-microvms", "lambda-microvms.authentication." + a.Token, "lambda-microvms.port.8080"},
	}
	ws, resp, err := d.DialContext(ctx, u, nil)
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("connect to %s/seats/%d/events: %s: %w", a.Endpoint, a.Seat, resp.Status, err)
		}
		return nil, fmt.Errorf("connect to %s/seats/%d/events: %w", a.Endpoint, a.Seat, err)
	}
	return wsConn{ws}, nil
}

type wsConn struct{ ws *websocket.Conn }

func (c wsConn) Next() ([]byte, error) {
	_, data, err := c.ws.ReadMessage()
	return data, err
}

func (c wsConn) Close() error { return c.ws.Close() }

// accessURL is the API's origin, for its plain HTTP routes: the MCP endpoint
// without its /mcp.
func accessURL() string {
	return strings.TrimSuffix(strings.TrimSuffix(apiURL(), "/"), "/mcp")
}

// liveWatcher is a watcher of the signed-in player's live game that the
// harness session named session owns, woken by wake; with no session it
// stops at once.
func liveWatcher(emit func(watchLine), log io.Writer, session string, wake <-chan struct{}) *watcher {
	if session == "" {
		wake = woken()
	}
	return &watcher{
		wake: wake,
		access: func(ctx context.Context) (api.GameAccess, error) {
			if session == "" {
				return api.GameAccess{}, errNoSession
			}
			token, err := authConfig().AccessToken(ctx)
			if err != nil {
				return api.GameAccess{}, err
			}
			return api.AccessClient{URL: accessURL(), Token: token}.LiveGameAccess(ctx, session)
		},
		emit:  emit,
		now:   time.Now,
		after: time.After,
		logf:  func(f string, a ...any) { fmt.Fprintf(log, f+"\n", a...) },
	}
}

// jsonLines writes each line as one JSON object and a newline.
func jsonLines(out io.Writer) func(watchLine) {
	var mu sync.Mutex
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return func(l watchLine) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(l)
	}
}

// signalContext is done on SIGINT or SIGTERM.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func runWatch(args []string, out io.Writer) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown argument %q\nusage: timewalk watch", args[0])
	}
	ctx, cancel := signalContext()
	defer cancel()
	id := session.FromEnv().ID
	wake := make(chan struct{}, 1)
	w := liveWatcher(jsonLines(out), os.Stderr, id, wake)
	if id != "" {
		w.livePath = livePath(authConfig().Dir, id)
		go hearSignals(ctx, signalPath(authConfig().Dir, id), wake, time.After)
	}
	return w.run(ctx)
}

// woken is a watcher's signals with one already sent.
func woken() chan struct{} {
	c := make(chan struct{}, 1)
	c <- struct{}{}
	return c
}

// hearSignals connects to the channel's signal socket at path and passes
// each game line to wake, connecting again after it waits on after while the
// channel isn't up or once it goes, until ctx is done.
func hearSignals(ctx context.Context, path string, wake chan<- struct{}, after func(time.Duration) <-chan time.Time) {
	var d net.Dialer
	lost := lostFirst
	for {
		if c, err := d.DialContext(ctx, "unix", path); err == nil {
			lost = lostFirst
			stop := context.AfterFunc(ctx, func() { c.Close() })
			sc := bufio.NewScanner(c)
			for sc.Scan() {
				if sc.Text() != "game" {
					continue
				}
				select {
				case wake <- struct{}{}:
				default: // one waiting signal is as good as two
				}
			}
			stop()
			c.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-after(lost):
		}
		lost = min(2*lost, lostMost)
	}
}
