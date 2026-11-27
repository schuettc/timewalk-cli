// Package session names the harness session timewalk runs in, by the
// family's one rule (tools-common/harness, settled 2026-09-24), which
// timewalk-cli cannot import:
//  1. AGENT_SESSION_CHILD=1 with a non-empty AGENT_SESSION_ID: the agent id
//     (a pi-claude-bridge child belongs to the outer pi session).
//  2. else CLAUDE_CODE_SESSION_ID.
//  3. else AGENT_SESSION_ID (pi).
//  4. else no session ("").
package session

import "os"

// Session is the resolved session.
type Session struct {
	// ID is the session's id; "" outside pi and Claude Code.
	ID string
	// Claude reports that this runs under Claude Code (CLAUDE_CODE_SESSION_ID
	// is set), whichever id the rule picked: a bridge child of a pi session is
	// still a Claude Code process, whose plugin runs its own `timewalk watch`.
	Claude bool
}

// Resolve applies the rule to the environment getenv reads.
func Resolve(getenv func(string) string) Session {
	claude, agent := getenv("CLAUDE_CODE_SESSION_ID"), getenv("AGENT_SESSION_ID")
	if getenv("AGENT_SESSION_CHILD") == "1" && agent != "" {
		return Session{ID: agent, Claude: claude != ""}
	}
	if claude != "" {
		return Session{ID: claude, Claude: true}
	}
	return Session{ID: agent}
}

// FromEnv resolves the process's session.
func FromEnv() Session { return Resolve(os.Getenv) }
