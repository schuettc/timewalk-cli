package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Token is token.json: the tokens and who they are for.
type Token struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken,omitempty"`
	TokenType    string `json:"tokenType,omitempty"`
	// ExpiresAt is when the access token runs out, in unix seconds.
	ExpiresAt int64  `json:"expiresAt"`
	Scope     string `json:"scope,omitempty"`
	Sub       string `json:"sub,omitempty"`
	Email     string `json:"email,omitempty"`
	Issuer    string `json:"issuer,omitempty"`
	ClientID  string `json:"clientId,omitempty"`
}

// skew is how early an access token counts as run out.
const skew = 60

// Expired reports whether the access token has run out (or will within a minute).
func (t *Token) Expired(now int64) bool { return now >= t.ExpiresAt-skew }

// Load reads token.json; a missing file is an error satisfying os.ErrNotExist.
func Load(path string) (*Token, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t Token
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, err
	}
	if t.AccessToken == "" {
		return nil, errors.New(path + " holds no access token")
	}
	return &t, nil
}

// Save writes token.json mode 600 in a directory mode 700. It writes a temp
// file beside it and renames it over, so a reader never sees half a token.
func Save(path string, t *Token) error {
	return WritePrivate(path, t)
}

// WritePrivate writes v as JSON to path, readable only by its owner.
func WritePrivate(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*") // CreateTemp makes it 0600
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(append(data, '\n'))
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Clear removes token.json; a missing file is fine.
func Clear(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// jwtClaims decodes a JWT's payload without checking its signature: the CLI
// only reads who it is for; the API checks the signature.
func jwtClaims(jwt string) map[string]any {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if json.Unmarshal(b, &claims) != nil {
		return nil
	}
	return claims
}

// Subject is the user id a JWT is for, or "".
func Subject(jwt string) string {
	s, _ := jwtClaims(jwt)["sub"].(string)
	return s
}
