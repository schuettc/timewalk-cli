package auth

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// EnvToken, when set, is the access token every command uses instead of token.json.
const EnvToken = "TIMEWALK_TOKEN"

// ErrNotSignedIn says there is no sign-in to use.
var ErrNotSignedIn = errors.New("not signed in: run `timewalk login` (or `timewalk login --device`)")

// AccessToken is the bearer token for the API: TIMEWALK_TOKEN when set,
// else the cached access token, refreshed under the lock when it has run
// out. It never opens a browser.
func (c Config) AccessToken(ctx context.Context) (string, error) {
	if tok := os.Getenv(EnvToken); tok != "" {
		return tok, nil
	}
	t, err := Load(c.TokenPath())
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotSignedIn
	}
	if err != nil {
		return "", err
	}
	if !t.Expired(time.Now().Unix()) {
		return t.AccessToken, nil
	}
	t, _, err = c.RefreshUnderLock(ctx, func(t *Token, now int64) bool { return t.Expired(now) })
	if err != nil {
		return "", err
	}
	return t.AccessToken, nil
}

// RefreshUnderLock refreshes token.json when needs(token, now) holds. It
// takes an exclusive lock on token.json.lock and re-reads the file first,
// so when another process has just refreshed, its token is used and no
// second refresh is sent (a rotated refresh token would undo the other's).
// refreshed is false when the re-read token no longer needs one.
func (c Config) RefreshUnderLock(ctx context.Context, needs func(t *Token, now int64) bool) (tok *Token, refreshed bool, err error) {
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(c.TokenPath()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return nil, false, fmt.Errorf("lock token.json: %w", err)
	}
	defer unlockFile(f)

	t, err := Load(c.TokenPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, ErrNotSignedIn
	}
	if err != nil {
		return nil, false, err
	}
	if !needs(t, time.Now().Unix()) {
		return t, false, nil
	}
	if t.RefreshToken == "" {
		return nil, false, errors.New("token.json has no refresh token: run `timewalk login`")
	}
	if t.Issuer != "" && strings.TrimSuffix(t.Issuer, "/") != strings.TrimSuffix(c.Issuer, "/") {
		return nil, false, fmt.Errorf("token.json is for %s, not %s: run `timewalk login`", t.Issuer, c.Issuer)
	}
	e, err := c.Discover(ctx)
	if err != nil {
		return nil, false, err
	}
	tr, err := c.requestToken(ctx, e, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.RefreshToken}})
	if err != nil {
		return nil, false, fmt.Errorf("refresh the sign-in: %w", err)
	}
	next := c.fromResponse(tr, t)
	if err := Save(c.TokenPath(), next); err != nil {
		return nil, false, fmt.Errorf("save the refreshed sign-in: %w", err)
	}
	return next, true, nil
}

// saveNew saves the tokens of a fresh sign-in, with the user's email from
// the id token or, failing that, the userinfo endpoint.
func (c Config) saveNew(ctx context.Context, e Endpoints, tr *tokenResponse) (*Token, error) {
	t := c.fromResponse(tr, nil)
	if t.Email == "" && e.Userinfo != "" {
		t.Email = c.userinfoEmail(ctx, e.Userinfo, t.AccessToken)
	}
	if err := Save(c.TokenPath(), t); err != nil {
		return nil, fmt.Errorf("save the sign-in: %w", err)
	}
	return t, nil
}

// fromResponse turns a token answer into token.json, keeping what the
// answer leaves out (the refresh token, the email) from prev.
func (c Config) fromResponse(tr *tokenResponse, prev *Token) *Token {
	t := &Token{
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		TokenType:    tr.TokenType,
		ExpiresAt:    time.Now().Unix() + tr.ExpiresIn,
		Scope:        tr.Scope,
		Issuer:       c.Issuer,
		ClientID:     c.ClientID,
	}
	if t.TokenType == "" {
		t.TokenType = "Bearer"
	}
	if id := jwtClaims(tr.IDToken); id != nil {
		t.Sub, _ = id["sub"].(string)
		t.Email, _ = id["email"].(string)
	}
	if t.Sub == "" {
		t.Sub = Subject(tr.AccessToken)
	}
	if prev != nil {
		if t.RefreshToken == "" {
			t.RefreshToken = prev.RefreshToken
		}
		if t.Email == "" {
			t.Email = prev.Email
		}
		if t.Sub == "" {
			t.Sub = prev.Sub
		}
	}
	return t
}

// userinfoEmail asks the userinfo endpoint for the email; "" on any failure.
func (c Config) userinfoEmail(ctx context.Context, endpoint, access string) string {
	req, err := newBearerGet(ctx, endpoint, access)
	if err != nil {
		return ""
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var info struct {
		Email string `json:"email"`
	}
	if resp.StatusCode != 200 || decodeJSON(resp.Body, &info) != nil {
		return ""
	}
	return info.Email
}

// Logout revokes the refresh token where the issuer offers revocation
// (RFC 7009; a failure is ignored) and removes token.json.
func (c Config) Logout(ctx context.Context) error {
	if t, err := Load(c.TokenPath()); err == nil && t.RefreshToken != "" {
		if e, err := c.Discover(ctx); err == nil && e.Revocation != "" {
			_ = c.postForm(ctx, e.Revocation, url.Values{
				"token":           {t.RefreshToken},
				"token_type_hint": {"refresh_token"},
				"client_id":       {c.ClientID},
			}, nil)
		}
	}
	return Clear(c.TokenPath())
}
