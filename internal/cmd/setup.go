package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	plugin "github.com/schuettc/timewalk-cli/plugins/timewalk"
)

const setupUsage = "usage: timewalk setup pi"

// piChannelEntry is the channelServers entry pi starts the timewalk channel from.
var piChannelEntry = map[string]any{"command": "timewalk", "args": []any{"channel"}}

// runSetup installs what a harness needs to play timewalk. Only pi needs it:
// the Claude Code plugin carries its own copies.
func runSetup(args []string, out io.Writer) error {
	if len(args) != 1 || args[0] != "pi" {
		return fmt.Errorf("%s", setupUsage)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find your home folder: %w", err)
	}
	return setupPi(home, out)
}

// setupPi writes the binary's playing skill and subagents into pi's folders,
// adds the timewalk channel to channels.json (an entry already there, even one
// naming another path, is kept as it is) and removes the old timewalk MCP
// connector, keeping every other entry. Running it again changes nothing.
func setupPi(home string, out io.Writer) error {
	agent := filepath.Join(home, ".pi", "agent")

	// Check channels.json first, so a file it can't read stops it before it
	// writes anything.
	channels := filepath.Join(agent, "channels.json")
	doc, err := readJSONObject(channels)
	if err != nil {
		return err
	}

	copies := []struct{ from, to string }{
		{"skills/playing-timewalk", filepath.Join(agent, "skills", "playing-timewalk")},
		{"pi-agents", filepath.Join(agent, "agents")},
	}
	for _, c := range copies {
		entries, err := fs.ReadDir(plugin.Files, c.from)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(c.to, 0o755); err != nil {
			return err
		}
		for _, e := range entries {
			data, err := fs.ReadFile(plugin.Files, path.Join(c.from, e.Name()))
			if err != nil {
				return err
			}
			dest := filepath.Join(c.to, e.Name())
			if old, err := os.ReadFile(dest); err == nil && bytes.Equal(old, data) {
				fmt.Fprintf(out, "up to date  %s\n", dest)
				continue
			}
			if err := os.WriteFile(dest, data, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(out, "wrote       %s\n", dest)
		}
	}

	if doc == nil {
		doc = map[string]any{}
	}
	servers, _ := doc["channelServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	if _, ok := servers["timewalk"]; ok {
		fmt.Fprintf(out, "already has the timewalk channel  %s\n", channels)
	} else {
		servers["timewalk"] = piChannelEntry
		doc["channelServers"] = servers
		if err := writeJSONObject(channels, doc); err != nil {
			return err
		}
		fmt.Fprintf(out, "added the timewalk channel  %s\n", channels)
	}

	// The old connector: the channel carries the game's tools now.
	for _, f := range []string{filepath.Join(home, ".config", "mcp", "mcp.json"), filepath.Join(agent, "mcp-adapter.json")} {
		doc, err := readJSONObject(f)
		if err != nil {
			fmt.Fprintf(out, "left alone   %s: %v\n", f, err)
			continue
		}
		servers, _ := doc["mcpServers"].(map[string]any)
		if _, ok := servers["timewalk"]; !ok {
			continue
		}
		delete(servers, "timewalk")
		if err := writeJSONObject(f, doc); err != nil {
			return err
		}
		fmt.Fprintf(out, "removed the old timewalk MCP server  %s\n", f)
	}

	fmt.Fprintln(out, "Run /reload in pi (or restart pi) to load them.")
	return nil
}

// readJSONObject reads a JSON object file; a missing file is nil and no error.
func readJSONObject(file string) (map[string]any, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("read %s: %w (fix it and run `timewalk setup pi` again)", file, err)
	}
	return doc, nil
}

func writeJSONObject(file string, doc map[string]any) error {
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append(data, '\n'), 0o644)
}

// hasPiChannel says whether pi's channels.json under home has the timewalk entry.
func hasPiChannel(home string) bool {
	doc, err := readJSONObject(filepath.Join(home, ".pi", "agent", "channels.json"))
	if err != nil || doc == nil {
		return false
	}
	servers, _ := doc["channelServers"].(map[string]any)
	_, ok := servers["timewalk"]
	return ok
}
