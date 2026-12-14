# Playing timewalk: a guide for testers

timewalk lets you play a game of Magic from a past season in your browser. Your opponent reads its deck's playbook and plays on your subscription. Your notes help improve the playbooks. You don't need an API key or a download.

The quickest way to play is entirely in your browser, on [play.timewalk.gg](https://play.timewalk.gg/). If you would rather start games from Claude Code or pi, see [Playing from Claude Code or pi](#playing-from-claude-code-or-pi) after the browser way.

## 1. Get access

The person who invited you has put your email on timewalk's sign-in list. If sign-in is refused, ask the person who invited you to add your email.

## 2. Sign in

Open [Start](https://play.timewalk.gg/start) and sign in with the email you were invited with. This signs you in to timewalk, not to your opponent's service.

## 3. Connect an opponent

Open [You](https://play.timewalk.gg/you). Most invited players see **Claude**. Only the designated tester sees both choices under **Opponents**.

- **Claude:** Choose **Connect Claude**, open Claude's sign-in and approve timewalk. Paste the code Claude gives you **back into timewalk** and press **Connect**.
- **ChatGPT (restricted test):** Choose **Connect ChatGPT**. Copy the temporary code from timewalk and enter it **on OpenAI's sign-in page**. Approve there and return to timewalk. If the code expires, start a new attempt.

Timewalk uses your only connection. Adding another keeps your first choice. With both connected, you can change **Default opponent** on You. Reconnect or disconnect each plan separately there. A replacement ChatGPT login works for new games, not games tied to the disconnected login.

## 4. Start a game

Choose a season, decks and format: one game, best of three or a tournament (FNM, PTQ or Survivor). On **Ready to play**, check the opponent, model and plan, then press **Start**. With both plans connected you can switch just for this game, match or entire tournament without changing your default.

**Play today's shuffle** and **Earlier this week** open a dated Ready to play page. The decks and seed are fixed. A shared deal or tournament code uses your plan, not your friend's.

A retry, sideboarding, resuming a match or playing another round keeps the original opponent even if you change your default. If the connection is refused, check You. Timewalk won't try the other plan. If you've reached a usage limit, wait for the reset instead of reconnecting.

More seasons open as their playbooks are written. You can read every season's decks and playbooks on [play.timewalk.gg](https://play.timewalk.gg/s).

## 5. Play

You play on the board; your opponent takes its own turns.

The game plays close to that season's rules: mana burn is on, and mulligans are the Paris mulligan. One rule isn't enforced: combat damage doesn't use the stack, so a blocker can't deal its damage and then be sacrificed.

To stop, press **Concede** on the board. It asks what you mean: conceding gives your opponent the win, **End without a winner** saves it as unfinished, and **Keep playing** goes back to the game.

A game you leave alone for six hours ends by itself and is saved.

## 6. Leave notes

When your opponent makes a mistake, use the note button beside Concede on the board and write it in your own words, for example `My opponent should have held Force of Will for my Living Death`. The note is saved against the move the game was at, and the game's review reads it. When the game is over, the board shows a note box too, so you can leave notes after the last move.

## 7. What happens to your notes

Every game that ends with a winner (including when you concede) is reviewed with your notes. A game you end without a winner isn't reviewed, so if you want your notes used, play on or concede. The review suggests changes to the deck's playbook. Court reads each finished game's review with its notes, keeps the good suggestions, and the playbook changes. Your notes are the most useful thing a game produces, so leave them freely.

Want to improve a deck or a playbook? play.timewalk.gg/contribute says how.

## Playing from Claude Code or pi

You can also ask Claude for a game from Claude Code (or pi). It starts a hosted game by default: your opponent plays on the site and your session stays free. This starts directly, so name your choice up front or use your default. For example, the designated tester can ask `Play today's timewalk shuffle against ChatGPT.` Say "play it here" and Claude plays its seat in your own session instead, with a playbook for its deck. Either way you play on the board page in your browser, and notes and endings work as above.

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

If you play from pi, install timewalk (or run `timewalk update`), sign in with `timewalk login`, run `timewalk setup pi`, then `/reload` in pi. The README's [Play from pi](../README.md#play-from-pi) says what it installs. `timewalk update` keeps pi's copy of the skill current from then on. Already set up pi with the old pasted prompt? Run `timewalk update`, then `timewalk setup pi` once, then `/reload`.

### Start a game from Claude

Ask Claude what you can play:

```
Which timewalk seasons and decks can we play?
```

Claude lists the seasons that are open and their decks: it reads them from the game itself (the `new_game` tool's description), so the list is always current. Pick the deck you want and the one your opponent plays, and say so:

```
Let's play timewalk: I'll play The Rock, you play Oath of Druids.
```

Claude asks whether you want one game or a best of three, with sideboarding between games. To say it up front: `Let's play timewalk, best of three: I'll play The Rock, you play Oath of Druids.`

More seasons open as their playbooks are written. Signed in, you can read every season's decks and playbooks on [play.timewalk.gg](https://play.timewalk.gg/s). Claude gives you a board link, `play.timewalk.gg/g/<game id>`. Open it and sign in with the same account.

If a hosted start is refused, the session tells you why and stops. For connection problems, [check your opponent on You](https://play.timewalk.gg/you). To ask for a separate in-session game, say `Let's play timewalk here: I'll play The Rock, you play Oath of Druids.`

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
