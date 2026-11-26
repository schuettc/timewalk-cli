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
