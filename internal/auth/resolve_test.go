package auth

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func saveExpired(t *testing.T, c Config) {
	t.Helper()
	tok := &Token{AccessToken: "old", RefreshToken: "refresh-1", ExpiresAt: time.Now().Add(-time.Minute).Unix(), Issuer: c.Issuer, Email: "ada@example.com"}
	if err := Save(c.TokenPath(), tok); err != nil {
		t.Fatal(err)
	}
}

func TestAccessTokenRefreshesWhenExpired(t *testing.T) {
	f := newFakeIssuer(t)
	c := f.config(t)
	saveExpired(t, c)
	got, err := c.AccessToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if jti(got) != "access-refreshed-1" {
		t.Errorf("access token = %q", got)
	}
	saved, _ := Load(c.TokenPath())
	if saved.RefreshToken != "refresh-2" || saved.Email != "ada@example.com" {
		t.Errorf("saved = %+v (rotated refresh token and email must be kept)", saved)
	}
	// Valid now: no second refresh.
	if _, err := c.AccessToken(context.Background()); err != nil || f.refreshes.Load() != 1 {
		t.Errorf("refreshes = %d, err %v", f.refreshes.Load(), err)
	}
}

func TestEnvTokenWinsOverTheFile(t *testing.T) {
	f := newFakeIssuer(t)
	c := f.config(t)
	saveExpired(t, c)
	t.Setenv(EnvToken, "from-env")
	got, err := c.AccessToken(context.Background())
	if err != nil || got != "from-env" {
		t.Fatalf("got %q, %v", got, err)
	}
	if f.refreshes.Load() != 0 {
		t.Error("refreshed despite TIMEWALK_TOKEN")
	}
}

func TestAccessTokenWithNoSignIn(t *testing.T) {
	c := Config{Issuer: "http://127.0.0.1:1", ClientID: testClientID, Dir: t.TempDir()}
	t.Setenv(EnvToken, "")
	_, err := c.AccessToken(context.Background())
	if err == nil || !strings.Contains(err.Error(), "timewalk login") {
		t.Fatalf("err = %v", err)
	}
}

// Two processes refreshing at once send one refresh: the second waits on the
// lock, re-reads the file and finds the first one's token.
func TestConcurrentRefreshesRefreshOnce(t *testing.T) {
	f := newFakeIssuer(t)
	f.refreshDelay = 300 * time.Millisecond
	c := f.config(t)
	saveExpired(t, c)

	var cmds []*exec.Cmd
	var outs []*strings.Builder
	for range 2 {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHelperRefreshProcess$")
		cmd.Env = append(os.Environ(),
			"TIMEWALK_HELPER_REFRESH=1",
			"TIMEWALK_HELPER_ISSUER="+c.Issuer,
			"TIMEWALK_HELPER_DIR="+c.Dir,
			EnvToken+"=")
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds, outs = append(cmds, cmd), append(outs, &out)
	}
	for i, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("process %d: %v\n%s", i, err, outs[i])
		}
	}
	if n := f.refreshes.Load(); n != 1 {
		t.Fatalf("refreshes = %d, want 1", n)
	}
	for i, out := range outs {
		if !strings.Contains(out.String(), "TOKEN=access-refreshed-1") {
			t.Errorf("process %d got %q", i, out)
		}
	}
}

func TestHelperRefreshProcess(t *testing.T) {
	if os.Getenv("TIMEWALK_HELPER_REFRESH") != "1" {
		t.Skip("run by TestConcurrentRefreshesRefreshOnce")
	}
	c := Config{Issuer: os.Getenv("TIMEWALK_HELPER_ISSUER"), ClientID: testClientID, Dir: os.Getenv("TIMEWALK_HELPER_DIR")}
	got, err := c.AccessToken(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("TOKEN=%s\n", jti(got))
}

func TestLogoutRevokesAndRemovesTheFile(t *testing.T) {
	f := newFakeIssuer(t)
	c := f.config(t)
	saveExpired(t, c)
	if err := c.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.TokenPath()); !os.IsNotExist(err) {
		t.Errorf("token.json still there: %v", err)
	}
	if len(f.revoked) != 1 || f.revoked[0] != "refresh-1" {
		t.Errorf("revoked = %v", f.revoked)
	}
}
