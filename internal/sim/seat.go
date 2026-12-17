// Package sim is `timewalk sim`: simulated games, a hosted game whose two
// seats are both headless Claude on this machine's login, and the runner that
// keeps a queue of them going.
//
// seat.go is a seat's configuration and prompts, ported from timewalk-table's
// mcp/src/seat-config.ts and the parts of shared/play-text.ts and
// mcp/src/match.ts a seat needs. The configurations (configs/*.json), the role
// agents (shared/roles/*.md) and the strategy guide (shared/strategy.md) are
// copied verbatim into seats/ by `just sim-seats <timewalk-table dir>` and
// embedded. A configuration is a single seat on a model and an effort
// ("seat": "single"), or an orchestrated seat, whose orchestrator and role
// subagents each have their own model and effort.
package sim

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"
)

//go:embed seats
var seats embed.FS

// MCPServer is the name of the seat's one MCP server, `timewalk channel`, in
// its --mcp-config: its tools are mcp__timewalk-table__*, as the prompts and
// --allowedTools name them.
const MCPServer = "timewalk-table"

// planRole reads the game for the plugin's orchestrator and decides nothing,
// so it is not among Roles(); a configuration may name it.
const planRole = "plan"

// efforts are Claude Code's --effort levels.
var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// firstRoles come first, in this order; any other role follows by name.
var firstRoles = []string{"mulligan", "combat", "main", "rest"}

var slug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Roles are the decision roles: the files in seats/roles/ but plan, the first
// four in their fixed order, then the others by name.
func Roles() []string {
	entries, _ := fs.ReadDir(seats, "seats/roles")
	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".md"); ok && n != planRole {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	rank := func(r string) int {
		if i := slices.Index(firstRoles, r); i >= 0 {
			return i
		}
		return len(firstRoles)
	}
	sort.SliceStable(names, func(i, j int) bool { return rank(names[i]) < rank(names[j]) })
	return names
}

// ModelEffort is a model and, optionally, its --effort.
type ModelEffort struct {
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

// SeatConfig is one configuration: Seat "single" with Model and Effort, or an
// orchestrated one with Orchestrator and Roles.
type SeatConfig struct {
	Name         string
	Seat         string
	Model        string
	Effort       string
	Orchestrator ModelEffort
	Roles        map[string]ModelEffort
}

// Single says whether the seat is one Claude with no subagents.
func (c SeatConfig) Single() bool { return c.Seat == "single" }

// SeatModel is the model the seat's claude is started on: the single seat's,
// or the orchestrator's.
func (c SeatConfig) SeatModel() ModelEffort {
	if c.Single() {
		return ModelEffort{Model: c.Model, Effort: c.Effort}
	}
	return c.Orchestrator
}

// ConfigNames are the embedded configurations' names, sorted.
func ConfigNames() []string {
	entries, _ := fs.ReadDir(seats, "seats/configs")
	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".json"); ok {
			names = append(names, n)
		}
	}
	return names
}

// LoadConfig reads the embedded configuration name.
func LoadConfig(name string) (SeatConfig, error) {
	if !slug.MatchString(name) || !slices.Contains(ConfigNames(), name) {
		return SeatConfig{}, fmt.Errorf("no configuration %s; there are %s", name, strings.Join(ConfigNames(), ", "))
	}
	b, err := seats.ReadFile("seats/configs/" + name + ".json")
	if err != nil {
		return SeatConfig{}, err
	}
	return ParseConfig(name+".json", b)
}

type singleFile struct {
	Name   string `json:"name"`
	Seat   string `json:"seat"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

type orchestratedFile struct {
	Name         string                 `json:"name"`
	Seat         string                 `json:"seat"`
	Orchestrator *ModelEffort           `json:"orchestrator"`
	Roles        map[string]ModelEffort `json:"roles"`
}

// ParseConfig reads a configuration file's text; file names it in the error,
// which says each thing wrong with it (not JSON, a missing or unknown field,
// an effort Claude Code doesn't take, a role missing or unknown).
func ParseConfig(file string, data []byte) (SeatConfig, error) {
	var head map[string]json.RawMessage
	if err := json.Unmarshal(data, &head); err != nil {
		return SeatConfig{}, fmt.Errorf("%s is not JSON: %w", file, err)
	}
	single := string(head["seat"]) == `"single"`
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var problems []string
	add := func(path, msg string) { problems = append(problems, path+": "+msg) }
	checkEffort := func(path, e string) {
		if e != "" && !slices.Contains(efforts, e) {
			add(path, "must be one of "+strings.Join(efforts, ", "))
		}
	}
	var c SeatConfig
	if single {
		var f singleFile
		if err := dec.Decode(&f); err != nil {
			add("the file", err.Error())
		}
		c = SeatConfig{Name: f.Name, Seat: f.Seat, Model: f.Model, Effort: f.Effort}
		if f.Model == "" {
			add("model", "must be a model's name")
		}
		checkEffort("effort", f.Effort)
	} else {
		var f orchestratedFile
		if err := dec.Decode(&f); err != nil {
			add("the file", err.Error())
		}
		c = SeatConfig{Name: f.Name, Seat: f.Seat, Roles: f.Roles}
		if f.Seat != "" && f.Seat != "orchestrated" {
			add("seat", `must be "single" or "orchestrated"`)
		}
		if f.Orchestrator == nil || f.Orchestrator.Model == "" {
			add("orchestrator.model", "must be a model's name")
		} else {
			c.Orchestrator = *f.Orchestrator
			checkEffort("orchestrator.effort", f.Orchestrator.Effort)
		}
		known := Roles()
		for _, r := range known {
			if _, ok := f.Roles[r]; !ok {
				add("roles."+r, fmt.Sprintf("missing role %s (shared/roles/%s.md)", r, r))
			}
		}
		given := make([]string, 0, len(f.Roles))
		for r := range f.Roles {
			given = append(given, r)
		}
		sort.Strings(given)
		for _, r := range given {
			me := f.Roles[r]
			if !slices.Contains(known, r) && r != planRole {
				add("roles."+r, fmt.Sprintf("no role %s in shared/roles/", r))
				continue
			}
			if me.Model == "" {
				add("roles."+r+".model", "must be a model's name")
			}
			checkEffort("roles."+r+".effort", me.Effort)
		}
	}
	if !slug.MatchString(c.Name) {
		add("name", "must be lower-case letters, digits and hyphens")
	}
	if len(problems) > 0 {
		kind := "an orchestrated seat"
		if single {
			kind = `"seat": "single"`
		}
		return SeatConfig{}, fmt.Errorf("%s is not a seat configuration (%s): %s", file, kind, strings.Join(problems, "; "))
	}
	return c, nil
}

// role is a role's file, seats/roles/<role>.md: front matter with its
// description, when (the decisions the orchestrator hands it) and tools (the
// game tools its subagent has), then its skill.
type role struct {
	description, when, skill string
	tools                    []string
}

var frontMatter = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n(.*)\z`)

func roleFile(name string) (role, error) {
	b, err := seats.ReadFile("seats/roles/" + name + ".md")
	if err != nil {
		return role{}, err
	}
	return parseRole(name, b)
}

// parseRole reads role name's file text, as timewalk-table's roleFile does:
// description, when and tools (comma-separated) are each required.
func parseRole(name string, b []byte) (role, error) {
	m := frontMatter.FindStringSubmatch(string(b))
	field := func(key string) string {
		if m == nil {
			return ""
		}
		for l := range strings.SplitSeq(m[1], "\n") {
			if v, ok := strings.CutPrefix(l, key+": "); ok {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	r := role{description: field("description"), when: field("when")}
	for t := range strings.SplitSeq(field("tools"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			r.tools = append(r.tools, t)
		}
	}
	if m == nil || r.description == "" || r.when == "" || len(r.tools) == 0 {
		return role{}, fmt.Errorf("shared/roles/%s.md needs description, when and tools in its front matter", name)
	}
	r.skill = strings.TrimSpace(m[2])
	return r, nil
}

// StrategyGuide is shared/strategy.md: read by the orchestrator and by a single seat.
func StrategyGuide() string {
	b, _ := seats.ReadFile("seats/strategy.md")
	return string(b)
}

var guideTitle = regexp.MustCompile(`\A# .*\n+`)
var guideSections = regexp.MustCompile(`(?m)^## `)

// The play-text.ts lines a seat's prompts share.
const (
	giveReason = "Give choose its reason with every pick but a pass: one line on why you pick it, kept for the game's record and shown to nobody while the game runs."

	playOrDraw = "When you are asked to play or draw (you lost the last game), choose as your playbook says, and play first when it says nothing."

	concedeOutright = "At the start of each of your turns, and whenever you face a win you can't answer (a lethal spell or ability on the\n" +
		"stack, or the opponent's loop you are asked to let run), count the cards left in your library that would change the\n" +
		"outcome, from your decklist and what you have seen. If no card left in your library would change the outcome, or\n" +
		"winning needs two or more specific draws in a row or a blunder, say so in one line and concede outright with concede:\n" +
		"no offer, not offer_concession, since nobody here accepts one. When that win is a loop you are asked to let run,\n" +
		"concede before you answer: you are not asked again until it ends."

	briefExample = "Role: lean wait (they win a race in about 5 turns, I win the long game; moves when their hand runs out). Standing: " +
		"behind. Clock: theirs about 5 turns, mine about 8. Beats me: damage before my answers are online. Life: protect (17; " +
		"I'm the one waiting). Turn 2: their one-drop attacked; I have two lands untapped."
)

// orchestratorCore is play-text.ts's orchestratorCore as just match has it (no
// plan role, each agent named by its role): the strategy guide, how the
// orchestrator reads and passes decisions, the roles and the brief's form.
func orchestratorCore() (string, error) {
	guide := guideSections.ReplaceAllString(guideTitle.ReplaceAllString(strings.TrimSpace(StrategyGuide()), ""), "### ")
	lines := []string{
		"## Reading the game",
		"",
		"At the start of the game and at the start of each turn, work out your five answers fresh from this guide:",
		"Role, Standing, Clock, Beats me and Life. They are the plan every brief carries to the roles.",
		"",
		guide,
		"",
		"## Each decision",
		"",
		"1. Read each decision with next_decision with brief: true. It gives the turn, the decision's kind and prompt line,",
		"   how many options it has, which is the pass, and each other option by number and a short name.",
		"2. Pass it yourself, with choose and the pass's option number,",
		"   only when nothing but the pass is offered, or, on your own turn, when every option is named (none left",
		"   in \"N more\"), each is one you can see (an ability of a permanent), and your plan says to hold them all.",
		"   Hand every decision that offers a card from your hand (the brief reads \"a spell from your hand\", \"a land from",
		"   your hand\" or \"a card from your hand\") or a card only you can see to its role: the brief names neither, and",
		"   the role reads it.",
		"   On the opponent's turn, hand every priority with an option other than a pass to respond: it reads the board and",
		"   decides whether to answer.",
		"   On your own turn, hand respond a priority outside your main phase (upkeep, combat, end step) or with something of the opponent's on the stack,",
		"   when it offers an option other than a pass.",
		"   Hand any other priority to its role. Never read the full board for a routine pass.",
		"3. Hand every other decision to its subagent with the Agent tool, subagent_type one of these (no other):",
	}
	for _, r := range Roles() {
		f, err := roleFile(r)
		if err != nil {
			return "", err
		}
		lines = append(lines, fmt.Sprintf("   - %s: %s.", r, f.when))
	}
	lines = append(lines,
		"4. The subagent's prompt is your brief: your five answers in this fixed form, then one line of turn note (the",
		"   matchup and playbook section, your plan, and what happened this turn). For example:",
		"   "+briefExample,
		"   The subagent answers the decision and what follows it until it passes. Don't repeat or sum up what it says.",
		"5. Write about one line per turn: at the start of each turn, yours and theirs, your five answers in the same form",
		"   (Role: … Standing: … Clock: … Beats me: … Life: …), so the game shows your role moving. Write nothing else.",
		"   Write no card from your hand, your library or a search in any line the player reads, including the Role line",
		"   and the briefs you hand on: the player may be watching this session.",
	)
	return strings.Join(lines, "\n"), nil
}

// OrchestratorPrompt is an orchestrated seat's prompt: play-text.ts's
// orchestratorPrompt, but that a hosted next_decision which waited for the
// other seat says "Not your move yet", and the seat calls it again.
func OrchestratorPrompt(seat int, deck, opponentDeck, snapshot, opponent string) (string, error) {
	core, err := orchestratorCore()
	if err != nil {
		return "", err
	}
	return strings.Join([]string{
		fmt.Sprintf("You are playing seat %d of a game of Magic in the %s snapshot: you play %s against %s,", seat, snapshot, deck, opponentDeck),
		fmt.Sprintf("played by %s. The game is already running, and the timewalk-table tools play your seat. You are the seat's", opponent),
		"orchestrator: you keep the plan, pass when only a pass is offered, and hand each real decision to the subagent for its kind.",
		"",
		fmt.Sprintf("1. Call my_deck once and read it. Pick the playbook's \"Against ...\" section that fits %s, and keep a one-line", opponentDeck),
		"   game plan from it.",
		"2. Work out your five answers (Reading the game, below) before your first decision.",
		"3. Then loop until the game is over, taking each decision as Each decision (below) says. If next_decision says no",
		"   decision yet or not your move yet, call it again.",
		"4. When next_decision says the game is over, say who won in one line and stop.",
		"",
		playOrDraw,
		concedeOutright,
		"",
		"Play to win, as a strong player of the era would. Nobody is watching: never ask a question or wait for an answer,",
		"and play your seat to the end.",
		"",
		core,
	}, "\n"), nil
}

// SeatPrompt is a single seat's prompt (match.ts's seatPrompt, with the same
// hosted change as OrchestratorPrompt): it carries the strategy guide, whose
// five answers it works out each turn, asks for choose's reason, and has a
// hopeless seat concede outright.
func SeatPrompt(seat int, deck, opponentDeck, snapshot, opponent string) (string, error) {
	guide := guideTitle.ReplaceAllString(strings.TrimSpace(StrategyGuide()), "")
	return strings.Join([]string{
		fmt.Sprintf("You are playing seat %d of a game of Magic in the %s snapshot: you play %s against %s,", seat, snapshot, deck, opponentDeck),
		fmt.Sprintf("played by %s. The game is already running, and the timewalk-table tools play your seat.", opponent),
		"",
		"1. Call my_deck once and read it: your list, how the deck plays, its playbook, the era's rules and when you are asked.",
		"2. At the start of the game and at the start of each turn, before you decide anything, work out fresh your five",
		"   answers from this guide (Role, Standing, Clock, Beats me and Life), and decide every decision with them:",
		"",
		guide,
		"",
		"3. Then loop until the game is over: call next_decision, think about the board, your five answers and your plan, and",
		"   answer with choose, always one of the listed options. If next_decision says no decision yet or not your move yet, call it again.",
		"   " + giveReason,
		"4. When next_decision says the game is over, say who won in one line and stop.",
		"",
		playOrDraw,
		concedeOutright,
		"",
		"Play to win, as a strong player of the era would. Nobody is watching: never ask a question or wait for an answer,",
		"and play your seat to the end.",
	}, "\n"), nil
}

// carriesPlay says whether a role answers its decision and what follows it
// until it picks the pass: all but mulligan.
func carriesPlay(role string) bool { return role != "mulligan" }

// rolePrompt is a role subagent's prompt (play-text.ts's rolePrompt): how to
// answer what it is handed, its skill and the deck's playbook.
func rolePrompt(skill string, playbook *string, carries bool) string {
	what := "one decision"
	if carries {
		what = "a play"
	}
	lines := []string{
		fmt.Sprintf("You decide %s of a game of Magic for the seat the timewalk-table tools play. The seat's orchestrator", what),
		"handed it to you with a brief: its answers on Role, Standing, Clock, Beats me and Life (where the seat sits between",
		"racing and waiting it out, who is winning and how close the end is, who wins first, what loses it the game, and",
		"whether to spend or protect its life), then the",
		"matchup, its plan and what happened this turn.",
		"",
		"1. Call next_decision (without brief) to read the whole decision: what changed, the board and the numbered options.",
		"2. Decide it as below, reading your deck's playbook (at the end) for what the deck wants.",
		"3. Answer with choose, always listed options, with reason: one line on why you chose it (every pick but a pass needs",
		"   one), and leave decision out: it defaults to the decision just shown. If it is refused, read why and choose again.",
	}
	if carries {
		lines = append(lines,
			"4. Then call next_decision again, without brief and with wait_seconds 10, and answer what it asks the same way",
			"   (steps 2 and 3): the targets and cost of the play you just made, then the next play. Keep going",
			"   until you pick the pass. Stop too when next_decision answers `No decision yet` or `Not your move yet`, even",
			"   though it says to call again (the opponent is playing: the orchestrator takes it from there), or says the",
			"   game is over. Stop too when the decision it shows is in a different turn from the first decision you answered",
			"   (its first line reads `turn <n>`), without answering it: the orchestrator hands it on with that turn's plan.",
			"5. Then stop and answer with one line, `Answered <k> decisions.`, naming no card (k is how many you chose): the",
			"   player may see this line, so no summary of the board, no card and no question.",
		)
	} else {
		lines = append(lines,
			"4. Then stop and answer with one line, `Chose option <n>.`, naming no card: the player may see this line, so no",
			"   summary of the board, no card and no question.",
			"",
			"Answer only this one decision: never call next_decision again after your choose.",
		)
	}
	book := "This deck has no playbook: decide from the board and the brief."
	if playbook != nil {
		book = *playbook
	}
	lines = append(lines, "", "## How to decide", "", skill, "", "## Your deck's playbook", "", book)
	return strings.Join(lines, "\n")
}

// AgentDefinition is one subagent in --agents, as Claude Code takes it.
type AgentDefinition struct {
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
	Model       string `json:"model"`
	Effort      string `json:"effort,omitempty"`
	// Tools are the only tools the subagent has: its role file's, by their
	// full names (mcp__timewalk-table__<tool>).
	Tools []string `json:"tools,omitempty"`
}

// SeatAgents is an orchestrated seat's --agents: one subagent per role, its
// skill and the deck's playbook (nil: none) in its prompt, with only its role
// file's tools.
func SeatAgents(c SeatConfig, playbook *string) (map[string]AgentDefinition, error) {
	out := map[string]AgentDefinition{}
	for _, r := range Roles() {
		f, err := roleFile(r)
		if err != nil {
			return nil, err
		}
		me := c.Roles[r]
		tools := make([]string, len(f.tools))
		for i, t := range f.tools {
			tools[i] = "mcp__" + MCPServer + "__" + t
		}
		out[r] = AgentDefinition{Description: f.description, Prompt: rolePrompt(f.skill, playbook, carriesPlay(r)), Model: me.Model, Effort: me.Effort, Tools: tools}
	}
	return out, nil
}

// SeatFiles are the files a seat's claude is started with, in the game's
// folder: its MCP config and, orchestrated, its --agents.
type SeatFiles struct {
	MCPConfig string
	Agents    string
}

// SeatArgs are a seat's claude arguments (match.ts's seatArgs), on session:
// a single seat on its model and effort with only the game's tools; an
// orchestrated one on its orchestrator's, with the Agent tool beside them, its
// roles from files.Agents, the subagents' text forwarded into the transcript,
// and no setting sources, so the user's own agents are not offered beside the
// roles.
func SeatArgs(prompt string, c SeatConfig, files SeatFiles, session string) ([]string, error) {
	me := c.SeatModel()
	args := []string{"-p", prompt, "--session-id", session, "--output-format", "stream-json", "--verbose", "--model", me.Model}
	if me.Effort != "" {
		args = append(args, "--effort", me.Effort)
	}
	args = append(args, "--strict-mcp-config", "--mcp-config", files.MCPConfig)
	tools := "mcp__" + MCPServer + "__*"
	if c.Single() {
		return append(args, "--tools", "", "--allowedTools", tools), nil
	}
	if files.Agents == "" {
		return nil, fmt.Errorf("an orchestrated seat needs its --agents file")
	}
	return append(args, "--setting-sources", "", "--tools", "Agent", "--allowedTools", "Agent,"+tools, "--forward-subagent-text", "--agents", files.Agents), nil
}

// MCPConfig is a seat's --mcp-config: one server, `<exe> channel`, whose calls
// carry session as their Timewalk-Session. The session is set in the
// server's environment too, and a pi session the runner may run inside is
// cleared, so the channel names this seat's session whoever started the runner.
func MCPConfig(exe, session string) []byte {
	b, _ := json.MarshalIndent(map[string]any{
		"mcpServers": map[string]any{
			MCPServer: map[string]any{
				"command": exe,
				"args":    []string{"channel"},
				"env":     map[string]string{"CLAUDE_CODE_SESSION_ID": session, "AGENT_SESSION_CHILD": "", "AGENT_SESSION_ID": ""},
			},
		},
	}, "", "  ")
	return append(b, '\n')
}
