import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  BLOCKER_CLEARED_STATE_TYPES,
  admitFirstCandidate,
  prUrlsOf,
  classifyBlocker,
  blockerVerdict,
  dependentPathsFrom,
  softClearedBlockers,
} from './blocker-clearance.mjs'
const url = 'https://github.com/example/project/pull/12'
const blocker = (type = 'started', urls = [url]) => ({
  state: { type },
  attachments: { nodes: urls.map((url) => ({ url })) },
})
test('closed states clear without PR facts', () => {
  assert.deepEqual([...BLOCKER_CLEARED_STATE_TYPES].sort(), ['canceled', 'completed'])
  for (const type of BLOCKER_CLEARED_STATE_TYPES)
    assert.deepEqual(classifyBlocker(blocker(type)), { clearance: 'cleared', reason: 'state' })
})
test('PR links normalize suffixes and ignore other attachments', () => {
  assert.deepEqual(
    prUrlsOf(
      blocker('started', [
        url + '/files',
        url,
        'https://github.com/example/project/issues/12',
        'https://other.com/example/project/pull/12',
      ]),
    ),
    [url],
  )
})
test('PR facts distinguish merged, open, missing and failed reads', () => {
  assert.equal(classifyBlocker(blocker()).clearance, 'needs-pr-facts')
  assert.deepEqual(classifyBlocker(blocker(), { prFacts: new Map([[url, { state: 'MERGED' }]]) }), {
    clearance: 'cleared',
    reason: 'merged-pr',
  })
  assert.equal(
    classifyBlocker(blocker(), { prFacts: new Map([[url, { state: 'OPEN' }]]) }).clearance,
    'uncleared',
  )
  assert.deepEqual(classifyBlocker(blocker(), { prFacts: new Map([[url, { error: 'failed' }]]) }), {
    clearance: 'uncleared',
    reason: 'pr-unknown',
  })
  assert.equal(classifyBlocker(blocker('started', [])).clearance, 'uncleared')
})
test('aggregate fails closed while preserving unknown verdicts', () => {
  assert.equal(blockerVerdict([blocker()]), 'unknown')
  assert.equal(blockerVerdict([blocker('completed'), blocker('started', [])]), 'blocked')
  assert.equal(
    blockerVerdict([blocker()], { prFacts: new Map([[url, { state: 'MERGED' }]]) }),
    'unblocked',
  )
  assert.equal(blockerVerdict([]), 'unblocked')
})

const reviewed = { id: 'ROOT', ...blocker(), state: { name: 'Code_Review', type: 'started' } }
const green = { state: 'OPEN', isDraft: false, green: true, files: ['src/root.mjs'] }
const selection = (fact = green, paths = ['src/child.mjs']) => ({
  mode: 'selection',
  inReviewState: 'Code Review',
  dependentPaths: paths,
  prFacts: new Map([[url, fact]]),
})
test('selection alone clears reviewed green disjoint work and reports its ordering', () => {
  assert.equal(classifyBlocker(reviewed, selection()).clearance, 'review-clearable')
  assert.equal(blockerVerdict([reviewed], selection()), 'unblocked')
  assert.deepEqual(softClearedBlockers([reviewed], selection()), [{ id: 'ROOT', pr: url }])
  assert.equal(blockerVerdict([reviewed], { ...selection(), mode: 'strict' }), 'blocked')
  assert.equal(blockerVerdict([reviewed, blocker('started', [])], selection()), 'blocked')
})
test('selection fails closed for overlap, incomplete facts and non-review states', () => {
  for (const fact of [
    { ...green, files: ['src/child.mjs'] },
    { ...green, files: null },
    { ...green, isDraft: true },
    { ...green, green: false },
    { ...green, state: 'CLOSED' },
    { error: 'unavailable' },
    null,
  ])
    assert.equal(classifyBlocker(reviewed, selection(fact)).clearance, 'uncleared')
  for (const paths of [[], ['src/'], ['src'], ['./src/child.mjs']]) {
    const fact = { ...green, files: ['src/child.mjs'] }
    assert.equal(classifyBlocker(reviewed, selection(fact, paths)).clearance, 'uncleared')
  }
  assert.equal(
    classifyBlocker({ ...reviewed, state: { name: 'In Progress', type: 'started' } }, selection())
      .clearance,
    'uncleared',
  )
  assert.equal(
    classifyBlocker(reviewed, { ...selection(), inReviewState: undefined }).clearance,
    'uncleared',
  )
  assert.equal(classifyBlocker(reviewed, selection({ state: 'MERGED' })).reason, 'merged-pr')
})
test('every linked open PR must be readable, green and disjoint', () => {
  const other = url.replace('/12', '/13')
  const root = { ...reviewed, attachments: { nodes: [{ url }, { url: other }] } }
  const opts = selection()
  assert.equal(classifyBlocker(root, opts).clearance, 'uncleared')
  opts.prFacts.set(other, { ...green, files: ['elsewhere.mjs'] })
  assert.equal(classifyBlocker(root, opts).clearance, 'review-clearable')
  opts.prFacts.set(other, { ...green, green: false })
  assert.equal(classifyBlocker(root, opts).clearance, 'uncleared')
})
test('gate permits possibly disjoint work without reading plan paths or files', () => {
  assert.equal(
    classifyBlocker(reviewed, { ...selection({ ...green, files: null }, []), mode: 'gate' })
      .clearance,
    'review-clearable',
  )
})
test('dependent paths use only repository path tokens in the supplied Key changes section', () => {
  assert.deepEqual(
    dependentPathsFrom(
      'Edit `./src/child.mjs`, `src/`, `README.md`, `not a path`, `--mode`, `scripts`, `/tmp/a`, `../outside`, `https://example.com/a`. Duplicate `src/child.mjs`.',
    ),
    ['src/child.mjs', 'src/', 'README.md', 'scripts'],
  )
  assert.deepEqual(dependentPathsFrom(null), [])
})

test('admitFirstCandidate never admits soft-cleared-only work without confirmation', async () => {
  const entry = { id: 'APP-1', blockers: [reviewed] }
  assert.equal(
    await admitFirstCandidate([entry], {
      inReviewState: 'Code Review',
      prLookup: async () => green,
    }),
    false,
  )
  assert.equal(
    await admitFirstCandidate([entry], {
      inReviewState: 'Code Review',
      prLookup: async () => ({ state: 'MERGED' }),
    }),
    true,
    'merged PRs clear strictly without needing confirmSoftCleared',
  )
  assert.equal(
    await admitFirstCandidate([entry], {
      inReviewState: 'Code Review',
    }),
    false,
    'without prLookup, entries needing PR facts return false',
  )
})

test('admitFirstCandidate walks entries in order and admits only when confirmation resolves true', async () => {
  const other = url.replace('/12', '/13')
  const secondReviewed = {
    id: 'ROOT-2',
    ...blocker('started', [other]),
    state: { name: 'Code_Review', type: 'started' },
  }
  const confirmed = []
  const result = await admitFirstCandidate(
    [
      { id: 'APP-1', blockers: [reviewed] },
      { id: 'APP-2', blockers: [secondReviewed] },
    ],
    {
      inReviewState: 'Code Review',
      prLookup: async () => green,
      confirmSoftCleared: async (id) => {
        confirmed.push(id)
        return id === 'APP-2'
      },
    },
  )
  assert.equal(result, true)
  assert.deepEqual(confirmed, ['APP-1', 'APP-2'])

  const allRejected = []
  assert.equal(
    await admitFirstCandidate(
      [
        { id: 'APP-1', blockers: [reviewed] },
        { id: 'APP-2', blockers: [secondReviewed] },
      ],
      {
        inReviewState: 'Code Review',
        prLookup: async () => green,
        confirmSoftCleared: async (id) => {
          allRejected.push(id)
          return false
        },
      },
    ),
    false,
  )
  assert.deepEqual(allRejected, ['APP-1', 'APP-2'])
})

test('admitFirstCandidate admits strictly unblocked work with no PR lookups or confirmation', async () => {
  let prCalls = 0
  let confirmCalls = 0
  assert.equal(
    await admitFirstCandidate(
      [
        { id: 'APP-1', blockers: [reviewed] },
        { id: 'APP-2', blockers: [blocker('completed')] },
      ],
      {
        inReviewState: 'Code Review',
        prLookup: async () => {
          prCalls++
          return green
        },
        confirmSoftCleared: async () => {
          confirmCalls++
          return true
        },
      },
    ),
    true,
  )
  assert.equal(prCalls, 0)
  assert.equal(confirmCalls, 0)
})

test('admitFirstCandidate memoises PR lookups, records failures, and honors maxLookups', async () => {
  const seen = []
  const urls = [1, 2, 3].map((n) => `https://github.com/example/project/pull/${n}`)
  const mkEntry = (id, u) => ({
    id,
    blockers: [{ ...blocker('started', [u]), state: { name: 'Code Review', type: 'started' } }],
  })
  const result = await admitFirstCandidate(
    [
      mkEntry('APP-1', urls[0]),
      mkEntry('APP-2', urls[0]),
      mkEntry('APP-3', urls[1]),
      mkEntry('APP-4', urls[2]),
    ],
    {
      inReviewState: 'Code Review',
      maxLookups: 2,
      prLookup: async (u) => {
        seen.push(u)
        if (u === urls[0]) throw new Error('offline')
        if (u === urls[1]) return { state: 'OPEN', isDraft: true, green: true }
        return { state: 'MERGED' }
      },
      confirmSoftCleared: async () => true,
    },
  )
  assert.equal(
    result,
    false,
    'third distinct URL is beyond maxLookups so its MERGED state is unread',
  )
  assert.deepEqual(
    seen,
    [urls[0], urls[1]],
    'failed first URL is memoised and lookup cap stops at 2',
  )
})
