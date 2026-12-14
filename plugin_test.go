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
			"new_game", "next_decision", "choose", "## Playing a game here", "reading-the-game.md",
			"Call `my_deck` once", "Your hand stays private after the game too", "not to read your hand here",
			"doesn't answer it: wait for the player's reply",
			// A game is hosted by default; "play it here" plays it in the session.
			"`hosted: true`", "play it here", "this session is free", "play.timewalk.gg/you",
			"`provider: \"claude\"`", "`provider: \"openai\"`", "`start_tournament`", "Never retry locally",
			"Don't call `my_deck`, don't read `reading-the-game.md`",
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
		// One Claude plays a game here: no subagents, no orchestrator.
		if name == "playing-timewalk" {
			for _, gone := range []string{"With subagents", "timewalk:plan", "timewalk-plan", "orchestrator.md", "subagent"} {
				if strings.Contains(strings.ToLower(body), strings.ToLower(gone)) {
					t.Errorf("%s still says %q", name, gone)
				}
			}
		}
	}
	for _, dir := range []string{"plugins/timewalk/agents", "plugins/timewalk/pi-agents", "plugins/timewalk/skills/playing-timewalk/orchestrator.md"} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s exists (%v); a game here has no agents", dir, err)
		}
	}
	// The strategy guide the skill reads, generated from timewalk-table's.
	guide, err := os.ReadFile("plugins/timewalk/skills/playing-timewalk/reading-the-game.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(guide), "Generated by timewalk-table's `just plugin-guide`") {
		t.Error("reading-the-game.md does not start with its generated-by line")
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
	// pi's copies come from the binary (`timewalk setup pi`, tested in
	// internal/cmd/setup_test.go), so the README names the command, not the files.
	if !strings.Contains(string(readme), "timewalk setup pi") {
		t.Error("README's pi setup does not run `timewalk setup pi`")
	}
	if !strings.Contains(string(readme), "## Contribute snapshots and playbooks") {
		t.Error("README lacks its Contribute snapshots and playbooks section")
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
