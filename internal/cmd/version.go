package cmd

import (
	"fmt"
	"io"

	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

func runVersion(_ []string, out io.Writer) error {
	_, err := fmt.Fprintln(out, buildinfo.Version)
	return err
}
