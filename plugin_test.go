package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The plugin's wiring: the marketplace lists plugins/timewalk, its mod runs
// the timewalk binary, and its .mcp.json names the hosted connector.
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

	var mcp struct {
		MCPServers map[string]struct{ Type, URL string } `json:"mcpServers"`
	}
	readJSON(t, "plugins/timewalk/.mcp.json", &mcp)
	if s := mcp.MCPServers["timewalk"]; s.Type != "http" || s.URL != "https://mcp.timewalk.gg/mcp" {
		t.Errorf(".mcp.json timewalk = %+v, want http https://mcp.timewalk.gg/mcp", s)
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
