---
name: contribute-snapshot
description: >-
  Researches a format's window (its events, banned list and archetypes), harvests the era's decklists verbatim from saved sources, and submits the new timewalk snapshot to the maintainer for review, all through the timewalk connector's tools, with no checkout of the timewalk repo. Use when a timewalk writer asks to "capture a snapshot of <format> <dates>", "research this window", "harvest the decks for <era>", or "contribute a snapshot".
---

# Contributing a snapshot

You research the era and harvest its decks the way the timewalk repo's own `research-window` and `harvest-decks` skills do, then send the snapshot to the maintainer, who verifies it, reviews it and opens the pull request. The method is theirs; this file says only what changes when you work outside the repo.

**Decklists are transcribed verbatim from a saved source, never from memory.** A snapshot's lists go live on the site when it merges and are what visitors print from. Every list comes from a page you saved (below) or an archived `src-` record you read with `read_source`, exactly as harvest-decks says. A list you can't source is left out, and you say so.

## Reading: everything comes through the tools

The contributor has no timewalk checkout and no archive. Read every input with the timewalk connector's tools:

- `list_content()`: the snapshots that exist, by format. Check the era isn't already captured.
- `read_content(path)`: one file under `snapshots/`, `atlas/`, `archive/manifest/` or `.claude/skills/`.
- `read_source(src)`: an archived source's text by its `src-NNNNNN` id. Search `archive/manifest/sources.jsonl` first: the archive may already hold the era's event pages.

Before starting, read the method with `read_content`, in full, and follow it:

1. `.claude/skills/research-window/SKILL.md`: the range, the anchor, the archetype landscape, the dossier, and its stop for approval.
2. `.claude/skills/harvest-decks/SKILL.md`: the stock build, verbatim transcription and its opt-outs, the deck file, `## Options`.
3. `.claude/skills/draft-knowledge/SKILL.md` and `.claude/skills/draft-knowledge/STYLE.md`: the provenance tags, and the rules for any title, blurb or prose.

Read one finished snapshot of the same format in full (`snapshot.json`, `notes.md`, a deck's `deck.md`, `options.md` and `notes.md`) and copy its shapes. `snapshots/extended-oath-trix/` is a complete one.

## What's different outside the repo

- **Ask the contributor their handle once**, at the start: the name their own-play claims will carry.
- **The approval stop is the contributor's.** Where research-window stops for the maintainer, show the contributor the anchor and slate table and wait for their go. The maintainer reviews the whole submission later.
- **No scripts.** `scaffold_snapshot.py`, `archive_fetch.py`, `deck_verify.py`, `content_check.py` and the `git` steps belong to the maintainer, who runs them when taking the submission. Instead:
  - Write `snapshot.json` by hand in the example's shape (`format`, `slug`, `title`, `windows`, `blurb`), with windows taken from `atlas/windows/<format>.json`. The folder is `<format>-<slug>`.
  - Do deck_verify's checks yourself. Check every card name against Scryfall (`https://api.scryfall.com/cards/named?exact=<name>`). Check every card is legal and not banned in the deck's window, per the atlas. Lists are 60 and 15 unless the source shows otherwise, then add the `nonstandard-size` flag.
- **The sourcing playbook isn't readable here** (`docs/` isn't served). Its main traps:
  - mtgtop8 pages are JS-rendered, so save the `/mtgo?d=<id>` plaintext export.
  - For events before about 2003, Wizards' "Sideboard" coverage on the Wayback Machine carries the Top 8 lists.
  - World Championship Deck products are the authority for Worlds finalists.
- **Sources are saved locally, never read live and transcribed.** Where harvest-decks says to archive a page, fetch its raw bytes into `~/timewalk-contrib/<id>/sources/source-N.<ext>` (curl the page, or its Wayback copy). Add one line per source to `~/timewalk-contrib/<id>/sources/sources.jsonl`:

  ```json
  {"source": "source-1", "file": "source-1.html", "url": "<the page>", "wayback_url": null, "title": "<its title>", "fetched_at": "<ISO time>"}
  ```

  Read the raw bytes to transcribe. Cite a saved source as `[[source-N]]`, and use `source-N` where a deck's `source:` field takes a `src-` id. The maintainer's review archives each source and rewrites it to its new `src-` id. Until `presign_submission_upload` answers the submission's id, work in `~/timewalk-contrib/draft/`, then rename the folder.
- **Tags.**
  - Beside `[[src-NNNNNN]]`, `[[inferred]]` and `[[flag: ...]]`: `[[source-N]]` (saved by you) and `[[game-<id>]]` (a recorded timewalk game).
  - `[[player-<handle>]]` marks the contributor's own play, and only what they said.
- **Write the files locally**, by their path in the repo, under `~/timewalk-contrib/<id>/`. A deck goes at `~/timewalk-contrib/<id>/snapshots/<format>-<slug>/decks/<deck>/deck.md`. Before submitting, show the contributor every decklist beside its source.
- **Prose is optional.** A snapshot of verified lists is a finished submission. The era story and each deck's How it plays follow draft-knowledge if the contributor wants them.

## Submitting

1. Call `presign_submission_upload(snapshot, files)`.
   - `snapshot` is the new folder's name (`<format>-<slug>`, as `extended-oath-trix` is).
   - `files` are the paths relative to `~/timewalk-contrib/<id>/`: every file under `snapshots/<format>-<slug>/`, and every source copy plus `sources/sources.jsonl`. Paths outside those two are refused.
   - Leave `id` out on the first call: it answers the submission's id and a PUT link per file. To add files before submitting, call it again with `id`.
2. PUT each file to its link: `curl -fsS -X PUT --upload-file <file> '<link>'`. Links last 15 minutes. Every PUT must exit 0. Retry a failure once with a fresh link, then stop and say which file failed.
3. Call `submit(id, snapshot, handle, note)`. The `note` is for the maintainer and runs up to 2,000 characters. It covers:
   - the range and its boundaries, and the anchor
   - per deck: the stock source and the lists compared, and how many Options
   - every `[[flag: ...]]` and `flags:` entry left
   - how many new sources it carries
4. Tell the contributor the submission is waiting for the maintainer. `list_submissions()` shows its state: `waiting`, `taken` with the pull request, or `declined` with the maintainer's note.
