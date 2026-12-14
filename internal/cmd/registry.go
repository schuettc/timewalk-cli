// Package cmd is the timewalk command dispatcher.
package cmd

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// The command registry: ONE registration site for a command's name, aliases,
// help text, group and handler, as in lwc-cli. Adding a command without a
// Summary, Usage and Group fails registry_test.go, so `timewalk help` cannot
// drift from what the CLI does.

const (
	GroupAccount = "Account"
	GroupGames   = "Games"
	GroupPlay    = "Play"
	GroupMisc    = "Maintenance"
)

var groupOrder = []string{GroupAccount, GroupGames, GroupPlay, GroupMisc}

// Command is one entry in the CLI's surface.
type Command struct {
	Name    string
	Aliases []string
	// Summary is the one-liner in `timewalk help`.
	Summary string
	// Usage is the copy-pasteable invocation, starting "timewalk <name>".
	Usage string
	// Detail is optional prose shown only by `timewalk help <command>`.
	Detail string
	Group  string
	Hidden bool
	Run    func(args []string, out io.Writer) error
}

// Commands returns the full surface. Order within a group is the order here.
func Commands() []Command {
	return []Command{
		{
			Name:    "login",
			Summary: "Sign in to timewalk",
			Usage:   "timewalk login [--device]",
			Detail: "Opens your browser to sign in and listens on 127.0.0.1:8767 for the\n" +
				"answer. On a machine with no browser, --device prints a code to enter\n" +
				"on any other device instead.\n\n" +
				"The tokens are kept in ~/.timewalk/token.json, readable only by you, and\n" +
				"renewed without asking. TIMEWALK_TOKEN, when set, is used instead.",
			Group: GroupAccount,
			Run:   runLogin,
		},
		{
			Name:    "logout",
			Summary: "Sign out on this machine",
			Usage:   "timewalk logout",
			Group:   GroupAccount,
			Run:     runLogout,
		},
		{
			Name:    "status",
			Summary: "Show who you are signed in as, and that you can play",
			Usage:   "timewalk status [--check]",
			Detail: "--check renews the sign-in when less than 18 hours are left, never opens a\n" +
				"browser, and on failure exits non-zero and writes ~/.timewalk/check.json\n" +
				"(removed again by the next good check). It uses token.json, never TIMEWALK_TOKEN.",
			Group: GroupAccount,
			Run:   runStatus,
		},
		{
			Name:    "games",
			Summary: "Upload, search, show, keep, fetch and review games in the game store",
			Usage:   "timewalk games upload|search|show|keep|fetch|review ...",
			Detail: gamesUsage + "\n\n" +
				"upload sends a game's folder (game.json, and review.json when there is one)\n" +
				"and records it; running it again replaces the game's rows. search runs one\n" +
				"SELECT or WITH over the game tables and prints at most 200 rows with the bytes\n" +
				"scanned. show prints a game, its notes and its review. keep marks review\n" +
				"suggestions kept (numbered from 1, as show lists them). fetch downloads a\n" +
				"stored game's files into a folder (writers only). review reviews every\n" +
				"finished game with no review (or the games named, or --folder's) with claude\n" +
				"and uploads each review (`timewalk games review --help`). --json prints the\n" +
				"API's JSON as sent.",
			Group: GroupGames,
			Run:   runGames,
		},
		{
			Name:    "sim",
			Summary: "Run Claude against Claude: queue simulated games and play them",
			Usage:   "timewalk sim add|vet|list|remove|resume|run ...",
			Detail:  simDetail(),
			Group:   GroupGames,
			Run:     runSim,
		},
		{
			Name:    "watch",
			Summary: "Print a line for Claude each time it is Claude's move in your live game",
			Usage:   "timewalk watch",
			Detail: "Waits on ~/.timewalk/run/<session>.sock until this session's timewalk\n" +
				"channel says a game call succeeded, then asks the timewalk API once for the\n" +
				"session's live game and follows Claude's seat on the game's server. It asks\n" +
				"nothing on a timer. Each line is one JSON object, as the timewalk Claude Code\n" +
				"plugin reads them: {\"text\": ..., \"report\": ...} when it is Claude's move, the\n" +
				"game ends or the game moves to another session, {\"stop\": ...} when it runs\n" +
				"outside a pi or Claude Code session. Signed out, it waits for the next call.\n" +
				"On each event it rewrites ~/.timewalk/live/<session>.json, the live game\n" +
				"the plugin's band draws above Claude Code's prompt.",
			Group: GroupPlay,
			Run:   runWatch,
		},
		{
			Name:    "channel",
			Summary: "The game's tools for pi and Claude Code, and watch's events for pi",
			Usage:   "timewalk channel",
			Detail: "A channels.tools channel server: newline-delimited JSON-RPC over stdio,\n" +
				"serving the timewalk API's game tools in pi and in Claude Code. In pi it\n" +
				"is also the watch, pushing notifications/claude/channel with each line\n" +
				"watch would print; under Claude Code it tells the session's `timewalk watch`\n" +
				"over ~/.timewalk/run/<session>.sock when a game call succeeds.\n" +
				"pi starts it from ~/.pi/agent/channels.json; the Claude Code plugin from\n" +
				"its MCP server entry.\n\n" +
				"Hosted games use your default opponent or sole connection. Ask for a different\n" +
				"opponent when starting a game, match or tournament, not when resuming one.\n" +
				"Manage connections at https://play.timewalk.gg/you. Say \"play it here\" for\n" +
				"in-session play instead; a refused start never switches plans.",
			Group: GroupPlay,
			Run:   runChannel,
		},
		{
			Name:    "note",
			Summary: "Leave a note on your game: what your opponent got wrong, in your words",
			Usage:   "timewalk note <text> [--game <id>]",
			Detail: "Keeps the note on the live game of the pi or Claude Code session it runs\n" +
				"in, against the decision and turn the game is at; --game names a game instead,\n" +
				"one of yours, live or ended. In pi run it as `!timewalk note ...`; in Claude\n" +
				"Code the timewalk plugin's `/timewalk note ...` runs it. The review of the\n" +
				"game reads the notes, and `timewalk games show` prints them.",
			Group: GroupPlay,
			Run:   runNote,
		},
		{
			Name:    "report",
			Summary: "Take the timewalk plugin's reports on watch's lines (records nothing yet)",
			Usage:   "timewalk report held|landed <token> | turn-ended | activity working|idle",
			Group:   GroupPlay,
			Hidden:  true,
			Run:     runReport,
		},
		{
			Name:    "setup",
			Summary: "Install the playing skill for pi, and its timewalk channel",
			Usage:   "timewalk setup pi",
			Detail: "Writes the playing-timewalk skill and its guide into\n" +
				"~/.pi/agent/skills/playing-timewalk/, from the copies this binary carries; adds\n" +
				"\"timewalk\": {\"command\": \"timewalk\", \"args\": [\"channel\"]} under\n" +
				"channelServers in ~/.pi/agent/channels.json, keeping every other entry; and\n" +
				"removes an old \"timewalk\" mcpServers entry from ~/.config/mcp/mcp.json and\n" +
				"~/.pi/agent/mcp-adapter.json. Then run /reload in pi. `timewalk update` runs\n" +
				"it again with the new binary whenever channels.json has the timewalk entry.",
			Group: GroupPlay,
			Run:   runSetup,
		},
		{
			Name:    "update",
			Summary: "Update timewalk to the newest release",
			Usage:   "timewalk update [--channel stable|dev] [--check]",
			Detail: "Reads the channel's manifest at https://get.timewalk.gg (latest.json, or\n" +
				"dev/latest.json), downloads this platform's binary, checks its SHA-256 and\n" +
				"swaps it in. --check only says whether an update is available. --channel\n" +
				"switches channel and is remembered in ~/.timewalk/config.json; stable is\n" +
				"the default. When ~/.pi/agent/channels.json has the timewalk channel, it\n" +
				"then runs the new binary's `timewalk setup pi`, so pi's skill and its guide\n" +
				"match the release.",
			Group: GroupMisc,
			Run:   runUpdate,
		},
		{
			Name:    "version",
			Aliases: []string{"--version", "-v"},
			Summary: "Print the version of timewalk you're running",
			Usage:   "timewalk version",
			Group:   GroupMisc,
			Run:     runVersion,
		},
		{
			Name:    "help",
			Aliases: []string{"--help", "-h"},
			Summary: "Show the commands, or the details of one",
			Usage:   "timewalk help [<command>]",
			Group:   GroupMisc,
			Run:     runHelp,
		},
	}
}

// Run dispatches argv (without the program name) to its command.
func Run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return runHelp(nil, out)
	}
	c, ok := lookup(args[0])
	if !ok {
		return fmt.Errorf("unknown command: %s\nknown commands: %s", args[0], strings.Join(visibleNames(), ", "))
	}
	// -h/--help right after a command prints its help and never reaches the
	// handler, so no handler can mistake it for an argument.
	if len(args) > 1 && (args[1] == "-h" || args[1] == "--help") {
		return runHelp([]string{c.Name}, out)
	}
	return c.Run(args[1:], out)
}

func lookup(name string) (Command, bool) {
	for _, c := range Commands() {
		if c.Name == name {
			return c, true
		}
		for _, a := range c.Aliases {
			if a == name {
				return c, true
			}
		}
	}
	return Command{}, false
}

func visibleNames() []string {
	var names []string
	for _, c := range Commands() {
		if !c.Hidden {
			names = append(names, c.Name)
		}
	}
	sort.Strings(names)
	return names
}

func runHelp(args []string, out io.Writer) error {
	if len(args) > 0 {
		c, ok := lookup(args[0])
		if !ok {
			return fmt.Errorf("unknown command: %s\nRun `timewalk help` to see what's available.", args[0])
		}
		fmt.Fprintf(out, "%s\n\nusage: %s\n", c.Summary, c.Usage)
		if len(c.Aliases) > 0 {
			fmt.Fprintf(out, "aliases: %s\n", strings.Join(c.Aliases, ", "))
		}
		if strings.TrimSpace(c.Detail) != "" {
			fmt.Fprintf(out, "\n%s\n", c.Detail)
		}
		return nil
	}
	var b strings.Builder
	b.WriteString("timewalk: play Magic by invitation. Claude is available to invited players; ChatGPT is restricted to the designated tester.\n")
	b.WriteString("New here? https://play.timewalk.gg/start and https://github.com/schuettc/timewalk-cli/blob/main/docs/testers.md\n\n")
	b.WriteString("usage: timewalk <command> [args]\n")
	byGroup := map[string][]Command{}
	width := 0
	for _, c := range Commands() {
		if c.Hidden {
			continue
		}
		byGroup[c.Group] = append(byGroup[c.Group], c)
		width = max(width, len(c.Name))
	}
	for _, g := range groupOrder {
		if len(byGroup[g]) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s\n", g)
		for _, c := range byGroup[g] {
			fmt.Fprintf(&b, "  %-*s  %s\n", width, c.Name, c.Summary)
		}
	}
	b.WriteString("\nRun `timewalk help <command>` for details on any of these.\n")
	_, err := io.WriteString(out, b.String())
	return err
}
