package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A stateless server like the timewalk API: whoami answers its caller's id
// and lists as JSON text, and a request with no bearer token is a 401.
func fakeAPI(t *testing.T) *httptest.Server {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "timewalk", Version: "test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "whoami"}, func(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
		writer := req.Extra.Header.Get("Authorization") == "Bearer writer-token"
		text, _ := json.Marshal(map[string]any{"userId": "user_123", "writer": writer, "reader": !writer})
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil, nil
	})
	// session answers the Timewalk-Session header its call carried.
	mcp.AddTool(server, &mcp.Tool{Name: "session"}, func(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: req.Extra.Header.Get("Timewalk-Session")}}}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, `{"error":"sign in with timewalk login"}`, http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWhoamiSendsTheBearerToken(t *testing.T) {
	srv := fakeAPI(t)
	for token, writer := range map[string]bool{"writer-token": true, "reader-token": false} {
		id, err := Client{URL: srv.URL, Token: token}.Whoami(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if id.UserID != "user_123" || id.Writer != writer || id.Reader == writer {
			t.Errorf("%s: whoami = %+v", token, id)
		}
	}
}

func TestA401IsARefusalNamingTheTool(t *testing.T) {
	srv := fakeAPI(t)
	_, err := Client{URL: srv.URL, Token: ""}.CallTool(context.Background(), "whoami", nil)
	var refused *Refused
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want a *Refused", err)
	}
	if refused.Tool != "whoami" || refused.Status != http.StatusUnauthorized || !strings.Contains(refused.Message, "timewalk login") {
		t.Errorf("refused = %+v", refused)
	}
}

func TestEveryCallCarriesTheSession(t *testing.T) {
	srv := fakeAPI(t)
	c := Client{URL: srv.URL, Token: "reader-token", Session: "s1"}
	res, err := c.Call(context.Background(), &mcp.CallToolParams{Name: "session"})
	if err != nil {
		t.Fatal(err)
	}
	if text := resultText(res); text != "s1" || res.IsError {
		t.Errorf("session tool answered %q (isError %t), want s1", text, res.IsError)
	}
	raw, err := Client{URL: srv.URL, Token: "reader-token"}.CallTool(context.Background(), "session", nil)
	if err != nil || string(raw) != `""` {
		t.Errorf("with no session: %s, %v; want no header", raw, err)
	}
}

func TestListToolsAnswersTheAPIsTools(t *testing.T) {
	srv := fakeAPI(t)
	tools, err := Client{URL: srv.URL, Token: "reader-token", Session: "s1"}.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "session,whoami" {
		t.Errorf("tools = %v", names)
	}
	_, err = Client{URL: srv.URL}.ListTools(context.Background())
	if r, ok := IsRefused(err); !ok || r.Status != http.StatusUnauthorized {
		t.Errorf("with no token: %v, want a 401 refusal", err)
	}
}
