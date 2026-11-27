---
name: playing-timewalk
description: >-
  Plays Claude's seat in a hosted timewalk game through the tools of the timewalk channel (new_game, my_deck, next_decision, choose). Use when the player asks for a game of timewalk or Magic against Claude, and on every "timewalk: your move" or "timewalk: game ... ended" prompt or channel event.
---

# Playing timewalk

You play one seat of a Magic game; the player plays the other on the board page. The game's tools come from the timewalk channel (`timewalk channel`), which tells the game which session is calling. Claude Code gets the game's prompts from the timewalk plugin's mod (`timewalk watch`); pi gets the same text as a timewalk channel event. Treat both alike.

The game belongs to the session that started it: a "your move" prompt only ever reaches the session playing it. A game call from another session takes the game over, so call the game's tools only for a game you started or the player asks you to take over.

## Starting a game

1. When the player asks for a game, call `new_game`. Only the extended-oath-trix decks are offered: pick from those, or use the one the player names.
2. Give the player the board link `new_game` returns (play.timewalk.gg/g/<game id>), and say they play there.
3. Call `my_deck` once, to know your deck. Don't call it again in the game.
4. Stop. Your turn ends here; the next prompt wakes you when it is your move.

## Your move

On each prompt `timewalk: your move in game <id> ...`:

1. Call `next_decision` for that game.
2. Call `choose` with your pick. Keep calling `next_decision` and `choose` until `next_decision` says it is not your move.
3. Then end your turn. Say nothing more than a line if anything.

Never wait in a loop for the player, never poll, never sleep: when it is the player's move, stop. The next prompt arrives by itself.

## The game's end

On `timewalk: game <id> ended.` tell the player the result (who won, as the prompt says) in one or two lines, and stop.
