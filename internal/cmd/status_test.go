package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/schuettc/timewalk-cli/internal/auth"
)

// useConfig points the commands at a temp ~/.timewalk and the given issuer and API.
func useConfig(t *testing.T, issuer, api string) auth.Config {
	t.Helper()
	c := auth.Config{Issuer: issuer, ClientID: "client_test", Port: 0, Dir: t.TempDir()}
	origC, origA := authConfig, apiURL
	authConfig = func() auth.Config { return c }
	apiURL = func() string { return api }
	t.Cleanup(func() { authConfig, apiURL = origC, origA })
	t.Setenv(auth.EnvToken, "")
	return c
}

func TestStatusCheckFailureWritesCheckJSON(t *testing.T) {
	// The issuer is unreachable, so the refresh fails.
	c := useConfig(t, "http://127.0.0.1:1", "")
	if err := auth.Save(c.TokenPath(), &auth.Token{AccessToken: "a", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour).Unix(), Issuer: c.Issuer}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run([]string{"status", "--check"}, &out); err == nil {
		t.Fatal("status --check succeeded with a failing refresh")
	}
	data, err := os.ReadFile(c.CheckPath())
	if err != nil {
		t.Fatal(err)
	}
	var check struct{ At, Error string }
	if err := json.Unmarshal(data, &check); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339, check.At); err != nil || check.Error == "" {
		t.Errorf("check.json = %s", data)
	}
}

func TestStatusCheckWithNoSignInWritesCheckJSON(t *testing.T) {
	c := useConfig(t, "http://127.0.0.1:1", "")
	if err := Run([]string{"status", "--check"}, &bytes.Buffer{}); err == nil {
		t.Fatal("status --check succeeded with no sign-in")
	}
	data, _ := os.ReadFile(c.CheckPath())
	if !strings.Contains(string(data), "timewalk login") {
		t.Errorf("check.json = %q", data)
	}
}

func TestStatusCheckSuccessRemovesCheckJSON(t *testing.T) {
	c := useConfig(t, "http://127.0.0.1:1", "")
	if err := auth.Save(c.TokenPath(), &auth.Token{AccessToken: "a", RefreshToken: "r", ExpiresAt: time.Now().Add(23 * time.Hour).Unix(), Issuer: c.Issuer}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.CheckPath(), []byte(`{"at":"x","error":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run([]string{"status", "--check"}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.CheckPath()); !os.IsNotExist(err) {
		t.Errorf("check.json still there after a good check: %v", err)
	}
}

// Every tester can play once signed in; the writers and readers lists are
// only the game store's, so status names them on a line of their own. A
// writer is a contributor, and the Contributing line says whether you are one.
func TestStatusSaysYouCanPlayAndNamesTheStoreAccess(t *testing.T) {
	for _, row := range []struct {
		whoami, store, contributing string
	}{
		{`{"userId":"user_123","writer":false,"reader":false}`, "Game store: none", "Contributing: not yet. Ask the person who invited you to make you a contributor; see play.timewalk.gg/contribute"},
		{`{"userId":"user_123","writer":true,"reader":false}`, "Game store: writer", "Contributing: yes. Ask Claude to draft or fix a playbook, a decklist or a snapshot; see play.timewalk.gg/contribute"},
	} {
		server := mcp.NewServer(&mcp.Implementation{Name: "timewalk", Version: "test"}, nil)
		mcp.AddTool(server, &mcp.Tool{Name: "whoami"}, func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: row.whoami}}}, nil, nil
		})
		api := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))

		c := useConfig(t, "http://127.0.0.1:1", api.URL)
		if err := auth.Save(c.TokenPath(), &auth.Token{AccessToken: "a", ExpiresAt: time.Now().Add(24 * time.Hour).Unix(), Sub: "user_123", Email: "ada@example.com", Issuer: c.Issuer}); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := Run([]string{"status"}, &out)
		api.Close()
		if err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		for _, want := range []string{"ada@example.com", "user_123", "You can play.", row.store, row.contributing} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("status printed %q, missing %q", out.String(), want)
			}
		}
		if strings.Contains(out.String(), "Access:") {
			t.Errorf("status printed %q, still saying Access:", out.String())
		}
	}
}
