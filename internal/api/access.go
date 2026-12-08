package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/schuettc/timewalk-cli/internal/api/httpapi"
)

// The API's plain HTTP routes beside /mcp, called through the client
// internal/api/httpapi generates from api/timewalk-api.yaml.

// GameAccess is a live game's MicroVM endpoint, the caller's seat and its token.
type GameAccess = httpapi.GameAccess

// ErrNoLiveGame is the API's 404: no live game owned by the calling session.
var ErrNoLiveGame = errors.New("no live game")

// GameStarting is the API's 503: the game's MicroVM is being launched.
type GameStarting struct {
	RetryAfter time.Duration
	Message    string
}

func (s *GameStarting) Error() string {
	return fmt.Sprintf("the game is starting (%s); try again in %s", s.Message, s.RetryAfter)
}

// AccessClient calls the API's access routes. URL is the API's origin,
// https://mcp.timewalk.gg, with no /mcp.
type AccessClient struct {
	URL   string
	Token string
	// HTTP is the base client; nil uses one with a 30s timeout.
	HTTP *http.Client
}

const liveAccessRoute = "games/live/access"

// LiveGameAccess asks for the access of the caller's one live game, when
// the harness session named session owns it; any other answers ErrNoLiveGame.
func (c AccessClient) LiveGameAccess(ctx context.Context, session string) (GameAccess, error) {
	client, err := routesClient(c.URL, c.Token, c.HTTP)
	if err != nil {
		return GameAccess{}, err
	}
	res, err := client.GetLiveGameAccessWithResponse(ctx, &httpapi.GetLiveGameAccessParams{Session: &session})
	if err != nil {
		return GameAccess{}, fmt.Errorf("GET %s: %w", liveAccessRoute, err)
	}
	message := func(e *httpapi.Error) string {
		if e != nil && e.Error != "" {
			return e.Error
		}
		return strings.TrimSpace(string(res.Body))
	}
	switch code := res.StatusCode(); {
	case code == http.StatusOK && res.JSON200 != nil:
		return *res.JSON200, nil
	case code == http.StatusNotFound:
		return GameAccess{}, ErrNoLiveGame
	case code == http.StatusServiceUnavailable:
		s := &GameStarting{RetryAfter: 5 * time.Second, Message: message(res.JSON503)}
		if h := res.Headers503; h != nil && h.RetryAfter != nil && *h.RetryAfter > 0 {
			s.RetryAfter = time.Duration(*h.RetryAfter) * time.Second
		}
		return GameAccess{}, s
	case code == http.StatusUnauthorized:
		return GameAccess{}, &Refused{Tool: liveAccessRoute, Status: code, Message: message(res.JSON401)}
	case code == http.StatusForbidden:
		return GameAccess{}, &Refused{Tool: liveAccessRoute, Status: code, Message: message(res.JSON403)}
	default:
		return GameAccess{}, fmt.Errorf("GET %s: %s: %.200s", liveAccessRoute, res.Status(), res.Body)
	}
}

// routesClient is the generated client for the API's origin url, sending
// token as the bearer when there is one; a nil doer has a 30s timeout.
func routesClient(url, token string, doer *http.Client) (*httpapi.ClientWithResponses, error) {
	if doer == nil {
		doer = &http.Client{Timeout: 30 * time.Second}
	}
	return httpapi.NewClientWithResponses(strings.TrimSuffix(url, "/")+"/",
		httpapi.WithHTTPClient(doer),
		httpapi.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			return nil
		}))
}

// errorText is an error answer's words: its JSON error, else its body.
func errorText(e *httpapi.Error, body []byte) string {
	if e != nil && e.Error != "" {
		return e.Error
	}
	return strings.TrimSpace(string(body))
}
