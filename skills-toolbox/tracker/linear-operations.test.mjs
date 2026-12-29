import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import '../../scripts/test-infra/undeclared-api-url.mjs'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { runLinearOperation } from './linear-operations.mjs'
import { TRACKER_INDETERMINATE_MARKER } from './outcome.mjs'

const env = { LINEAR_API_KEY: 'k' }

/** Answer each GraphQL request from `answers`, keyed by the operation name in its query. */
function linear(answers) {
  const calls = []
  const fetchImpl = async (url, { headers, body } = {}) => {
    if (!body) {
      calls.push({ name: 'download', url, headers })
      return answers.download()
    }
    const { query, variables } = JSON.parse(body)
    const name = query.match(/^\s*(?:query|mutation)\s+(\w+)/)?.[1]
    calls.push({ name, variables })
    if (!answers[name]) throw new Error(`unexpected request ${name}`)
    return { ok: true, status: 200, json: async () => ({ data: answers[name](variables) }) }
  }
  return { calls, deps: { env, fetchImpl } }
}

const issue = {
  id: 'uuid-1',
  team: { id: 'team-1', states: { nodes: [{ id: 'state-planned', name: 'Planned' }] } },
  labels: {
    nodes: [
      { id: 'label-old', name: 'old' },
      { id: 'label-kept', name: 'kept' },
    ],
  },
}
test('update-issue sends the whole desired label set, keeping ids the issue already carries', async () => {
  const { calls, deps } = linear({
    ApplyIssueWritesRead: () => ({ issue }),
    ApplyIssueWritesLabels: () => ({
      issueLabels: {
        nodes: [
          { id: 'label-other-team', name: 'new', team: { id: 'team-2' } },
          { id: 'label-new', name: 'new', team: null },
        ],
      },
    }),
    UpdateIssue: () => ({ issueUpdate: { success: true, issue: { identifier: 'APP-1' } } }),
  })
  await runLinearOperation(
    'update-issue',
    { id: 'APP-1', state: 'Planned', labels: ['kept', 'new'] },
    deps,
  )
  assert.deepEqual(calls.at(-1).variables, {
    id: 'APP-1',
    input: { stateId: 'state-planned', labelIds: ['label-kept', 'label-new'] },
  })
})

test('create-issue sends an epic child its parent, priority and estimate', async () => {
  const created = { id: 'uuid-2', identifier: 'APP-2', url: 'u' }
  const { calls, deps } = linear({
    CreateTeam: () => ({
      teams: { nodes: [{ id: 'team-1', states: { nodes: [{ id: 's-1', name: 'Unplanned' }] } }] },
    }),
    IssueCreate: () => ({ issueCreate: { success: true, issue: created } }),
  })
  const child = { title: 'Child', description: 'Body', parentId: 'APP-1', priority: 2, estimate: 3 }
  await runLinearOperation('create-issue', { ...child, team: 'Acme', state: 'Unplanned' }, deps)
  assert.deepEqual(calls.at(-1).variables, {
    input: { ...child, teamId: 'team-1', stateId: 's-1', labelIds: [] },
  })
})

test('update-issue writes nothing when a state, a label or an argument is unknown', async () => {
  for (const args of [{ state: 'Nope' }, { labels: ['absent'] }, { removeLabels: ['old'] }]) {
    const { calls, deps } = linear({
      ApplyIssueWritesRead: () => ({ issue }),
      ApplyIssueWritesLabels: () => ({ issueLabels: { nodes: [] } }),
    })
    await assert.rejects(runLinearOperation('update-issue', { id: 'APP-1', ...args }, deps))
    assert.equal(
      calls.some((call) => call.name === 'UpdateIssue'),
      false,
    )
  }
})

test('update-issue refuses to blank a description', async () => {
  for (const description of ['', ' \n', null]) {
    const { calls, deps } = linear({})
    await assert.rejects(
      runLinearOperation('update-issue', { id: 'APP-1', description }, deps),
      /refusing to blank/,
    )
    assert.equal(calls.length, 0)
  }
})

test('append-related reports a rejection after a landed relation as possibly applied', async () => {
  const none = { nodes: [], pageInfo: { hasNextPage: false } }
  let attempts = 0
  const { deps } = linear({
    IssueSnapshot: () => ({
      issue: {
        ...{ id: 'uuid-1', identifier: 'APP-1', title: 't', description: '', url: 'u' },
        ...{ priority: 0, estimate: null, createdAt: 'c', updatedAt: 'c', archivedAt: null },
        ...{ state: { name: 'Todo', type: 'unstarted' }, team: { name: 'Acme' }, parent: null },
        ...{ assignee: null, creator: null, project: null },
        ...{ labels: none, relations: none, inverseRelations: none, attachments: none },
      },
    }),
    RelateIssue: () => ({ issueRelationCreate: { success: ++attempts === 1 } }),
  })
  await assert.rejects(
    runLinearOperation('append-related', { id: 'APP-1', relatedTo: ['APP-2', 'APP-3'] }, deps),
    (error) => error.message.includes(TRACKER_INDETERMINATE_MARKER),
  )
  assert.equal(attempts, 2)
})

test('a write whose answer never arrived is marked as possibly applied', async () => {
  const { deps } = linear({
    CreateComment: () => {
      throw new Error('socket hang up')
    },
  })
  await assert.rejects(
    runLinearOperation('write-comment', { issueId: 'APP-1', body: 'hello' }, deps),
    (error) => error.message.includes(TRACKER_INDETERMINATE_MARKER),
  )
})

test('read-attachment writes the stored bytes and sends the key only to Linear uploads', async (t) => {
  const outFile = path.join(tempDir('linear-operations-', t), 'plan.md')
  const stored = Buffer.from('# Plan\n\nemoji ✅ and a trailing line\n')
  const at = (url) =>
    linear({
      PlanAttachment: () => ({ attachment: { id: 'att-1', title: 'Plan', url } }),
      download: () => new Response(stored),
    })
  const upload = at('https://uploads.linear.app/a/b')
  const result = await runLinearOperation('read-attachment', { id: 'att-1', outFile }, upload.deps)
  assert.deepEqual(readFileSync(outFile), stored)
  assert.equal(result.bytes, stored.length)
  assert.equal(result.sha256, createHash('sha256').update(stored).digest('hex'))

  const link = at('https://example.com/a/b')
  await assert.rejects(
    runLinearOperation('read-attachment', { id: 'att-1', outFile }, link.deps),
    /not an uploaded file/,
  )
  assert.equal(
    link.calls.some((call) => call.name === 'download'),
    false,
  )
})

test('read-attachment sends the key only to the upload origin of LINEAR_API_ENDPOINT', async (t) => {
  const outFile = path.join(tempDir('linear-operations-', t), 'plan.md')
  const attempt = async (endpoint, url) => {
    const { calls, deps } = linear({
      PlanAttachment: () => ({ attachment: { id: 'att-1', title: 'Plan', url } }),
      download: () => new Response('# Plan\n'),
    })
    const run = runLinearOperation(
      'read-attachment',
      { id: 'att-1', outFile },
      { ...deps, env: { ...env, LINEAR_API_ENDPOINT: endpoint } },
    )
    return { run, sent: () => calls.filter((call) => call.name === 'download') }
  }
  for (const [endpoint, url] of [
    ['https://api-staging.issues.so/graphql', 'https://uploads-staging.issues.so/a'],
    ['https://api.tracker.example:8443/graphql', 'https://uploads.tracker.example:8443/a'],
  ]) {
    const { run, sent } = await attempt(endpoint, url)
    await run
    assert.deepEqual(
      sent().map((call) => [call.url, call.headers.Authorization]),
      [[url, env.LINEAR_API_KEY]],
    )
  }
  for (const [endpoint, url] of [
    ['https://api-staging.issues.so/graphql', 'https://uploads.linear.app/a'],
    ['https://api-staging.issues.so/graphql', 'http://uploads-staging.issues.so/a'],
    ['https://api-staging.issues.so/graphql', 'https://uploads-staging.issues.so:8443/a'],
    ['https://api.tracker.example:8443/graphql', 'https://uploads.tracker.example/a'],
    ['https://tracker.example/graphql', 'https://uploads.linear.app/a'],
    ['https://tracker.example/graphql', 'https://tracker.example/a'],
    ['https://tracker.example/graphql', 'data:text/plain,plan'],
  ]) {
    const { run, sent } = await attempt(endpoint, url)
    await assert.rejects(run, /not an uploaded file/, `${endpoint} ${url}`)
    assert.deepEqual(sent(), [], `${endpoint} ${url}`)
  }
})

test('preflight refuses a key that cannot see the configured team', async (t) => {
  const { deps } = linear({
    Preflight: () => ({
      viewer: { id: 'me' },
      teams: { nodes: [{ id: 't', name: 'Acme', key: 'ACM' }], pageInfo: { hasNextPage: false } },
    }),
  })
  const run = (team) => {
    const cwd = tempDir('linear-operations-', t)
    writeFileSync(
      path.join(cwd, '.boss-skills.json'),
      JSON.stringify({ adapters: { tracker: 'linear' }, trackerConfig: { linear: { team } } }),
    )
    return runLinearOperation('preflight', {}, { ...deps, cwd })
  }
  assert.equal((await run('Acme')).ok, true)
  await assert.rejects(run('Elsewhere'), /cannot see the configured team "Elsewhere"/)
})

function repoDeclaringApiUrl(t) {
  const dir = tempDir('linear-api-url-', t)
  const config = {
    trackerConfig: { linear: { apiUrl: 'https://declared.example.invalid/graphql' } },
  }
  writeFileSync(path.join(dir, '.boss-skills.json'), JSON.stringify(config))
  return dir
}

const EVERY_VERB = {
  preflight: {},
  'select-planned': { state: 'Planned' },
  'get-issue': { id: 'APP-1' },
  'create-issue': { title: 't', description: 'd', state: 'Planned' },
  'update-issue': { id: 'APP-1', priority: 2 },
  'read-labels': { id: 'APP-1' },
  'append-dependency': { id: 'APP-1', blockedBy: 'APP-2' },
  'append-related': { id: 'APP-1', relatedTo: 'APP-2' },
  'read-comments': { issueId: 'APP-1' },
  'write-comment': { issueId: 'APP-1', body: 'b' },
  'update-comment': { id: 'c', body: 'b' },
  'delete-comment': { id: 'c' },
  'prepare-attachment': { issue: 'APP-1', filename: 'f.md', size: 1 },
  'finalize-attachment': { issue: 'APP-1', assetUrl: 'https://x.invalid/f', title: 't' },
  'read-attachment': { id: 'a', outFile: 'unused' },
  'delete-attachment': { id: 'a' },
}

test('a declared apiUrl with an empty LINEAR_API_ENDPOINT stops every verb before any request', async (t) => {
  const cwd = repoDeclaringApiUrl(t)
  for (const [verb, args] of Object.entries(EVERY_VERB)) {
    for (const variable of [{}, { LINEAR_API_ENDPOINT: '' }]) {
      const calls = []
      const fetchImpl = async (url) => {
        calls.push(url)
        throw new Error('no request expected')
      }
      await assert.rejects(
        runLinearOperation(verb, args, { env: { ...env, ...variable }, fetchImpl, cwd }),
        /trackerConfig\.linear\.apiUrl.*LINEAR_API_ENDPOINT/,
        verb,
      )
      assert.equal(calls.length, 0, verb)
    }
  }
})

test('requests go to LINEAR_API_ENDPOINT, never to the declared apiUrl', async (t) => {
  const cwd = repoDeclaringApiUrl(t)
  const endpoint = 'https://exported.example.invalid/graphql'
  const urls = []
  const fetchImpl = async (url) => {
    urls.push(url)
    return {
      ok: true,
      status: 200,
      json: async () => ({ data: { commentDelete: { success: true } } }),
    }
  }
  await runLinearOperation(
    'delete-comment',
    { id: 'c' },
    { env: { ...env, LINEAR_API_ENDPOINT: endpoint }, fetchImpl, cwd },
  )
  assert.deepEqual(urls, [endpoint])
})
