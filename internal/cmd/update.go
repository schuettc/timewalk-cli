package cmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/schuettc/timewalk-cli/internal/update"
)

const updateUsage = "usage: timewalk update [--channel stable|dev] [--check]"

// Seams for tests: the self-update, the path of the binary it replaces, and
// running that binary's `setup pi`.
var (
	updateRun        = update.Run
	updateExecutable = func() (string, error) {
		p, err := os.Executable()
		if err != nil {
			return "", err
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		return p, nil
	}
	execSetupPi = func(exe string, out io.Writer) error {
		c := exec.Command(exe, "setup", "pi")
		c.Stdout, c.Stderr = out, out
		return c.Run()
	}
)

// runUpdate replaces the running timewalk with the newest release of its
// channel, then, when pi has the timewalk channel, runs the new binary's
// `setup pi` so pi's skill and its guide come from the release just installed.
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
	// The path is taken before the swap: on Windows the running exe is moved
	// aside to .old and the new one takes this path.
	exe, exeErr := updateExecutable()
	if err := updateRun(opts); err != nil {
		return err
	}
	if opts.Check {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !hasPiChannel(home) {
		return nil
	}
	if exeErr != nil {
		fmt.Fprintf(out, "could not refresh pi's timewalk skill (%v): run `timewalk setup pi`, then /reload in pi\n", exeErr)
		return nil
	}
	if err := execSetupPi(exe, out); err != nil {
		fmt.Fprintf(out, "`timewalk setup pi` failed (%v): run it yourself, then /reload in pi\n", err)
	}
	return nil
}
