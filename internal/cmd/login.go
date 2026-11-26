package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/schuettc/timewalk-cli/internal/auth"
	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

// authConfig and apiURL are this build's channel; tests point them elsewhere.
var (
	authConfig = auth.DefaultConfig
	apiURL     = func() string { return buildinfo.APIURL }
)

// openBrowser shows the sign-in page; a test seam.
var openBrowser = auth.OpenBrowser

func runLogin(args []string, out io.Writer) error {
	device := false
	for _, a := range args {
		switch a {
		case "--device":
			device = true
		default:
			return fmt.Errorf("unknown argument %q\nusage: timewalk login [--device]", a)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c := authConfig()
	var (
		tok *auth.Token
		err error
	)
	if device {
		tok, err = c.LoginDevice(ctx, out)
	} else {
		tok, err = c.LoginBrowser(ctx, out, openBrowser)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Signed in as %s.\n", who(tok.Email, tok.Sub))
	if os.Getenv(auth.EnvToken) != "" {
		fmt.Fprintf(out, "Note: %s is set, and commands use it instead of this sign-in.\n", auth.EnvToken)
	}
	return nil
}

// who names a user by email and id, whichever are known.
func who(email, sub string) string {
	switch {
	case email != "" && sub != "":
		return fmt.Sprintf("%s (%s)", email, sub)
	case email != "":
		return email
	case sub != "":
		return sub
	}
	return "an unknown user"
}
