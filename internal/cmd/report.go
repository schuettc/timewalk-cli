package cmd

import (
	"errors"
	"io"
)

const reportUsage = `usage:
  timewalk report held|landed <token>
  timewalk report turn-ended
  timewalk report activity working|idle`

// runReport takes the generated mod's reports on watch's lines and the
// session's turns. It checks their form and records nothing yet: it exists so
// the mod's calls succeed.
func runReport(args []string, _ io.Writer) error {
	switch {
	case len(args) == 2 && (args[0] == "held" || args[0] == "landed") && args[1] != "":
		return nil
	case len(args) == 1 && args[0] == "turn-ended":
		return nil
	case len(args) == 2 && args[0] == "activity" && (args[1] == "working" || args[1] == "idle"):
		return nil
	}
	return errors.New(reportUsage)
}
