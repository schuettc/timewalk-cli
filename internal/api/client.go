// Package api calls the timewalk API, a remote MCP server, over streamable
// HTTP with the caller's bearer token.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

// Client is one call's connection settings.
type Client struct {
	URL   string
	Token string
	// HTTP is the base client; nil uses one with a 60s timeout.
	HTTP *http.Client
}

// CallTool connects, calls one tool and returns its result: the structured
// content when there is some, else the text (as JSON when it parses).
func (c Client) CallTool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	base := c.HTTP
	if base == nil {
		base = &http.Client{Timeout: 60 * time.Second}
	}
	httpClient := *base
	rt := httpClient.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	httpClient.Transport = bearer{base: rt, token: c.Token}

	transport := &mcp.StreamableClientTransport{
		Endpoint:   c.URL,
		HTTPClient: &httpClient,
		// The API is stateless (one Lambda answer per request): no stream to keep open.
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "timewalk-cli", Version: buildinfo.Version}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", c.URL, err)
	}
	defer session.Close()

	if args == nil {
		args = map[string]any{}
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("call %s: %w", name, err)
	}
	text := resultText(res)
	if res.IsError {
		return nil, fmt.Errorf("%s: %s", name, text)
	}
	if res.StructuredContent != nil {
		return json.Marshal(res.StructuredContent)
	}
	if json.Valid([]byte(text)) {
		return json.RawMessage(text), nil
	}
	return json.Marshal(text)
}

func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// Identity is whoami's answer: who the token is for and its lists.
type Identity struct {
	UserID string `json:"userId"`
	Writer bool   `json:"writer"`
	Reader bool   `json:"reader"`
}

// Whoami calls the API's whoami tool.
func (c Client) Whoami(ctx context.Context) (Identity, error) {
	raw, err := c.CallTool(ctx, "whoami", nil)
	if err != nil {
		return Identity{}, err
	}
	var id Identity
	if err := json.Unmarshal(raw, &id); err != nil {
		return Identity{}, fmt.Errorf("whoami answered %s: %w", raw, err)
	}
	return id, nil
}

type bearer struct {
	base  http.RoundTripper
	token string
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(req)
}
