package cmd

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schuettc/timewalk-cli/internal/update"
)

// stubUpdate replaces the self-update and the exec of the new binary's setup,
// returning the binary paths setup was run with.
func stubUpdate(t *testing.T, setupErr error) *[]string {
	t.Helper()
	oldRun, oldSetup, oldExe := updateRun, execSetupPi, updateExecutable
	t.Cleanup(func() { updateRun, execSetupPi, updateExecutable = oldRun, oldSetup, oldExe })
	updateRun = func(opts update.Options) error {
		_, _ = io.WriteString(opts.Out, "updated timewalk 0.6.1 -> 0.6.2\n")
		return nil
	}
	updateExecutable = func() (string, error) { return "/opt/bin/timewalk", nil }
	var calls []string
	execSetupPi = func(exe string, out io.Writer) error {
		calls = append(calls, exe)
		_, _ = io.WriteString(out, "setup output\n")
		return setupErr
	}
	return &calls
}

func TestUpdateRunsTheNewBinarysSetupWhenPiHasTheChannel(t *testing.T) {
	home := tempHome(t)
	writeFile(t, filepath.Join(home, ".pi", "agent", "channels.json"),
		`{"channelServers": {"timewalk": {"command": "timewalk", "args": ["channel"]}}}`)
	calls := stubUpdate(t, nil)

	var out bytes.Buffer
	if err := Run([]string{"update"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(*calls) != 1 || (*calls)[0] != "/opt/bin/timewalk" {
		t.Errorf("setup ran with %v, want [/opt/bin/timewalk]", *calls)
	}
	if !strings.Contains(out.String(), "setup output") {
		t.Errorf("setup's output not passed through:\n%s", out.String())
	}
}

func TestUpdateLeavesPiAloneWithoutTheChannel(t *testing.T) {
	home := tempHome(t)
	writeFile(t, filepath.Join(home, ".pi", "agent", "channels.json"),
		`{"channelServers": {"muster": {"command": "muster"}}}`)
	calls := stubUpdate(t, nil)

	if err := Run([]string{"update"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Errorf("setup ran with %v, want not at all", *calls)
	}
}

func TestUpdateCheckNeverRunsSetup(t *testing.T) {
	home := tempHome(t)
	writeFile(t, filepath.Join(home, ".pi", "agent", "channels.json"),
		`{"channelServers": {"timewalk": {"command": "timewalk", "args": ["channel"]}}}`)
	calls := stubUpdate(t, nil)
	if err := Run([]string{"update", "--check"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Errorf("--check ran setup with %v", *calls)
	}
}

func TestUpdateReportsAFailedSetupWithoutFailing(t *testing.T) {
	home := tempHome(t)
	writeFile(t, filepath.Join(home, ".pi", "agent", "channels.json"),
		`{"channelServers": {"timewalk": {"command": "timewalk", "args": ["channel"]}}}`)
	stubUpdate(t, errors.New("exit status 1"))

	var out bytes.Buffer
	if err := Run([]string{"update"}, &out); err != nil {
		t.Fatalf("a failed setup failed the update: %v", err)
	}
	if !strings.Contains(out.String(), "timewalk setup pi") || !strings.Contains(out.String(), "exit status 1") {
		t.Errorf("failure not reported:\n%s", out.String())
	}
}
