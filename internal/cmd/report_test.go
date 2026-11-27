package cmd

import (
	"bytes"
	"testing"
)

// The generated mod runs these after each watch line and turn; they must succeed.
func TestReportAcceptsTheModsFourForms(t *testing.T) {
	for _, args := range [][]string{
		{"report", "held", testGame + ".7"},
		{"report", "landed", testGame + ".end"},
		{"report", "turn-ended"},
		{"report", "activity", "working"},
		{"report", "activity", "idle"},
	} {
		var out bytes.Buffer
		if err := Run(args, &out); err != nil {
			t.Errorf("%v: %v", args, err)
		}
		if out.Len() != 0 {
			t.Errorf("%v printed %q", args, out.String())
		}
	}
}

func TestReportRefusesWhatTheModNeverSends(t *testing.T) {
	for _, args := range [][]string{
		{"report"},
		{"report", "held"},
		{"report", "activity", "busy"},
		{"report", "sent", "x"},
	} {
		if err := Run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("%v succeeded", args)
		}
	}
}
