// Package api calls the timewalk API, a remote MCP server, over streamable
// HTTP with the caller's bearer token.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

// Client is one call's connection settings.
type Client struct {
	URL   string
	Token string
	// Session is the calling harness session's id, sent as the
	// Timewalk-Session header on every request when set: the API makes the
	// game a game tool plays that session's.
	Session string
	// HTTP is the base client; nil uses one with a 60s timeout.
	HTTP *http.Client
}

// SessionHeader names the caller's session to the API.
const SessionHeader = "Timewalk-Session"

// connect opens one MCP session with the API; what names the call in a
// refusal. The caller closes the session.
func (c Client) connect(ctx context.Context, what string) (*mcp.ClientSession, *refusal, error) {
	base := c.HTTP
	if base == nil {
		base = &http.Client{Timeout: 60 * time.Second}
	}
	httpClient := *base
	rt := httpClient.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	seen := &refusal{}
	httpClient.Transport = bearer{base: rt, token: c.Token, session: c.Session, seen: seen}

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
		if r := seen.get(what); r != nil {
			return nil, nil, r
		}
		return nil, nil, fmt.Errorf("connect to %s: %w", c.URL, err)
	}
	return session, seen, nil
}

// ListTools answers the tools the API offers this caller.
func (c Client) ListTools(ctx context.Context) ([]*mcp.Tool, error) {
	session, seen, err := c.connect(ctx, "tools/list")
	if err != nil {
		return nil, err
	}
	defer session.Close()
	var tools []*mcp.Tool
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			if r := seen.get("tools/list"); r != nil {
				return nil, r
			}
			return nil, fmt.Errorf("list tools: %w", err)
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

// Call calls one tool and returns the API's result as it sent it, an error
// result included. A tool the API doesn't offer this caller, sent as a
// JSON-RPC error, is a *Refused with Status 0.
func (c Client) Call(ctx context.Context, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	name := params.Name
	session, seen, err := c.connect(ctx, name)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	if params.Arguments == nil {
		p := *params
		p.Arguments = map[string]any{}
		params = &p
	}
	res, err := session.CallTool(ctx, params)
	if err != nil {
		if r := seen.get(name); r != nil {
			return nil, r
		}
		if notOffered(name, err.Error()) {
			return nil, &Refused{Tool: name, Message: err.Error()}
		}
		return nil, fmt.Errorf("call %s: %w", name, err)
	}
	return res, nil
}

// NotOffered reports whether res is the API's answer to a tool it doesn't
// offer this caller.
func NotOffered(name string, res *mcp.CallToolResult) bool {
	return res.IsError && notOffered(name, resultText(res))
}

// CallTool connects, calls one tool and returns its result: the structured
// content when there is some, else the text (as JSON when it parses).
func (c Client) CallTool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error) {
	if args == nil {
		args = map[string]any{}
	}
	res, err := c.Call(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, err
	}
	text := resultText(res)
	if res.IsError {
		if notOffered(name, text) {
			return nil, &Refused{Tool: name, Message: text}
		}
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

// Refused is the API turning a call down: an HTTP 401 (no or bad token) or
// 403 (not on the allowlist), or a tool it doesn't offer this caller (a
// writers' tool called by a reader isn't registered for them; Status is 0).
type Refused struct {
	Tool    string
	Status  int
	Message string
}

func (r *Refused) Error() string {
	if r.Status == 0 {
		return fmt.Sprintf("timewalk refused %s: the API does not offer it to you (%s); uploading and keeping are for writers only", r.Tool, r.Message)
	}
	return fmt.Sprintf("timewalk refused %s: %d %s: %s", r.Tool, r.Status, http.StatusText(r.Status), r.Message)
}

// IsRefused reports whether err is the API refusing a call.
func IsRefused(err error) (*Refused, bool) {
	var r *Refused
	ok := errors.As(err, &r)
	return r, ok
}

// notOffered is the TypeScript SDK's answer to a tool the server didn't
// register for this caller: "Tool <name> not found" (as an error result or a
// JSON-RPC error, depending on the SDK version).
func notOffered(name, text string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower("tool "+name+" not found"))
}

// refusal keeps the first 401 or 403 the transport saw, with its body, since
// the go-sdk's error carries only the status text.
type refusal struct {
	mu      sync.Mutex
	status  int
	message string
}

func (r *refusal) set(status int, body []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status != 0 {
		return
	}
	r.status = status
	r.message = strings.TrimSpace(string(body))
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		r.message = e.Error
	}
}

func (r *refusal) get(tool string) *Refused {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == 0 {
		return nil
	}
	return &Refused{Tool: tool, Status: r.status, Message: r.message}
}

type bearer struct {
	base    http.RoundTripper
	token   string
	session string
	seen    *refusal
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	if b.session != "" {
		req.Header.Set(SessionHeader, b.session)
	}
	resp, err := b.base.RoundTrip(req)
	if err == nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		b.seen.set(resp.StatusCode, body)
	}
	return resp, err
}

// The games tools. Each answer's shape is the one timewalk-table's
// cloud/src/tools returns as JSON text.

// Presigned is presign_game_upload's answer: a PUT link per file name.
type Presigned struct {
	URLs             map[string]string `json:"urls"`
	ExpiresInSeconds int               `json:"expiresInSeconds"`
	Folder           string            `json:"folder"`
}

// PresignGameUpload asks for PUT links for the named files of a game.
func (c Client) PresignGameUpload(ctx context.Context, id, snapshot string, files []string) (Presigned, error) {
	var p Presigned
	err := c.call(ctx, "presign_game_upload", map[string]any{"id": id, "snapshot": snapshot, "files": files}, &p)
	return p, err
}

// Recorded is record_game's answer: rows written per table.
type Recorded struct {
	ID           string         `json:"id"`
	Snapshot     string         `json:"snapshot"`
	Rows         map[string]int `json:"rows"`
	BytesScanned int64          `json:"bytesScanned"`
}

// RecordGame records an uploaded game, replacing any rows it had.
func (c Client) RecordGame(ctx context.Context, id, snapshot string) (Recorded, error) {
	var r Recorded
	err := c.call(ctx, "record_game", map[string]any{"id": id, "snapshot": snapshot}, &r)
	return r, err
}

// SearchResult is search_games's answer. A null value is a nil pointer.
type SearchResult struct {
	Columns      []string             `json:"columns"`
	Rows         []map[string]*string `json:"rows"`
	RowCount     int                  `json:"rowCount"`
	Truncated    bool                 `json:"truncated"`
	BytesScanned int64                `json:"bytesScanned"`
}

// SearchGames runs one read-only statement; raw is the tool's JSON as sent.
func (c Client) SearchGames(ctx context.Context, sql string) (res SearchResult, raw json.RawMessage, err error) {
	raw, err = c.CallTool(ctx, "search_games", map[string]any{"sql": sql})
	if err != nil {
		return res, nil, err
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return res, raw, fmt.Errorf("search_games answered %.200s: %w", raw, err)
	}
	return res, raw, nil
}

// ReadGame returns read_game's JSON as sent: {game, review, files}.
func (c Client) ReadGame(ctx context.Context, id string) (json.RawMessage, error) {
	return c.CallTool(ctx, "read_game", map[string]any{"id": id})
}

// Kept is keep_suggestions's answer: KeptBy is the signed-in user that kept
// them, ApprovedBy the login named as who approved keeping them.
type Kept struct {
	ID         string `json:"id"`
	Kept       []int  `json:"kept"`
	KeptBy     string `json:"keptBy"`
	ApprovedBy string `json:"approvedBy"`
	KeptAt     string `json:"keptAt"`
}

// KeepSuggestions marks a game's review suggestions kept, approved by the
// login approvedBy (the API stores it in approved_by, beside kept_by).
func (c Client) KeepSuggestions(ctx context.Context, id string, numbers []int, approvedBy string) (Kept, error) {
	var k Kept
	err := c.call(ctx, "keep_suggestions", map[string]any{"id": id, "suggestions": numbers, "approvedBy": approvedBy}, &k)
	return k, err
}

func (c Client) call(ctx context.Context, name string, args map[string]any, into any) error {
	raw, err := c.CallTool(ctx, name, args)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("%s answered %.200s: %w", name, raw, err)
	}
	return nil
}

// Note is leave_note's answer: where the note was kept, and the game's note
// count after it. Turn and Decision are nil when the API has none (a game
// that has ended has no pending decision).
type Note struct {
	GameID   string  `json:"gameId"`
	Turn     *int    `json:"turn"`
	Decision *string `json:"decision"`
	Count    int     `json:"count"`
}

// LeaveNote keeps a note on game, or, with game "", on the live game of the
// session the client names.
func (c Client) LeaveNote(ctx context.Context, text, game string) (Note, error) {
	args := map[string]any{"text": text}
	if game != "" {
		args["game"] = game
	}
	var n Note
	err := c.call(ctx, "leave_note", args, &n)
	return n, err
}

// GameFiles is game_files's answer: a presigned GET link per file the store
// keeps for the game.
type GameFiles struct {
	GameID   string `json:"gameId"`
	Snapshot string `json:"snapshot"`
	Files    []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"files"`
}

// GameFilesOf asks for GET links to every file of a stored game.
func (c Client) GameFilesOf(ctx context.Context, game string) (GameFiles, error) {
	var f GameFiles
	err := c.call(ctx, "game_files", map[string]any{"game": game}, &f)
	return f, err
}
