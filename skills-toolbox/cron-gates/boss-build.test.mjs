import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import '../../scripts/test-infra/undeclared-api-url.mjs'

import { runUnblockedGate } from '../linear-deps-lib.mjs'
import { evaluateBossBuildGate, runBossBuildGate } from './boss-build.mjs'
import { DEFAULT_CONFIG, mergeConfig, validateConfig } from '../skill-config.mjs'

// A tracker stand-in that records the exact argument object it was handed. The RECORDED object is
// what every assertion below reads: the point of this suite is the gate's outgoing argument shape,
// and a stub that only answered true/false would let that shape drift silently — which is exactly
// what it did before this entry point was reachable from a test at all.
function recordingTracker(hasWork = false) {
  const tracker = {
    calls: [],
    hasUnblockedWork(query) {
      tracker.calls.push(query)
      return Promise.resolve(hasWork)
    },
  }
  return tracker
}

/** A validated config whose tracker adapter carries the given `selection` value (or none). */
function configWith(selection) {
  const config = mergeConfig(DEFAULT_CONFIG, {
    adapters: { ...DEFAULT_CONFIG.adapters, tracker: 'demo' },
    trackerConfig: {
      demo: {
        mcpServer: 'demo-tracker',
        team: 'Demo',
        states: { planned: 'Planned' },
        labels: { agentBuild: 'agent-build', needsHuman: 'needs-human' },
        ...(selection === undefined ? {} : { selection }),
      },
    },
  })
  // Validated, not hand-rolled: a synthetic config that the real loader would have rejected would
  // make every assertion below a statement about an input no operator can actually produce.
  validateConfig(config, 'test')
  return config
}

// The three precedence cases the gate and the worker must agree on: config only, flags only, and
// a flag overriding its one config slot. `cli.test.mjs` drives the SAME cases through
// `list-planned` and asserts the identical query.
const GATE_SELECTION_CASES = [
  [
    'config only',
    { labels: { include: ['backend'] }, stages: { build: { labels: { exclude: ['infra'] } } } },
    [],
  ],
  ['flags only', undefined, ['--exclude-label', 'infra', '--exclude-creator', 'bot@example.com']],
  [
    'flag over config',
    {
      labels: { include: ['backend'], exclude: ['shared-out'] },
      stages: { build: { labels: { exclude: ['infra'] } } },
    },
    ['--exclude-label', 'flag-out'],
  ],
]

test('with no selection the gate scans planned AND agent-build AND NOT needs-human, unnarrowed', async () => {
  const tracker = recordingTracker(true)
  const { hasWork, reason } = await evaluateBossBuildGate({
    config: configWith(undefined),
    tracker,
  })
  assert.equal(tracker.calls.length, 1)
  assert.deepEqual(tracker.calls[0], {
    state: 'Planned',
    selection: {
      labels: { include: [], exclude: [] },
      assignees: { include: [], exclude: [] },
      creators: { include: [], exclude: [] },
      projects: { include: [], exclude: [] },
    },
    requireLabels: ['agent-build'],
    excludeLabels: ['needs-human'],
  })
  assert.equal(hasWork, true)
  assert.equal(reason, null)
})

test('config only: the shared block and stages.build reach the tracker per slot', async () => {
  const tracker = recordingTracker(false)
  await evaluateBossBuildGate({ config: configWith(GATE_SELECTION_CASES[0][1]), tracker })
  assert.deepEqual(tracker.calls[0].selection.labels, { include: ['backend'], exclude: ['infra'] })
  assert.deepEqual(tracker.calls[0].requireLabels, ['agent-build'])
})

test('flags only: the gate argv narrows exactly like a config block', async () => {
  const tracker = recordingTracker(false)
  await evaluateBossBuildGate({
    config: configWith(undefined),
    tracker,
    argv: GATE_SELECTION_CASES[1][2],
  })
  assert.deepEqual(tracker.calls[0].selection.labels, { include: [], exclude: ['infra'] })
  assert.deepEqual(tracker.calls[0].selection.creators, {
    include: [],
    exclude: ['bot@example.com'],
  })
})

test('flag over config: a flag replaces its one slot and keeps the other polarity', async () => {
  const tracker = recordingTracker(false)
  await evaluateBossBuildGate({
    config: configWith(GATE_SELECTION_CASES[2][1]),
    tracker,
    argv: GATE_SELECTION_CASES[2][2],
  })
  assert.deepEqual(tracker.calls[0].selection.labels, {
    include: ['backend'],
    exclude: ['flag-out'],
  })
})

test('the gate refuses a positional or unknown argument before any tracker call', async () => {
  for (const argv of [['BOS-1'], ['--labels', 'x'], ['--label']]) {
    const tracker = recordingTracker(true)
    await assert.rejects(
      evaluateBossBuildGate({ config: configWith(undefined), tracker, argv }),
      /unexpected argument|requires a non-empty value/,
    )
    assert.equal(tracker.calls.length, 0, JSON.stringify(argv))
  }
})

test('the gate refuses a legacy selection block (validation throws at load)', () => {
  assert.throws(() => configWith({ assigneeOrCreator: 'me' }), /assigneeOrCreator was removed/)
})

// The operator-facing half of the wiring: a narrowed scan that found nothing and an empty backlog
// call for opposite responses, and the gate-output log is the only place either is visible.
test('the skip reason names the effective filter, distinguishing a narrowed scan', async () => {
  const unnarrowed = await evaluateBossBuildGate({
    config: configWith(undefined),
    tracker: recordingTracker(false),
  })
  assert.equal(
    unnarrowed.reason,
    'boss-build gate: no unblocked Planned issues labelled agent-build without needs-human',
  )
  const narrowed = await evaluateBossBuildGate({
    config: configWith({ stages: { build: { labels: { exclude: ['infra'] } } } }),
    tracker: recordingTracker(false),
    argv: ['--exclude-creator', 'bot@example.com'],
  })
  assert.equal(
    narrowed.reason,
    'boss-build gate: no unblocked Planned issues labelled agent-build without needs-human matching selection labels.exclude=[infra] creators.exclude=[bot@example.com]',
  )
  assert.notEqual(narrowed.reason, unnarrowed.reason)
})

test('a gate that found work reports no reason, narrowed or not', async () => {
  for (const argv of [[], ['--exclude-label', 'infra']]) {
    const { hasWork, reason } = await evaluateBossBuildGate({
      config: configWith(undefined),
      tracker: recordingTracker(true),
      argv,
    })
    assert.equal(hasWork, true)
    assert.equal(reason, null, 'a gate with work must not render a skip reason')
  }
})

// ---------------------------------------------------------------------------------------------
// THE PROCESS-LEVEL PINS.
//
// Everything above tests `evaluateBossBuildGate` — the decision. None of it can see whether the
// decision is REACHED, and that is the gap a fail-closed cron gate cannot afford: a registered
// entry point that runs nothing exits 0, which the scheduler reads as "there is work", turning
// the gate into an unconditional always-run. That is not hypothetical — it is exactly what the
// `isMainModule` guard did to the `scripts/` forwarding shim, which kept importing the canonical
// module for side effects that the guard had just stopped producing. Every decision test above
// stayed green through it.
//
// So both registered paths are spawned as real child processes here, with the credential removed,
// and asserted on their EXIT CODE. A gate that cannot prove work exists must not exit 0.
const REPO_ROOT = fileURLToPath(new URL('../../', import.meta.url))

// Named, so an `apiUrl` in this repository's config is not the reason a gate refuses.
const LINEAR = 'https://api.linear.app/graphql'

// Both are registered entry points. `scripts/` is the path persisted in existing cron jobs'
// GateCommand, so it is as load-bearing as the canonical one and is tested identically.
const ENTRY_POINTS = [
  ['canonical', 'skills-toolbox/cron-gates/boss-build.mjs'],
  ['scripts shim', 'scripts/cron-gates/boss-build.mjs'],
]

/** Run an entry point as a child process with the tracker credential removed from its env. */
function runGateWithoutCredential(relativePath) {
  // The key is deleted rather than blanked: a developer machine or CI runner that exports a real
  // one would otherwise send this test to the network and make its verdict depend on a backlog.
  const env = { ...process.env, LINEAR_API_ENDPOINT: LINEAR }
  delete env.LINEAR_API_KEY
  const result = spawnSync(process.execPath, [relativePath], {
    cwd: REPO_ROOT,
    env,
    encoding: 'utf8',
  })
  return { status: result.status, stderr: result.stderr ?? '' }
}

for (const [label, relativePath] of ENTRY_POINTS) {
  test(`${label}: the entry point exits NON-ZERO when it cannot prove work exists`, () => {
    const { status, stderr } = runGateWithoutCredential(relativePath)
    // The assertion that would have caught the shim regression: an entry point whose body never
    // runs exits 0, and 0 means "run the implementer".
    assert.notEqual(
      status,
      0,
      `${relativePath} exited 0 without a credential; a fail-closed gate must not. stderr: ${JSON.stringify(stderr)}`,
    )
    assert.equal(status, 69, `${relativePath} must exit 69 when evaluation fails`)
    // Exit 1 alone is satisfiable by a crash, which is a different failure with a different fix.
    // The reason line is what proves the gate's own fail-closed path ran and reported.
    assert.match(
      stderr,
      /boss-build gate: LINEAR_API_KEY is not set/,
      `${relativePath} must name its fail-closed reason on stderr for the scheduler's gate log`,
    )
  })
}

for (const [label, relativePath] of ENTRY_POINTS) {
  test(`${label}: refused argument exits 69 with a reason`, () => {
    const env = { ...process.env, LINEAR_API_ENDPOINT: LINEAR }
    delete env.LINEAR_API_KEY
    const result = spawnSync(process.execPath, [relativePath, '--refused-token'], {
      cwd: REPO_ROOT,
      env,
      encoding: 'utf8',
    })
    assert.equal(result.status, 69)
    assert.match(result.stderr, /boss-build gate:.*(?:argument|flag|option)/i)
  })
}

test('cron entry supplies PR lookup so merged blockers clear but unstarted work does not', async () => {
  for (const withPr of [true, false]) {
    let lookups = 0
    const issue = {
      inverseRelations: {
        nodes: [
          {
            type: 'blocks',
            issue: {
              state: { type: 'unstarted' },
              attachments: {
                nodes: withPr ? [{ url: 'https://github.com/example/project/pull/1' }] : [],
              },
            },
          },
        ],
      },
    }
    const tracker = {
      hasUnblockedWork: (_query, options) =>
        runUnblockedGate({
          apiKey: 'k',
          fetchImpl: async () => ({
            ok: true,
            json: async () => ({ data: { issues: { nodes: [issue] } } }),
          }),
          ...options,
        }),
    }
    const result = await evaluateBossBuildGate({
      config: configWith(),
      tracker,
      prLookup: async () => {
        lookups++
        return { state: 'MERGED' }
      },
    })
    assert.equal(result.hasWork, withPr)
    assert.equal(lookups, withPr ? 1 : 0)
  }
})

function reviewBlockedNode(
  id,
  blockerId = 'APP-3',
  prUrl = 'https://github.com/example/project/pull/12',
  reviewStateName = 'code_review',
) {
  return {
    id: `uuid-${id}`,
    identifier: id,
    inverseRelations: {
      nodes: [
        {
          type: 'blocks',
          issue: {
            id: `uuid-${blockerId}`,
            identifier: blockerId,
            state: { type: 'started', name: reviewStateName },
            attachments: { nodes: [{ url: prUrl }] },
          },
        },
      ],
    },
  }
}

function softClearFixture({
  nodes,
  blockersById = {},
  prFactsByUrl = {},
  inReview = 'Code Review',
}) {
  const config = configWith()
  config.trackerConfig.demo.states.inReview = inReview
  const readBlockerCalls = []
  const tracker = {
    hasUnblockedWork: (_query, options) =>
      runUnblockedGate({
        apiKey: 'k',
        ...options,
        fetchImpl: async () => ({
          ok: true,
          json: async () => ({ data: { issues: { nodes } } }),
        }),
      }),
    readBlockers: async (ids, options) => {
      readBlockerCalls.push({ ids, options })
      const rows = []
      for (const id of ids) {
        const entry = blockersById[id]
        if (entry instanceof Error) throw entry
        rows.push(entry)
      }
      return rows
    },
  }
  const prLookup = async (url) => prFactsByUrl[url]
  return { config, tracker, prLookup, readBlockerCalls }
}

function selectionCandidate(
  id,
  description,
  blockerId = 'APP-3',
  prUrl = 'https://github.com/example/project/pull/12',
  reviewStateName = 'code_review',
) {
  return {
    id,
    description,
    blockers: [
      {
        id: blockerId,
        state: { type: 'started', name: reviewStateName },
        attachments: { nodes: [{ url: prUrl }] },
      },
    ],
  }
}

test('soft-cleared candidate with overlapping Key changes is rejected and names candidate and PR URL', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const fixture = softClearFixture({
    nodes: [reviewBlockedNode('APP-7', 'APP-3', prUrl)],
    blockersById: {
      'APP-7': selectionCandidate(
        'APP-7',
        '## Key changes\n- `src/shared.mjs`: update shared helper\n',
        'APP-3',
        prUrl,
      ),
    },
    prFactsByUrl: {
      [prUrl]: { state: 'OPEN', isDraft: false, green: true, files: ['src/shared.mjs'] },
    },
  })
  const result = await evaluateBossBuildGate({
    config: fixture.config,
    tracker: fixture.tracker,
    prLookup: fixture.prLookup,
  })
  assert.equal(result.hasWork, false)
  assert.match(result.reason, /1 review-clearable candidate\(s\) failed Step 2's file test/)
  assert.match(result.reason, /APP-7/)
  assert.match(result.reason, /APP-3/)
  assert.ok(result.reason.includes(prUrl), `expected reason to contain ${prUrl}: ${result.reason}`)
  assert.deepEqual(fixture.readBlockerCalls, [{ ids: ['APP-7'], options: { mode: 'selection' } }])
})

test('soft-cleared candidate with disjoint Key changes is admitted', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const fixture = softClearFixture({
    nodes: [reviewBlockedNode('APP-7', 'APP-3', prUrl)],
    blockersById: {
      'APP-7': selectionCandidate(
        'APP-7',
        '## Key changes\n- `src/feature.mjs`: add feature\n',
        'APP-3',
        prUrl,
      ),
    },
    prFactsByUrl: {
      [prUrl]: { state: 'OPEN', isDraft: false, green: true, files: ['src/other.mjs'] },
    },
  })
  const result = await evaluateBossBuildGate({
    config: fixture.config,
    tracker: fixture.tracker,
    prLookup: fixture.prLookup,
  })
  assert.deepEqual(result, { hasWork: true, reason: null })
  assert.deepEqual(fixture.readBlockerCalls, [{ ids: ['APP-7'], options: { mode: 'selection' } }])
})

test('soft-cleared candidate with no Key changes section is rejected noting no Key changes paths', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const fixture = softClearFixture({
    nodes: [reviewBlockedNode('APP-7', 'APP-3', prUrl)],
    blockersById: {
      'APP-7': selectionCandidate(
        'APP-7',
        '## Summary\nDescription with no key changes section.\n',
        'APP-3',
        prUrl,
      ),
    },
    prFactsByUrl: {
      [prUrl]: { state: 'OPEN', isDraft: false, green: true, files: ['src/other.mjs'] },
    },
  })
  const result = await evaluateBossBuildGate({
    config: fixture.config,
    tracker: fixture.tracker,
    prLookup: fixture.prLookup,
  })
  assert.equal(result.hasWork, false)
  assert.match(result.reason, /APP-7/)
  assert.match(result.reason, /no Key changes paths/)
})

test('unreadable soft-clear confirmation rejects and runBossBuildGate exits 69 when no other candidate exists', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const makeFixture = () =>
    softClearFixture({
      nodes: [reviewBlockedNode('APP-7', 'APP-3', prUrl)],
      blockersById: { 'APP-7': new Error('tracker timeout') },
      prFactsByUrl: {
        [prUrl]: { state: 'OPEN', isDraft: false, green: true, files: ['src/other.mjs'] },
      },
    })
  const direct = makeFixture()
  await assert.rejects(
    evaluateBossBuildGate({
      config: direct.config,
      tracker: direct.tracker,
      prLookup: direct.prLookup,
    }),
    /boss-build gate: could not confirm 1 review-clearable candidate\(s\): APP-7: tracker timeout/,
  )

  const cli = makeFixture()
  let exitCode = null
  let errOutput = ''
  await runBossBuildGate([], {
    config: cli.config,
    tracker: cli.tracker,
    prLookup: cli.prLookup,
    exit: (code) => {
      exitCode = code
    },
    stderr: {
      write: (chunk) => {
        errOutput += chunk
      },
    },
  })
  assert.equal(exitCode, 69)
  assert.match(
    errOutput,
    /^boss-build gate: could not confirm 1 review-clearable candidate\(s\): APP-7: tracker timeout\n$/,
  )
})

test('unreadable soft-clear confirmation on first candidate still admits a later confirmed candidate', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const fixture = softClearFixture({
    nodes: [reviewBlockedNode('APP-7', 'APP-3', prUrl), reviewBlockedNode('APP-8', 'APP-3', prUrl)],
    blockersById: {
      'APP-7': new Error('transient read error'),
      'APP-8': selectionCandidate(
        'APP-8',
        '## Key changes\n- `src/independent.mjs`: add\n',
        'APP-3',
        prUrl,
      ),
    },
    prFactsByUrl: {
      [prUrl]: { state: 'OPEN', isDraft: false, green: true, files: ['src/other.mjs'] },
    },
  })
  const result = await evaluateBossBuildGate({
    config: fixture.config,
    tracker: fixture.tracker,
    prLookup: fixture.prLookup,
  })
  assert.deepEqual(result, { hasWork: true, reason: null })
})

test('draft blocker PR is rejected by prefilter without calling readBlockers', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const fixture = softClearFixture({
    nodes: [reviewBlockedNode('APP-7', 'APP-3', prUrl)],
    blockersById: {
      'APP-7': selectionCandidate(
        'APP-7',
        '## Key changes\n- `src/feature.mjs`: add\n',
        'APP-3',
        prUrl,
      ),
    },
    prFactsByUrl: {
      [prUrl]: { state: 'OPEN', isDraft: true, green: true, files: ['src/other.mjs'] },
    },
  })
  const result = await evaluateBossBuildGate({
    config: fixture.config,
    tracker: fixture.tracker,
    prLookup: fixture.prLookup,
  })
  assert.equal(result.hasWork, false)
  assert.deepEqual(fixture.readBlockerCalls, [])
})

test('strictly unblocked candidate is admitted without calling readBlockers', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const fixture = softClearFixture({
    nodes: [
      reviewBlockedNode('APP-7', 'APP-3', prUrl),
      { id: 'uuid-APP-8', identifier: 'APP-8', inverseRelations: { nodes: [] } },
    ],
    blockersById: {
      'APP-7': selectionCandidate(
        'APP-7',
        '## Key changes\n- `src/feature.mjs`: add\n',
        'APP-3',
        prUrl,
      ),
    },
    prFactsByUrl: {
      [prUrl]: { state: 'OPEN', isDraft: false, green: true, files: ['src/other.mjs'] },
    },
  })
  const result = await evaluateBossBuildGate({
    config: fixture.config,
    tracker: fixture.tracker,
    prLookup: fixture.prLookup,
  })
  assert.deepEqual(result, { hasWork: true, reason: null })
  assert.deepEqual(fixture.readBlockerCalls, [])
})

test('rejection suffix caps named candidates at three with a unicode ellipsis', async () => {
  const prUrl = 'https://github.com/example/project/pull/12'
  const ids = ['APP-1', 'APP-2', 'APP-3', 'APP-4']
  const fixture = softClearFixture({
    nodes: ids.map((id) => reviewBlockedNode(id, 'APP-9', prUrl)),
    blockersById: Object.fromEntries(
      ids.map((id) => [
        id,
        selectionCandidate(id, '## Key changes\n- `src/shared.mjs`: edit\n', 'APP-9', prUrl),
      ]),
    ),
    prFactsByUrl: {
      [prUrl]: { state: 'OPEN', isDraft: false, green: true, files: ['src/shared.mjs'] },
    },
  })
  const result = await evaluateBossBuildGate({
    config: fixture.config,
    tracker: fixture.tracker,
    prLookup: fixture.prLookup,
  })
  assert.equal(result.hasWork, false)
  assert.match(result.reason, /4 review-clearable candidate\(s\) failed Step 2's file test/)
  assert.match(result.reason, /APP-1/)
  assert.match(result.reason, /APP-2/)
  assert.match(result.reason, /APP-3/)
  assert.doesNotMatch(result.reason, /APP-4/)
  assert.ok(result.reason.includes('…'), `expected unicode ellipsis in: ${result.reason}`)
  assert.ok(!result.reason.includes('...'), `must not use three full stops in: ${result.reason}`)
})

function recordingLister(result) {
  const lister = async (fetch) => {
    lister.calls.push(fetch)
    return result
  }
  lister.calls = []
  return lister
}

test('without --max-open-prs the gate never lists PRs and scans as before', async () => {
  const tracker = recordingTracker(true)
  const listOpenPrs = recordingLister({ error: 'must not be called' })
  const result = await evaluateBossBuildGate({
    config: configWith(undefined),
    tracker,
    argv: ['--exclude-label', 'infra'],
    listOpenPrs,
  })
  assert.deepEqual(result, { hasWork: true, reason: null })
  assert.deepEqual(listOpenPrs.calls, [])
  assert.deepEqual(tracker.calls[0].selection.labels, { include: [], exclude: ['infra'] })
})

test('under the open-PR limit the gate falls through to the unchanged tracker scan', async () => {
  for (const argv of [
    ['--max-open-prs', '3', '--exclude-label', 'infra'],
    ['--exclude-label', 'infra', '--max-open-prs=3'],
  ]) {
    const tracker = recordingTracker(true)
    const listOpenPrs = recordingLister({ prs: [11, 12], truncated: false })
    const result = await evaluateBossBuildGate({
      config: configWith(undefined),
      tracker,
      argv,
      listOpenPrs,
    })
    assert.deepEqual(result, { hasWork: true, reason: null }, JSON.stringify(argv))
    assert.equal(listOpenPrs.calls.length, 1)
    assert.ok(listOpenPrs.calls[0] > 3, 'the read must be able to see past the limit')
    assert.deepEqual(tracker.calls[0].selection.labels, { include: [], exclude: ['infra'] })
  }
})

test('at or over the open-PR limit the gate reports no work without scanning the tracker', async () => {
  for (const prs of [
    [11, 12, 13],
    [11, 12, 13, 14],
  ]) {
    const tracker = recordingTracker(true)
    const result = await evaluateBossBuildGate({
      config: configWith(undefined),
      tracker,
      argv: ['--max-open-prs', '3'],
      listOpenPrs: recordingLister({ prs, truncated: false }),
    })
    assert.equal(result.hasWork, false)
    assert.equal(
      result.reason,
      `boss-build gate: ${prs.length} open PRs reach --max-open-prs 3 (${prs.map((n) => `#${n}`).join(', ')})`,
    )
    assert.equal(tracker.calls.length, 0)
  }
})

test('an unreadable open-PR count fails closed before the tracker scan', async () => {
  const tracker = recordingTracker(true)
  await assert.rejects(
    evaluateBossBuildGate({
      config: configWith(undefined),
      tracker,
      argv: ['--max-open-prs', '3'],
      listOpenPrs: recordingLister({ error: 'timeout' }),
    }),
    /open PRs unreadable through gh \(timeout\); --max-open-prs fails closed/,
  )
  assert.equal(tracker.calls.length, 0)
})

test('an invalid --max-open-prs is refused before gh or the tracker is touched', async () => {
  for (const argv of [
    ['--max-open-prs', '0'],
    ['--max-open-prs', 'eight'],
    ['--max-open-prs=-2'],
    ['--max-open-prs'],
    ['--max-open-prs', '2', '--max-open-prs', '3'],
  ]) {
    const tracker = recordingTracker(true)
    const listOpenPrs = recordingLister({ prs: [], truncated: false })
    await assert.rejects(
      evaluateBossBuildGate({ config: configWith(undefined), tracker, argv, listOpenPrs }),
      /--max-open-prs/,
      JSON.stringify(argv),
    )
    assert.deepEqual(listOpenPrs.calls, [], JSON.stringify(argv))
    assert.equal(tracker.calls.length, 0, JSON.stringify(argv))
  }
})
