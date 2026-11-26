package cmd

import (
	"bytes"
	"testing"

	"github.com/schuettc/timewalk-cli/internal/buildinfo"
)

func TestVersionPrintsTheBuildVersion(t *testing.T) {
	orig := buildinfo.Version
	buildinfo.Version = "1.2.3"
	t.Cleanup(func() { buildinfo.Version = orig })
	for _, name := range []string{"version", "--version", "-v"} {
		var out bytes.Buffer
		if err := Run([]string{name}, &out); err != nil {
			t.Fatal(err)
		}
		if out.String() != "1.2.3\n" {
			t.Errorf("%s printed %q", name, out.String())
		}
	}
}
