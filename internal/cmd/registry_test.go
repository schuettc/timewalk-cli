package cmd

import (
	"bytes"
	"strings"
	"testing"
)

// The registry is the one place a command is named, described and wired, so
// `timewalk help` cannot drift from what the CLI does.

func TestEveryVisibleCommandHasHelpText(t *testing.T) {
	for _, c := range Commands() {
		if c.Hidden {
			continue
		}
		if strings.TrimSpace(c.Summary) == "" {
			t.Errorf("%q has no Summary", c.Name)
		}
		if !strings.HasPrefix(c.Usage, "timewalk "+c.Name) {
			t.Errorf("%q usage %q must start with %q", c.Name, c.Usage, "timewalk "+c.Name)
		}
		if strings.TrimSpace(c.Group) == "" {
			t.Errorf("%q has no Group", c.Name)
		}
	}
}

func TestHelpListsEveryVisibleCommand(t *testing.T) {
	var out bytes.Buffer
	if err := Run([]string{"help"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, c := range Commands() {
		if !c.Hidden && !strings.Contains(out.String(), c.Summary) {
			t.Errorf("%q is missing from help:\n%s", c.Name, out.String())
		}
	}
}

func TestCommandHelpFlagNeverReachesTheHandler(t *testing.T) {
	var out bytes.Buffer
	if err := Run([]string{"version", "--help"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "usage: timewalk version") {
		t.Errorf("version --help printed %q", out.String())
	}
}

func TestUnknownCommandFails(t *testing.T) {
	var out bytes.Buffer
	err := Run([]string{"nope"}, &out)
	if err == nil || !strings.Contains(err.Error(), "unknown command: nope") {
		t.Fatalf("err = %v", err)
	}
}
