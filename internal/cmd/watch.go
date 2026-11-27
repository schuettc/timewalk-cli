package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

const (
	// noGameEvery is how often watch asks again while there is no live game,
	// or after a game has ended.
	noGameEvery = 30 * time.Second
	// renewBefore is how long before the endpoint token's expiresAt watch
	// asks for a new one and reconnects with it.
	renewBefore = 5 * time.Minute
	// renewAtLeast keeps a token that is already close to running out from
	// being renewed in a tight loop.
	renewAtLeast = time.Minute
	// lostFirst and lostMost bound the wait before reconnecting a lost socket.
	lostFirst = time.Second
	lostMost  = noGameEvery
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
	} `json:"view"`
	Decision *struct {
		ID int `json:"id"`
	} `json:"decision"`
}

// eventConn is one events WebSocket: each Next is one message.
type eventConn interface {
	Next() ([]byte, error)
	Close() error
}

type watcher struct {
	access func(context.Context) (api.GameAccess, error)
	// dial opens the seat's events socket; nil dials the MicroVM endpoint.
	dial  func(context.Context, api.GameAccess) (eventConn, error)
	emit  func(watchLine)
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	logf  func(string, ...any)

	// told is the last decision prompted per game, ended the games whose end was told.
	told  map[string]int
	ended map[string]bool
}

var (
	// errNoSession is a watcher run outside pi and Claude Code: no session owns a game it could follow.
	errNoSession = errors.New("no harness session")
	errRenew     = errors.New("token due for renewal")
	errEnded     = errors.New("game ended")
	// errMoved is the game no longer being this session's: another session took it over.
	errMoved = errors.New("game moved to another session")
)

// run follows the live game until ctx is done or watch must stop.
func (w *watcher) run(ctx context.Context) error {
	if w.told == nil {
		w.told = map[string]int{}
	}
	if w.ended == nil {
		w.ended = map[string]bool{}
	}
	lost := lostFirst
	for {
		a, err := w.access(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var starting *api.GameStarting
		var wait time.Duration
		switch r, refused := api.IsRefused(err); {
		case err == nil:
		case errors.Is(err, errNoSession):
			w.emit(watchLine{Stop: "timewalk watch needs a pi or Claude Code session: run it from one"})
			return nil
		case errors.Is(err, auth.ErrNotSignedIn):
			w.emit(watchLine{Stop: "timewalk is not signed in: run `timewalk login`, then start a new session"})
			return nil
		case refused && (r.Status == http.StatusUnauthorized || r.Status == http.StatusForbidden):
			w.emit(watchLine{Stop: r.Error()})
			return nil
		case errors.Is(err, api.ErrNoLiveGame):
			wait = noGameEvery
		case errors.As(err, &starting):
			wait = starting.RetryAfter
		default:
			w.logf("timewalk watch: %v", err)
			wait = noGameEvery
		}
		if err == nil && a.State == "ended" {
			wait = noGameEvery
		}
		if wait == 0 {
			err = w.follow(ctx, a)
			switch {
			case ctx.Err() != nil:
				return nil
			case errors.Is(err, errRenew):
				lost = lostFirst
				continue
			case errors.Is(err, errEnded), errors.Is(err, errMoved):
				lost = lostFirst
				wait = noGameEvery
			default:
				w.logf("timewalk watch: game %s: %v", a.GameId, err)
				wait = lost
				lost = min(2*lost, lostMost)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-w.after(wait):
		}
	}
}

// follow holds the seat's events socket until the game ends, the token is
// due for renewal, or the socket is lost.
func (w *watcher) follow(ctx context.Context, a api.GameAccess) error {
	if w.ended[a.GameId] {
		return errEnded
	}
	dial := w.dial
	if dial == nil {
		dial = dialEvents
	}
	conn, err := dial(ctx, a)
	if err != nil {
		return err
	}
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
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-renew:
			return errRenew
		case m := <-messages:
			if m.err != nil {
				return m.err
			}
			if err := w.handle(ctx, a.GameId, m.data); err != nil {
				return err
			}
		}
	}
}

// handle prints what one event says, if anything: errEnded once the game
// ended, errMoved when the game is no longer this session's.
func (w *watcher) handle(ctx context.Context, game string, data []byte) error {
	var e seatEvent
	if err := json.Unmarshal(data, &e); err != nil {
		w.logf("timewalk watch: game %s sent %.200s: %v", game, data, err)
		return nil
	}
	if e.View.GameOver {
		if !w.ended[game] {
			w.ended[game] = true
			w.emit(watchLine{Text: endText(game, e), Report: game + ".end"})
		}
		return errEnded
	}
	if e.Decision == nil {
		return nil
	}
	if last, ok := w.told[game]; ok && last == e.Decision.ID {
		return nil
	}
	// The socket's access was checked when it opened; another session may
	// have taken the game over since, so ask again before telling a move.
	switch a, err := w.access(ctx); {
	case errors.Is(err, api.ErrNoLiveGame), err == nil && a.GameId != game:
		return errMoved
	case err != nil:
		return err
	}
	w.told[game] = e.Decision.ID
	w.emit(watchLine{
		Text:   fmt.Sprintf("timewalk: your move in game %s (%s). Call next_decision for game %s, then choose.", game, where(e), game),
		Report: fmt.Sprintf("%s.%d", game, e.Decision.ID),
	})
	return nil
}

// where is the game's position in a few words: turn 3, MAIN1.
func where(e seatEvent) string {
	if e.View.Phase == "" {
		return fmt.Sprintf("turn %d", e.View.Turn)
	}
	return fmt.Sprintf("turn %d, %s", e.View.Turn, e.View.Phase)
}

func endText(game string, e seatEvent) string {
	text := fmt.Sprintf("timewalk: game %s ended.", game)
	if e.View.Winner != nil && *e.View.Winner != "" {
		text += fmt.Sprintf(" %s won.", *e.View.Winner)
	}
	return text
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
// harness session named session owns; with no session it stops.
func liveWatcher(emit func(watchLine), log io.Writer, session string) *watcher {
	return &watcher{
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
	return liveWatcher(jsonLines(out), os.Stderr, session.FromEnv().ID).run(ctx)
}
