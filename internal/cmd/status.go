package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/schuettc/timewalk-cli/internal/api"
	"github.com/schuettc/timewalk-cli/internal/auth"
)

// checkRefreshBelow is when `status --check` refreshes. Run hourly against
// Clerk's day-long access tokens, the first check to refresh sees 17 to 18
// hours left, so a failed refresh leaves at least 17 hours to sign in again.
const checkRefreshBelow = 18 * time.Hour

func runStatus(args []string, out io.Writer) error {
	check := false
	for _, a := range args {
		switch a {
		case "--check":
			check = true
		default:
			return fmt.Errorf("unknown argument %q\nusage: timewalk status [--check]", a)
		}
	}
	if check {
		return runCheck(out)
	}
	ctx := context.Background()
	c := authConfig()

	if env := os.Getenv(auth.EnvToken); env != "" {
		fmt.Fprintf(out, "Using %s (user %s).\n", auth.EnvToken, who("", auth.Subject(env)))
	} else {
		t, err := auth.Load(c.TokenPath())
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(out, "Not signed in. Run `timewalk login` (or `timewalk login --device`).")
			return auth.ErrNotSignedIn
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Signed in as %s.\n", who(t.Email, t.Sub))
	}

	token, err := c.AccessToken(ctx)
	if err != nil {
		return err
	}
	id, err := api.Client{URL: apiURL(), Token: token}.Whoami(ctx)
	if err != nil {
		fmt.Fprintln(out, "Game store: unknown (the timewalk API did not answer)")
		return err
	}
	fmt.Fprintln(out, "You can play.")
	switch {
	case id.Writer:
		fmt.Fprintln(out, "Game store: writer (you can upload and search games)")
	case id.Reader:
		fmt.Fprintln(out, "Game store: reader (you can search games but not upload)")
	default:
		fmt.Fprintln(out, "Game store: none (needed only to upload or search games)")
	}
	if id.Writer {
		fmt.Fprintln(out, "Contributing: yes. Ask Claude to draft or fix a playbook, a decklist or a snapshot; see play.timewalk.gg/contribute")
	} else {
		fmt.Fprintln(out, "Contributing: not yet. Ask the person who invited you to make you a contributor; see play.timewalk.gg/contribute")
	}
	return nil
}

// runCheck renews the token file's sign-in when it is close to running out,
// never opening a browser. A failure exits non-zero and is written to
// check.json for `just match` to show; a success removes check.json.
func runCheck(out io.Writer) error {
	c := authConfig()
	t, refreshed, err := c.RefreshUnderLock(context.Background(), func(t *auth.Token, now int64) bool {
		return time.Duration(t.ExpiresAt-now)*time.Second < checkRefreshBelow
	})
	if err != nil {
		if werr := writeCheck(c, err); werr != nil {
			return fmt.Errorf("%w (and writing %s failed: %v)", err, c.CheckPath(), werr)
		}
		return err
	}
	if err := os.Remove(c.CheckPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	left := time.Until(time.Unix(t.ExpiresAt, 0)).Round(time.Minute)
	if refreshed {
		fmt.Fprintf(out, "Sign-in renewed: %s left.\n", left)
	} else {
		fmt.Fprintf(out, "Sign-in good: %s left.\n", left)
	}
	return nil
}

func writeCheck(c auth.Config, cause error) error {
	return auth.WritePrivate(c.CheckPath(), struct {
		At    string `json:"at"`
		Error string `json:"error"`
	}{time.Now().UTC().Format(time.RFC3339), cause.Error()})
}
