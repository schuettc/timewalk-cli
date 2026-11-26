// Package auth signs the timewalk CLI in to Clerk as a public OAuth client
// (no client secret): the authorization code flow with PKCE on a fixed
// loopback port, the device code flow (RFC 8628) for machines with no
// browser, the token file and its refresh under a file lock.
package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

// LoopbackPort is the port of the redirect URI registered with Clerk,
// http://127.0.0.1:8767/callback. It is fixed: Clerk's redirect allowlist
// would not match another.
const LoopbackPort = 8767

// Scope is what the CLI asks for; offline_access brings the refresh token.
const Scope = "openid profile email offline_access"

// Config is one Clerk instance and client, and where the tokens live.
type Config struct {
	Issuer   string
	ClientID string
	// Port is the loopback port for the browser sign-in (LoopbackPort; tests
	// use a free one).
	Port int
	// Dir holds token.json and check.json (~/.timewalk).
	Dir string
	// HTTP makes every call to Clerk; nil uses a client with a 30s timeout,
	// so a hung connection never hangs an unattended check.
	HTTP *http.Client

	// sleep waits between device code polls; nil waits for real.
	sleep func(context.Context, time.Duration) error
}

// DefaultConfig is this build's channel: its issuer and client id from
// buildinfo, the fixed port and ~/.timewalk.
func DefaultConfig() Config {
	dir := ".timewalk"
	if home, err := os.UserHomeDir(); err == nil {
		dir = filepath.Join(home, ".timewalk")
	}
	return Config{Issuer: buildinfo.Issuer, ClientID: buildinfo.ClientID, Port: LoopbackPort, Dir: dir}
}

// RedirectURI is where the browser sign-in comes back to.
func (c Config) RedirectURI() string {
	return fmt.Sprintf("http://127.0.0.1:%d/callback", c.Port)
}

// TokenPath is ~/.timewalk/token.json.
func (c Config) TokenPath() string { return filepath.Join(c.Dir, "token.json") }

// CheckPath is ~/.timewalk/check.json, written by a failed `status --check`.
func (c Config) CheckPath() string { return filepath.Join(c.Dir, "check.json") }

func (c Config) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// Endpoints are the issuer's OAuth endpoints, from its metadata.
type Endpoints struct {
	Authorization string `json:"authorization_endpoint"`
	Token         string `json:"token_endpoint"`
	Device        string `json:"device_authorization_endpoint"`
	Revocation    string `json:"revocation_endpoint"`
	Userinfo      string `json:"userinfo_endpoint"`
}

// Discover reads the issuer's /.well-known/oauth-authorization-server (RFC 8414).
func (c Config) Discover(ctx context.Context) (Endpoints, error) {
	u := strings.TrimSuffix(c.Issuer, "/") + "/.well-known/oauth-authorization-server"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Endpoints{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return Endpoints{}, fmt.Errorf("read sign-in settings from %s: %w", c.Issuer, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return Endpoints{}, fmt.Errorf("read sign-in settings from %s: %d %s", c.Issuer, resp.StatusCode, body)
	}
	var e Endpoints
	if err := json.Unmarshal(body, &e); err != nil {
		return Endpoints{}, fmt.Errorf("read sign-in settings from %s: %w", c.Issuer, err)
	}
	if e.Token == "" {
		return Endpoints{}, fmt.Errorf("%s names no token endpoint", u)
	}
	return e, nil
}

// tokenResponse is the token endpoint's answer, success or error.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`

	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// oauthError is an error the token endpoint named (RFC 6749 5.2).
type oauthError struct {
	Code, Description string
}

func (e *oauthError) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

// postForm POSTs a form to an OAuth endpoint and decodes the JSON answer
// into v; an error answer comes back as *oauthError.
func (c Config) postForm(ctx context.Context, endpoint string, form url.Values, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e tokenResponse
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			return &oauthError{Code: e.Error, Description: e.ErrorDescription}
		}
		return fmt.Errorf("%s answered %d: %s", endpoint, resp.StatusCode, body)
	}
	if v == nil {
		return nil
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%s answered with something other than JSON: %s", endpoint, body)
	}
	return nil
}

// requestToken calls the token endpoint with one grant.
func (c Config) requestToken(ctx context.Context, e Endpoints, form url.Values) (*tokenResponse, error) {
	form.Set("client_id", c.ClientID)
	var tr tokenResponse
	if err := c.postForm(ctx, e.Token, form, &tr); err != nil {
		return nil, err
	}
	if tr.AccessToken == "" {
		return nil, fmt.Errorf("%s answered with no access token", e.Token)
	}
	return &tr, nil
}

func newBearerGet(ctx context.Context, endpoint, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }
