import assert from 'node:assert/strict'
import { test } from 'node:test'

import { recoveryTable } from './measure-recovery.mjs'

test('recoveryTable says how many restarts its times leave out', () => {
  const idle = {
    totals: {
      trials: 100,
      sessionsLost: 0,
      chatsLost: 0,
      panesLost: 0,
      panesReplaced: 0,
      panesEmptied: 0,
      fields: {},
    },
    correctMs: { median: 390, p95: 840, max: 1713 },
    neverCorrect: 2,
    statusesNeverBack: 1,
  }
  const [header, row] = recoveryTable({ idle }).split('\n')
  const column = header.indexOf('never correct/status never back')
  assert.ok(column > 0)
  assert.match(row.slice(column), /^2\/1\s/)
})
