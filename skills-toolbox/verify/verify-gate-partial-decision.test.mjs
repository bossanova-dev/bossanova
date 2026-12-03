import test from 'node:test'
import assert from 'node:assert/strict'
import { decideVerdict, parseHumanReasonList } from './verify-gate.mjs'
import { parkVerdict } from './verify-park-note.mjs'

const facts = (extra = {}) => ({
  changedPaths: [],
  prState: 'OPEN',
  isDraft: false,
  ci: { settled: true, green: true },
  receipt: 'success',
  extensions: [],
  eligibilityReasons: ['partial-marker'],
  judgeAreas: [],
  mergePolicy: { auto: [{ level: 'high' }] },
  ...extra,
})

test('decision partial parks for one head-bound approval; unfinished partial stays blocked', () => {
  const decision = decideVerdict(facts({ partialDecision: true }))
  assert.equal(decision.verdict, 'human')
  assert.equal(decision.reason, 'partial-decision')
  assert.equal(decideVerdict(facts()).reason, 'partial-build')
  assert.deepEqual(parseHumanReasonList('partial-decision'), ['partial-decision'])
  const approved = decideVerdict(facts({ partialDecision: true, waive: 'partial-decision' }))
  assert.equal(approved.verdict, 'pass')
  assert.equal(approved.reason, 'approved')
})

test('decision partial joins its UI review and a single waiver lifts both', () => {
  const ui = {
    judgeAreas: [
      {
        area: 'ui',
        label: 'UI',
        reason: 'Changed UI',
        source: 'builtin',
        defaultAsk: 'always',
        paths: ['web/app.tsx'],
      },
    ],
  }
  const decision = decideVerdict(facts({ ...ui, partialDecision: true }))
  assert.equal(decision.verdict, 'human')
  assert.ok(decision.reasons.includes('partial-decision'))
  assert.ok(decision.reasons.includes('human-review:ui'))
  assert.equal(
    decideVerdict(facts({ ...ui, partialDecision: true, waive: decision.reason })).verdict,
    'pass',
  )
})

test('an initial decision park describes the unmet criterion before verification runs', () => {
  const decision = decideVerdict(
    facts({ partialDecision: true, judgeAreas: undefined, extensions: [{ name: 'proof' }] }),
  )
  assert.equal(decision.verdict, 'human')
  assert.equal(decision.reason, 'partial-decision')
  const shown = parkVerdict(decision.reasons)
  assert.equal(shown.state, 'Not verified')
  assert.equal(shown.reason, 'an acceptance criterion was not met and waits on your decision')
})
