package cmd

import (
	"fmt"
	"io"

	"github.com/schuettc/timewalk-cli/internal/update"
)

const updateUsage = "usage: timewalk update [--channel stable|dev] [--check]"

// runUpdate replaces the running timewalk with the newest release of its channel.
func runUpdate(args []string, out io.Writer) error {
	opts := update.Options{Out: out}
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--channel" && i+1 < len(args):
			opts.Channel = args[i+1]
			i++
		case args[i] == "--check":
			opts.Check = true
		default:
			return fmt.Errorf("%s", updateUsage)
		}
	}
	return update.Run(opts)
}
