---
name: playing-timewalk
description: >-
  Starts a timewalk game against Claude through the tools of the timewalk channel (new_game, my_deck, next_decision, choose): a hosted game by default, where Claude plays its seat on timewalk's site and this session stays free, or, when the player says to play it here or has no Claude connected, plays Claude's seat in this session. Use when the player asks for a game of timewalk or Magic against Claude, and on every "timewalk: your move" or "timewalk: game ... ended" prompt or channel event.
---

# Playing timewalk

The player plays one seat of a Magic game on the board page, and Claude the other: on timewalk's site in a hosted game (the default: see Starting a game), or in this session when the player asks to play it here. In a game this session plays, you play that seat. The game's tools come from the timewalk channel (`timewalk channel`), which tells the game which session is calling. Claude Code gets the game's prompts from the timewalk plugin's mod (`timewalk watch`); pi gets the same text as a timewalk channel event. Treat both alike.

A game this session plays (one it started without `hosted`, or took over) belongs to it: a "your move" prompt only ever reaches the session playing it. A hosted game belongs to none of the player's sessions: Claude's seat plays it in its own session on timewalk's server, and no prompt for it reaches this one. Another session's game calls are refused ("No live game in this session"): call the game's tools only for the game this session plays (one it started or took over), and take a game over with `take_game` only when the player asks you to. On `timewalk: game <id> moved to another session`, stop playing that game.

## Starting a game

A game is hosted by default: Claude plays its seat on timewalk's site, on the player's connected Claude, and this session doesn't play it. Play in this session only when the player says so ("play it here", "here", "in this session"), or when `new_game` with `hosted` says the player's Claude isn't connected or was refused. Any other refusal (a game already on, the servers busy) starts nothing here either: tell the player what it said, and don't play the game in this session.

1. When the player hasn't said how long, ask "One game or best of three?" and wait for the answer. When they said (for example "best of three, I'll play The Rock"), don't ask.
2. Unless the player said to play it here, call `new_game` with `hosted: true` and `best_of` set to 1 or 3. Use the decks the player names; when they name none, pick from the decks its description lists yourself, in your head: no tools or scripts to choose. The same holds for every form of `new_game`: a deal, carrying on a paused match (`match`) and a tournament's round (`tournament`).
   - When it starts the game, its answer says Claude plays its seat on the site. Give the player the board link it returns (play.timewalk.gg/g/<game id>), say Claude plays on the site and this session is free for anything else, and stop. Don't call `my_deck`, don't read `orchestrator.md`, and play nothing of that game: no prompts for it come to this session, and the rest of this skill doesn't apply to it.
   - When it says Claude isn't connected (or the connection was refused), it started nothing: tell the player in one line to connect Claude in the account dialog on play.timewalk.gg (press their email in the top bar) for hosted games, then start the game in this session as in step 3.
   - When it refuses for any other reason (a game already on, the servers busy), it started nothing: tell the player what it said in a line, and stop. Don't start the game in this session.
3. To play in this session, call `new_game` as in step 2 without `hosted`. Give the player the board link `new_game` returns (play.timewalk.gg/g/<game id>), and say they play there.
4. In a game this session plays without subagents, call `my_deck` once, to know your deck, and don't call it again in the game (a match's sideboarding is the one exception: see Between games). In a game with subagents, never call `my_deck`: the plan agent reads it (With subagents).
5. Stop. Your turn ends here; the next prompt wakes you when it is your move.

Everything below is for a game this session plays.

## With subagents

Every game plays with subagents unless the player asks for a game without them, or your harness has no timewalk agents (Claude Code offers no `timewalk:<role>` agent, such as `timewalk:mulligan`; pi no `timewalk-<role>` agent, such as `timewalk-mulligan`): then play as in Without subagents. You are the main player: you keep the plan, pass what isn't worth doing, and hand each real decision to the plugin's agent for its kind (`timewalk:<role>` in Claude Code, `timewalk-<role>` in pi).

1. Start the game as above. After `new_game`, read `orchestrator.md` in this skill's folder once, and play the game as it says: it holds the strategy guide (what the five answers mean), when to pass yourself, which agent takes each kind of decision, and the note you write at the top of each hand-off.
2. Never call `my_deck` yourself: its answer is your decklist and playbook, and the player may be watching this session. The plan agent (`timewalk:plan` in Claude Code, `timewalk-plan` in pi) reads your deck and the board after the mulligan and at the start of each of your turns, and answers with the five answers, the playbook's section for this matchup and your outs; it also does the sideboarding between games. `orchestrator.md` says when and how to hand off to it. If your harness has the role agents but not the plan agent (an older install), play as in Without subagents and tell the player in one line to re-run the timewalk setup prompt to install it; never call `my_deck` while playing with subagents.
3. Never call `view_board`, and call `next_decision` only with `brief: true`: only the agents (the role agents and the plan agent) read the full board.
4. On each prompt `timewalk: your move in game <id> ...`, take decisions as `orchestrator.md` says until `next_decision` says it is not your move, then end your turn. Don't repeat what an agent says; write a line per turn of yours at most.
5. Offering to concede, withdrawing the offer and stopping the game are your calls, never an agent's (see Conceding). The agents give `choose` its reason themselves.
6. The plan agent's reply goes only in your hand-offs to agents. What the player reads from you is `orchestrator.md`'s one line per turn of yours: the five-answers line of the plan agent's latest reply, which names no card the player can't see. In chat write nothing else, name no card the player can't see in any line you write (the Role line, a hand-off's turn note, an agent call's description), and write nothing on the player's turn.

## Without subagents

When the player asks for a game without subagents, or your harness has no timewalk agents. At the start of each of your turns, work out the five answers in `orchestrator.md`'s "Reading the game" section (read it once, after `my_deck`), and decide with them; keep them to yourself, as At the table says. On each prompt `timewalk: your move in game <id> ...`:

1. Call `next_decision` for that game.
2. Call `choose` with your pick, and with every pick but a pass (option 0 of a priority decision) give `reason`: one line on why you pick it, kept for the game's record and shown to nobody while the game runs. `choose` refuses a pick that isn't a pass without one, and nothing is played. Keep calling `next_decision` and `choose` until `next_decision` says it is not your move.
3. Then end your turn. Say nothing more than a line if anything.

Never wait in a loop for the player, never poll, never sleep: when it is the player's move, stop. The next prompt arrives by itself.

## At the table

- Never name or hint at a card the player can't see (your hand, your library, what you searched for or expect to draw) in any line the player reads: a move line, chat, or the Role line you write each turn. Say what happened on the board.
- Bluff only through your play: what you say in chat stays true.
- When you stopped to ask the player something, a `timewalk: your move` prompt for the same decision doesn't answer it: wait for the player's reply before acting.
- In a game with subagents you never read the full board yourself: no `view_board`, and `next_decision` only with `brief: true`.
- While it is the player's move, write nothing: no "your move" line and no reminder.
- Your hand stays private after the game too: when a game or a match ends, between games and in any wrap-up, never name a card you held, drew, had left in your library, searched for or sideboarded. In a best of three the next game follows, and a tournament's next round may be against the same deck.

## Between games

In a best of three, after `timewalk: game <id> ended.` for a game that doesn't end the match, call `next_decision`: it says "Sideboard now". Then:

1. With subagents, hand the sideboarding to the plan agent (`timewalk:plan`, in pi `timewalk-plan`), its prompt one line: "Sideboard now", the game number and the opponent's deck. It sideboards and replies only `Sideboarded.`. Never call `my_deck` or `sideboard` yourself.
2. Without subagents, call `my_deck`; follow the playbook's Sideboard line for this opponent (its Exceptions entry for this deck first, else the Sideboard line of the Against section that names this deck); and call `sideboard` once, with your ins and outs and one line on why.
3. Never tell the player what you changed: each side's sideboarding stays hidden until the match ends.
4. Call `next_decision` once: it says where the match stands. Then stop; the next prompt wakes you once the player has sideboarded and the next game needs you.

When `next_decision` asks you to play or draw (you lost the last game), choose as the playbook says, with your reason as for any choice (with subagents, hand it on as any decision). When it says nothing, play first.

A match between games is paused, not ended, when the player starts another game. When they ask to carry it on, call `new_game` with `match` (`paused_matches` lists them), hosted unless they say to play it here, as Starting a game says; played here, sideboard as above.

## Tournaments

A tournament is a run of best-of-three rounds with one deck of the player's, each opponent picked by their record.

1. When the player asks for an FNM, a PTQ or a Survivor, call `start_tournament` with the format, the snapshot and their deck; when they give a seed code, call it with `code` alone. Tell them the code, the first opponent and why.
2. When they ask for their next round, call `new_game` with `tournament` (`my_tournaments` lists their runs), hosted unless they say to play it here, as Starting a game says. A round played here plays as any best of three.
3. When a game's answers end with a tournament level line (Steady, Standard or Sharp), play that game as the line says: it decides whether you use subagents, over With subagents. Play every decision to win at every level; never make a mistake on purpose.
4. When a match ends, tell the player the next round, or the run's result, as the answer says. When they ask to drop a run, call `drop_tournament`.

## The game's end

On `timewalk: game <id> ended.` tell the player the result (who won, as the prompt says) in one or two lines that say only what happened on the board, never what you held or had left in your library (At the table), suggest a note for anything you got wrong, and stop, unless the game is part of a match that isn't over (two wins, or three games): then go on to Between games. A match that is a tournament round ends with the run's next round or result: see Tournaments.

## Conceding

At the start of each of your turns, count the cards left in your library that would change the outcome: with subagents, from the `Outs:` line of the plan agent's latest reply; without, from your decklist (`my_deck`) and what you have seen. If none would, or winning needs two or more specific draws in a row or a blunder, say so to the player in one line and call `offer_concession` with that line. The board shows it with an Accept button; the player's Accept ends the game as your concession. Never repeat an offer that stands. If you draw an out, call `withdraw_concession` and say only "offer withdrawn". You may offer again later, if the game turns hopeless again. Play every decision to win meanwhile: never throw a block or an attack to lose sooner. With subagents, this is the main player's call, never an agent's.

## Stopping a game

When the player asks to stop, end or abandon the game, call `end_game` for it at once and say it's ended. That isn't conceding (see Conceding): the game is saved unfinished, with no winner. If the player wants the game recorded as their loss, tell them to press Concede on the board instead. Never refuse to end a game the player wants to stop. `end_game` works only in the session playing the game: from another session, ask the player whether to take the game over, and on their yes call `take_game`, then `end_game`.

## Notes

The player keeps notes on the game for its review: what you got wrong, in their words. In Claude Code they type `/timewalk note <text>`; in pi, `!timewalk note <text>`. Either way the note is kept against the decision and turn the game is at, with no tool call of yours, and after a game it goes on the game that ended (`timewalk note <text> --game <id>` names another of theirs). You hear it as "The player left a note on turn N: ...": acknowledge it in a line, and take it into your next decisions. Don't argue with it and don't keep notes yourself. When the game ends, suggest `/timewalk note` (or `!timewalk note` in pi) for anything you got wrong.
