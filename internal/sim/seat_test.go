package sim

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestRolesAreTheRoleFilesButPlanInTheirOrder(t *testing.T) {
	got := Roles()
	if want := []string{"mulligan", "combat", "main", "rest", "respond"}; !slices.Equal(got, want) {
		t.Fatalf("Roles() = %v, want %v", got, want)
	}
	for _, r := range got {
		f, err := roleFile(r)
		if err != nil || len(f.when) < 10 || f.description == "" || f.skill == "" {
			t.Errorf("%s: %+v, %v", r, f, err)
		}
	}
}

func TestEveryConfigurationLoadsAndNamesEveryRole(t *testing.T) {
	names := ConfigNames()
	if want := []string{"baseline", "fable-all", "opus-all", "opus-high-haiku-low", "opus-medium", "sonnet-medium"}; !slices.Equal(names, want) {
		t.Fatalf("ConfigNames() = %v", names)
	}
	for _, n := range names {
		c, err := LoadConfig(n)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if c.Name != n {
			t.Errorf("%s names itself %s", n, c.Name)
		}
	}
	base, _ := LoadConfig("baseline")
	if !base.Single() || base.SeatModel().Model != "claude-fable-5-2" {
		t.Errorf("baseline = %+v", base)
	}
	opus, _ := LoadConfig("opus-all")
	if opus.Single() || opus.SeatModel() != (ModelEffort{Model: "claude-opus-5-5", Effort: "high"}) {
		t.Errorf("opus-all = %+v", opus)
	}
	medium, _ := LoadConfig("opus-medium")
	if medium.Single() || medium.SeatModel() != (ModelEffort{Model: "claude-opus-5-5", Effort: "medium"}) {
		t.Errorf("opus-medium = %+v", medium)
	}
	if _, err := LoadConfig("nope"); err == nil || !strings.Contains(err.Error(), "opus-all") {
		t.Errorf("LoadConfig(nope) = %v, want the configurations named", err)
	}
}

func TestABadConfigurationIsRefusedSayingWhatIsWrong(t *testing.T) {
	all := map[string]any{}
	for _, r := range Roles() {
		all[r] = map[string]any{"model": "m"}
	}
	without := func(role string) map[string]any {
		m := map[string]any{}
		for k, v := range all {
			if k != role {
				m[k] = v
			}
		}
		return m
	}
	with := func(role string) map[string]any {
		m := without("")
		m[role] = map[string]any{"model": "m"}
		return m
	}
	for _, c := range []struct {
		name string
		v    any
		want string
	}{
		{"no-rest", map[string]any{"name": "x", "orchestrator": map[string]any{"model": "m"}, "roles": without("rest")}, "roles.rest: missing role rest"},
		{"bluff", map[string]any{"name": "x", "orchestrator": map[string]any{"model": "m"}, "roles": with("bluff")}, "roles.bluff: no role bluff"},
		{"effort", map[string]any{"name": "x", "seat": "single", "model": "claude-fable-5-2", "effort": "huge"}, "effort: "},
		{"extra", map[string]any{"name": "x", "seat": "single", "model": "m", "colour": "blue"}, "colour"},
		{"no-model", map[string]any{"name": "x", "seat": "single"}, "model: "},
		{"name", map[string]any{"name": "X Y", "seat": "single", "model": "m"}, "name: "},
	} {
		b, _ := json.Marshal(c.v)
		_, err := ParseConfig(c.name+".json", b)
		if err == nil || !strings.Contains(err.Error(), c.name+".json is not a seat configuration") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := ParseConfig("broken.json", []byte("{ name")); err == nil || !strings.Contains(err.Error(), "broken.json is not JSON") {
		t.Errorf("broken: %v", err)
	}
	if _, err := ParseConfig("plan.json", mustJSON(map[string]any{"name": "x", "orchestrator": map[string]any{"model": "m"}, "roles": with("plan")})); err != nil {
		t.Errorf("a configuration may name plan too: %v", err)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The prompts are timewalk-table's (testdata, written by its shared/play-text.ts
// at 84e3cc1, its concede-outright text since widened to a loop the seat is asked to let run) with one change: a hosted next_decision that waited for the other
// seat says "Not your move yet", and the seat calls it again.
func hosted(ts string) string {
	return strings.Replace(ts, "If next_decision says no\n   decision yet, call it again.",
		"If next_decision says no\n   decision yet or not your move yet, call it again.", 1)
}

func TestTheOrchestratorPromptIsTimewalkTables(t *testing.T) {
	for _, c := range []struct {
		seat            int
		deck, opp, file string
	}{{1, "oath", "trix", "orchestrator-seat1.txt"}, {2, "trix", "oath", "orchestrator-seat2.txt"}} {
		want := hosted(string(golden(t, c.file)))
		if want == string(golden(t, c.file)) {
			t.Fatal("the golden prompt no longer has the line the hosted game changes")
		}
		got, err := OrchestratorPrompt(c.seat, c.deck, c.opp, "extended-oath-trix", "another Claude")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("seat %d's prompt differs from timewalk-table's:\n%s", c.seat, firstDiff(got, want))
		}
	}
}

func TestTheSeatAgentsAreTimewalkTables(t *testing.T) {
	c, err := LoadConfig("opus-high-haiku-low")
	if err != nil {
		t.Fatal(err)
	}
	playbook := "# Oath\n\nAttack with Spirit of the Night.\n"
	for _, g := range []struct {
		playbook *string
		file     string
	}{{&playbook, "agents-opus-high-haiku-low.json"}, {nil, "agents-no-playbook.json"}} {
		agents, err := SeatAgents(c, g.playbook)
		if err != nil {
			t.Fatal(err)
		}
		var got, want map[string]AgentDefinition
		b, _ := json.Marshal(agents)
		_ = json.Unmarshal(b, &got)
		if err := json.Unmarshal(golden(t, g.file), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			for r := range want {
				if !reflect.DeepEqual(got[r], want[r]) {
					t.Errorf("%s's %s differs:\n%s", g.file, r, firstDiff(got[r].Prompt, want[r].Prompt))
				}
			}
		}
	}
}

func TestTheSinglePromptCarriesTheGuideAndLoopsUntilTheEnd(t *testing.T) {
	p, err := SeatPrompt(2, "trix", "oath", "extended-oath-trix", "another Claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"You are playing seat 2 of a game of Magic in the extended-oath-trix snapshot: you play trix against oath,\nplayed by another Claude.",
		"## 1. Where do I sit between racing and waiting it out?",
		"If next_decision says no decision yet or not your move yet, call it again.",
		"concede outright with concede",
		"and play your seat to the end.",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("the single seat's prompt has no %q", want)
		}
	}
	if strings.Contains(p, "\n# How to read") {
		t.Error("the guide's title stays out of the prompt")
	}
}

func TestSeatArgsAndTheMCPConfigAgreeOnTheServersName(t *testing.T) {
	opus, _ := LoadConfig("opus-all")
	args, err := SeatArgs("PROMPT", opus, SeatFiles{MCPConfig: "/g/mcp-seat1.json", Agents: "/g/agents-seat1.json"}, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-p", "PROMPT", "--session-id", "sess-1", "--output-format", "stream-json", "--verbose",
		"--model", "claude-opus-5-5", "--effort", "high", "--strict-mcp-config", "--mcp-config", "/g/mcp-seat1.json",
		"--setting-sources", "", "--tools", "Agent", "--allowedTools", "Agent,mcp__timewalk-table__*",
		"--forward-subagent-text", "--agents", "/g/agents-seat1.json",
	}
	if !slices.Equal(args, want) {
		t.Errorf("orchestrated args =\n%q\nwant\n%q", args, want)
	}
	base, _ := LoadConfig("baseline")
	args, _ = SeatArgs("P", base, SeatFiles{MCPConfig: "/g/m.json"}, "sess-2")
	want = []string{"-p", "P", "--session-id", "sess-2", "--output-format", "stream-json", "--verbose",
		"--model", "claude-fable-5-2", "--strict-mcp-config", "--mcp-config", "/g/m.json", "--tools", "", "--allowedTools", "mcp__timewalk-table__*"}
	if !slices.Equal(args, want) {
		t.Errorf("single args =\n%q\nwant\n%q", args, want)
	}
	if _, err := SeatArgs("P", opus, SeatFiles{MCPConfig: "/g/m.json"}, "s"); err == nil {
		t.Error("an orchestrated seat with no --agents file was started")
	}

	var cfg struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(MCPConfig("/bin/timewalk", "sess-1"), &cfg); err != nil {
		t.Fatal(err)
	}
	s, ok := cfg.MCPServers[MCPServer]
	if len(cfg.MCPServers) != 1 || !ok || "mcp__"+MCPServer+"__*" != "mcp__timewalk-table__*" {
		t.Fatalf("servers = %+v", cfg.MCPServers)
	}
	if s.Command != "/bin/timewalk" || !slices.Equal(s.Args, []string{"channel"}) ||
		s.Env["CLAUDE_CODE_SESSION_ID"] != "sess-1" || s.Env["AGENT_SESSION_CHILD"] != "" {
		t.Errorf("server = %+v", s)
	}
}

// firstDiff shows where two texts part.
func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	from := max(0, i-80)
	return "got:  …" + got[from:min(len(got), i+80)] + "\nwant: …" + want[from:min(len(want), i+80)]
}

func TestEachSeatAgentHasOnlyItsRoleFilesTools(t *testing.T) {
	c, err := LoadConfig("opus-high-haiku-low")
	if err != nil {
		t.Fatal(err)
	}
	agents, err := SeatAgents(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	game := []string{"next_decision", "choose", "find_option", "view_board", "my_deck"}
	for _, r := range Roles() {
		b, _ := seats.ReadFile("seats/roles/" + r + ".md")
		if !strings.Contains(string(b), "\ntools: "+strings.Join(game, ", ")+"\n") {
			t.Fatalf("%s.md does not list the game tools", r)
		}
		var want []string
		for _, tool := range game {
			want = append(want, "mcp__timewalk-table__"+tool)
		}
		if got := agents[r].Tools; !slices.Equal(got, want) {
			t.Errorf("%s's tools = %v, want %v", r, got, want)
		}
	}
}

func TestARoleFileWithoutToolsIsRefused(t *testing.T) {
	_, err := parseRole("combat", []byte("---\ndescription: d\nwhen: w\n---\nskill\n"))
	if err == nil || !strings.Contains(err.Error(), "tools") {
		t.Fatalf("parseRole without tools: err = %v, want one naming tools", err)
	}
	r, err := parseRole("plan", []byte("---\ndescription: d\nwhen: w\ntools: my_deck, view_board,sideboard\n---\nskill\n"))
	if err != nil || !slices.Equal(r.tools, []string{"my_deck", "view_board", "sideboard"}) {
		t.Fatalf("parseRole = %v, %v", r.tools, err)
	}
}
