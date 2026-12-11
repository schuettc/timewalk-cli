package cmd

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	plugin "github.com/schuettc/timewalk-cli/plugins/timewalk"
)

func tempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows
	return home
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

// The plugin folder is the one source: the binary carries exactly its
// playing skill and its guide, byte for byte.
func TestEmbeddedCopiesEqualThePluginFolder(t *testing.T) {
	for _, dir := range []string{"skills/playing-timewalk"} {
		disk, err := filepath.Glob(filepath.Join("..", "..", "plugins", "timewalk", dir, "*.md"))
		if err != nil || len(disk) == 0 {
			t.Fatalf("no files in plugins/timewalk/%s (%v)", dir, err)
		}
		entries, err := fs.ReadDir(plugin.Files, dir)
		if err != nil {
			t.Fatal(err)
		}
		var embedded []string
		for _, e := range entries {
			embedded = append(embedded, e.Name())
		}
		var names []string
		for _, p := range disk {
			names = append(names, filepath.Base(p))
			want, _ := os.ReadFile(p)
			got, err := fs.ReadFile(plugin.Files, dir+"/"+filepath.Base(p))
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("embedded %s/%s differs from the plugin folder (%v)", dir, filepath.Base(p), err)
			}
		}
		sort.Strings(names)
		if strings.Join(names, ",") != strings.Join(embedded, ",") {
			t.Errorf("%s: embedded %v, plugin folder %v", dir, embedded, names)
		}
	}
}

func TestSetupPiWritesTheSkillAndChannelKeepingOtherEntries(t *testing.T) {
	home := tempHome(t)
	channels := filepath.Join(home, ".pi", "agent", "channels.json")
	writeFile(t, channels, `{"channelServers": {"muster": {"command": "muster", "args": ["channel"]}}, "other": 1}`)
	mcp := filepath.Join(home, ".config", "mcp", "mcp.json")
	writeFile(t, mcp, `{"mcpServers": {"timewalk": {"url": "https://old"}, "keep": {"command": "k"}}}`)
	writeFile(t, filepath.Join(home, ".pi", "agent", "skills", "playing-timewalk", "SKILL.md"), "old skill")

	var out bytes.Buffer
	if err := Run([]string{"setup", "pi"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}

	for _, f := range []string{"skills/playing-timewalk/SKILL.md", "skills/playing-timewalk/reading-the-game.md"} {
		want, _ := fs.ReadFile(plugin.Files, f)
		got, err := os.ReadFile(filepath.Join(home, ".pi", "agent", filepath.FromSlash(f)))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s not written from the binary (%v)", f, err)
		}
	}
	if agents, _ := os.ReadDir(filepath.Join(home, ".pi", "agent", "agents")); len(agents) != 0 {
		t.Errorf("setup pi wrote %d files into ~/.pi/agent/agents, want none", len(agents))
	}

	c := readJSONFile(t, channels)
	servers := c["channelServers"].(map[string]any)
	got, _ := json.Marshal(servers["timewalk"])
	if string(got) != `{"args":["channel"],"command":"timewalk"}` {
		t.Errorf("timewalk channel entry = %s", got)
	}
	if servers["muster"] == nil || c["other"] == nil {
		t.Errorf("other entries lost: %v", c)
	}

	m := readJSONFile(t, mcp)["mcpServers"].(map[string]any)
	if m["timewalk"] != nil || m["keep"] == nil {
		t.Errorf("mcp.json servers = %v, want only keep", m)
	}

	for _, want := range []string{"SKILL.md", "reading-the-game.md", "channels.json", "mcp.json", "/reload"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestSetupPiCreatesChannelsJSONAndIsIdempotent(t *testing.T) {
	home := tempHome(t)
	var first bytes.Buffer
	if err := Run([]string{"setup", "pi"}, &first); err != nil {
		t.Fatalf("%v\n%s", err, first.String())
	}
	snapshot := func() map[string]string {
		files := map[string]string{}
		_ = filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := os.ReadFile(p)
				files[p] = string(b)
			}
			return nil
		})
		return files
	}
	before := snapshot()
	if !hasPiChannel(home) {
		t.Fatalf("channels.json lacks the timewalk entry: %v", before)
	}
	var second bytes.Buffer
	if err := Run([]string{"setup", "pi"}, &second); err != nil {
		t.Fatalf("%v\n%s", err, second.String())
	}
	after := snapshot()
	if len(before) != len(after) {
		t.Errorf("second run changed the file set: %d -> %d", len(before), len(after))
	}
	for p, b := range before {
		if after[p] != b {
			t.Errorf("second run changed %s", p)
		}
	}
	if !strings.Contains(second.String(), "already") {
		t.Errorf("second run should say the channel is already there:\n%s", second.String())
	}
}

func TestSetupNeedsPi(t *testing.T) {
	tempHome(t)
	if err := Run([]string{"setup"}, &bytes.Buffer{}); err == nil {
		t.Error("setup with no harness should fail with its usage")
	}
}

func TestSetupPiRefusesABrokenChannelsJSON(t *testing.T) {
	home := tempHome(t)
	channels := filepath.Join(home, ".pi", "agent", "channels.json")
	writeFile(t, channels, `{not json`)
	if err := Run([]string{"setup", "pi"}, &bytes.Buffer{}); err == nil {
		t.Error("setup should refuse a channels.json it can't read")
	}
	if b, _ := os.ReadFile(channels); string(b) != `{not json` {
		t.Errorf("broken channels.json was overwritten: %s", b)
	}
}
