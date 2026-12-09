// Package plugin carries the timewalk plugin's playing skill and pi subagents
// in the timewalk binary, so `timewalk setup pi` installs the copies of the
// release it ships with. This folder stays their one source: go:embed cannot
// reach outside a package's directory, so the embed lives here. Claude Code's
// plugin loader ignores this file.
package plugin

import "embed"

// Files holds skills/playing-timewalk/*.md and pi-agents/*.md.
//
//go:embed skills/playing-timewalk/*.md pi-agents/*.md
var Files embed.FS
