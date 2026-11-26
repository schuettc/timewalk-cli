package auth

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestDefaultConfigUsesTheFixedPort(t *testing.T) {
	c := DefaultConfig()
	if c.Port != 8767 {
		t.Fatalf("port = %d, want 8767 (the redirect URI registered with Clerk)", c.Port)
	}
	if got := c.RedirectURI(); got != "http://127.0.0.1:8767/callback" {
		t.Fatalf("redirect URI = %q", got)
	}
}

func TestLoginBrowserExchangesTheCodeWithItsVerifier(t *testing.T) {
	f := newFakeIssuer(t)
	c := f.config(t)
	var opened string
	// The "browser" follows the authorize URL, which redirects to the loopback listener.
	open := func(u string) error {
		opened = u
		go func() {
			resp, err := http.Get(u)
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	var out bytes.Buffer
	tok, err := c.LoginBrowser(context.Background(), &out, open)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), opened) {
		t.Errorf("the authorize URL was not printed: %q", out.String())
	}
	if !strings.Contains(opened, fmt.Sprintf("redirect_uri=http%%3A%%2F%%2F127.0.0.1%%3A%d%%2Fcallback", c.Port)) {
		t.Errorf("authorize URL %q does not redirect to the configured port", opened)
	}
	if jti(tok.AccessToken) != "access-code" || tok.RefreshToken != "refresh-1" {
		t.Errorf("token = %+v", tok)
	}
	if tok.Email != "ada@example.com" || tok.Sub != "user_123" {
		t.Errorf("user = %q %q", tok.Email, tok.Sub)
	}
	saved, err := Load(c.TokenPath())
	if err != nil || saved.RefreshToken != "refresh-1" {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
}

func TestLoginBrowserRefusesAPortInUse(t *testing.T) {
	f := newFakeIssuer(t)
	c := f.config(t)
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.Port))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, err = c.LoginBrowser(context.Background(), &bytes.Buffer{}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("err = %v", err)
	}
}
