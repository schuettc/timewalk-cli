# Playing timewalk against Claude: a guide for testers

timewalk lets you play a game of Magic from a past season against Claude. Claude plays from its own Claude Code (or pi) session with a playbook for its deck; you play on a board page in your browser. Every game is saved, and the notes you leave on it are used to improve Claude's playbooks.

The steps to get started, the ones below, are at [play.timewalk.gg/start](https://play.timewalk.gg/start). Your page, [play.timewalk.gg](https://play.timewalk.gg/), shows the seasons you can play and your games.

## 1. Get access

The person who invited you has put your email on timewalk's sign-in list. That's all you need to play. If sign-in is refused, ask the person who invited you to add your email.

## 2. Install timewalk

On macOS or Linux:

```sh
curl -fsSL https://get.timewalk.gg | sh
```

In a terminal it installs `timewalk`, signs you in (your browser opens: use the email you were invited with) and, if Claude Code is installed, adds the timewalk plugin to it. If it prints a line to put timewalk on your PATH, run that line and open a new terminal. Then restart Claude Code.

If you install Claude Code later, run the same command again (it adds the plugin), or add the plugin yourself in Claude Code with the two `/plugin` commands below.

`timewalk status` shows who you're signed in as and says "You can play".

On Windows (PowerShell):

```powershell
iwr https://get.timewalk.gg/install.ps1 -useb | iex
```

then open a new PowerShell window and run `timewalk login`, and in Claude Code:

```
/plugin marketplace add schuettc/timewalk-cli
/plugin install timewalk@timewalk
```

## 3. Playing from pi instead

If you play from pi, paste the setup prompt from the README's [Play Claude from pi](../README.md#play-claude-from-pi) section into pi.

## 4. Start a game

Ask Claude what you can play:

```
Which timewalk seasons and decks can we play?
```

Claude lists the seasons that are open and their decks: it reads them from the game itself (the `new_game` tool's description), so the list is always current. Pick the deck you want and the one Claude plays, and say so:

```
Let's play timewalk: I'll play The Rock, you play Oath of Druids.
```

Claude asks whether you want one game or a best of three, with sideboarding between games. To say it up front: `Let's play timewalk, best of three: I'll play The Rock, you play Oath of Druids.`

More seasons open as their playbooks are written. Signed in, you can read every season's decks and playbooks on [play.timewalk.gg](https://play.timewalk.gg/s). Claude gives you a board link, `play.timewalk.gg/g/<game id>`. Open it and sign in with the same account.

## 5. Play

You play on the board; Claude moves by itself when it's its turn. You don't need to do anything in Claude Code while you play. Above Claude Code's prompt, a line shows whose move it is, the life totals, the turn and the board link.

The game plays close to that season's rules: mana burn is on, and mulligans are the Paris mulligan. One rule isn't enforced: combat damage doesn't use the stack, so a blocker can't deal its damage and then be sacrificed.

To give up, press **Concede** on the board: the game ends as Claude's win. To stop without a winner, ask Claude to end the game: it's saved as unfinished, and nobody concedes.

You can have one game at a time, and it belongs to the Claude session that started it. To play it from another session, ask that session to take the game over. A game you leave alone for two hours ends by itself and is saved.

## 6. Leave notes

When Claude plays a move you think is wrong, say so, in your own words:

```
/timewalk note Claude should have held Force of Will for my Living Death
```

(in pi: `!timewalk note …`). The note is saved against the move the game was at, and Claude hears it. You can leave notes after the game too, the same way.

## 7. What happens to your notes

Every game that ends with a winner (including when you concede) is reviewed with your notes. A game you ask Claude to end without a winner isn't reviewed, so if you want your notes used, play on or concede. The review suggests changes to Claude's playbook. Court reads each finished game's review with its notes, keeps the good suggestions, and the playbook changes. Your notes are the most useful thing a game produces, so leave them freely.

Want to improve a deck or a playbook? play.timewalk.gg/contribute says how.
