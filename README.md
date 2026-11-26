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
