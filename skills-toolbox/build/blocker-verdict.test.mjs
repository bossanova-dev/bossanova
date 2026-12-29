import assert from 'node:assert/strict'
import test from 'node:test'
import {
  DEFAULT_CONFIG,
  mergeConfig,
  validateConfig,
  withTrackerDefaults,
} from '../skill-config.mjs'
import { evaluateBlockerRows, main } from './blocker-verdict.mjs'

const url = 'https://github.com/example/project/pull/12'
const blocker = (id, prs = [], type = 'started') => ({
  id,
  state: { name: 'In Review', type },
  attachments: { nodes: prs.map((url) => ({ url })) },
})

async function invoke(argv, tracker, prLookup = async () => ({ state: 'OPEN' })) {
  let output = ''
  let errors = ''
  const code = await main(argv, {
    tracker,
    prLookup,
    stdout: {
      write: (text) => {
        output += text
      },
    },
    stderr: {
      write: (text) => {
        errors += text
      },
    },
  })
  return { code, rows: output.trim() ? output.trim().split('\n').map(JSON.parse) : [], errors }
}

test('prints one verdict per requested id and shares PR lookups', async () => {
  let calls = 0
  const result = await invoke(
    ['--id', 'TASK-1', '--id', 'TASK-2'],
    {
      readBlockers: async (ids) => ids.map((id) => ({ id, blockers: [blocker('ROOT', [url])] })),
    },
    async (pr) => {
      assert.equal(pr, url)
      calls++
      return { state: 'MERGED', mergedAt: '2026-01-01T00:00:00Z' }
    },
  )
  assert.equal(result.code, 0)
  assert.equal(calls, 1)
  assert.deepEqual(
    result.rows.map(({ id, verdict }) => ({ id, verdict })),
    [
      { id: 'TASK-1', verdict: 'unblocked' },
      { id: 'TASK-2', verdict: 'unblocked' },
    ],
  )
  assert.equal(result.rows[0].blockers[0].reason, 'merged-pr')
  assert.deepEqual(result.rows[0].blockers[0].prs, [url])
})

test('summary ranks uncleared blockers by unique dependents held', async () => {
  const result = await invoke(['--id', 'TASK-1', '--id', 'TASK-2', '--summary'], {
    readBlockers: async () => [
      {
        id: 'TASK-1',
        blockers: [blocker('B'), blocker('A'), blocker('A'), blocker('DONE', [], 'completed')],
      },
      { id: 'TASK-2', blockers: [blocker('A')] },
    ],
  })
  assert.equal(result.code, 0)
  assert.deepEqual(
    result.rows[2].gating.map(({ id, dependentsHeld }) => ({ id, dependentsHeld })),
    [
      { id: 'A', dependentsHeld: 2 },
      { id: 'B', dependentsHeld: 1 },
    ],
  )
  assert.deepEqual(result.rows[2].gating[0].state, blocker('A').state)
})

test('state-cleared and attachment-free blockers make no PR calls', async () => {
  const result = await invoke(
    ['--id', 'TASK-1'],
    {
      readBlockers: async () => [
        { id: 'TASK-1', blockers: [blocker('DONE', [url], 'completed'), blocker('OPEN')] },
      ],
    },
    async () => {
      throw new Error('unexpected lookup')
    },
  )
  assert.equal(result.code, 0)
  assert.equal(result.rows[0].verdict, 'blocked')
})

test('lookup failures fail closed without failing the adapter evaluation', async () => {
  const result = await invoke(
    ['--id', 'TASK-1'],
    {
      readBlockers: async () => [{ id: 'TASK-1', blockers: [blocker('ROOT', [url])] }],
    },
    async () => {
      throw new Error('lookup unavailable')
    },
  )
  assert.equal(result.code, 0)
  assert.equal(result.rows[0].verdict, 'blocked')
  assert.equal(result.rows[0].blockers[0].reason, 'pr-unknown')
})

for (const [name, argv, tracker] of [
  ['missing capability', ['--id', 'TASK-1'], {}],
  ['unknown flag', ['--wat'], {}],
  ['missing id', ['--summary'], {}],
  ['blank id', ['--id', '  '], {}],
  [
    'read failure',
    ['--id', 'TASK-1'],
    {
      readBlockers: async () => {
        throw new Error('unavailable')
      },
    },
  ],
  ['omitted candidate', ['--id', 'TASK-1'], { readBlockers: async () => [] }],
  [
    'invalid blockers',
    ['--id', 'TASK-1'],
    { readBlockers: async () => [{ id: 'TASK-1', blockers: null }] },
  ],
]) {
  test(`exits 2 on ${name}`, async () => {
    const result = await invoke(argv, tracker)
    assert.equal(result.code, 2)
    assert.notEqual(result.errors, '')
    assert.deepEqual(result.rows, [])
  })
}

test('selection emits soft-cleared ordering from dependent Key changes', async () => {
  const result = await invoke(
    ['--id', 'TASK-1', '--mode', 'selection'],
    {
      readBlockers: async (ids, options) => {
        assert.equal(options.mode, 'selection')
        return [
          {
            id: ids[0],
            description: '## Key changes\nEdit `src/child.mjs`.',
            blockers: [blocker('ROOT', [url])],
          },
        ]
      },
    },
    async () => ({ state: 'OPEN', isDraft: false, green: true, files: ['src/root.mjs'] }),
  )
  assert.equal(result.code, 0, result.errors)
  assert.equal(result.rows[0].verdict, 'unblocked')
  assert.deepEqual(result.rows[0].softCleared, [{ id: 'ROOT', pr: url }])
})
test('selection without a readable dependent plan remains blocked', async () => {
  const result = await invoke(
    ['--id', 'TASK-1', '--mode', 'selection'],
    {
      readBlockers: async () => [{ id: 'TASK-1', blockers: [blocker('ROOT', [url])] }],
    },
    async () => ({ state: 'OPEN', isDraft: false, green: true, files: ['src/root.mjs'] }),
  )
  assert.equal(result.code, 0, result.errors)
  assert.equal(result.rows[0].verdict, 'blocked')
  assert.deepEqual(result.rows[0].softCleared, [])
})

test('selection preserves top-level directories alongside individual files', async () => {
  for (const directory of ['scripts', './scripts', 'scripts/']) {
    const result = await invoke(
      ['--id', 'TASK-1', '--mode', 'selection'],
      {
        readBlockers: async () => [
          {
            id: 'TASK-1',
            description: `## Key changes\nEdit \`${directory}\` and \`README.md\`.`,
            blockers: [blocker('ROOT', [url])],
          },
        ],
      },
      async () => ({ state: 'OPEN', isDraft: false, green: true, files: ['scripts/foo.mjs'] }),
    )
    assert.equal(result.code, 0, result.errors)
    assert.equal(result.rows[0].verdict, 'blocked', directory)
    assert.deepEqual(result.rows[0].softCleared, [], directory)
  }
})

function injectedConfig(inReview = 'In Review') {
  const config = withTrackerDefaults(
    mergeConfig(DEFAULT_CONFIG, {
      adapters: { ...DEFAULT_CONFIG.adapters, tracker: 'demo' },
      trackerConfig: {
        demo: {
          mcpServer: 'demo-tracker',
          team: 'Demo',
          states: { inReview },
        },
      },
    }),
  )
  validateConfig(config, 'test')
  return config
}

test('evaluateBlockerRows matches CLI row with an injected config and honors custom review state', async () => {
  const tracker = {
    readBlockers: async (ids, options) => {
      assert.equal(options.mode, 'selection')
      return [
        {
          id: ids[0],
          description: '## Key changes\nEdit `src/child.mjs`.',
          blockers: [blocker('ROOT', [url])],
        },
      ]
    },
  }
  const prLookup = async () => ({
    state: 'OPEN',
    isDraft: false,
    green: true,
    files: ['src/root.mjs'],
  })

  const cli = await invoke(['--id', 'TASK-1', '--mode', 'selection'], tracker, prLookup)
  assert.equal(cli.code, 0, cli.errors)

  const direct = await evaluateBlockerRows({
    ids: ['TASK-1'],
    mode: 'selection',
    tracker,
    prLookup,
    config: injectedConfig('In Review'),
  })
  assert.deepEqual(direct.rows, cli.rows)
  assert.deepEqual(direct.dependentPathCounts, { 'TASK-1': 1 })

  const customStateTracker = {
    readBlockers: async () => [
      {
        id: 'TASK-1',
        description: '## Key changes\nEdit `src/child.mjs`.',
        blockers: [
          {
            id: 'ROOT',
            state: { name: 'Code Review', type: 'started' },
            attachments: { nodes: [{ url }] },
          },
        ],
      },
    ],
  }
  const custom = await evaluateBlockerRows({
    ids: ['TASK-1'],
    mode: 'selection',
    tracker: customStateTracker,
    prLookup,
    config: injectedConfig('Code Review'),
  })
  assert.equal(custom.rows[0].verdict, 'unblocked')
  assert.deepEqual(custom.rows[0].softCleared, [{ id: 'ROOT', pr: url }])
})

test('evaluateBlockerRows reports dependentPathCounts only in selection mode', async () => {
  const tracker = {
    readBlockers: async () => [
      {
        id: 'TASK-1',
        description: '## Key changes\nEdit `src/a.mjs` and `src/b.mjs`.',
        blockers: [blocker('ROOT', [url])],
      },
      {
        id: 'TASK-2',
        description: '## Summary\nNo key changes section here.',
        blockers: [blocker('ROOT', [url])],
      },
      {
        id: 'TASK-3',
        blockers: [blocker('ROOT', [url])],
      },
    ],
  }
  const prLookup = async () => ({
    state: 'OPEN',
    isDraft: false,
    green: true,
    files: ['src/root.mjs'],
  })
  const config = injectedConfig()

  const selection = await evaluateBlockerRows({
    ids: ['TASK-1', 'TASK-2', 'TASK-3'],
    mode: 'selection',
    tracker,
    prLookup,
    config,
  })
  assert.deepEqual(selection.dependentPathCounts, {
    'TASK-1': 2,
    'TASK-2': 0,
    'TASK-3': 0,
  })
  assert.equal(selection.rows[0].verdict, 'unblocked')
  assert.equal(selection.rows[1].verdict, 'blocked')
  assert.equal(selection.rows[2].verdict, 'blocked')

  const strict = await evaluateBlockerRows({
    ids: ['TASK-1'],
    mode: 'strict',
    tracker: {
      readBlockers: async () => [
        {
          id: 'TASK-1',
          description: '## Key changes\nEdit `src/a.mjs`.',
          blockers: [blocker('ROOT', [url])],
        },
      ],
    },
    prLookup,
    config,
  })
  assert.deepEqual(strict.dependentPathCounts, {})
  assert.equal(strict.rows[0].verdict, 'blocked')
})

for (const [name, tracker, pattern] of [
  ['missing readBlockers', {}, /tracker does not support readBlockers/],
  ['non-array result', { readBlockers: async () => null }, /readBlockers did not return an array/],
  [
    'omitted candidate',
    { readBlockers: async () => [] },
    /readBlockers did not return blockers for TASK-1/,
  ],
  [
    'missing blockers for id',
    { readBlockers: async () => [{ id: 'TASK-1', blockers: null }] },
    /readBlockers did not return blockers for TASK-1/,
  ],
]) {
  test(`evaluateBlockerRows throws on ${name}`, async () => {
    await assert.rejects(
      evaluateBlockerRows({
        ids: ['TASK-1'],
        mode: 'selection',
        tracker,
        prLookup: async () => ({ state: 'OPEN' }),
        config: injectedConfig(),
      }),
      pattern,
    )
  })
}

test('--stack starts on the open pull request the ticket needs, not beside it @boss-skills.AC559303', async () => {
  const open = {
    state: 'OPEN',
    isDraft: false,
    green: true,
    files: ['src/other.mjs'],
    headRefName: 'root',
    baseRefName: 'main',
  }
  const tracker = {
    readBlockers: async () => [
      { id: 'TASK-1', description: '', blockers: [blocker('ROOT', [url])] },
    ],
  }
  const run = async (repo) => {
    let output = ''
    await main(['--id', 'TASK-1', '--mode', 'selection', '--stack'], {
      tracker,
      prLookup: async () => open,
      stdout: { write: (text) => (output += text) },
      stack: { repo, prByHead: () => null },
    })
    return JSON.parse(output)
  }
  const row = await run('example/project')
  assert.equal(row.verdict, 'unblocked')
  assert.deepEqual(row.stackOn, { id: 'ROOT', pr: url, number: 12, also: [] })
  assert.deepEqual(row.softCleared, [])
  assert.equal((await run('example/other')).verdict, 'blocked')
})
