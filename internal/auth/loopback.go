package auth

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// loginTimeout is how long the browser sign-in waits for the callback.
const loginTimeout = 5 * time.Minute

type callback struct {
	code, state, err string
}

// LoginBrowser signs in with the authorization code flow and PKCE (S256):
// it listens on 127.0.0.1:Port, prints the authorize URL and asks open to
// show it, waits for the redirect to /callback, exchanges the code with its
// verifier and saves the tokens.
func (c Config) LoginBrowser(ctx context.Context, out io.Writer, open func(string) error) (*Token, error) {
	e, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if e.Authorization == "" {
		return nil, fmt.Errorf("%s names no authorization endpoint", c.Issuer)
	}

	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.Port))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return nil, fmt.Errorf("port %d is already in use, and sign-in needs it (Clerk only redirects there). "+
				"Stop what is using it (lsof -nP -iTCP:%d) or run `timewalk login --device`", c.Port, c.Port)
		}
		return nil, err
	}
	results := make(chan callback, 1)
	srv := &http.Server{Handler: callbackHandler(results), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()

	verifier, state := newVerifier(), newState()
	authURL, err := url.Parse(e.Authorization)
	if err != nil {
		return nil, err
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", c.ClientID)
	q.Set("redirect_uri", c.RedirectURI())
	q.Set("scope", Scope)
	q.Set("state", state)
	q.Set("code_challenge", challenge(verifier))
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	fmt.Fprintf(out, "Sign in in your browser. If it doesn't open, visit:\n  %s\n", authURL)
	if err := open(authURL.String()); err != nil {
		fmt.Fprintf(out, "Could not open a browser (%v).\n", err)
	}

	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	var cb callback
	select {
	case cb = <-results:
	case <-ctx.Done():
		return nil, errors.New("sign-in timed out: run `timewalk login` to try again")
	}
	if cb.err != "" {
		return nil, fmt.Errorf("sign-in failed: %s", cb.err)
	}
	if cb.state != state {
		return nil, errors.New("sign-in failed: the callback's state does not match this sign-in")
	}
	tr, err := c.requestToken(ctx, e, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {cb.code},
		"redirect_uri":  {c.RedirectURI()},
		"code_verifier": {verifier},
	})
	if err != nil {
		return nil, fmt.Errorf("sign-in failed: %w", err)
	}
	return c.saveNew(ctx, e, tr)
}

func callbackHandler(results chan<- callback) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		cb := callback{code: q.Get("code"), state: q.Get("state")}
		switch {
		case q.Get("error") != "":
			cb.err = q.Get("error")
			if d := q.Get("error_description"); d != "" {
				cb.err += " (" + d + ")"
			}
		case cb.code == "" || cb.state == "":
			cb.err = "the callback carried no code"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if cb.err != "" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, "<!doctype html><title>timewalk</title><h1>Sign-in failed</h1><p>%s</p><p>Run <code>timewalk login</code> to try again.</p>", html.EscapeString(cb.err))
		} else {
			fmt.Fprint(w, "<!doctype html><title>timewalk</title><h1>Signed in to timewalk</h1><p>You can close this tab.</p>")
		}
		select {
		case results <- cb:
		default: // only the first callback counts
		}
	})
	return mux
}

// OpenBrowser shows url in the default browser without waiting for it.
func OpenBrowser(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
