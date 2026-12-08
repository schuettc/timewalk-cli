package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/schuettc/timewalk-cli/internal/api/httpapi"
)

// The routes `timewalk sim` plays simulated games with: POST /sim/games and
// GET /sim/games/{id} (a writer's game whose two seats are both Claude), and
// the hosted seasons its games are checked against (/seasons, and a deck's
// playbook from /seasons/{snapshot}/{deck}).

// SimGameInput is POST /sim/games's body.
type SimGameInput = httpapi.SimGameInput

// SimGame is where a simulated game stands: starting, playing or over.
type SimGame = httpapi.SimGame

// Season is one hosted season with its decks.
type Season = httpapi.Season

// ErrNoSimGame is GET /sim/games/{id}'s 404: no such game of the caller's
// (another's, or one gone unrecorded).
var ErrNoSimGame = errors.New("no such simulated game")

// QuotaFull is POST /sim/games's 409: every game server is in use, and
// nothing was started.
type QuotaFull struct{ Message string }

func (q *QuotaFull) Error() string { return "no game server free: " + q.Message }

// SimRefused is POST /sim/games's 400: the game asked for isn't one the API
// starts (a snapshot not hosted, a deck not in it), with its words.
type SimRefused struct{ Message string }

func (r *SimRefused) Error() string { return "the API refused the game: " + r.Message }

// SimClient calls the sim routes. URL is the API's origin,
// https://mcp.timewalk.gg, with no /mcp.
type SimClient struct {
	URL   string
	Token string
	// HTTP is the base client; nil uses one with a 30s timeout.
	HTTP *http.Client
}

const simRoute = "sim/games"

// StartSimGame starts a simulated game and answers its id.
func (c SimClient) StartSimGame(ctx context.Context, in SimGameInput) (string, error) {
	client, err := routesClient(c.URL, c.Token, c.HTTP)
	if err != nil {
		return "", err
	}
	res, err := client.StartSimGameWithResponse(ctx, in)
	if err != nil {
		return "", fmt.Errorf("POST %s: %w", simRoute, err)
	}
	switch code := res.StatusCode(); {
	case code == http.StatusCreated && res.JSON201 != nil:
		return res.JSON201.GameId, nil
	case code == http.StatusConflict:
		return "", &QuotaFull{Message: errorText(res.JSON409, res.Body)}
	case code == http.StatusBadRequest:
		return "", &SimRefused{Message: errorText(res.JSON400, res.Body)}
	case code == http.StatusUnauthorized:
		return "", &Refused{Tool: "POST " + simRoute, Status: code, Message: errorText(res.JSON401, res.Body)}
	case code == http.StatusForbidden:
		return "", &Refused{Tool: "POST " + simRoute, Status: code, Message: errorText(res.JSON403, res.Body)}
	default:
		return "", fmt.Errorf("POST %s: %s: %.200s", simRoute, res.Status(), res.Body)
	}
}

// SimGame answers where the caller's simulated game id stands.
func (c SimClient) SimGame(ctx context.Context, id string) (SimGame, error) {
	client, err := routesClient(c.URL, c.Token, c.HTTP)
	if err != nil {
		return SimGame{}, err
	}
	res, err := client.GetSimGameWithResponse(ctx, id)
	if err != nil {
		return SimGame{}, fmt.Errorf("GET %s/%s: %w", simRoute, id, err)
	}
	switch code := res.StatusCode(); {
	case code == http.StatusOK && res.JSON200 != nil:
		return *res.JSON200, nil
	case code == http.StatusNotFound:
		return SimGame{}, ErrNoSimGame
	case code == http.StatusUnauthorized:
		return SimGame{}, &Refused{Tool: "GET " + simRoute, Status: code, Message: errorText(res.JSON401, res.Body)}
	case code == http.StatusForbidden:
		return SimGame{}, &Refused{Tool: "GET " + simRoute, Status: code, Message: errorText(res.JSON403, res.Body)}
	default:
		return SimGame{}, fmt.Errorf("GET %s/%s: %s: %.200s", simRoute, id, res.Status(), res.Body)
	}
}

// Seasons answers the hosted seasons with their decks; it needs no token.
func (c SimClient) Seasons(ctx context.Context) ([]Season, error) {
	client, err := routesClient(c.URL, c.Token, c.HTTP)
	if err != nil {
		return nil, err
	}
	res, err := client.GetSeasonsWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("GET seasons: %w", err)
	}
	if res.StatusCode() != http.StatusOK || res.JSON200 == nil {
		return nil, fmt.Errorf("GET seasons: %s: %.200s", res.Status(), res.Body)
	}
	return res.JSON200.Seasons, nil
}

// Playbook answers a hosted deck's playbook.md, whole.
func (c SimClient) Playbook(ctx context.Context, snapshot, deck string) (string, error) {
	client, err := routesClient(c.URL, c.Token, c.HTTP)
	if err != nil {
		return "", err
	}
	res, err := client.GetDeckWithResponse(ctx, snapshot, deck)
	if err != nil {
		return "", fmt.Errorf("GET seasons/%s/%s: %w", snapshot, deck, err)
	}
	if res.StatusCode() != http.StatusOK || res.JSON200 == nil {
		return "", fmt.Errorf("GET seasons/%s/%s: %s: %.200s", snapshot, deck, res.Status(), res.Body)
	}
	return res.JSON200.Playbook, nil
}
