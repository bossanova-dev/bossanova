import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  compareSnapshots,
  descendants,
  parseCpuTime,
  parseFootprint,
  parseProcStat,
  parsePs,
  parseSmapsRollup,
  summarize,
  table,
  tallyComparisons,
} from './measure-stats.mjs'

test('summarize reports the median and a measured 95th percentile', () => {
  assert.deepEqual(summarize([3, 1, 2, 4]), { n: 4, min: 1, median: 2.5, p95: 4, max: 4 })
  const hundred = Array.from({ length: 100 }, (_, i) => i + 1)
  assert.equal(summarize(hundred).p95, 95)
  assert.equal(summarize([]).median, null)
})

test('parsePs reads macOS and Linux cpu times and command lines with spaces', () => {
  assert.equal(parseCpuTime('1:02.50'), 62.5)
  assert.equal(parseCpuTime('01:02:03'), 3723)
  assert.equal(parseCpuTime('2-00:00:01'), 172801)
  assert.throws(() => parseCpuTime('soon'))
  const rows = parsePs('  10     1  2048   0:01.00 /a b/bossd --x\n 11 10 1 00:00:02 sh -c true\n')
  assert.deepEqual(rows[0], {
    pid: 10,
    ppid: 1,
    rssBytes: 2048 * 1024,
    cpuSeconds: 1,
    command: '/a b/bossd --x',
  })
  assert.deepEqual(
    descendants([...rows, { pid: 12, ppid: 11 }, { pid: 13, ppid: 1 }], 10).map((row) => row.pid),
    [11, 12],
  )
})

test('proportional memory, reaped-child cpu and footprint bytes are read', () => {
  const rollup = 'Rss:    1024 kB\nPss:     512 kB\nShared_Clean: 9 kB\n'
  assert.deepEqual(parseSmapsRollup(rollup), { rssBytes: 1024 * 1024, pssBytes: 512 * 1024 })
  assert.throws(() => parseSmapsRollup('Rss: 1 kB\n'), /Pss/)
  const stat = '7 (a) b) S 1 7 7 0 -1 0 0 0 0 0 11 22 33 44 20 0 1 0 100 0 0'
  assert.deepEqual(parseProcStat(stat), { ownTicks: 33, childTicks: 77 })
  assert.deepEqual(
    parseFootprint({
      'bytes per unit': 1,
      'total footprint': 30,
      processes: [
        { pid: 5, footprint: 20 },
        { pid: 6, footprint: 20 },
      ],
    }),
    { perPid: { 5: 20, 6: 20 }, totalBytes: 30 },
  )
})

const snapshot = (over = {}) => ({
  sessions: { s1: { id: 's1', title: 'one', state: 'IMPLEMENTING_PLAN', updatedAt: 'a' } },
  chats: { c1: { agentSessionId: 'c1', tmuxSessionName: 't1' } },
  statuses: {},
  panes: { t1: { pid: 1, text: 'stub working 1\n' } },
  ...over,
})

test('a comparison names lost rows and panes, and separates durable changes from derived', () => {
  const grown = snapshot({ panes: { t1: { pid: 1, text: 'stub working 1\nstub working 2\n' } } })
  const same = compareSnapshots(snapshot(), grown)
  assert.deepEqual(same.sessions.lost, [])
  assert.deepEqual(same.panes, { lost: [], replaced: [], emptied: [] })
  assert.deepEqual(same.changes, [])

  const moved = compareSnapshots(
    snapshot(),
    snapshot({
      sessions: { s1: { id: 's1', title: 'one', state: 'AWAITING_CHECKS', updatedAt: 'b' } },
      chats: {},
      panes: { t1: { pid: 2, text: '' } },
    }),
  )
  assert.deepEqual(moved.chats.lost, ['c1'])
  assert.deepEqual(moved.panes.replaced, ['t1'])
  assert.deepEqual(
    moved.changes.map((change) => [change.field, change.durable]),
    [
      ['state', true],
      ['updatedAt', false],
    ],
  )
  assert.deepEqual(compareSnapshots(snapshot(), snapshot({ panes: {} })).panes.lost, ['t1'])
  assert.deepEqual(
    compareSnapshots(snapshot(), snapshot({ panes: { t1: { pid: 1, text: 'other' } } })).panes
      .emptied,
    ['t1'],
  )
  assert.deepEqual(compareSnapshots(snapshot(), snapshot({ sessions: {} })).sessions.lost, ['s1'])

  const totals = tallyComparisons([same, moved])
  assert.equal(totals.trials, 2)
  assert.equal(totals.chatsLost, 1)
  assert.deepEqual(totals.fields['session.state'].transitions, {
    '"IMPLEMENTING_PLAN" -> "AWAITING_CHECKS"': 1,
  })
})

test('table aligns its columns', () => {
  assert.equal(
    table(
      ['a', 'bb'],
      [
        ['ccc', 1],
        ['d', null],
      ],
    ),
    'a    bb\nccc  1\nd    -',
  )
})
