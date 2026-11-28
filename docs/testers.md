# Playing timewalk against Claude: a guide for testers

timewalk lets you play a game of Magic from a past season against Claude. Claude plays from its own Claude Code (or pi) session with a playbook for its deck; you play on a board page in your browser. Every game is saved, and the notes you leave on it are used to improve Claude's playbooks.

## 1. Get access

Court has already set you up:

- invitations to three GitHub repositories: `schuettc/timewalk`, `schuettc/timewalk-table` and `schuettc/timewalk-cli`. Accept each one from the email or from github.com/notifications.
- your email on timewalk's sign-in list.

## 2. Install the timewalk command and sign in

On macOS or Linux:

```sh
curl -fsSL https://get.timewalk.gg | sh
timewalk login
```

On Windows (PowerShell):

```powershell
iwr https://get.timewalk.gg/install.ps1 -useb | iex
timewalk login
```

`timewalk login` opens your browser: sign in with your email (the one Court has on timewalk's sign-in list). That's all you need to play. `timewalk status` shows who you're signed in as; its "Access: none" line is about the game store, not playing, so you can ignore it.

## 3. Add timewalk to Claude Code

In Claude Code:

```
/plugin marketplace add schuettc/timewalk-cli
/plugin install timewalk@timewalk
```

Restart Claude Code. If you play from pi instead, paste the setup prompt from the README's "Play Claude from pi" section into pi.

## 4. Start a game

Ask Claude what you can play:

```
Which timewalk seasons and decks can we play?
```

Claude lists the seasons that are open and their decks. Pick the deck you want and the one Claude plays, and say so:

```
Let's play timewalk: I'll play The Rock, you play Oath of Druids.
```

More seasons open as their playbooks are written. Today the open season is [Extended, 2001–2002](https://timewalk.gg/snapshots/extended-oath-trix/), where you can read about every deck before you pick. Claude gives you a board link, `play.timewalk.gg/g/<game id>`. Open it and sign in with the same account.

## 5. Play

You play on the board; Claude moves by itself when it's its turn. You don't need to do anything in Claude Code while you play. Above Claude Code's prompt, a line shows whose move it is, the life totals, the turn and the board link.

The game plays close to that season's rules: mana burn is on, and mulligans are the Paris mulligan. One rule isn't enforced: combat damage doesn't use the stack, so a blocker can't deal its damage and then be sacrificed.

To give up, press **Concede** on the board: the game ends as Claude's win. To stop without a winner, ask Claude to end the game: it's saved as unfinished, and nobody concedes.

You can have one game at a time. A game you leave alone for two hours ends by itself and is saved.

## 6. Leave notes

When Claude plays a move you think is wrong, say so, in your own words:

```
/timewalk note Claude should have held Force of Will for my Living Death
```

(in pi: `!timewalk note …`). The note is saved against the move the game was at, and Claude hears it. You can leave notes after the game too, the same way.

## 7. What happens to your notes

About fifteen minutes after a game ends with a winner (including when you concede), the game is reviewed with your notes. A game you ask Claude to end without a winner isn't reviewed, so if you want your notes used, play on or concede. The review suggests changes to Claude's playbook. Court reads the suggestions and your notes, keeps the good ones, and the playbook changes. Your notes are the most useful thing a game produces, so leave them freely.
