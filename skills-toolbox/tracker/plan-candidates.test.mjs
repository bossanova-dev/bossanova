import { test } from 'node:test'
import assert from 'node:assert/strict'
import { listPlanCandidates, selectPlanCandidates } from './plan-candidates.mjs'
import { formatClaimComment } from '../linear-claim.mjs'
import { runCli } from './cli.mjs'
import { DEFAULT_CONFIG, mergeConfig } from '../skill-config.mjs'

const now = '2026-11-08T12:00:00Z'
const claim = (createdAt, scope = 'plan') => ({
  id: '1',
  body: formatClaimComment('a'.repeat(32), null, { scope }),
  createdAt,
})
const asUnits = (rows) => rows.map((row) => ({ kind: 'issue', ...row }))
const epicParent = (identifier, comments = [], type = 'unstarted', labels = []) => ({
  identifier,
  state: { type },
  labels: { nodes: labels.map((name) => ({ name })) },
  planClaimComments: comments,
})
const child = (identifier, parent, comments = []) => ({
  identifier,
  parent,
  planClaimComments: comments,
})
const select = (rows, options = { now }) =>
  selectPlanCandidates({ planClaimSelection: true, selectPlanned: async () => rows }, {}, options)
const shape = ({ units }) =>
  units.map((unit) =>
    unit.kind === 'epic'
      ? [unit.identifier, unit.children.map((row) => row.identifier)]
      : unit.identifier,
  )

test('selection groups siblings under their open parent where the best-ranked child sat', async () => {
  const epic = epicParent('APP-1')
  const result = await select([
    { identifier: 'APP-10', planClaimComments: [] },
    child('APP-11', epic),
    child('APP-12', epicParent('APP-2')),
    child('APP-13', epic),
    child('APP-14', epicParent('APP-3', [], 'duplicate')),
    child('APP-15', epicParent('APP-3', [], 'duplicate')),
    child('APP-16', epicParent('https://github.com/other/repo/issues/1', null)),
    child('APP-17', epicParent('https://github.com/other/repo/issues/1', null)),
  ])
  assert.deepEqual(shape(result), [
    'APP-10',
    ['APP-1', ['APP-11', 'APP-13']],
    'APP-12',
    'APP-14',
    'APP-15',
    'APP-16',
    'APP-17',
  ])
  assert.deepEqual(result.excluded, [])
  assert.doesNotMatch(JSON.stringify(result.units), /planClaimComments/)
})

test('a sweep never offers a needs-human parent, only its queued children as single tickets', async () => {
  const parent = epicParent('APP-1', [], 'unstarted', ['Needs Human'])
  const adapter = {
    planClaimSelection: true,
    selectPlanned: async () => [child('APP-11', parent), child('APP-12', parent)],
  }
  const result = await selectPlanCandidates(adapter, { excludeLabels: ['needs-human'] }, { now })
  assert.deepEqual(shape(result), ['APP-11', 'APP-12'])
})

test('a sweep moves past the units it was refused and stops after three', async () => {
  const epic = epicParent('APP-1')
  const adapter = {
    planClaimSelection: true,
    selectPlanned: async () => [
      child('APP-11', epic),
      child('APP-12', epic),
      ...['APP-2', 'APP-3', 'APP-4'].map((id) => ({ identifier: id, planClaimComments: [] })),
    ],
  }
  const next = async (...passed) =>
    (await listPlanCandidates(adapter, {}, () => {}, { now, passed })).map(
      (unit) => unit.identifier,
    )
  assert.deepEqual(await next('APP-1'), ['APP-2', 'APP-3', 'APP-4'])
  assert.deepEqual(await next('APP-1', 'APP-2'), ['APP-3', 'APP-4'])
  assert.deepEqual(await next('APP-1', 'APP-2', 'APP-3'), [])
})

test('a queued parent is planned through its children, down to the last one', async () => {
  const parent = { identifier: 'APP-1', planClaimComments: [] }
  const only = (comments) => child('APP-11', epicParent('APP-1'), comments)
  assert.deepEqual(shape(await select([parent, only([])])), [['APP-1', ['APP-11']]])
  const held = await select([parent, only([claim('2026-11-08T11:00:00Z')])])
  assert.deepEqual(held.units, [])
  assert.deepEqual(
    held.excluded.map(({ identifier, reason }) => [identifier, reason]),
    [
      ['APP-11', 'live-plan-claim'],
      ['APP-1', 'children-excluded'],
    ],
  )
})

test('a live claim on the parent excludes every child until it expires', async () => {
  const rows = (createdAt) =>
    ['APP-11', 'APP-12'].map((identifier) =>
      child(identifier, epicParent('APP-1', [claim(createdAt)])),
    )
  const held = await select(rows('2026-11-08T11:00:00Z'))
  assert.deepEqual(held.units, [])
  assert.deepEqual(
    held.excluded,
    ['APP-11', 'APP-12'].map((identifier) => ({
      identifier,
      reason: 'epic-claimed',
      parent: 'APP-1',
      claimCreatedAt: '2026-11-08T11:00:00Z',
    })),
  )
  assert.deepEqual(shape(await select(rows('2026-11-08T09:59:59Z'))), [
    ['APP-1', ['APP-11', 'APP-12']],
  ])
})

test('selection excludes live plan claims, retains forfeited and build claims, and strips comments', async () => {
  const rows = [
    { identifier: 'APP-1', planClaimComments: [claim('2026-11-08T11:00:00Z')] },
    { identifier: 'APP-2', planClaimComments: [claim('2026-11-08T09:00:00Z')] },
    { identifier: 'APP-3', planClaimComments: [claim('2026-11-08T11:00:00Z', 'build')] },
  ]
  const adapter = {
    planClaimSelection: true,
    selectPlanned: async (query) => {
      assert.deepEqual(query, { state: 'Unplanned', planClaims: true })
      return rows
    },
  }
  assert.deepEqual(await selectPlanCandidates(adapter, { state: 'Unplanned' }, { now }), {
    units: [
      { kind: 'issue', identifier: 'APP-2' },
      { kind: 'issue', identifier: 'APP-3' },
    ],
    excluded: [
      { identifier: 'APP-1', reason: 'live-plan-claim', claimCreatedAt: '2026-11-08T11:00:00Z' },
    ],
    claimAware: true,
  })
})

test('reference exclusions persist across sweeps and clear with the tolerance or description', async () => {
  const rows = [{ identifier: 'APP-1', description: 'See APP-2 and #3.' }]
  const adapter = {
    referenceRewrites: ['bare-reference-autolinking', 'pull-request-reference-autolinking'],
    selectPlanned: async () => rows,
  }
  const options = { tolerated: new Set(['bare-reference-autolinking']) }
  for (let sweep = 0; sweep < 2; sweep += 1) {
    const result = await selectPlanCandidates(adapter, {}, options)
    assert.deepEqual(result.units, [])
    assert.deepEqual(result.excluded, [
      {
        identifier: 'APP-1',
        reason: 'unmodelled-references',
        tokens: [{ token: '#3', transform: 'pull-request-reference-autolinking' }],
      },
    ])
  }
  assert.deepEqual(
    (
      await selectPlanCandidates(
        adapter,
        {},
        {
          tolerated: new Set(adapter.referenceRewrites),
        },
      )
    ).units,
    asUnits(rows),
  )
  assert.deepEqual((await selectPlanCandidates(adapter, {})).units, asUnits(rows))
  assert.deepEqual(
    (await selectPlanCandidates({ ...adapter, referenceRewrites: undefined }, {}, options)).units,
    asUnits(rows),
  )
  rows[0].description = 'See PR 3.'
  assert.deepEqual((await selectPlanCandidates(adapter, {}, options)).units, asUnits(rows))
})

test('selection keeps references in multiline code containing definition-like text', async () => {
  const rows = [
    {
      identifier: 'APP-1',
      description: 'Literal `\n[ref]: https://example.com\nAPP-123 #123\nAnother `',
    },
  ]
  const adapter = {
    referenceRewrites: ['bare-reference-autolinking', 'pull-request-reference-autolinking'],
    selectPlanned: async () => rows,
  }
  assert.deepEqual(await selectPlanCandidates(adapter, {}, { tolerated: new Set() }), {
    units: asUnits(rows),
    excluded: [],
    claimAware: false,
  })
})

test('selection keeps references in adjacent inline-link destinations', async () => {
  const rows = [
    {
      identifier: 'APP-1',
      description: '[first](https://example.com)[ref](APP-123)\n\n[ref]: https://example.com',
    },
  ]
  const adapter = {
    referenceRewrites: ['bare-reference-autolinking', 'pull-request-reference-autolinking'],
    selectPlanned: async () => rows,
  }
  assert.deepEqual(await selectPlanCandidates(adapter, {}, { tolerated: new Set() }), {
    units: asUnits(rows),
    excluded: [],
    claimAware: false,
  })
})

test('claims take precedence over reference exclusions and diagnostics bound token output', async () => {
  const adapter = {
    planClaimSelection: true,
    referenceRewrites: ['bare-reference-autolinking', 'pull-request-reference-autolinking'],
    selectPlanned: async () => [
      {
        identifier: 'APP-1',
        description: '#1',
        planClaimComments: [claim('2026-11-08T11:00:00Z')],
      },
      { identifier: 'APP-2', description: '#1 #2 #3 #4 #5 #6 APP-99', planClaimComments: [] },
    ],
  }
  const options = { now, tolerated: new Set() }
  const result = await selectPlanCandidates(adapter, {}, options)
  assert.deepEqual(
    result.excluded.map((entry) => entry.reason),
    ['live-plan-claim', 'unmodelled-references'],
  )
  let stderr = ''
  assert.deepEqual(
    await listPlanCandidates(
      adapter,
      {},
      (text) => {
        stderr += text
      },
      options,
    ),
    [],
  )
  assert.match(stderr, /excluded APP-1 \(live peer plan claim/)
  assert.match(stderr, /excluded APP-2.*#1, #2, #3, #4, #5/)
  assert.doesNotMatch(stderr, /#6/)
  assert.match(stderr, /bare-reference-autolinking/)
  assert.match(stderr, /pull-request-reference-autolinking/)
  assert.match(stderr, /descriptionNormalization.tolerated.*edit the description/)
})
test('selection refuses missing, malformed comments and invalid claim dates', async () => {
  for (const row of [
    {},
    { planClaimComments: null },
    { planClaimComments: [claim('invalid')] },
    { planClaimComments: [], parent: { identifier: 'APP-1' } },
  ]) {
    await assert.rejects(
      selectPlanCandidates(
        { planClaimSelection: true, selectPlanned: async () => [row] },
        {},
        { now },
      ),
    )
  }
})
test('undeclared adapters receive the original query unchanged', async () => {
  const query = { state: 'Unplanned' }
  const adapter = {
    selectPlanned: async (received) => {
      assert.equal(received, query)
      return [{ identifier: 'APP-1' }]
    },
  }
  assert.deepEqual(await selectPlanCandidates(adapter, query), {
    units: [{ kind: 'issue', identifier: 'APP-1' }],
    excluded: [],
    claimAware: false,
  })
})

test('list-unplanned applies configured reference tolerances while list-planned keeps build candidates', async () => {
  const config = mergeConfig(DEFAULT_CONFIG, {
    trackerConfig: {
      linear: {
        team: 'Demo',
        descriptionNormalization: { tolerated: [] },
        states: { unplanned: 'Unplanned', planned: 'Todo' },
        labels: { agentPlan: 'agent-plan', agentBuild: 'agent-build', needsHuman: 'needs-human' },
      },
    },
  })
  const adapter = {
    referenceRewrites: ['pull-request-reference-autolinking'],
    selectPlanned: async () => [{ identifier: 'APP-1', description: '#42' }],
  }
  for (const verb of ['list-unplanned', 'list-planned']) {
    let out = '',
      err = ''
    const code = await runCli([verb], {
      resolveAdapter: () => adapter,
      loadConfig: () => config,
      env: {},
      write: (text) => {
        out += text
      },
      errWrite: (text) => {
        err += text
      },
    })
    assert.equal(code, 0)
    assert.equal(JSON.parse(out).length, verb === 'list-unplanned' ? 0 : 1)
    if (verb === 'list-unplanned') {
      assert.match(err, /APP-1.*#42.*pull-request-reference-autolinking/)
    }
  }
})
