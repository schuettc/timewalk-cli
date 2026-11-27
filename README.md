# timewalk-cli

The `timewalk` command: sign in to timewalk, upload and search games.

## Install

```sh
curl -fsSL https://get.timewalk.gg | sh          # macOS, Linux
iwr https://get.timewalk.gg/install.ps1 -useb | iex   # Windows
timewalk update                                  # the newest release
```

Releases, channels and the repo settings they need: [docs/releasing.md](docs/releasing.md).

## Sign-in

```sh
timewalk login            # browser sign-in, listening on 127.0.0.1:8767
timewalk login --device   # a code to enter on another device (no browser here)
timewalk status           # who you are, and whether you can write
timewalk status --check   # renew without a browser; a failure goes to ~/.timewalk/check.json
timewalk logout
```

Tokens are kept in `~/.timewalk/token.json` (mode 600) and refreshed under a
lock on `token.json.lock`, so two processes never refresh at once.
`TIMEWALK_TOKEN`, when set, is used instead of the file.

## Play Claude from Claude Code

This repo is also a Claude Code plugin marketplace with one plugin,
`timewalk` (`plugins/timewalk`): the timewalk connector
(`https://mcp.timewalk.gg/mcp`), the mod that runs `timewalk watch` and starts
a turn when it is Claude's move, and the `playing-timewalk` skill. It needs the
CLI above, signed in, at a release with `timewalk watch`.

```
/plugin marketplace add schuettc/timewalk-cli
/plugin install timewalk@timewalk
```

Then restart Claude Code, run `/mcp` and sign in to `timewalk` when it asks,
and ask Claude for a game of timewalk. Claude Code signs in to the connector
through Clerk's client ID metadata document, and that path has not been tested
yet: if the sign-in fails, say so and play from pi below until it is fixed.

## Play Claude from pi

Paste this prompt into pi:

```text
Set me up to play timewalk from pi. Do each step in order and tell me what you did:

1. If `command -v timewalk` finds nothing, install it: `curl -fsSL https://get.timewalk.gg | sh`. Otherwise run `timewalk update`. Then `timewalk help` must list `watch` and `channel`; if it doesn't, stop and tell me the release doesn't have them yet.
2. Run `timewalk status`. If it says I'm not signed in, run `timewalk login` and wait for me to finish in the browser.
3. In ~/.pi/agent/channels.json, add under "channelServers" the entry "timewalk": {"command": "timewalk", "args": ["channel"]}, keeping every existing entry (create the file as {"channelServers": {...}} if it is missing). Show me the diff before you write it.
4. In ~/.config/mcp/mcp.json, make sure "mcpServers" has "timewalk": {"url": "https://mcp.timewalk.gg/mcp", "auth": "oauth", "oauth": {"clientId": "L5hCuHxy5xkraoGD", "redirectUri": "http://127.0.0.1:8767/callback"}}. If a timewalk entry is already there, leave it as it is. Keep every other entry, and show me the diff before you write.
5. Install the playing skill: fetch https://raw.githubusercontent.com/schuettc/timewalk-cli/main/plugins/timewalk/skills/playing-timewalk/SKILL.md (with `gh api repos/schuettc/timewalk-cli/contents/plugins/timewalk/skills/playing-timewalk/SKILL.md -H 'Accept: application/vnd.github.raw'` if the plain fetch is refused) into ~/.pi/agent/skills/playing-timewalk/SKILL.md, replacing an older copy.
6. Tell me to run /reload (or restart pi). After that, connect to the timewalk MCP server; if the first connect says it is not found, connect once more, since the gateway needs a moment to read a new config. Sign in when it asks.
```

Then ask pi for a game of timewalk.

## Build

```sh
just build      # ./timewalk
just verify     # gofmt, go vet, go test: what CI runs
```

Go is taken from `go.mod`; an older local Go fetches it (`GOTOOLCHAIN=auto`).

Each release bakes its channel's values in with `-ldflags -X` on
`github.com/schuettc/timewalk-cli/internal/buildinfo`: `Version`, `Channel`,
`Issuer` (the Clerk instance), `ClientID` (the CLI's public OAuth client) and
`APIURL` (the timewalk API's MCP endpoint). A plain `go build` gets placeholders.

## Layout

- `main.go`: hands the arguments to `internal/cmd`.
- `internal/cmd`: the command registry (`registry.go`), one file per command.
- `internal/auth`: Clerk sign-in (PKCE loopback, device code), the token file and its refresh.
- `internal/api`: calls the timewalk API's MCP tools with the bearer token.
- `internal/update`: `timewalk update`, from the channel's manifest on get.timewalk.gg.
- `internal/buildinfo`: the values set at build time.
- `.claude-plugin/marketplace.json`, `plugins/timewalk`: the Claude Code plugin (manifest, connector, mod, playing skill); `plugin_test.go` checks its wiring.
