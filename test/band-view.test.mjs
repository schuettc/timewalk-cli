// The band's pure parts (plugins/timewalk/hooks/band-view.js), and the one
// session id band.js keeps, run with `node --test test/`; plugin_test.go runs
// it under `go test`.
import { test } from 'node:test'
import assert from 'node:assert/strict'

import { bandSegments, deckName, noteReply, parseNoteArgs } from '../plugins/timewalk/hooks/band-view.js'
import { register } from '../plugins/timewalk/hooks/band.js'

const live = {
  gameId: '20261128T1402Z-a91c',
  snapshot: 'extended-oath-trix',
  boardUrl: 'https://play.timewalk.gg/g/20261128T1402Z-a91c',
  claude: { seat: 1, deck: 'oath-of-druids', life: 14 },
  you: { seat: 2, deck: 'sligh', life: 20 },
  move: 'claude',
  turn: 4,
  notes: 0,
  over: false,
}

// Each segment as plain text, the link as its label: what the band reads as.
const plain = segs => segs.map(s => (s.link ? s.label : s.parts.map(p => p.text).join('')))

test('no live game draws no band', () => {
  assert.equal(bandSegments(null), null)
  assert.equal(bandSegments({}), null)
})

test('a live game: snapshot, decks, whose move, life, turn and the board link', () => {
  assert.deepEqual(plain(bandSegments(live)), [
    'timewalk · extended-oath-trix',
    'Oath of Druids (Claude) vs Sligh (you)',
    "Claude's move",
    '14 – 20 · turn 4',
    'play.timewalk.gg/g/20261128T1402Z-a91c',
  ])
  const segs = bandSegments(live)
  assert.equal(segs[4].link, live.boardUrl)
  assert.equal(segs[2].parts[0].tone, 'claude')
  assert.equal(segs[1].parts.at(-1).tone, 'you')
})

test("the player's move, and the notes once there are some", () => {
  assert.deepEqual(plain(bandSegments({ ...live, move: 'you', turn: 5, you: { ...live.you, life: 18 }, notes: 1 })), [
    'timewalk · extended-oath-trix',
    'Oath of Druids (Claude) vs Sligh (you)',
    'your move',
    '14 – 18 · turn 5',
    '1 note',
    'play.timewalk.gg/g/20261128T1402Z-a91c',
  ])
  assert.equal(bandSegments({ ...live, move: 'you' }).find(s => !s.link && s.parts[0].text === 'your move').parts[0].tone, 'you')
})

test('the game over: the result and the notes', () => {
  assert.deepEqual(plain(bandSegments({ ...live, over: true, move: '', winner: 'claude', turn: 9, notes: 2 })), [
    'timewalk · game a91c ended · Claude won on turn 9',
    '2 notes',
  ])
  assert.deepEqual(plain(bandSegments({ ...live, over: true, move: '', winner: 'you', turn: 7 })), [
    'timewalk · game a91c ended · you won on turn 7',
  ])
  assert.deepEqual(plain(bandSegments({ ...live, over: true, move: '', turn: 7 })), ['timewalk · game a91c ended on turn 7'])
})

test('without the snapshot and decks the band still draws', () => {
  const bare = { ...live, snapshot: '', claude: { seat: 1, life: 20 }, you: { seat: 2, life: 20 } }
  assert.deepEqual(plain(bandSegments(bare)).slice(0, 2), ['timewalk · game a91c', 'Claude vs you'])
})

test('deck names', () => {
  assert.equal(deckName('sligh'), 'Sligh')
  assert.equal(deckName('the-rock'), 'The Rock')
  assert.equal(deckName('oath-of-druids'), 'Oath of Druids')
})

test('/timewalk takes note and its text', () => {
  assert.deepEqual(parseNoteArgs('note Claude should have held Oath back'), { text: 'Claude should have held Oath back' })
  assert.deepEqual(parseNoteArgs('  note   two  spaces '), { text: 'two  spaces' })
  assert.match(parseNoteArgs('').error, /\/timewalk note <text>/)
  assert.match(parseNoteArgs('note').error, /\/timewalk note <text>/)
  assert.match(parseNoteArgs('notes x').error, /\/timewalk note <text>/)
})

test('the note reply tells Claude the note', () => {
  assert.equal(
    noteReply('Claude should have held Oath back a turn: I had no creatures', {
      code: 0,
      stdout: 'Note kept on game a91c, turn 4, decision 31.\n',
      stderr: '',
    }),
    'Note kept on game a91c, turn 4, decision 31.\n' +
      'The player left a note on turn 4: "Claude should have held Oath back a turn: I had no creatures".',
  )
  assert.equal(
    noteReply('gg', { code: 0, stdout: 'Note kept on game a91c.\n', stderr: '' }),
    'Note kept on game a91c.\nThe player left a note: "gg".',
  )
})

test('a failed note says why, and that nothing was kept', () => {
  assert.equal(
    noteReply('gg', { code: 1, stdout: '', stderr: 'timewalk: leave_note: no live game for this session\n' }),
    'No note kept: leave_note: no live game for this session',
  )
})

// After /clear Claude Code answers a new session id, but the channel and
// `timewalk watch` keep the first: so do the band and /timewalk note.
test('the band and /timewalk note keep the first session id across /clear', async () => {
  const handlers = {}
  // band.js's own hooks are the ones with a matcher; register.js's have none
  register((event, ...rest) => {
    if (rest.length === 2) handlers[event] = rest[1]
  })
  let id = 'first'
  const read = []
  const env = []
  const $ = {
    session: { id: async () => id },
    env: { get: async () => '/home/p' },
    fs: { exists: async path => (read.push(path), false), read: async () => null },
    clock: { every: () => ({ cancel() {} }) },
    command: { register: async () => {} },
    ui: { invalidate() {}, log() {} },
    process: {
      spawn: ({ env: e }) => {
        env.push(e.CLAUDE_CODE_SESSION_ID)
        return { async *[Symbol.asyncIterator]() {}, result: Promise.resolve({ code: 0 }) }
      },
    },
  }
  await handlers['session.start']($, {}, async () => ({}))
  id = 'second' // /clear
  await handlers['turn.start']($, {}, async () => ({}))
  await handlers['command.run']($, { args: 'note held up a land' })
  await new Promise(resolve => setTimeout(resolve, 10))
  assert.ok(read.length > 0, 'the band read no live file')
  assert.deepEqual([...new Set(read)], ['/home/p/.timewalk/live/first.json'])
  assert.deepEqual(env, ['first'])
})
