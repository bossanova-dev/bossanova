import assert from 'node:assert/strict'
import { test } from 'node:test'
import { PARK_HOLD_REVISION, conflictOnly, heldExtensionContext } from './verify-held-park.mjs'

const conflict = (id = 'conflict:base') => ({
  id,
  kind: 'conflict',
  severity: null,
  file: null,
  line: null,
  summary: 'head conflicts with its base branch',
  text: '',
})

test('conflictOnly is true for a blocked verdict whose blockers are all conflict', () => {
  assert.equal(conflictOnly({ verdict: 'blocked', blockers: [conflict()] }), true)
  assert.equal(
    conflictOnly({
      verdict: 'blocked',
      blockers: [conflict('conflict:1'), conflict('conflict:2')],
    }),
    true,
  )
})

test('conflictOnly is false when blockers mix conflict with any other blocker kind', () => {
  for (const kind of ['check', 'review-finding', 'operator-note', 'no-review']) {
    assert.equal(
      conflictOnly({ verdict: 'blocked', blockers: [conflict(), { id: `other:${kind}`, kind }] }),
      false,
      `expected false for mixed conflict + ${kind}`,
    )
    assert.equal(
      conflictOnly({ verdict: 'blocked', blockers: [{ id: `only:${kind}`, kind }] }),
      false,
      `expected false for ${kind} alone`,
    )
  }
  assert.equal(conflictOnly({ verdict: 'blocked', blockers: [conflict(), null] }), false)
})

test('conflictOnly is false for blocked verdicts with empty, missing, or non-array blockers', () => {
  assert.equal(conflictOnly({ verdict: 'blocked', blockers: [] }), false)
  assert.equal(conflictOnly({ verdict: 'blocked' }), false)
  assert.equal(conflictOnly({ verdict: 'blocked', blockers: null }), false)
  assert.equal(conflictOnly({ verdict: 'blocked', blockers: 'conflict' }), false)
  assert.equal(conflictOnly({ verdict: 'blocked', blockers: { kind: 'conflict' } }), false)
})

test('conflictOnly is false for non-blocked verdicts even with conflict blockers', () => {
  for (const verdict of ['human', 'pass', 'wait', 'defect', 'resolution-required']) {
    assert.equal(
      conflictOnly({ verdict, blockers: [conflict()] }),
      false,
      `expected false for verdict ${verdict}`,
    )
  }
})

test('conflictOnly is false for null, undefined, and non-object inputs', () => {
  for (const input of [null, undefined, 'blocked', 42, true, []]) {
    assert.equal(conflictOnly(input), false)
  }
})

test('PARK_HOLD_REVISION is bumped past 3 for conflict-only park holding', () => {
  assert.ok(Number.isInteger(PARK_HOLD_REVISION) && PARK_HOLD_REVISION > 3)
  assert.equal(PARK_HOLD_REVISION, 4)
})

test('heldExtensionContext reconstructs extension reasons and recorded outcomes from a live record', () => {
  const humanReasons = ['human-review:security', 'human-review:unproven', 'extension-failed']
  const isSignOff = (code) => code.startsWith('human-review:')
  assert.deepEqual(
    heldExtensionContext(['human-review:security'], {
      fresh: [],
      applicable: ['ui-proof', 'sec'],
      record: [
        { extension: 'ui-proof', outcome: 'recorded' },
        { extension: 'sec', outcome: 'human-review:security' },
        { extension: 'removed', outcome: 'human-review:unproven' },
      ],
      humanReasons,
      isSignOff,
    }),
    {
      extensionReasons: ['human-review:security'],
      outcomes: [{ extension: 'ui-proof', outcome: 'ok', verdict: 'pass', recorded: true }],
    },
  )
  // Without a clean record (e.g. malfunction park or legacy park), falls back to sign-off codes
  // absent from fresh base-policy reasons.
  assert.deepEqual(
    heldExtensionContext(['extension-failed', 'human-review:security'], {
      fresh: [],
      applicable: ['sec'],
      record: [{ extension: 'sec', outcome: 'pass' }],
      humanReasons,
      isSignOff,
    }),
    { extensionReasons: ['human-review:security'], outcomes: [] },
  )
  assert.deepEqual(
    heldExtensionContext(['human-review:security'], {
      fresh: ['human-review:security'],
      applicable: [],
      record: null,
      humanReasons,
      isSignOff,
    }),
    { extensionReasons: [], outcomes: [] },
  )
})
