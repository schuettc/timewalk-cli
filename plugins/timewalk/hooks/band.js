// The timewalk plugin's hooks module. A plugin has one, so this file
// registers the generated register.js's hooks (timewalk watch's lines)
// unchanged, then adds its own:
//   - the band above the prompt: the live game from the file `timewalk watch`
//     keeps, ~/.timewalk/live/<session>.json, redrawn on each turn a watch
//     line starts, after each note and every 5 s;
//   - /timewalk note <text>: runs `timewalk note <text>` at once, with no
//     Claude turn, and answers its line, which Claude reads.
// The words are band-view.js's, which test/band-view.test.mjs runs.

import { register as registerWatch } from './register.js'
import { bandSegments, noteReply, parseNoteArgs } from './band-view.js'

const BIN = 'timewalk'
const EVERY = 5000
const TONES = { you: '#6db8ff', claude: '#f0a35e' }

// live is the last live file read, null for none; text is what it read.
let live = null
let text = null
let timer = null

// sessionId is the first session id this window's mod saw. After /clear,
// Claude Code answers a new id, but session.start doesn't run again, so the
// channel and `timewalk watch` keep the first one: the band's live file and
// `timewalk note` must name that one too, so they never ask again.
let sessionId = null

async function sessionID($) {
  if (!sessionId) sessionId = await $.session.id()
  return sessionId
}

// readLive reads the session's live file and redraws the band when it changed.
async function readLive($) {
  try {
    const id = await sessionID($)
    const home = await $.env.get('HOME')
    const path = home + '/.timewalk/live/' + id + '.json'
    let now = null
    if (await $.fs.exists(path)) {
      const read = await $.fs.read(path)
      now = typeof read === 'string' ? read : null
    }
    if (now === text) return
    text = now
    try {
      live = now ? JSON.parse(now) : null
    } catch {
      live = null
    }
    $.ui.invalidate('ui.render')
  } catch (error) {
    $.ui.log(BIN + ' band: ' + String(error?.message ?? error), { to: 'debug' })
  }
}

// runNote runs `timewalk note <text>` in this session.
async function runNote($, note) {
  try {
    const id = await sessionID($)
    const child = $.process.spawn({ argv: [BIN, 'note', note], env: { CLAUDE_CODE_SESSION_ID: id } })
    let stdout = ''
    let stderr = ''
    for await (const { stream, text: chunk } of child) {
      if (stream === 'stdout') stdout += chunk
      else stderr += chunk
    }
    const r = await child.result
    return { code: r.signal ? -1 : r.code, stdout, stderr }
  } catch (error) {
    return { code: -1, stdout: '', stderr: String(error?.message ?? error) }
  }
}

export function register(on) {
  registerWatch(on)

  // register.js has session.start and turn.start without a matcher; a second
  // one needs one, and {} matches every event.
  on('session.start', {}, async ($, e, next) => {
    const started = await next(e)
    if (timer) timer.cancel()
    timer = $.clock.every(EVERY, () => readLive($))
    void readLive($) // its first read keeps the session's id
    try {
      await $.command.register({
        name: 'timewalk',
        description: 'Leave a note on your timewalk game: what Claude got wrong, for its review',
        argumentHint: 'note <text>',
        immediate: true,
      })
    } catch (error) {
      $.ui.log(BIN + ': /timewalk not added: ' + String(error?.message ?? error))
    }
    return started
  })

  // Each watch line starts a turn: the band follows it.
  on('turn.start', {}, async ($, e, next) => {
    void readLive($)
    return next(e)
  })

  on('command.run', { command: 'timewalk' }, async ($, e) => {
    const parsed = parseNoteArgs(e.args)
    if (parsed.error) return { text: parsed.error }
    const run = await runNote($, parsed.text)
    await readLive($)
    return { text: noteReply(parsed.text, run) }
  })

  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    const segs = bandSegments(live)
    if (!segs) return next(e)
    const { Box, Text, Link } = $.ui.resolve(e)
    const children = segs.map((s, i) =>
      s.link
        ? Link({ key: 'link', href: s.link, label: s.label })
        : Text({
            key: 'seg' + i,
            children: s.parts.map(p => (p.tone ? Text({ color: TONES[p.tone], children: [p.text] }) : p.text)),
          }),
    )
    return Box({ flexDirection: 'row', columnGap: 2, borderStyle: 'round', paddingX: 1, children })
  })
}
