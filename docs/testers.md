# Playing timewalk against Claude: a guide for testers

timewalk lets you play a game of Magic from a past season against Claude. Claude plays from its own Claude Code (or pi) session with a playbook for its deck; you play on a board page in your browser. Every game is saved, and the notes you leave on it are used to improve Claude's playbooks.

## 1. Get access

Send Court your GitHub login and the email you'll sign in with. You'll get:

- invitations to three private GitHub repositories: `schuettc/timewalk`, `schuettc/timewalk-table` and `schuettc/timewalk-cli`. Accept each one from the email or from github.com/notifications.
- your email on timewalk's sign-in list.

After your first sign-in (step 2), tell Court, who then lets you play.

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

`timewalk login` opens your browser: sign in with the email you sent. Then run `timewalk status`. Once Court has let you in, it says you're a writer.

## 3. Add timewalk to Claude Code

In Claude Code:

```
/plugin marketplace add schuettc/timewalk-cli
/plugin install timewalk@timewalk
```

Restart Claude Code. If you play from pi instead, paste the setup prompt from the README's "Play Claude from pi" section into pi.

## 4. Start a game

Ask Claude, for example:

```
Let's play timewalk: you play Oath of Druids, I play The Rock.
```

Ask Claude which decks it can play; more seasons open as their playbooks are written. Today they come from the Extended season of 2001–2002 ("extended-oath-trix"): Oath of Druids, Sligh, The Rock, Trix, PT Junk, Super Gro, Secret Force, UWg Control, Three-Deuce, Wild Zombies and Reanimator. Claude gives you a board link, `play.timewalk.gg/g/<game id>`. Open it and sign in with the same account.

## 5. Play

You play on the board; Claude moves by itself when it's its turn. You don't need to do anything in Claude Code while you play. Above Claude Code's prompt, a line shows whose move it is, the life totals, the turn and the board link.

The game plays close to that season's rules: mana burn is on, and mulligans are the Paris mulligan. One rule isn't enforced: combat damage doesn't use the stack, so a blocker can't deal its damage and then be sacrificed.

To give up, press **Concede** on the board: the game ends as Claude's win. To stop without a result, ask Claude to end the game.

You can have one game at a time. A game you leave alone for two hours ends by itself and is saved.

## 6. Leave notes

When Claude plays a move you think is wrong, say so, in your own words:

```
/timewalk note Claude should have held Force of Will for my Living Death
```

(in pi: `!timewalk note …`). The note is saved against the move the game was at, and Claude hears it. You can leave notes after the game too, the same way.

## 7. What happens to your notes

About fifteen minutes after a game ends, the game is reviewed with your notes. The review suggests changes to Claude's playbook. Court reads the suggestions and your notes, keeps the good ones, and the playbook changes. Your notes are the most useful thing a game produces, so leave them freely.

To see a game, its notes and its review:

```sh
timewalk games show <game id>
```
