package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The plugin's wiring: the marketplace lists plugins/timewalk, its mod runs
// the timewalk binary, and its .mcp.json runs `timewalk channel` over stdio,
// which carries the API's tools with the session's header.
func TestPluginWiring(t *testing.T) {
	var market struct {
		Plugins []struct{ Name, Source string }
	}
	readJSON(t, ".claude-plugin/marketplace.json", &market)
	if len(market.Plugins) != 1 || market.Plugins[0].Name != "timewalk" || market.Plugins[0].Source != "./plugins/timewalk" {
		t.Errorf("marketplace plugins = %+v, want timewalk at ./plugins/timewalk", market.Plugins)
	}

	mod, err := os.ReadFile("plugins/timewalk/hooks/register.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"const NAME = \"timewalk\"\n", "const BIN = \"timewalk\"\n"} {
		if !strings.Contains(string(mod), want) {
			t.Errorf("register.js lacks %q", want)
		}
	}

	// One hooks module per plugin: band.js, which registers the generated
	// register.js's hooks unchanged and adds the band and /timewalk.
	var hooks struct{ Modules []string }
	readJSON(t, "plugins/timewalk/hooks/hooks.json", &hooks)
	if len(hooks.Modules) != 1 || hooks.Modules[0] != "./band.js" {
		t.Errorf("hooks.json modules = %v, want [./band.js]", hooks.Modules)
	}
	band, err := os.ReadFile("plugins/timewalk/hooks/band.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"import { register as registerWatch } from './register.js'",
		"registerWatch(on)",
		"on('ui.render', { component: 'AbovePrompt' }",
		"on('command.run', { command: 'timewalk' }",
		"argumentHint: 'note <text>'",
	} {
		if !strings.Contains(string(band), want) {
			t.Errorf("band.js lacks %q", want)
		}
	}

	var mcp struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	readJSON(t, "plugins/timewalk/.mcp.json", &mcp)
	got, _ := json.Marshal(mcp.MCPServers["timewalk"])
	if want := `{"args":["channel"],"command":"timewalk"}`; string(got) != want {
		t.Errorf(".mcp.json timewalk = %s, want %s", got, want)
	}
}

// The plugin's skills: each is plugins/timewalk/skills/<name>/SKILL.md with
// frontmatter naming it, its description a folded block (an unquoted one with
// ": " in it is a YAML mapping, and pi skips the skill), and the contributor
// skills read and submit through the connector's tools. The marketplace and the
// README say how to contribute.
func TestPluginSkills(t *testing.T) {
	skills := map[string][]string{
		"playing-timewalk": {
			"new_game", "next_decision", "choose", "## With subagents", "orchestrator.md", "without subagents",
			"Reading the game", "no timewalk agents", "only in your hand-offs",
			"`timewalk:plan`", "`timewalk-plan`", "Never call `my_deck` yourself", "Outs:", "Your hand stays private after the game too",
			"not the plan agent (an older install)", "Never call `view_board`", "doesn't answer it: wait for the player's reply",
			// A game is hosted by default; "play it here", or no Claude connected, plays it in the session.
			"`hosted: true`", "play it here", "this session is free", "account dialog on play.timewalk.gg",
			"Don't call `my_deck`, don't read `orchestrator.md`",
		},
		"contribute-playbook": {
			"list_content()", "read_content(path)", "read_source(src)", "`archive/manifest/` or `.claude/skills/`",
			".claude/skills/draft-playbook/SKILL.md", ".claude/skills/draft-playbook/KINDS.md",
			".claude/skills/draft-knowledge/STYLE.md",
			"[[player-<handle>]]", "[[game-<id>]]", "[[source-N]]", "~/timewalk-contrib/<id>/sources/",
			"presign_submission_upload(snapshot, files)", "submit(id, snapshot, handle, note)", "list_submissions()",
		},
		"contribute-snapshot": {
			"list_content()", "read_content(path)", "read_source(src)", "`archive/manifest/` or `.claude/skills/`",
			".claude/skills/research-window/SKILL.md", ".claude/skills/harvest-decks/SKILL.md",
			".claude/skills/draft-knowledge/SKILL.md", "verbatim",
			"[[player-<handle>]]", "[[game-<id>]]", "[[source-N]]", "~/timewalk-contrib/<id>/sources/",
			"presign_submission_upload(snapshot, files)", "submit(id, snapshot, handle, note)", "list_submissions()",
		},
	}
	entries, err := os.ReadDir("plugins/timewalk/skills")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		dirs = append(dirs, e.Name())
	}
	if len(dirs) != len(skills) {
		t.Errorf("plugins/timewalk/skills = %v, want the %d skills this test checks", dirs, len(skills))
	}
	for name, wants := range skills {
		b, err := os.ReadFile("plugins/timewalk/skills/" + name + "/SKILL.md")
		if err != nil {
			t.Error(err)
			continue
		}
		body := string(b)
		if head := "---\nname: " + name + "\ndescription: >-\n  "; !strings.HasPrefix(body, head) {
			t.Errorf("%s: frontmatter does not open with %q", name, head)
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
		if name == "playing-timewalk" && strings.Contains(body, "timewalk:rest") {
			t.Errorf("%s still routes roles by hand; orchestrator.md holds the routing", name)
		}
	}

	var market struct {
		Plugins []struct{ Description string }
	}
	readJSON(t, ".claude-plugin/marketplace.json", &market)
	if len(market.Plugins) != 1 || !strings.Contains(market.Plugins[0].Description, "contribute-playbook") || !strings.Contains(market.Plugins[0].Description, "contribute-snapshot") {
		t.Errorf("marketplace description does not name the contributor skills: %+v", market.Plugins)
	}
	// Both descriptions say asking Claude for a game starts a hosted game by default.
	var plugin struct{ Description string }
	readJSON(t, "plugins/timewalk/.claude-plugin/plugin.json", &plugin)
	for name, desc := range map[string]string{"plugin.json": plugin.Description, "marketplace.json": market.Plugins[0].Description} {
		if !strings.Contains(desc, "starts a hosted game by default") || !strings.Contains(desc, "play it here") {
			t.Errorf("%s description does not say games are hosted by default and \"play it here\" plays in the session: %q", name, desc)
		}
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "playing-timewalk/orchestrator.md") {
		t.Error("README's pi setup does not install orchestrator.md beside the playing skill")
	}
	if !strings.Contains(string(readme), "## Contribute snapshots and playbooks") {
		t.Error("README lacks its Contribute snapshots and playbooks section")
	}
}

// The plugin's agents: plugins/timewalk/agents/<role>.md, which Claude Code
// registers as timewalk:<role> for the playing-timewalk skill's "With
// subagents" game. Each is copied from timewalk-table's `just plugin-agents`:
// frontmatter first (name, model, effort, tools, omitClaudeMd), then the header naming the commit.
// The plan agent decides nothing: it reads the deck and the board for the
// orchestrator, and sideboards, so its tools are those alone.
func TestPluginAgents(t *testing.T) {
	roles := []string{"combat", "main", "mulligan", "plan", "respond", "rest"}
	entries, err := os.ReadDir("plugins/timewalk/agents")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(roles) {
		t.Errorf("plugins/timewalk/agents has %d files, want the %d this test checks", len(entries), len(roles))
	}
	for _, role := range roles {
		b, err := os.ReadFile("plugins/timewalk/agents/" + role + ".md")
		if err != nil {
			t.Error(err)
			continue
		}
		body := string(b)
		if !strings.HasPrefix(body, "---\nname: "+role+"\n") {
			t.Errorf("%s.md: frontmatter does not open with name: %s", role, role)
		}
		end := strings.Index(body[4:], "\n---\n")
		if end < 0 {
			t.Errorf("%s.md: frontmatter has no closing ---", role)
			continue
		}
		front, rest := body[:end+4], body[end+4+5:]
		// tools and omitClaudeMd keep a subagent from loading the session's every MCP tool and CLAUDE.md.
		tools := "\ntools: mcp__plugin_timewalk_timewalk__next_decision, mcp__plugin_timewalk_timewalk__choose"
		if role == "plan" {
			tools = "\ntools: mcp__plugin_timewalk_timewalk__my_deck, mcp__plugin_timewalk_timewalk__view_board, mcp__plugin_timewalk_timewalk__sideboard\n"
		}
		for _, want := range []string{"\nmodel: claude-", tools, "\nomitClaudeMd: true"} {
			if !strings.Contains(front, want) {
				t.Errorf("%s.md: frontmatter lacks %q", role, strings.TrimSpace(want))
			}
		}
		if !strings.HasPrefix(rest, "\n<!-- Copied (below this header) from timewalk-table's `just plugin-agents` at commit ") ||
			!strings.Contains(rest, "timewalk-table is the source: change it there first, copy it here again with this header's commit updated") ||
			!strings.Contains(rest, "configs/opus-all.json") {
			t.Errorf("%s.md: no source header naming configs/opus-all.json right after the frontmatter", role)
		}
	}
}

// The pi agents: plugins/timewalk/pi-agents/timewalk-<role>.md, which the
// README's pi setup fetches into ~/.pi/agent/agents/. Each is copied from
// timewalk-table's `just plugin-agents <folder> pi` with the header naming the
// commit; its name has no colon (pi's agent names are plain) and its tools are
// only the timewalk channel's, ext:channels.tools/<tool>.
func TestPluginPiAgents(t *testing.T) {
	roles := []string{"combat", "main", "mulligan", "plan", "respond", "rest"}
	entries, err := os.ReadDir("plugins/timewalk/pi-agents")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(roles) {
		t.Errorf("plugins/timewalk/pi-agents has %d files, want the %d this test checks", len(entries), len(roles))
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range roles {
		file := "timewalk-" + role + ".md"
		if !strings.Contains(string(readme), file) {
			t.Errorf("README's pi setup does not fetch %s", file)
		}
		b, err := os.ReadFile("plugins/timewalk/pi-agents/" + file)
		if err != nil {
			t.Error(err)
			continue
		}
		body := string(b)
		end := strings.Index(body[4:], "\n---\n")
		if !strings.HasPrefix(body, "---\n") || end < 0 {
			t.Errorf("%s: no frontmatter", file)
			continue
		}
		front, rest := body[4:end+4], body[end+4+5:]
		var name, tools string
		for _, line := range strings.Split(front, "\n") {
			if v, ok := strings.CutPrefix(line, "name: "); ok {
				name = v
			}
			if v, ok := strings.CutPrefix(line, "tools: "); ok {
				tools = v
			}
		}
		if name != "timewalk-"+role || strings.Contains(name, ":") {
			t.Errorf("%s: name = %q, want timewalk-%s", file, name, role)
		}
		if tools == "" {
			t.Errorf("%s: no tools line", file)
		}
		if want := "ext:channels.tools/my_deck, ext:channels.tools/view_board, ext:channels.tools/sideboard"; role == "plan" && tools != want {
			t.Errorf("%s: tools = %q, want %q", file, tools, want)
		}
		for _, tool := range strings.Split(tools, ",") {
			if tool = strings.TrimSpace(tool); !strings.HasPrefix(tool, "ext:channels.tools/") {
				t.Errorf("%s: tool %q is not the timewalk channel's (ext:channels.tools/...)", file, tool)
			}
		}
		if strings.Contains(body, "mcp__") {
			t.Errorf("%s names a Claude Code tool (mcp__...)", file)
		}
		if !strings.HasPrefix(rest, "\n<!-- Copied (below this header) from timewalk-table's `just plugin-agents` at commit ") ||
			!strings.Contains(rest, "`just plugin-agents <this folder> pi`") {
			t.Errorf("%s: no source header right after the frontmatter", file)
		}
	}
}

// The orchestrator's instructions for a game with subagents: generated by timewalk-table's `just plugin-agents`
// beside the role agents, and copied beside the playing-timewalk skill (not into agents/, where Claude Code would
// load it as an agent), with the header naming the commit. It carries the strategy guide and the brief's five answers.
func TestPluginOrchestrator(t *testing.T) {
	b, err := os.ReadFile("plugins/timewalk/skills/playing-timewalk/orchestrator.md")
	if err != nil {
		t.Fatal(err)
	}
	body := string(b)
	if !strings.HasPrefix(body, "<!-- Copied (below this header) from timewalk-table's `just plugin-agents` at commit ") {
		t.Error("orchestrator.md: no source header at the top")
	}
	for _, want := range []string{"Role:", "Standing:", "Clock:", "Beats me:", "Life:", "timewalk:respond", "timewalk:mulligan", "brief: true", "timewalk:plan", "Never call my_deck yourself"} {
		if !strings.Contains(body, want) {
			t.Errorf("orchestrator.md lacks %q", want)
		}
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// The band's words: test/band-view.test.mjs under node, when there is one
// (CI's ubuntu-latest has it).
func TestBandView(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node on PATH")
	}
	out, err := exec.Command(node, "--test", "test/band-view.test.mjs").CombinedOutput()
	if err != nil {
		t.Fatalf("node --test test/band-view.test.mjs: %v\n%s", err, out)
	}
}
