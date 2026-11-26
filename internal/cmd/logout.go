package cmd

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/schuettc/timewalk-cli/internal/auth"
)

func runLogout(args []string, out io.Writer) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: timewalk logout")
	}
	if err := authConfig().Logout(context.Background()); err != nil {
		return err
	}
	fmt.Fprintln(out, "Signed out on this machine.")
	if os.Getenv(auth.EnvToken) != "" {
		fmt.Fprintf(out, "%s is still set, and commands still use it.\n", auth.EnvToken)
	}
	return nil
}
