---
name: contribute-playbook
description: >-
  Drafts a new playbook or revises the existing one for one deck of a timewalk snapshot (the pilot's guide Claude reads before playing it), self-audits it, and submits it to the timewalk maintainer for review, all through the timewalk connector's tools, with no checkout of the timewalk repo. Use when a timewalk contributor asks to "draft a playbook for <deck>", "write the playbook for <deck> in <snapshot>", "revise the playbook for <deck>", "fix the playbook for <deck>", or "contribute a playbook".
---

# Contributing a playbook

You write a new playbook, or revise a deck's existing one, the way the timewalk repo's own `draft-playbook` skill does, then send it to the maintainer, who reviews it and opens the pull request. The method is theirs; this file says only what changes when you work outside the repo.

## Reading: everything comes through the tools

The contributor has no timewalk checkout and no archive. Read every input with the timewalk connector's tools:

- `list_content()`: the snapshots, their decks, and which decks have a playbook. Start here to find the snapshot and deck. A deck with no playbook gets a new one; a deck with one gets a revision (below).
- `read_content(path)`: one file under `snapshots/`, `atlas/`, `archive/manifest/` or `.claude/skills/`.
- `read_source(src)`: an archived source's extract by its `src-NNNNNN` id.

Before writing a line, read the method with `read_content`, in full, and follow it:

1. `.claude/skills/draft-playbook/SKILL.md`: the file's sections, tags, self-audit and handback.
2. `.claude/skills/draft-playbook/KINDS.md`: the kinds, and how to place a deck.
3. `.claude/skills/draft-knowledge/SKILL.md` and `.claude/skills/draft-knowledge/STYLE.md`: the shared discipline draft-playbook says binds it (archive-first, the provenance tags, flag-don't-fill, oracle-checked mechanics, era rules checked separately).

Where draft-playbook names a path (`snapshots/<slug>/decks/<deck>/deck.md`, `archive/manifest/sources.jsonl`, a unit's `notes.md`), read it with `read_content`. Where it reads a source from the store, use `read_source(src)`. Scryfall oracle text is fetched as draft-playbook says.

## A new playbook or a revision

- **A new playbook** follows draft-playbook from its inputs to its handback.
- **A revision** starts from the deck's current file: read `snapshots/<snapshot>/decks/<deck>/playbook.md` with `read_content`. Change only what the contributor asks for or what the sources support. Keep every tag on a line you don't change as it stands. A line that carries someone else's `[[player-…]]` tag stays as it is: add a new line beside it instead, since the maintainer's take stops on a changed line whose player tag names anyone but the submitter. Keep draft-playbook's sections in their order. Then run the self-audit on the whole file, not only the lines you changed. The file you send is the whole playbook, and it replaces the one on main.

## Kinds travel in deck.md

Read each deck's kind from the `kind:` line in its deck.md, as draft-playbook says. When a deck in the snapshot has no kind, place it per KINDS.md's "Placing a deck": read that deck.md with `read_content`, write it locally at `~/timewalk-contrib/<id>/snapshots/<snapshot>/decks/<that deck>/deck.md` with one line added, `kind: <kind>` after `role:`, and change nothing else in it. Every deck.md you place is sent with the playbook, and the note names each deck placed and its kind.

## What's different outside the repo

- **Ask the contributor their handle once**, at the start: the name their own-play claims will carry. Use it unchanged everywhere.
- **Three more tags** beside draft-playbook's `[[src-NNNNNN]]`, `[[inferred]]` and `[[flag: ...]]`:
  - `[[player-<handle>]]`: a claim from the contributor's own play of the deck, outside a recorded game ("against Sligh I side out Force of Will on the draw"). Ask them for these; never write one they didn't say.
  - `[[game-<id>]]`: a claim from a recorded timewalk game (its id, like `20261125T2244Z-55cd14`).
  - `[[source-N]]`: a page the contributor or you read that isn't in the archive yet (below). The maintainer's review archives it and rewrites the tag to its new `src-` id.
- **New sources are saved locally, never cited from memory.** When a page that isn't in `archive/manifest/sources.jsonl` is worth citing, fetch its raw bytes into `~/timewalk-contrib/<id>/sources/source-N.<ext>` (curl the page; for a dead link, the Wayback copy) and add one line to `~/timewalk-contrib/<id>/sources/sources.jsonl`:

  ```json
  {"source": "source-1", "file": "source-1.html", "url": "<the page>", "wayback_url": null, "title": "<its title>", "fetched_at": "<ISO time>"}
  ```

  `<id>` is the submission's id from `presign_submission_upload`. Until you have it, use `~/timewalk-contrib/draft/` and rename the folder afterwards. Most playbooks need no new source: the archive and the decklists usually carry them.
- **No gate here.** `content_check.py` and the manifest grep are the maintainer's, run when they take the submission. Do the self-audit's items yourself instead: every `src-` id you cite must appear in `archive/manifest/sources.jsonl` (read it), every `[[source-N]]` in your `sources.jsonl`.
- **Write the file locally**, by its path in the repo, at `~/timewalk-contrib/<id>/snapshots/<snapshot>/decks/<deck>/playbook.md`. Show it to the contributor before submitting.

## Submitting

1. Call `presign_submission_upload(snapshot, files)`.
   - `snapshot` is the snapshot's name as `list_content` gives it (`extended-oath-trix`).
   - `files` are the paths relative to `~/timewalk-contrib/<id>/`: the playbook (`snapshots/extended-oath-trix/decks/sligh/playbook.md`), each deck.md you placed (`snapshots/extended-oath-trix/decks/<deck>/deck.md`), plus each source copy and `sources/sources.jsonl` when there are any. Only paths under `snapshots/<snapshot>/` and `sources/` are accepted.
   - Leave `id` out on the first call: it answers the submission's id and a PUT link per file. To add files before submitting, call it again with `id`.
2. PUT each file to its link: `curl -fsS -X PUT --upload-file <file> '<link>'`. Links last 15 minutes. Every PUT must exit 0. Retry a failure once with a fresh link, then stop and say which file failed.
3. Call `submit(id, snapshot, handle, note)`. The `note` is a few lines for the maintainer, up to 2,000 characters: the deck, the kind, the draft-playbook handback (sections, the self-audit items that needed a fix, every `[[flag: ...]]` left), every deck placed with its kind, and how many `[[player-]]` claims and new sources it carries. For a revision, add one or two lines beside the handback on what changed and why.
4. Tell the contributor it is waiting for the maintainer, and that `list_submissions()` shows its state (`waiting`, `taken` with the pull request, or `declined` with the maintainer's note).
5. Tell them the maintainer checks the change against its sources, and that it shows under Your edits on play.timewalk.gg.
