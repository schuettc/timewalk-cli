---
name: playing-timewalk
description: >-
  Starts a timewalk game through the timewalk channel (new_game, my_deck, next_decision, choose). The selected opponent plays on the site by default. Only when asked to play here, play Claude's seat in this session. Use when the player asks for a game of timewalk or Magic against Claude or ChatGPT (designated tester only), and on every "timewalk: your move" or "timewalk: game ... ended" prompt or channel event.
---

# Playing timewalk

The player plays one seat of a Magic game on the board page, and the opponent the other: on timewalk's site in a hosted game (the default: see Starting a game), or in this session when the player asks to play it here. In a game this session plays, you play that seat. The game's tools come from the timewalk channel (`timewalk channel`), which tells the game which session is calling. Claude Code gets the game's prompts from the timewalk plugin's mod (`timewalk watch`); pi gets the same text as a timewalk channel event. Treat both alike.

A game this session plays (one it started without `hosted`, or took over) belongs to it: a "your move" prompt only ever reaches the session playing it. A hosted game belongs to none of the player's sessions: the opponent plays on timewalk's server, and no prompt for it reaches this one. Another session's game calls are refused ("No live game in this session"): call the game's tools only for the game this session plays (one it started or took over), and take a game over with `take_game` only when the player asks you to. On `timewalk: game <id> moved to another session`, stop playing that game.

## Starting a game

Use hosted play unless the player explicitly asks to “play it here” (in this session). A hosted start uses the player's saved default or sole connection. Omit `provider` unless the player explicitly chooses an opponent. Asking Claude Code for a game isn't itself a choice of plan.

For an explicit hosted choice, use `provider: "claude"` for Claude or `provider: "openai"` for ChatGPT (designated tester only). An override never changes the default. Never send `provider` for play here. If the player asks for ChatGPT here, explain that it requires hosted play and wait for their choice.

- **New game or best of three:** Ask "One game or best of three?" only if unspecified. Use `best_of` 1 or 3, `deck` for the opponent and `opponent_deck` for the player. Use the decks they name; if they name none, pick from the tool description yourself, without tools or scripts.
- **Daily Shuffle:** Use `deal` ("today" or YYYY-MM-DD) instead of decks, snapshot, seed and format. Keep any shared deal's supplied decks and seed.
- **New tournament:** Call `start_tournament` with format, snapshot and deck or a friend's `code`. Include any hosted override here, never `hosted`. This creates the run, not a game. Give the player the code, first pairing and why. Start a round only when asked.
- **Continuation:** Use `match` from `paused_matches` or `tournament` from `my_tournaments` instead of decks, snapshot, seed and format. Never pass `provider` with either, even for round one. Retries, sideboarding and continuations keep the original opponent. If asked to switch, explain this before proceeding.

On any refusal show the reason and stop. Never retry locally or on another plan. For a missing or refused connection, point to [You](https://play.timewalk.gg/you) → Claude (Opponents for the tester). The player pastes Claude's code into timewalk or enters timewalk's temporary ChatGPT code on OpenAI's page. Never ask for a code in chat. For a usage limit, wait for reset instead.

1. For hosted play call `new_game` with `hosted: true`. Include an explicit override only for a new game, shuffle or best of three. Give the returned board link, name the opponent from the answer and say this session is free. Stop. Don't call `my_deck`, don't read `reading-the-game.md`, and play nothing of that hosted game.
2. Only for play here, call `new_game` without `hosted` or `provider`. Give the player the board link `new_game` returns and say they play there.
3. Call `my_deck` once, to know your deck, and don't call it again in the game (a match's sideboarding is the one exception: see Between games).
4. Stop. Your turn ends here; the next prompt wakes you when it is your move.

Everything below is for a game this session plays.

## Playing a game here

After `my_deck`, read `reading-the-game.md` in this skill's folder once: it is the strategy guide. At the start of each of your turns, work out its five answers (Role, Standing, Clock, Beats me, Life) and decide with them; keep them to yourself, as At the table says. On each prompt `timewalk: your move in game <id> ...`:

1. Call `next_decision` for that game.
2. Call `choose` with your pick, and with every pick but a pass (option 0 of a priority decision) give `reason`: one line on why you pick it, kept for the game's record and shown to nobody while the game runs. `choose` refuses a pick that isn't a pass without one, and nothing is played. Keep calling `next_decision` and `choose` until `next_decision` says it is not your move.
3. Then end your turn. Say nothing more than a line if anything.

Never wait in a loop for the player, never poll, never sleep: when it is the player's move, stop. The next prompt arrives by itself.

## At the table

- Never name or hint at a card the player can't see (your hand, your library, what you searched for or expect to draw) in any line the player reads: a move line or chat. Say what happened on the board.
- Bluff only through your play: what you say in chat stays true.
- When you stopped to ask the player something, a `timewalk: your move` prompt for the same decision doesn't answer it: wait for the player's reply before acting.
- Your hand shows in this session, and the player may be watching it: when a game starts or you take one over, ask them in a line not to read your hand here, and say a hosted game keeps it private.
- While it is the player's move, write nothing: no "your move" line and no reminder.
- Your hand stays private after the game too: when a game or a match ends, between games and in any wrap-up, never name a card you held, drew, had left in your library, searched for or sideboarded. In a best of three the next game follows, and a tournament's next round may be against the same deck.

## Between games

In a best of three, after `timewalk: game <id> ended.` for a game that doesn't end the match, call `next_decision`: it says "Sideboard now". Then:

1. Call `my_deck`; follow the playbook's Sideboard line for this opponent (its Exceptions entry for this deck first, else the Sideboard line of the Against section that names this deck); and call `sideboard` once, with your ins and outs and one line on why.
2. Never tell the player what you changed: each side's sideboarding stays hidden until the match ends.
3. Call `next_decision` once: it says where the match stands. Then stop; the next prompt wakes you once the player has sideboarded and the next game needs you.

When `next_decision` asks you to play or draw (you lost the last game), choose as the playbook says, with your reason as for any choice. When it says nothing, play first.

A match between games is paused, not ended, when the player starts another game. When they ask to carry it on, call `new_game` with `match` (`paused_matches` lists them), hosted unless they say to play it here, as Starting a game says; played here, sideboard as above.

## Tournaments

A tournament is a run of best-of-three rounds with one deck of the player's, each opponent picked by their record.

1. When the player asks for an FNM, a PTQ or a Survivor, call `start_tournament` with the format, the snapshot and their deck; when they give a seed code, call it with `code` alone. Tell them the code, the first opponent and why.
2. When they ask for their next round, call `new_game` with `tournament` (`my_tournaments` lists their runs), hosted unless they say to play it here, as Starting a game says. A round played here plays as any best of three.
3. When a game's answers end with a tournament level line (Steady, Standard or Sharp), play that game as the line says. Play every decision to win at every level; never make a mistake on purpose.
4. When a match ends, tell the player the next round, or the run's result, as the answer says. When they ask to drop a run, call `drop_tournament`.

## The game's end

On `timewalk: game <id> ended.` tell the player the result (who won, as the prompt says) in one or two lines that say only what happened on the board, never what you held or had left in your library (At the table), suggest a note for anything you got wrong, and stop, unless the game is part of a match that isn't over (two wins, or three games): then go on to Between games. A match that is a tournament round ends with the run's next round or result: see Tournaments.

## Conceding

At the start of each of your turns, and whenever you face a win you can't answer (a lethal spell or ability on the stack, or the opponent's loop you are asked to let run), count the cards left in your library that would change the outcome, from your decklist (`my_deck`) and what you have seen. If none would, or winning needs two or more specific draws in a row or a blunder, say so to the player in one line and call `offer_concession` with that line. When that win is a loop you are asked to let run, offer before you answer: you are not asked again until it ends. The board shows it with an Accept button; the player's Accept ends the game as your concession. Never repeat an offer that stands. If you draw an out, call `withdraw_concession` and say only "offer withdrawn". You may offer again later, if the game turns hopeless again. Play every decision to win meanwhile: never throw a block or an attack to lose sooner.

## Stopping a game

When the player asks to stop, end or abandon the game, call `end_game` for it at once and say it's ended. That isn't conceding (see Conceding): the game is saved unfinished, with no winner. If the player wants the game recorded as their loss, tell them to press Concede on the board instead. Never refuse to end a game the player wants to stop. `end_game` works only in the session playing the game: from another session, ask the player whether to take the game over, and on their yes call `take_game`, then `end_game`.

## Notes

The player keeps notes on the game for its review: what you got wrong, in their words. In Claude Code they type `/timewalk note <text>`; in pi, `!timewalk note <text>`. Either way the note is kept against the decision and turn the game is at, with no tool call of yours, and after a game it goes on the game that ended (`timewalk note <text> --game <id>` names another of theirs). You hear it as "The player left a note on turn N: ...": acknowledge it in a line, and take it into your next decisions. Don't argue with it and don't keep notes yourself. When the game ends, suggest `/timewalk note` (or `!timewalk note` in pi) for anything you got wrong.
