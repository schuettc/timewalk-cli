// The band's words, apart from the mods API so `node --test test/` can run
// them: what band.js draws above Claude Code's prompt from the live file
// `timewalk watch` keeps (~/.timewalk/live/<session>.json), and what
// /timewalk note answers. Approved look: the hosted-play plan's
// mockups/claude-code-band.html.

const USAGE = 'Usage: /timewalk note <text>: keeps a note on your live timewalk game, for its review.'

const SMALL = new Set(['of', 'the', 'and', 'a'])

// deckName turns a deck's slug into its name: oath-of-druids is Oath of Druids.
export function deckName(slug) {
  return String(slug)
    .split('-')
    .filter(Boolean)
    .map((w, i) => (i > 0 && SMALL.has(w) ? w : w.charAt(0).toUpperCase() + w.slice(1)))
    .join(' ')
}

// shortId is a game id's tail, as the board's short links use it: a91c.
function shortId(id) {
  const s = String(id)
  const i = s.lastIndexOf('-')
  return i >= 0 ? s.slice(i + 1) : s
}

function seg(...parts) {
  return { parts: parts.map(p => (typeof p === 'string' ? { text: p } : p)) }
}

function notes(n) {
  return n === 1 ? '1 note' : n + ' notes'
}

// bandSegments is the band for one live file, or null for no band: a list
// of segments, each { parts: [{ text, tone }] } (tone you, claude or none)
// or { link, label }.
export function bandSegments(s) {
  if (!s || typeof s !== 'object' || !s.gameId) return null
  const count = Number(s.notes) || 0
  if (s.over) {
    let result = 'timewalk · game ' + shortId(s.gameId) + ' ended'
    if (s.winner === 'claude') result += ' · Claude won on turn ' + s.turn
    else if (s.winner === 'you') result += ' · you won on turn ' + s.turn
    else result += ' on turn ' + s.turn
    const segs = [seg(result)]
    if (count > 0) segs.push(seg(notes(count)))
    return segs
  }
  const claude = s.claude || {}
  const you = s.you || {}
  const segs = [seg('timewalk · ' + (s.snapshot ? s.snapshot : 'game ' + shortId(s.gameId)))]
  segs.push(
    claude.deck && you.deck
      ? seg(deckName(claude.deck) + ' (Claude) vs ', { text: deckName(you.deck) + ' (you)', tone: 'you' })
      : seg('Claude vs ', { text: 'you', tone: 'you' }),
  )
  if (s.move === 'claude') segs.push(seg({ text: "Claude's move", tone: 'claude' }))
  else if (s.move === 'you') segs.push(seg({ text: 'your move', tone: 'you' }))
  segs.push(seg((claude.life ?? '?') + ' – ' + (you.life ?? '?') + ' · turn ' + s.turn))
  if (count > 0) segs.push(seg(notes(count)))
  if (s.boardUrl) segs.push({ link: s.boardUrl, label: String(s.boardUrl).replace(/^https?:\/\//, '') })
  return segs
}

// parseNoteArgs reads what follows /timewalk: note and the note's text.
export function parseNoteArgs(args) {
  const m = /^\s*note(?:\s+([\s\S]*))?$/.exec(String(args ?? ''))
  const text = m && m[1] ? m[1].trim() : ''
  return text ? { text } : { error: USAGE }
}

// noteReply is the command's answer from `timewalk note`'s run: its line,
// then the note in the words Claude hears; or why no note was kept.
export function noteReply(text, run) {
  const out = String(run?.stdout ?? '').trim()
  if (run?.code !== 0) {
    const why = (String(run?.stderr ?? '').trim() || out || 'timewalk note exited with code ' + run?.code).replace(/^timewalk:\s*/, '')
    return 'No note kept: ' + why
  }
  const turn = /\bturn (\d+)/.exec(out)
  return out + '\nThe player left a note' + (turn ? ' on turn ' + turn[1] : '') + ': "' + text + '".'
}
