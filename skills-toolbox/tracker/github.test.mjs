import { main as planClaim } from '../plan/plan-claim.mjs'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { join } from 'node:path'
import { declaredOperationArgKeys } from './adapter.mjs'
import { createLinearAdapter } from './linear.mjs'
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createGithubAdapter } from './github.mjs'
import { runCli } from './cli.mjs'
import { readFileSync, rmSync } from 'node:fs'
import { assertConforms, operationTransport } from './adapter-core.mjs'
const config = { trackerConfig: { github: { repository: 'acme/tasks' } } }
const raw = (number, labels = ['boss:todo']) => ({
  number,
  title: `Issue ${number}`,
  state: 'OPEN',
  stateReason: null,
  labels: labels.map((name) => ({ name })),
  assignees: [],
  author: { login: 'alice' },
  body: 'text',
  createdAt: '2026-01-01',
  url: `https://github.com/acme/tasks/issues/${number}`,
})
// The rank-facts GraphQL answer: every aliased candidate, with `facts[number]` when given.
const rankFactsAnswer = (args, facts = {}) => {
  const query = args[args.indexOf('-f') + 1]
  const numbers = [...query.matchAll(/i(\d+): issue\(number: \d+\)/g)].map((match) => match[1])
  return {
    data: {
      repository: Object.fromEntries(
        numbers.map((number) => [
          `i${number}`,
          facts[number] ?? { milestone: null, parent: null, blocking: { nodes: [] } },
        ]),
      ),
    },
  }
}
const isGraphql = (args) => args[0] === 'api' && args[1] === 'graphql'
function harness(rows = [], facts = {}, viewerLogin = 'alice') {
  const calls = []
  const spawn = (cmd, args, options) => {
    calls.push({ cmd, args, options })
    let output
    if (args[0] === 'label')
      output = ['boss:todo', 'agent-build', 'needs-human', 'other', 'boss:priority-1'].map(
        (name) => ({ name }),
      )
    else if (args[0] === 'issue' && args[1] === 'list') output = rows
    else if (args[0] === 'api' && args[1] === 'user') output = { login: viewerLogin }
    else if (isGraphql(args)) output = rankFactsAnswer(args, facts)
    else throw new Error(`unexpected ${args.join(' ')}`)
    return { status: 0, stdout: JSON.stringify(output) }
  }
  return { adapter: createGithubAdapter({ config, spawn }), calls }
}
test('conforming command adapter normalizes role conflicts and closed reasons', () => {
  const { adapter } = harness()
  assertConforms(adapter)
  assert.equal(typeof adapter.applyIssueCreate, 'function')
  assert.ok(adapter.operationMap.listChildren)
  assert.equal(adapter.operationMap.appendRelatedTo, undefined)
  for (const operation of Object.values(adapter.operationMap))
    assert.equal(operationTransport(operation), 'command')
  assert.equal(adapter.normalizeTicket(raw(1)).stateName, 'boss:todo')
  assert.equal(adapter.normalizeTicket(raw(1, [])).stateName, null)
  assert.deepEqual(adapter.normalizeTicket(raw(1, ['boss:todo', 'boss:in-review'])).stateConflict, [
    'boss:todo',
    'boss:in-review',
  ])
  for (const [reason, role] of [
    ['COMPLETED', 'closed:completed'],
    ['NOT_PLANNED', 'closed:not-planned'],
    ['DUPLICATE', 'closed:duplicate'],
    [null, 'closed:completed'],
  ])
    assert.equal(
      adapter.normalizeTicket({ ...raw(1), state: 'CLOSED', stateReason: reason }).stateName,
      role,
    )
  assert.equal(
    adapter.normalizeTicket({ ...raw(1), assignees: [{ login: 'a' }, { login: 'b' }] }).assigneeId,
    undefined,
  )
})
test('selection sends AND labels and applies disjunction, exclusions, identity and ranking', async () => {
  const { adapter, calls } = harness([
    raw(1, ['boss:todo', 'agent-build', 'needs-human']),
    raw(2, ['boss:todo', 'agent-build', 'other']),
    raw(3, ['boss:todo', 'agent-build', 'other', 'boss:priority-1']),
    raw(4, ['boss:todo', 'boss:in-review', 'agent-build', 'other']),
  ])
  const query = {
    state: 'boss:todo',
    requireLabels: ['agent-build'],
    excludeLabels: ['needs-human'],
    selection: {
      labels: { include: ['OTHER', 'missing-optional'].slice(0, 1), exclude: [] },
      assignees: { include: [], exclude: [] },
      creators: { include: ['me'], exclude: [] },
      projects: { include: [], exclude: [] },
    },
  }
  assert.deepEqual(
    (await adapter.selectPlanned(query)).map((row) => row.id),
    ['GH-3', 'GH-2'],
  )
  assert.equal(await adapter.hasWork(query), true)
  const request = calls.find((call) => call.args[0] === 'issue').args
  assert.deepEqual(
    request.filter((_, i) => request[i - 1] === '--label'),
    ['boss:todo', 'agent-build'],
  )
  for (const extra of [{ unknown: 1 }, { label: 'x' }])
    await assert.rejects(adapter.selectPlanned({ ...query, ...extra }), /unsupported/)
  for (const selection of [
    { creators: { include: ['a@example.com'] } },
    { projects: { include: ['x'] } },
    { labels: { include: ['missing'] } },
  ])
    await assert.rejects(adapter.selectPlanned({ ...query, selection }), /selector|supported|label/)
  assert.equal(await harness([]).adapter.hasWork(query), false)
  await assert.rejects(
    harness(Array.from({ length: 1000 }, () => raw(1))).adapter.selectPlanned(query),
    /incomplete/,
  )
})

test('GitHub candidates rank by epic chain, milestone deadline and the work they block', async () => {
  const issue = (number, labels, more = {}) => ({
    number,
    url: `https://github.com/acme/tasks/issues/${number}`,
    state: 'OPEN',
    repository: { nameWithOwner: 'acme/tasks' },
    labels: { nodes: labels.map((name) => ({ name })) },
    milestone: null,
    ...more,
  })
  const { adapter, calls } = harness(
    [
      raw(1, ['boss:todo', 'boss:priority-2']),
      raw(2, ['boss:todo', 'boss:priority-4']),
      raw(3, ['boss:todo', 'boss:priority-4']),
      raw(4, ['boss:todo', 'boss:priority-2']),
    ],
    {
      2: {
        milestone: null,
        parent: issue(9, ['epic'], { parent: issue(8, ['boss:priority-1']) }),
        blocking: { nodes: [] },
      },
      3: { milestone: null, parent: null, blocking: { nodes: [issue(7, ['boss:priority-1'])] } },
      4: { milestone: { dueOn: '2026-11-20T00:00:00Z' }, parent: null, blocking: { nodes: [] } },
    },
  )
  const ranked = await adapter.selectPlanned({ state: 'boss:todo', requireLabels: [] })
  assert.deepEqual(
    ranked.map((row) => [row.id, row.rank.tier, row.rank.tierFrom, row.rank.deadline]),
    [
      ['GH-3', 1, 'blocks GH-7', null],
      ['GH-2', 1, 'epic GH-8', null],
      ['GH-4', 2, 'own', '2026-11-20'],
      ['GH-1', 2, 'own', null],
    ],
  )
  assert.equal(calls.filter((call) => isGraphql(call.args)).length, 1, 'one batched facts read')
  assert.equal(await adapter.hasWork({ state: 'boss:todo', requireLabels: [] }), true)
  assert.equal(
    calls.filter((call) => isGraphql(call.args)).length,
    1,
    'the cron gate reads no rank facts',
  )
})

test('an unreadable rank-facts answer stops selection instead of ranking without facts', async () => {
  const adapter = createGithubAdapter({
    config,
    spawn: (_cmd, args) => ({
      status: 0,
      stdout: JSON.stringify(
        args[0] === 'label' ? [{ name: 'boss:todo' }] : isGraphql(args) ? { data: {} } : [raw(1)],
      ),
    }),
  })
  await assert.rejects(
    adapter.selectPlanned({ state: 'boss:todo', requireLabels: [] }),
    /rank facts unreadable/,
  )
})

test('logical operation argument names match the reference adapter', () => {
  const { adapter } = harness()
  const linear = createLinearAdapter({ apiKey: 'unused' })
  for (const candidate of [adapter, linear]) {
    for (const [name, operation] of Object.entries(candidate.operationMap)) {
      const keys = declaredOperationArgKeys(operation)
      if (name === 'preflight') {
        assert.equal(keys.size, 0)
        continue
      }
      assert.ok(keys.size > 0, `${name} must declare argument keys`)
      for (const key of keys) assert.ok(!key.includes('?'), `${name}: ${key}`)
    }
  }
  assert.deepEqual(
    declaredOperationArgKeys(adapter.operationMap.readPlanAttachment),
    new Set(['id', 'outFile']),
  )
  assert.deepEqual(
    declaredOperationArgKeys(linear.operationMap.readPlanAttachment),
    new Set(['id', 'outFile']),
  )
  assert.deepEqual(
    declaredOperationArgKeys(adapter.operationMap.readComments),
    new Set(['issueId']),
  )
  assert.deepEqual(declaredOperationArgKeys(adapter.operationMap.readLabels), new Set(['id']))
  for (const op of [
    'moveState',
    'readComments',
    'writeComment',
    'updateComment',
    'deleteComment',
    'readLabels',
    'setPriorityEstimate',
    'appendDependency',
  ])
    assert.deepEqual(
      declaredOperationArgKeys(adapter.operationMap[op]),
      declaredOperationArgKeys(linear.operationMap[op]),
    )
})

test('configured repository pins every transport host despite inherited GH_HOST', async () => {
  for (const [repository, host] of [
    ['acme/tasks', 'github.com'],
    ['git.example/acme/tasks', 'git.example'],
  ]) {
    const calls = []
    const adapter = createGithubAdapter({
      config: { trackerConfig: { github: { repository } } },
      env: { GH_HOST: 'other.example' },
      spawn: (_command, args, options) => {
        const flag = args[0] === 'api' ? '--hostname' : '--repo'
        const target = args[args.indexOf(flag) + 1]
        const effectiveHost =
          flag === '--hostname'
            ? target
            : target.split('/').length === 3
              ? target.split('/')[0]
              : options.env.GH_HOST
        assert.equal(effectiveHost, host)
        calls.push(args[0])
        const output = isGraphql(args)
          ? rankFactsAnswer(args)
          : args[0] === 'api'
            ? { login: 'alice' }
            : args[0] === 'label'
              ? [{ name: 'boss:todo' }, { name: 'needs-human' }]
              : [raw(1)]
        return { status: 0, stdout: JSON.stringify(output) }
      },
    })
    assert.equal(
      (
        await adapter.selectPlanned({
          state: 'boss:todo',
          selection: { creators: { include: ['me'] } },
        })
      )[0].id,
      'GH-1',
    )
    assert.deepEqual(calls, ['label', 'api', 'issue', 'api'])
  }
})

test('GitHub claims conform and format identically to Linear in both scopes', () => {
  const { adapter } = harness()
  const linear = createLinearAdapter({ apiKey: 'unused' })
  assertConforms(adapter)
  assert.deepEqual(adapter.claimScopes, ['build', 'plan'])
  assert.equal(operationTransport(adapter.operationMap.deleteComment), 'command')
  for (const scope of ['build', 'plan'])
    for (const session of [null, 'session-123'])
      assert.equal(
        adapter.formatClaimComment('a'.repeat(32), session, { scope }),
        linear.formatClaimComment('a'.repeat(32), session, { scope }),
      )
})

test('forged claim comments from untrusted authors never win GitHub claim arbitration', () => {
  const { adapter } = harness([], {}, 'runner')
  for (const scope of ['build', 'plan']) {
    const tokens = ['a'.repeat(32), 'b'.repeat(32)]
    const comments = tokens.map((token, index) => ({
      id: index + 1,
      createdAt: new Date().toISOString(),
      body: adapter.formatClaimComment(token, null, { scope }),
      author: index === 0 ? 'outsider' : 'runner',
      authorAssociation: 'NONE',
    }))
    for (const association of ['NONE', 'CONTRIBUTOR', 'FIRST_TIME_CONTRIBUTOR', undefined]) {
      comments[0].authorAssociation = association
      for (const input of [comments, { comments }])
        assert.equal(adapter.resolveClaim(input, tokens[1], { scope }), true)
    }
    for (const association of ['OWNER', 'MEMBER', 'COLLABORATOR']) {
      comments[0].authorAssociation = association
      assert.equal(adapter.resolveClaim(comments, tokens[1], { scope }), false)
    }
    assert.equal(
      adapter.resolveClaim([{ id: 1, body: comments[0].body }], tokens[0], { scope }),
      null,
    )
  }
})

test("a claim from the runner's own login counts even without a trusted association", async () => {
  const { adapter, calls } = harness([], {}, 'Runner')
  for (const scope of ['build', 'plan']) {
    const tokens = ['a'.repeat(32), 'b'.repeat(32)]
    const comments = tokens.map((token, index) => ({
      id: index + 1,
      createdAt: new Date().toISOString(),
      body: adapter.formatClaimComment(token, null, { scope }),
      author: index === 0 ? 'RUNNER' : 'runner',
      authorAssociation: index === 0 ? 'CONTRIBUTOR' : 'NONE',
    }))
    assert.equal(adapter.resolveClaim(comments, tokens[0], { scope }), true)
    assert.equal(adapter.resolveClaim(comments, tokens[1], { scope }), false)
  }
  await adapter.resolveSelection({ selection: { creators: { include: ['me'] } } })
  assert.equal(calls.filter(({ args }) => args[0] === 'api' && args[1] === 'user').length, 1)
})

test('concurrent GitHub leases agree on the first comment and the loser releases its claim', async (t) => {
  const dir = tempDir('github-claim-')
  t.after(() => rmSync(dir, { recursive: true, force: true, maxRetries: 3 }))
  for (const scope of ['build', 'plan']) {
    const createdAt = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z')
    let nextId = 99
    let store = []
    const adapter = createGithubAdapter({
      config,
      spawn: (command, args, options) => {
        assert.equal(command, 'gh')
        assert.equal(options.shell, false)
        const method = args[args.indexOf('--method') + 1]
        let result
        if (args[0] === 'api' && args[1] === 'user') result = { login: 'runner' }
        else if (method === 'POST') {
          const { body } = JSON.parse(readFileSync(args[args.indexOf('--input') + 1], 'utf8'))
          const comment = {
            id: nextId++,
            body,
            created_at: createdAt,
            user: { login: 'runner' },
            author_association: 'NONE',
          }
          store.push(comment)
          result = comment
        } else if (args.includes('DELETE')) {
          store = store.filter((comment) => String(comment.id) !== args[1].split('/').at(-1))
          return { status: 0, stdout: '' }
        } else result = [store]
        return { status: 0, stdout: JSON.stringify(result) }
      },
    })
    const cli = (args, write = () => {}) =>
      runCli(args, { resolveAdapter: () => adapter, write, errWrite: () => {} })
    const tokens = ['b'.repeat(32), 'a'.repeat(32)]
    const receipts = tokens.map((_, index) =>
      join(dir, `.linear-plans/run-peer-${index}/GH-42.claim-receipt.json`),
    )
    const plan = (args, write = () => {}) =>
      planClaim(args, { resolveAdapter: () => adapter, write, errWrite: () => {} })
    if (scope === 'plan') {
      for (const [index, receipt] of receipts.entries()) {
        assert.equal(plan(['start', '--receipt', receipt, '--issue', 'GH-42']), 0)
        tokens[index] = JSON.parse(readFileSync(receipt, 'utf8')).token
      }
    }
    const ids = []
    for (const [index, token] of tokens.entries()) {
      let body = ''
      assert.equal(
        scope === 'plan'
          ? plan(['comment', '--receipt', receipts[index]], (text) => {
              body += text
            })
          : cli(['claim-comment', '--scope', scope, '--token', token], (text) => {
              body += text
            }),
        0,
      )
      ids.push(
        (await adapter.runOperation('write-comment', { issueId: 'GH-42', body: body.trim() })).id,
      )
    }
    const comments = await adapter.runOperation('read-comments', { issueId: 'GH-42' })
    assert.equal(comments[0].createdAt, comments[1].createdAt)
    for (const evidence of [comments, { comments }]) {
      for (const [index, status] of [
        [0, 0],
        [1, 3],
      ]) {
        assert.equal(
          scope === 'plan'
            ? plan([
                'verdict',
                '--receipt',
                receipts[index],
                '--comments',
                JSON.stringify(evidence),
              ])
            : cli([
                'claim-verdict',
                '--scope',
                scope,
                '--me',
                tokens[index],
                '--comments',
                JSON.stringify(evidence),
              ]),
          status,
        )
      }
    }
    const op = adapter.operationMap.deleteComment
    assert.deepEqual(await adapter.runOperation(op.command.verb, { id: ids[1] }), {
      id: ids[1],
      deleted: true,
    })
    assert.deepEqual(
      store.map((comment) => String(comment.id)),
      [ids[0]],
    )
    for (const id of [undefined, '', 'bad', '0']) {
      const malformed = [{ ...comments[0], id }]
      assert.equal(
        cli([
          'claim-verdict',
          '--scope',
          scope,
          '--me',
          tokens[0],
          '--comments',
          JSON.stringify(malformed),
        ]),
        2,
      )
    }
  }
})

test('selection accepts only the configured repository as team', async () => {
  for (const repository of ['acme/tasks', 'github.com/acme/tasks', 'git.example/acme/tasks']) {
    const adapter = createGithubAdapter({
      config: { trackerConfig: { github: { repository } } },
      spawn: (_cmd, args) => ({
        status: 0,
        stdout: JSON.stringify(
          args[0] === 'label'
            ? [{ name: 'boss:todo' }]
            : isGraphql(args)
              ? rankFactsAnswer(args)
              : [raw(1)],
        ),
      }),
    })
    const query = { state: 'boss:todo', selection: {}, excludeLabels: ['absent'] }
    const baseline = await adapter.selectPlanned(query)
    const spellings = repository.startsWith('git.example')
      ? [repository.toUpperCase()]
      : ['ACME/TASKS', 'GITHUB.COM/ACME/TASKS']
    for (const team of spellings)
      assert.deepEqual(await adapter.selectPlanned({ ...query, team }), baseline)
    for (const team of ['elsewhere/tasks', 'git.other/acme/tasks', ''])
      await assert.rejects(
        adapter.selectPlanned({ ...query, team }),
        /--team .* does not name the configured repository/,
      )
  }
})

test('planClaims reads paginated comments only for surviving candidates', async () => {
  const calls = []
  const spawn = (cmd, args) => {
    calls.push(args)
    let output
    if (args[0] === 'label') output = [{ name: 'boss:todo' }]
    else if (args[0] === 'issue') output = [raw(1), raw(2)]
    else if (isGraphql(args)) output = rankFactsAnswer(args)
    else if (args[1] === 'user') output = { login: 'runner' }
    else if (args[1] === 'repos/acme/tasks/issues/1/comments')
      output = [
        [
          { id: 1, body: 'ordinary', created_at: '2026-11-08' },
          {
            id: 2,
            body: `bs-plan-claim:${'a'.repeat(32)}`,
            created_at: '2026-11-08',
            author_association: 'MEMBER',
            user: { login: 'peer' },
          },
          {
            id: 3,
            body: `bs-plan-claim:${'b'.repeat(32)}`,
            created_at: '2026-11-08',
            author_association: 'NONE',
            user: { login: 'outsider' },
          },
        ],
        [
          {
            id: 4,
            body: `bs-plan-claim:${'c'.repeat(32)}`,
            created_at: '2026-11-08',
            author_association: 'NONE',
            user: { login: 'RUNNER' },
          },
        ],
      ]
    else throw new Error(`unexpected ${args.join(' ')}`)
    return { status: 0, stdout: JSON.stringify(output) }
  }
  const adapter = createGithubAdapter({ config, spawn })
  const rows = await adapter.selectPlanned({ state: 'boss:todo', limit: 1, planClaims: true })
  assert.equal(adapter.planClaimSelection, true)
  assert.equal(rows.length, 1)
  assert.deepEqual(rows[0].planClaimComments, [
    {
      id: 2,
      body: `bs-plan-claim:${'a'.repeat(32)}`,
      createdAt: '2026-11-08',
      authorAssociation: 'MEMBER',
      author: 'peer',
    },
    {
      id: 4,
      body: `bs-plan-claim:${'c'.repeat(32)}`,
      createdAt: '2026-11-08',
      authorAssociation: 'NONE',
      author: 'RUNNER',
    },
  ])
  assert.ok(calls.some((args) => args.includes('--paginate') && args.includes('--slurp')))
  await assert.rejects(
    adapter.selectPlanned({ state: 'boss:todo', unknown: true }),
    /unsupported query key/,
  )
})

test('planClaims reads each local parent once and marks a foreign parent unclaimable', async () => {
  const parent = (number, repository) => ({
    number,
    url: `https://github.com/${repository}/issues/${number}`,
    state: 'OPEN',
    repository: { nameWithOwner: repository },
    labels: { nodes: [{ name: 'needs-human' }] },
  })
  const facts = Object.fromEntries(
    [parent(9, 'acme/tasks'), parent(9, 'acme/tasks'), parent(4, 'acme/other')].map((row, i) => [
      i + 1,
      { milestone: null, parent: row, blocking: { nodes: [] } },
    ]),
  )
  const claim = {
    id: 7,
    body: `bs-plan-claim:${'a'.repeat(32)}`,
    created_at: '2026-11-08',
    author_association: 'MEMBER',
    user: { login: 'peer' },
  }
  let parentReads = 0
  const spawn = (cmd, args) => {
    let output
    if (args[0] === 'label') output = [{ name: 'boss:todo' }]
    else if (args[0] === 'issue') output = [raw(1), raw(2), raw(3)]
    else if (isGraphql(args)) output = rankFactsAnswer(args, facts)
    else if (args[1] === 'user') output = { login: 'runner' }
    else if (args[1] === 'repos/acme/tasks/issues/9/comments') {
      parentReads += 1
      output = [[claim]]
    } else output = [[]]
    return { status: 0, stdout: JSON.stringify(output) }
  }
  const adapter = createGithubAdapter({ config, spawn })
  const rows = await adapter.selectPlanned({ state: 'boss:todo', planClaims: true })
  assert.equal(parentReads, 1)
  assert.deepEqual(
    rows.map((row) => row.parent.planClaimComments?.map(({ id }) => id) ?? null),
    [[7], [7], null],
  )
  assert.deepEqual(rows[0].parent.labels, { nodes: [{ name: 'needs-human' }] })
  const read = await adapter.readClaimComments('GH-9')
  assert.equal(read.identifier, 'GH-9')
  assert.deepEqual(
    read.comments.map(({ id, author }) => [id, author]),
    [['7', 'peer']],
  )
})

test('readIssueState reads one issue and reports its workflow state like Linear', async () => {
  const views = {
    7: raw(7, ['boss:in-progress']),
    8: { ...raw(8), state: 'CLOSED', stateReason: 'COMPLETED' },
    9: { ...raw(9), state: 'CLOSED', stateReason: 'NOT_PLANNED' },
    10: raw(10, []),
  }
  const adapter = createGithubAdapter({
    config,
    spawn: (_cmd, args) => {
      if (args[0] !== 'issue' || args[1] !== 'view') throw new Error(`unexpected ${args.join(' ')}`)
      return { status: 0, stdout: JSON.stringify(views[args[2]]) }
    },
  })
  assert.deepEqual(await adapter.readIssueState('GH-7'), {
    id: 'GH-7',
    identifier: 'GH-7',
    state: { name: 'boss:in-progress', type: 'started' },
  })
  assert.deepEqual((await adapter.readIssueState('#8')).state, {
    name: 'closed:completed',
    type: 'completed',
  })
  assert.deepEqual((await adapter.readIssueState('GH-9')).state, {
    name: 'closed:not-planned',
    type: 'canceled',
  })
  await assert.rejects(adapter.readIssueState('GH-10'), /no single workflow state/)
})
