package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testClientID = "client_test"

// fakeIssuer is a fake Clerk instance: discovery, authorize, token (code,
// refresh and device grants), device authorization and revocation.
type fakeIssuer struct {
	srv *httptest.Server

	mu         sync.Mutex
	challenges map[string]string // code -> code_challenge
	redirects  map[string]string // code -> redirect_uri
	tokenForms []url.Values

	// deviceReplies are the token endpoint's answers to the device grant, in
	// order; the last one repeats.
	deviceReplies []string
	devicePolls   int

	refreshes    atomic.Int32
	refreshDelay time.Duration
	refreshFail  bool
	revoked      []string
	noRevocation bool
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	f := &fakeIssuer{challenges: map[string]string{}, redirects: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		doc := map[string]string{
			"issuer":                        f.srv.URL,
			"authorization_endpoint":        f.srv.URL + "/oauth/authorize",
			"token_endpoint":                f.srv.URL + "/oauth/token",
			"device_authorization_endpoint": f.srv.URL + "/oauth/device",
			"userinfo_endpoint":             f.srv.URL + "/oauth/userinfo",
		}
		if !f.noRevocation {
			doc["revocation_endpoint"] = f.srv.URL + "/oauth/revoke"
		}
		_ = json.NewEncoder(w).Encode(doc)
	})
	// authorize approves at once: it redirects back with a code tied to the
	// challenge, as Clerk does once the user has signed in.
	mux.HandleFunc("/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != testClientID || q.Get("response_type") != "code" ||
			q.Get("code_challenge_method") != "S256" || q.Get("scope") != Scope {
			http.Error(w, "bad authorize request: "+r.URL.RawQuery, http.StatusBadRequest)
			return
		}
		code := fmt.Sprintf("code-%d", time.Now().UnixNano())
		f.mu.Lock()
		f.challenges[code] = q.Get("code_challenge")
		f.redirects[code] = q.Get("redirect_uri")
		f.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code="+code+"&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.tokenForms = append(f.tokenForms, r.PostForm)
		f.mu.Unlock()
		if r.PostForm.Get("client_id") != testClientID {
			writeOAuthError(w, "invalid_client")
			return
		}
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			code := r.PostForm.Get("code")
			f.mu.Lock()
			challenge, redirect := f.challenges[code], f.redirects[code]
			f.mu.Unlock()
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if challenge == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge ||
				r.PostForm.Get("redirect_uri") != redirect {
				writeOAuthError(w, "invalid_grant")
				return
			}
			writeTokens(w, "access-code", "refresh-1", 86400)
		case "refresh_token":
			f.refreshes.Add(1)
			time.Sleep(f.refreshDelay)
			if f.refreshFail || r.PostForm.Get("refresh_token") == "" {
				writeOAuthError(w, "invalid_grant")
				return
			}
			n := f.refreshes.Load()
			writeTokens(w, fmt.Sprintf("access-refreshed-%d", n), fmt.Sprintf("refresh-%d", n+1), 86400)
		case "urn:ietf:params:oauth:grant-type:device_code":
			if r.PostForm.Get("device_code") != "dev-code" {
				writeOAuthError(w, "invalid_grant")
				return
			}
			f.mu.Lock()
			i := min(f.devicePolls, len(f.deviceReplies)-1)
			reply := f.deviceReplies[i]
			f.devicePolls++
			f.mu.Unlock()
			if reply != "ok" {
				writeOAuthError(w, reply)
				return
			}
			writeTokens(w, "access-device", "refresh-device", 86400)
		default:
			writeOAuthError(w, "unsupported_grant_type")
		}
	})
	mux.HandleFunc("/oauth/device", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("client_id") != testClientID || r.PostForm.Get("scope") != Scope {
			writeOAuthError(w, "invalid_request")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code":               "dev-code",
			"user_code":                 "WDJB-MJHT",
			"verification_uri":          f.srv.URL + "/device",
			"verification_uri_complete": f.srv.URL + "/device?user_code=WDJB-MJHT",
			"expires_in":                600,
			"interval":                  5,
		})
	})
	mux.HandleFunc("/oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.revoked = append(f.revoked, r.PostForm.Get("token"))
		f.mu.Unlock()
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func writeOAuthError(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// writeTokens answers with an access token and an id token whose payloads
// carry the user, as Clerk's do.
func writeTokens(w http.ResponseWriter, access, refresh string, expiresIn int) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":  fakeJWT(map[string]any{"sub": "user_123", "jti": access}),
		"id_token":      fakeJWT(map[string]any{"sub": "user_123", "email": "ada@example.com"}),
		"refresh_token": refresh,
		"token_type":    "Bearer",
		"expires_in":    expiresIn,
		"scope":         Scope,
	})
}

func fakeJWT(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(b) + ".sig"
}

// jti reads back the marker writeTokens put in an access token.
func jti(access string) string {
	if c := jwtClaims(access); c != nil {
		s, _ := c["jti"].(string)
		return s
	}
	return ""
}

func (f *fakeIssuer) config(t *testing.T) Config {
	return Config{
		Issuer:   f.srv.URL,
		ClientID: testClientID,
		Port:     freePort(t),
		Dir:      t.TempDir(),
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, p, _ := net.SplitHostPort(l.Addr().String())
	n, _ := strconv.Atoi(p)
	return n
}
