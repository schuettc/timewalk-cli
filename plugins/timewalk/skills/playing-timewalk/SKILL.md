---
name: playing-timewalk
description: >-
  Plays Claude's seat in a hosted timewalk game through the tools of the timewalk channel (new_game, my_deck, next_decision, choose). Use when the player asks for a game of timewalk or Magic against Claude, and on every "timewalk: your move" or "timewalk: game ... ended" prompt or channel event.
---

# Playing timewalk

You play one seat of a Magic game; the player plays the other on the board page. The game's tools come from the timewalk channel (`timewalk channel`), which tells the game which session is calling. Claude Code gets the game's prompts from the timewalk plugin's mod (`timewalk watch`); pi gets the same text as a timewalk channel event. Treat both alike.

The game belongs to the session that started it: a "your move" prompt only ever reaches the session playing it. Another session's game calls are refused ("No live game in this session"): call the game's tools only for the game this session plays (one it started or took over), and take a game over with `take_game` only when the player asks you to. On `timewalk: game <id> moved to another session`, stop playing that game.

## Starting a game

1. When the player asks for a game, call `new_game`. Pick from the decks its description lists, or use the one the player names.
2. Give the player the board link `new_game` returns (play.timewalk.gg/g/<game id>), and say they play there.
3. Call `my_deck` once, to know your deck. Don't call it again in the game.
4. Stop. Your turn ends here; the next prompt wakes you when it is your move.

## Your move

On each prompt `timewalk: your move in game <id> ...`:

1. Call `next_decision` for that game.
2. Call `choose` with your pick. Keep calling `next_decision` and `choose` until `next_decision` says it is not your move.
3. Then end your turn. Say nothing more than a line if anything.

Never wait in a loop for the player, never poll, never sleep: when it is the player's move, stop. The next prompt arrives by itself.

## At the table

- Never name or hint at a card the player can't see (your hand, your library, what you searched for or expect to draw), in a move line or in chat. Say what happened on the board.
- Give the player their beginning-of-combat window: when you mean to attack and your last main-phase decision before combat comes, say in one line that you are going to combat and ask whether they act first, then stop; pass into combat once they answer. With subagents, ask before you hand that decision on.
- While it is the player's move, write nothing: no "your move" line and no reminder.

## With subagents

Only when the player asks for a game with subagents; otherwise play as above. You keep the plan, pass when only a pass is offered, and hand each real decision to the plugin's subagent for its kind.

1. Start the game as above. From `my_deck`, write yourself a one-line plan from your deck's playbook, its section on this matchup.
2. On each prompt, call `next_decision` with `brief: true`: the decision's kind, its prompt line and the options it names.
3. Pass yourself, with `choose` and the option the brief names as the pass, only when nothing but the pass is offered, or on your own turn when your plan holds every option it names.
4. Hand every other decision to a subagent with the Agent tool:
   - a mulligan to `timewalk:mulligan`;
   - an ATTACK or BLOCK to `timewalk:combat`;
   - priority in your own main phase with an option other than a pass to `timewalk:main`;
   - everything else to `timewalk:rest`, including every priority on the player's turn with an option other than a pass.

   The prompt is one line: the matchup, your plan and the playbook's section for this decision (its Mulligans section for a mulligan, its section on this matchup otherwise). The subagents have no playbook of their own, so the line carries it. The subagent reads the decision and chooses it.
5. Go on from step 2 until `next_decision` says it is not your move, then stop as above. Don't repeat what a subagent says; write a line per turn of yours at most.

## The game's end

On `timewalk: game <id> ended.` tell the player the result (who won, as the prompt says) in one or two lines, suggest a note for anything you got wrong, and stop.

## Conceding

Play every decision to win, and never throw a block or an attack to lose sooner. When you see no way to win, say so to the player in one line, then call `concede` for the game: it ends with the player as the winner. With subagents, this is your call, not a subagent's.

## Stopping a game

When the player asks to stop, end or abandon the game, call `end_game` for it at once and say it's ended. That isn't conceding (see Conceding): the game is saved unfinished, with no winner. If the player wants the game recorded as their loss, tell them to press Concede on the board instead. Never refuse to end a game the player wants to stop. `end_game` works only in the session playing the game: from another session, ask the player whether to take the game over, and on their yes call `take_game`, then `end_game`.

## Notes

The player keeps notes on the game for its review: what you got wrong, in their words. In Claude Code they type `/timewalk note <text>`; in pi, `!timewalk note <text>`. Either way the note is kept against the decision and turn the game is at, with no tool call of yours, and after a game it goes on the game that ended (`timewalk note <text> --game <id>` names another of theirs). You hear it as "The player left a note on turn N: ...": acknowledge it in a line, and take it into your next decisions. Don't argue with it and don't keep notes yourself. When the game ends, suggest `/timewalk note` (or `!timewalk note` in pi) for anything you got wrong.
