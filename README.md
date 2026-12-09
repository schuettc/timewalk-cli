# timewalk-cli

Play Magic against Claude: the `timewalk` command and the Claude Code plugin. Play is by invitation for now. The first way to play is in your browser: sign in at [play.timewalk.gg](https://play.timewalk.gg/), connect Claude and press Start game, as the [testers' guide](docs/testers.md) says. The rest of this page is for playing from Claude Code or pi, and for the command. The command also signs you in to timewalk and uploads and searches games.

## Install

```sh
curl -fsSL https://get.timewalk.gg | sh          # macOS, Linux: in a terminal, also signs you in and adds the Claude Code plugin
iwr https://get.timewalk.gg/install.ps1 -useb | iex   # Windows
timewalk update                                  # the newest release
```

Releases, channels and the repo settings they need: [docs/releasing.md](docs/releasing.md).

## Sign-in

```sh
timewalk login            # browser sign-in, listening on 127.0.0.1:8767
timewalk login --device   # a code to enter on another device (no browser here)
timewalk status           # who you are; that you can play; your game-store access
timewalk status --check   # renew without a browser; a failure goes to ~/.timewalk/check.json
timewalk logout
```

Tokens are kept in `~/.timewalk/token.json` (mode 600) and refreshed under a
lock on `token.json.lock`, so two processes never refresh at once.
`TIMEWALK_TOKEN`, when set, is used instead of the file.

## Play Claude from Claude Code

The browser is the first way to play, and needs none of this: see the testers' guide, [docs/testers.md](docs/testers.md). Play from Claude Code when you want Claude to run in your own session.

This repo is also a Claude Code plugin marketplace with one plugin, `timewalk` (`plugins/timewalk`): an MCP server that runs `timewalk channel` and carries the game's tools, the mod that runs `timewalk watch` and starts a turn when it is Claude's move, and the `playing-timewalk` skill. It needs the CLI above at 0.3.0 or later, signed in with `timewalk login`: that sign-in is the plugin's only one.

On macOS and Linux the installer, when run in a terminal, runs these two for you when Claude Code is installed (as `claude plugin marketplace add schuettc/timewalk-cli` and `claude plugin install timewalk@timewalk`); on Windows, run them yourself in Claude Code:

```
/plugin marketplace add schuettc/timewalk-cli
/plugin install timewalk@timewalk
```

Then restart Claude Code and ask Claude for a game of timewalk. It starts a hosted game by default: Claude plays its seat on play.timewalk.gg on the Claude you connected there, gives you the board link, and the session stays free. With no Claude connected, it says where to connect it and plays the game in the session. Say "play it here" to have the session play Claude's seat: such a game belongs to the session that starts it, only that session gets its moves, and another session takes it over only when you ask it to (it calls `take_game`).

While a game the session plays is live, a band above the prompt shows it: the snapshot and decks, whose move it is, the life totals, the turn, the notes and the board link, then the result once it ends. `timewalk watch` keeps it in `~/.timewalk/live/<session>.json`. `/timewalk note <text>` leaves a note on the game (see [Notes on a game](#notes-on-a-game)). The plugin's one hooks module is `hooks/band.js`, which loads the generated `hooks/register.js` unchanged; its words are in `hooks/band-view.js`, tested by `test/band-view.test.mjs`.

## Play Claude from pi

The browser is the first way to play ([docs/testers.md](docs/testers.md)); this is for playing from pi. Paste this prompt into pi:

```text
Set me up to play timewalk from pi. Do each step in order and tell me what you did:

1. If `command -v timewalk` finds nothing, install it: `curl -fsSL https://get.timewalk.gg | sh`. Otherwise run `timewalk update`. Then `timewalk version` must be 0.3.0 or later; if it isn't, stop and tell me the release isn't out yet.
2. Run `timewalk status`. If it says I'm not signed in, run `timewalk login` and wait for me to finish in the browser.
3. In ~/.pi/agent/channels.json, add under "channelServers" the entry "timewalk": {"command": "timewalk", "args": ["channel"]}, keeping every existing entry (create the file as {"channelServers": {...}} if it is missing). Show me the diff before you write it.
4. If ~/.config/mcp/mcp.json or ~/.pi/agent/mcp-adapter.json has a "timewalk" entry under "mcpServers" (the old connector), remove it from each, keeping every other entry, and show me the diff before you write. The channel carries the game's tools now.
5. Install the playing skill: fetch https://raw.githubusercontent.com/schuettc/timewalk-cli/main/plugins/timewalk/skills/playing-timewalk/SKILL.md (with `gh api repos/schuettc/timewalk-cli/contents/plugins/timewalk/skills/playing-timewalk/SKILL.md -H 'Accept: application/vnd.github.raw'` if the plain fetch is refused) into ~/.pi/agent/skills/playing-timewalk/SKILL.md, replacing an older copy. Fetch plugins/timewalk/skills/playing-timewalk/orchestrator.md the same way into ~/.pi/agent/skills/playing-timewalk/orchestrator.md: the skill reads its strategy guide.
6. Install the subagents the skill hands decisions to: fetch each of plugins/timewalk/pi-agents/timewalk-combat.md, timewalk-main.md, timewalk-mulligan.md, timewalk-plan.md, timewalk-respond.md and timewalk-rest.md the same way into ~/.pi/agent/agents/ under the same name, replacing older copies.
7. Tell me to run /reload (or restart pi).
```

Then ask pi for a game of timewalk. As in Claude Code, it starts a hosted game by default, and "play it here" has the session play it. Every pi session runs the channel, and a game played here belongs to the session that starts it: only that session gets its moves, and another session takes it over only when you ask it to (it calls `take_game`).

## Contribute snapshots and playbooks

Anyone who is a contributor (playing needs only a sign-in) can write a deck's playbook, revise one, fix a decklist, or capture a new snapshot, and send it to the maintainer, who reviews it and opens the pull request. For a small wording fix, use Suggest an edit on play.timewalk.gg. Every way in, and how to become a contributor, is at [play.timewalk.gg/contribute](https://play.timewalk.gg/contribute). You don't need the timewalk repo: the plugin's skills read its snapshots, atlas and archived sources through the timewalk tools. `timewalk status` says whether you are a contributor.

1. Install the plugin as for playing ([Claude Code](#play-claude-from-claude-code) or [pi](#play-claude-from-pi); in pi, fetch `plugins/timewalk/skills/contribute-playbook/SKILL.md` and `contribute-snapshot/SKILL.md` the same way as the playing skill, into `~/.pi/agent/skills/<name>/SKILL.md`).
2. Ask Claude to draft or revise the playbook for `<deck>` (`contribute-playbook`), to fix the decklist for `<deck>`, or to capture a snapshot of `<format>` from `<dates>` (`contribute-snapshot`). It asks your handle once: claims from your own play are cited as yours, `[[player-<handle>]]`.
3. Pages it reads that the archive doesn't hold yet are saved in `~/timewalk-contrib/<id>/sources/` and uploaded with the files. When you've read the draft, it submits it.

`list_submissions` shows each submission's state: waiting, taken (with the pull request) or declined (with the maintainer's note).

## Notes on a game

When Claude plays a move you think is wrong, say so in a note: it is kept on the game against the decision and turn the game is at, and the game's review reads it.

```sh
timewalk note <text>                 # on this session's live game (in pi: !timewalk note ...)
timewalk note <text> --game <id>     # on a game of yours, live or ended
timewalk games show <id>             # the game, its notes and its review
timewalk games fetch <id> <folder>   # a stored game's files, for its review (writers only)
```

## Reviews

A finished game's review is a `claude -p` run that reads the game's record, both playbooks and the player's notes, and suggests playbook changes (review.json and review.md, kept with the game). It runs on whatever machine you're at, on the Claude account signed in there (claude from the PATH, or `CLAUDE_BIN`), about $1 to $1.6 a game:

```sh
timewalk games review                      # every finished game with no review you may fetch (hosted games for a runner, and your own)
timewalk games review <id>...              # just these (a new review replaces the old)
timewalk games review --folder <dir>       # a game's folder on disk (just match's): writes the review there, uploads nothing
timewalk games review --model <m> --max-budget-usd <n>
```

Each game is fetched into `~/.timewalk/review/<id>/`, reviewed and uploaded; a game reviewed but not uploaded is uploaded on the next run without a second review. A failed game is left for the next run and the command exits 1. One run at a time (`~/.timewalk/review/.lock`). Only games with a winner are reviewed. Fetching every tester's game needs your account on the runners list.

The prompts are in `internal/review/prompts/` and embedded in the binary. `api/game-record.schema.json` and `api/review.schema.json` are copies of timewalk-table's, which validates every uploaded review; `just schema-gen` generates `internal/review/*.gen.go` from them and `just schema-gen-check` (in `just verify`) fails when they drift. `internal/review/testdata` holds timewalk-table's TypeScript reviewer's own prompts and review.md for fixed games, which the Go port matches byte for byte.

In Claude Code, `/timewalk note <text>` runs `timewalk note` with no Claude turn and tells Claude the note.

## Run Claude against Claude

`timewalk sim` plays simulated games: hosted games whose two seats are both Claude, from a queue on your machine. The API starts each game's server as for any hosted game; your machine starts one headless `claude -p` per seat (claude from the PATH, or `CLAUDE_BIN`), each with `timewalk channel` as its one MCP server on a session of its own, and each game is recorded in the game store with both seats `claude:<model>` and `ran_by` `runner:<job id>`.

What you need: this CLI signed in with `timewalk login` as a writer, and Claude Code signed in on the same machine. Nothing else: the decks and playbooks come from the hosted content, and the seat configurations (`internal/sim/seats/configs/`, copied from timewalk-table's `configs/` with `just sim-seats <timewalk-table dir>`, with its role agents and strategy guide) ship inside the CLI.

```sh
timewalk sim add <snapshot> <deck> <deck> [--seed <n>] [--games <n>] [--config <name>] [--review]   # queue a job (default 1 game, a fresh seed each, opus-all)
timewalk sim vet <snapshot> <deck> <deck> [--seeds <n>]   # vet a matchup: per fresh seed (default 2), two 3-game opus-medium jobs at the front, one with each deck in seat 2
timewalk sim vet <snapshot> <claude-deck> <player-deck> --seed <n> --stack <name>   # vet a hand-built puzzle: one 3-game opus-medium job at the front, each game dealt the stack
timewalk sim list [--all]                                  # the jobs not done (--all: every job), and the pause if one stands
timewalk sim remove <id>                                   # drop a job
timewalk sim resume                                        # clear the usage guard's pause
timewalk sim run                                           # the runner: leave it going in a terminal
```

`add` and `vet` check the snapshot and its decks against the API's `/seasons` and the configuration against the ones the CLI carries. A seedless job swaps its decks' seats from game to game; a seeded one keeps its first deck in seat 1, so every game deals the same hands. `vet --stack` takes the stack's snapshot, decks and seed as timewalk's `deals/stacks/<name>.json` has them (`just deals vet --stack <name>` in timewalk passes them); the API reads the stack itself and refuses one whose snapshot, decks or seed differ.

`timewalk sim run` keeps up to `max_games` games going (default 3) and starts the next as one ends: the queue's front first, else a filler game, the hosted seasons' pairing with the fewest finished runner games at opus-medium in the store. Vetting, par games and filler games play `opus-medium`, opus-all with every effort at medium, so each game takes less of the week's Claude usage; `add` plays opus-all unless given `--config`. A hosted game's seats are labelled with the model alone, so the filler's count takes a hosted game at opus-all as one at opus-medium. With nothing to start it looks at the queue every 5 seconds, so a game you add starts within seconds. It prints a line as each game starts and ends. Ctrl-C starts nothing more and waits for the running games to end and count; a second Ctrl-C stops them, and they go back on their jobs. A second `timewalk sim run` on the same machine is refused, naming the first one's pid. A job queued on one machine plays only there.

A finished game counts toward its job's record; an unfinished one toward its end only; a game refused (every game server in use, a seat's usage rejected, a Claude not signed in) goes back on its job uncounted. After each game the usage guard reads each seat's last rate-limit event: rejected, or utilization at or above `pause_at`, pauses the runner until the reset. A Claude that isn't signed in, a seat's claude that can't start or stops at once (before it answers a decision, or within a minute), or the API refusing the runner, pauses it until `timewalk sim resume`. `run` refuses to start when the claude it would run can't be found. Closing the terminal (SIGHUP) or SIGTERM stops the running games as a second Ctrl-C does.

Everything is under `~/.timewalk/sim/`: `queue.jsonl` (written whole under `queue.lock`), `settings.json` (`{"max_games": 3, "pause_at": 0.9, "calendar": "<timewalk>/deals/calendar.json"}`, any left out taking its default, plus `deals_ahead` (2) and `filler` (true)), `pause.json`, `deals.json`, `run.lock`, and `games/<id>/` with each seat's transcript, stderr and the game's `sim.log`. With `calendar` set, the runner reads it every minute and queues each Daily Shuffle day dropping within 3 days once, at the front: its par runs (3 games on its seed) and 10 games on other seeds; a day with a difficulty gets no par job, since its vetting games are its par games, and a day with a stack (a hand-built puzzle) gets no job at all: its stack vet's games are its par games. Without it, as on every helper's runner, no par games are queued.

## Build

```sh
just build      # ./timewalk
just verify     # the generated code's checks, gofmt, go vet, go test: what CI runs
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
- `internal/review`: the review after a finished game (`timewalk games review`): its prompts, the claude run, review.json and review.md.
- `internal/api`: calls the timewalk API's MCP tools with the bearer token and the session's `Timewalk-Session` header.
- `internal/sim`: `timewalk sim`: one simulated game (`game.go`), a seat's configuration and prompts (`seat.go`, `seats/`), the queue, guard, filler, deals and the runner.
- `internal/session`: which pi or Claude Code session this is, by the family's rule (`tools-common/harness`).
- `internal/update`: `timewalk update`, from the channel's manifest on get.timewalk.gg.
- `internal/buildinfo`: the values set at build time.
- `.claude-plugin/marketplace.json`, `plugins/timewalk`: the Claude Code plugin (manifest, `timewalk channel` as its MCP server, mod, playing and contributor skills); `plugin_test.go` checks its wiring and runs `test/band-view.test.mjs` under node.
