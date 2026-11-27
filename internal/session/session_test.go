package session

import "testing"

// The cases of tools-common/harness's resolution rule (harness.go, settled 2026-09-24).
func TestResolve(t *testing.T) {
	for _, c := range []struct {
		name               string
		claude, agent, kid string
		wantID             string
		wantClaude         bool
	}{
		{name: "no harness", wantID: ""},
		{name: "pi", agent: "pi-1", wantID: "pi-1"},
		{name: "Claude Code", claude: "cc-1", wantID: "cc-1", wantClaude: true},
		{name: "Claude Code launched from pi", claude: "cc-1", agent: "pi-1", wantID: "cc-1", wantClaude: true},
		{name: "bridge child of a pi session, under Claude Code", claude: "cc-1", agent: "pi-1", kid: "1", wantID: "pi-1", wantClaude: true},
		{name: "marker with no agent id", claude: "cc-1", kid: "1", wantID: "cc-1", wantClaude: true},
		{name: "marker not 1", claude: "cc-1", agent: "pi-1", kid: "true", wantID: "cc-1", wantClaude: true},
		{name: "bridge child, no Claude id", agent: "pi-1", kid: "1", wantID: "pi-1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{"CLAUDE_CODE_SESSION_ID": c.claude, "AGENT_SESSION_ID": c.agent, "AGENT_SESSION_CHILD": c.kid}
			got := Resolve(func(k string) string { return env[k] })
			if got.ID != c.wantID || got.Claude != c.wantClaude {
				t.Errorf("Resolve = %+v, want {ID:%s Claude:%t}", got, c.wantID, c.wantClaude)
			}
		})
	}
}
