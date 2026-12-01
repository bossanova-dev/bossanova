import { test } from 'node:test'
import assert from 'node:assert/strict'
import { proofBundle } from './verify-proof-bundle.mjs'

/** A record with two areas: one in the PR's own files, one only in a parent's. */
function input(ownBase) {
  const area = (id, paths) => ({ id, name: id, ask: false, paths })
  return {
    judged: { verdict: 'merge', facts: { areas: [] } },
    record: {
      proof: {
        pr: 12,
        base: 'b'.repeat(40),
        head: 'c'.repeat(40),
        confidence: 'moderate',
        areas: [],
        review: { blockers: [], notes: [] },
      },
      areas: [area('admin', ['admin/edit.tsx']), area('api', ['api/fees.go']), area('notes', [])],
    },
    pr: { title: 'Fee method', url: 'https://github.com/acme/widgets/pull/12' },
    repo: 'acme/widgets',
    files: [{ path: 'admin/edit.tsx', adds: 4, dels: 1 }],
    commits: [],
    canAutoMerge: null,
    media: null,
    branch: undefined,
    ownBase,
  }
}

test('a stacked PR bundle keeps the areas its own files touch, and names where its changes start', () => {
  const start = 'a'.repeat(40)
  const stacked = proofBundle(input(start))
  assert.deepEqual(
    stacked.areas.map((a) => a.id),
    ['admin', 'notes'],
    'the parent-only area leaves; an area naming no paths stays',
  )
  assert.equal(stacked.pr.ownBase, start)

  const alone = proofBundle(input(null))
  assert.deepEqual(
    alone.areas.map((a) => a.id),
    ['admin', 'api', 'notes'],
  )
  assert.equal(alone.pr.ownBase, undefined)
})
