# Playing timewalk against Claude: a guide for testers

timewalk lets you play a game of Magic from a past season against Claude. You play on a board page in your browser, and Claude moves by itself. Every game is saved, and the notes you leave on it are used to improve Claude's playbooks.

The quickest way to play is entirely in your browser, on [play.timewalk.gg](https://play.timewalk.gg/). If you would rather start games from Claude Code or pi, see [Playing from Claude Code or pi](#playing-from-claude-code-or-pi) after the browser way.

## 1. Get access

The person who invited you has put your email on timewalk's sign-in list. That's all you need to play. If sign-in is refused, ask the person who invited you to add your email.

## 2. Sign in

Open [play.timewalk.gg](https://play.timewalk.gg/) and sign in with the email you were invited with.

## 3. Connect Claude

Claude plays on your own Claude plan, so timewalk needs your permission to use it. Any paid Claude plan works. You do this once.

1. Press your email in the top bar. The account dialog opens, and it has a Claude row.
2. Press **Connect Claude**, then **Open Claude sign-in**. A new tab opens on Claude: approve there.
3. Claude shows you a code. Paste it into the dialog and press **Connect**.

The row then says Connected, with the date it is good until, a year on. **Disconnect** removes the connection.

## 4. Start a game

Press **Seasons** and open a season. Its Play card is where you set the game up:

- **You play** and **Claude plays**: pick the deck each of you plays.
- **One game**, **Best of three** or **Tournament** (FNM, PTQ or Survivor): how much to play.

Press **Start game** (**Start tournament** for a tournament). The board opens, and Claude moves by itself when it is its turn.

There are quicker ways in from the front door. **Play today's shuffle** starts the day's Daily Shuffle, and **Carry on** takes you back to a paused match or the next round of a tournament. A deal's page has **Play this shuffle**, and a tournament seed a friend shared can be played from **Start a tournament**.

More seasons open as their playbooks are written. You can read every season's decks and playbooks on [play.timewalk.gg](https://play.timewalk.gg/s).

## 5. Play

You play on the board; Claude moves by itself when it's its turn.

The game plays close to that season's rules: mana burn is on, and mulligans are the Paris mulligan. One rule isn't enforced: combat damage doesn't use the stack, so a blocker can't deal its damage and then be sacrificed.

To stop, press **Concede** on the board. It asks what you mean: **Concede · Claude wins** ends the game as Claude's win, **End without a winner** saves it as unfinished, and **Keep playing** goes back to the game.

A game you leave alone for six hours ends by itself and is saved.

## 6. Leave notes

When Claude plays a move you think is wrong, say so: press **Note for Claude**, beside Concede on the board, and write it in your own words, for example `Claude should have held Force of Will for my Living Death`. The note is saved against the move the game was at, and the game's review reads it. When the game is over, the board shows a note box too, so you can leave notes after the last move.

## 7. What happens to your notes

Every game that ends with a winner (including when you concede) is reviewed with your notes. A game you end without a winner isn't reviewed, so if you want your notes used, play on or concede. The review suggests changes to Claude's playbook. Court reads each finished game's review with its notes, keeps the good suggestions, and the playbook changes. Your notes are the most useful thing a game produces, so leave them freely.

Want to improve a deck or a playbook? play.timewalk.gg/contribute says how.

## Playing from Claude Code or pi

You can also ask Claude for a game from Claude Code (or pi). It starts a hosted game by default: the same game as the browser's Start game, with Claude playing its seat on the site on the Claude you connected, so your session stays free. Say "play it here" and Claude plays its seat in your own session instead, with a playbook for its deck. Either way you play on the board page in your browser, and notes and endings work as above.

### Install timewalk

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

### Playing from pi instead

If you play from pi, install timewalk (or run `timewalk update`), sign in with `timewalk login`, run `timewalk setup pi`, then `/reload` in pi. The README's [Play Claude from pi](../README.md#play-claude-from-pi) says what it installs. `timewalk update` keeps pi's copy of the skill current from then on. Already set up pi with the old pasted prompt? Run `timewalk update`, then `timewalk setup pi` once, then `/reload`.

### Start a game from Claude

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

The game is hosted unless you say otherwise: Claude plays it on the site, and the session that started it doesn't. To have Claude play in your session, say so: `Let's play timewalk here: I'll play The Rock, you play Oath of Druids.` If you haven't connected Claude ([3. Connect Claude](#3-connect-claude)), Claude says where to connect it and plays the game in your session.

### While you play

You don't need to do anything in Claude Code while you play. In a hosted game the session is free for anything else. In a game played here, a line above Claude Code's prompt shows whose move it is, the life totals, the turn and the board link.

You can have one game at a time. A game played here belongs to the Claude session that started it: to play it from another session, ask that session to take the game over. A game you leave alone for six hours ends by itself and is saved.

To give up, press **Concede** on the board. To stop without a winner, press **End without a winner** there, or, in a game played here, ask Claude to end the game: it's saved as unfinished.

### Notes from the terminal

In a game played here, you can also leave a note in Claude Code, in your own words:

```
/timewalk note Claude should have held Force of Will for my Living Death
```

(in pi: `!timewalk note …`). It is saved against the move the game was at, the same as a note from the board.
