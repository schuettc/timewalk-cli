---
name: contribute-snapshot
description: >-
  Researches a format's window (its events, banned list and archetypes), harvests the era's decklists verbatim from saved sources, and submits the new timewalk snapshot to the maintainer for review, all through the timewalk connector's tools, with no checkout of the timewalk repo. Use when a timewalk writer asks to "capture a snapshot of <format> <dates>", "research this window", "harvest the decks for <era>", or "contribute a snapshot".
---

# Contributing a snapshot

A snapshot is one metagame era of a format: its dates (atlas windows), a `snapshot.json`, and one stock decklist per archetype. You research it and harvest its decks the way the timewalk repo's `research-window` and `harvest-decks` skills do, then send it to the maintainer, who verifies it, reviews it and opens the pull request.

## The one rule that matters most

**Decklists are transcribed verbatim from a saved source, never from memory.** A snapshot's lists go live on the site when it merges and are what visitors print from. Every list comes from a page you saved (below) or an archived `src-` record you read with `read_source`; every line is `N Card Name` exactly as the source prints it, main and sideboard, never rounded, fixed or filled in. A card name the source misspells is written in its Scryfall name and declared in the deck's `flags:` as `verbatim-exception: <Canonical Name> — <source spelling>`. A list you can't source is left out and said so.

## Reading: everything comes through the tools

- `list_content()`: the snapshots that exist, by format. Check the era isn't already captured.
- `read_content(path)`: one file under `snapshots/`, `atlas/`, `archive/manifest/` or `.claude/skills/draft-*/`. The atlas is the ground truth for what was legal: `atlas/formats.json`, `atlas/windows/<format>.json` (each window's legal sets and banned/restricted list), `atlas/events/<format>.jsonl` (known events).
- `read_source(src)`: an archived source's extract. Search `archive/manifest/sources.jsonl` first: the archive may already hold the era's event pages.
- Read one finished snapshot of the same format in full (`snapshot.json`, `notes.md`, a deck's `deck.md`, `options.md` and `notes.md`) and copy its shapes exactly. `extended-oath-trix` is a complete one.
- Read `.claude/skills/draft-knowledge/SKILL.md` for the recipe doctrine and the provenance tags, and its `STYLE.md` before writing any title, blurb or other reader-facing words.

## Method

1. **Ask the contributor their handle once**: the name their own-play claims carry (`[[player-<handle>]]`).
2. **Pick the range.** An era is a stretch where the field's shape holds, expressed as contiguous atlas windows. Say what kind of boundary each end is: a ban or set the field responded to, or an observed shift, cited.
3. **Hunt and save sources.** Event pages, decklist pages and metagame articles (mtgtop8's `/mtgo?d=<id>` plaintext export for a list, Wizards coverage, the Wayback copy of a dead page). Save each page's raw bytes before reading it for a claim (below).
4. **Anchor and slate.** Name 1 to 2 defining events, and for each archetype with real presence its role in the reader-clean taxonomy ("Artifact aggro", "Big-mana ramp") and its candidate lists. Write it as the unit's `notes.md` dossier (atlas state, anchor, archetype landscape with tags, a source table). **Stop and show the contributor the anchor and slate table** before harvesting; a thin era is said to be thin, never filled.
5. **Harvest, one archetype at a time.** Save every candidate list. The stock build is the majority configuration across them, else the anchor's highest finish; say which you compared in the deck's `notes.md`. Write `deck.md` (frontmatter `player`, `event`, `event_date`, `finish`, `format`, `role`, `source`, `source_url`, `flags`, an archetype-clean H1, `## Decklist`) and `options.md` from the runners-up, following the example snapshot and harvest-decks' Options rules: a fence ```` ```options ````, each line the variant's total copies, every card the variant needs more of than the base, each entry citing its list.
6. **Check what the gate will check.** Every card name against Scryfall (`https://api.scryfall.com/cards/named?exact=<name>`), every card legal and not banned in the deck's window per the atlas, 60 and 15 unless the source shows otherwise (then `nonstandard-size: <reason>` in `flags:`). The maintainer runs `deck_verify` and `content_check` when they take it; you catch what you can first.
7. **Prose is optional.** The era story and each deck's How it plays follow draft-knowledge and STYLE.md if the contributor wants them; a snapshot of verified lists alone is a finished submission.

## What's different outside the repo

- **No scripts.** `scaffold_snapshot.py`, `archive_fetch.py`, `deck_verify.py` and `content_check.py` are the maintainer's. Write `snapshot.json` by hand in the example's shape (`format`, `slug`, `title`, `windows`, `blurb`); the folder is `<format>-<slug>`.
- **Sources are saved locally.** Fetch each page's raw bytes into `~/timewalk-contrib/<id>/sources/source-N.<ext>` and add one line to `~/timewalk-contrib/<id>/sources/sources.jsonl`:

  ```json
  {"source": "source-1", "file": "source-1.html", "url": "<the page>", "wayback_url": null, "title": "<its title>", "fetched_at": "<ISO time>"}
  ```

  Cite it as `[[source-N]]`, and use `source-N` where a deck's `source:` field takes a `src-` id. The maintainer's review archives each one and rewrites the tag to its new `src-` id. Until `presign_submission_upload` gives the submission's id, use `~/timewalk-contrib/draft/` and move the folder.
- **Tags:** `[[src-NNNNNN]]` (already archived), `[[source-N]]` (saved by you), `[[inferred]]` with the reasoning in the sentence, `[[flag: ...]]`, `[[game-<id>]]` (a recorded timewalk game), and `[[player-<handle>]]` (the contributor's own play, only what they said).
- **Write the files locally** under `~/timewalk-contrib/<id>/files/snapshots/<format>-<slug>/`, and show the contributor the slate and every decklist beside its source before submitting.

## Submitting

1. `presign_submission_upload(snapshot, files)`: `snapshot` the new folder's name (`<format>-<slug>`, as `extended-oath-trix` is), `files` every file by its path inside the repo (`snapshots/<format>-<slug>/decks/<deck>/deck.md`) and every source copy plus `sources.jsonl` under `sources/`. Its own description is the authority on names: if it asks for them another way, follow it and say each file's place in the note. It answers the submission's id and a PUT link per file.
2. PUT each file to its link: `curl -fsS -X PUT --upload-file <file> '<link>'`. Every PUT must exit 0; retry a failure once, then stop and say which file failed.
3. `submit(id, snapshot, handle, note)`: `note` for the maintainer: the range and its boundaries, the anchor, per deck the stock source and the lists compared, Options count, every `[[flag: ...]]` and `flags:` entry left, and how many new sources it carries.
4. Tell the contributor it is waiting for the maintainer, and that `list_submissions()` shows its state (`waiting`, `taken` with the pull request, or `declined` with the maintainer's note).
