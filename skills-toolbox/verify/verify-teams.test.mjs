import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { evaluateBossVerifyGate } from '../cron-gates/boss-verify.mjs'
import { loadSkillConfig } from '../skill-config.mjs'
import { resolveTrackerAdapter } from '../tracker/adapter.mjs'
import { followUp } from './verify-followups.mjs'
import { candidates, markMerged } from './verify-gate.mjs'
import { buildNotes, notesComment } from './verify-notes.mjs'
import { claimedPrNumbers } from './verify-teams.mjs'

const KEY_A = 'fake-key-alpha'
const KEY_B = 'fake-key-beta'
const KEYS = { A_LINEAR_API_KEY: KEY_A, B_LINEAR_API_KEY: KEY_B }
const TEAMS = [
  { team: 'Alpha', teamKey: 'A', apiKeyEnv: 'A_LINEAR_API_KEY' },
  {
    team: 'Beta',
    teamKey: 'B',
    apiKeyEnv: 'B_LINEAR_API_KEY',
    states: { inReview: 'Checking', done: 'Shipped', unplanned: 'Inbox' },
    labels: { needsHuman: 'ask-us', agentPlan: 'plan-me', agentBuild: 'build-me' },
  },
]
const WORKSPACES = {
  [KEY_A]: { states: ['Done', 'Backlog', 'In Review'], labels: ['needs-human', 'agent-build'] },
  [KEY_B]: {
    states: ['Shipped', 'Inbox', 'Checking'],
    labels: ['ask-us', 'plan-me', 'build-me'],
  },
}
const ROOT = process.cwd()
const REPO = 'o/r'
const HEAD = 'a'.repeat(40)
const list = (nodes = []) => ({ nodes, pageInfo: { hasNextPage: false, endCursor: null } })
const named = (names, prefix) => names.map((name) => ({ id: `${prefix}-${name}`, name }))
const prUrl = (n) => `https://github.com/${REPO}/pull/${n}`

function fixture(t, { env = KEYS, down = [], review = {} } = {}) {
  const cwd = tempDir('verify-teams-', t)
  execFileSync('git', ['init', '-q', cwd])
  writeFileSync(
    path.join(cwd, '.boss-skills.json'),
    JSON.stringify({
      adapters: { tracker: 'linear' },
      trackerConfig: { linear: { teams: TEAMS } },
    }),
  )
  process.chdir(cwd)
  t.after(() => process.chdir(ROOT))
  const calls = []
  const fetchImpl = async (_url, { headers, body }) => {
    const { query, variables = {} } = JSON.parse(body)
    const key = headers.Authorization
    calls.push({ key, query, variables })
    if (down.includes(key)) throw Object.assign(new Error('refused'), { code: 'ECONNREFUSED' })
    return { ok: true, status: 200, json: async () => ({ data: answer(key, query, variables) }) }
  }
  const answer = (key, query, variables) => {
    const space = WORKSPACES[key]
    const issue = {
      id: `uuid-${variables.id}`,
      identifier: variables.id,
      url: 'https://l.example/1',
    }
    if (/^mutation/.test(query.trim())) {
      const verb = /(issue\w+|commentCreate)\(/.exec(query)[1]
      return { [verb]: { success: true, issue: { ...issue, id: 'uuid-new', identifier: 'B-9' } } }
    }
    if (query.includes('issueLabels(')) return { issueLabels: list(named(space.labels, 'label')) }
    if (query.includes('teams('))
      return { teams: list([{ id: 't', states: list(named(space.states, 'state')) }]) }
    if (query.includes('issues(')) return { issues: list(review[key]) }
    return {
      issue: {
        ...issue,
        team: { id: 't', states: list(named(space.states, 'state')) },
        labels: list(named(space.labels, 'label')),
        comments: list(),
        inverseRelations: list(),
      },
    }
  }
  const deps = {
    env,
    adapter: resolveTrackerAdapter({ env, fetchImpl, bindTeam: false }),
    warnings: [],
  }
  deps.warn = (line) => deps.warnings.push(line)
  return { cwd, calls, deps }
}

const mutations = (calls) => calls.filter(({ query }) => /^mutation/.test(query.trim()))
const keysOf = (calls) => [...new Set(calls.map(({ key }) => key))]

const openPrNode = (row) => ({
  ...row,
  labels: list(),
  commits: list([{ commit: { oid: row.headRefOid, status: null, statusCheckRollup: null } }]),
})

function github(prs, extra = () => undefined) {
  return (command, args) => {
    const ok = (payload) => ({ ok: true, payload, output: JSON.stringify(payload), exit: 0 })
    const own = extra(command, args)
    if (own !== undefined) return ok(own)
    if (command === 'gh' && args[0] === 'pr' && args[1] === 'view') return ok(prs[0])
    if (command === 'gh' && args[1] === 'graphql')
      return ok({ data: { repository: { pullRequests: list(prs.map(openPrNode)) } } })
    return { ok: false, error: 'exit-1', exit: 1, output: '' }
  }
}
const pr = (number, ticket, extra = {}) => ({
  number,
  url: prUrl(number),
  title: `Work ${ticket}`,
  body: `Linear issue: https://linear.app/x/issue/${ticket}`,
  headRefOid: HEAD,
  headRefName: `branch-${number}`,
  baseRefName: 'main',
  isDraft: false,
  state: 'OPEN',
  ...extra,
})
const merged = { state: 'MERGED', mergeCommit: { oid: 'b'.repeat(40) } }
const ticket = (identifier, number, label) => ({
  id: `uuid-${identifier}`,
  identifier,
  title: `Work ${identifier}`,
  description: '',
  priority: 2,
  createdAt: '2026-01-01T00:00:00.000Z',
  state: { name: 'any', type: 'started' },
  labels: list([{ name: label }]),
  attachments: list([{ url: prUrl(number), title: 'PR' }]),
  relations: list(),
  inverseRelations: list(),
  comments: list(),
})
const inReview = {
  [KEY_A]: [ticket('A-1', 1, 'agent-build')],
  [KEY_B]: [ticket('B-1', 2, 'build-me')],
}
const openPrs = [pr(1, 'A-1'), pr(2, 'B-1')]

for (const [id, key, state, label] of [
  ['A-1', KEY_A, 'Done', 'needs-human'],
  ['B-1', KEY_B, 'Shipped', 'ask-us'],
]) {
  test(`marking the PR of ${id} merged uses its team's key, state and label`, async (t) => {
    const { calls, deps } = fixture(t)
    const read = github([pr(7, id, merged)])
    const result = await markMerged({ pr: 7, repo: REPO }, { ...deps, read })
    assert.equal(result.trackerWrites, 'ok', result.why)
    assert.deepEqual(keysOf(calls), [key])
    const sent = JSON.stringify(mutations(calls).map(({ variables }) => variables))
    assert.match(sent, new RegExp(`"state-${state}"`))
    assert.match(sent, new RegExp(`"label-${label}"`))
  })
}

test('a ticket prefix no team owns is written nowhere', async (t) => {
  const { calls, deps } = fixture(t)
  const read = github([pr(7, 'Z-1', merged)])
  const result = await markMerged({ pr: 7, repo: REPO }, { ...deps, read })
  assert.deepEqual([result.merged, result.trackerWrites], [true, 'unavailable'])
  assert.deepEqual(calls, [])
})

test('candidates cover the in-review tickets of every team, each by its own names', async (t) => {
  const { calls, deps } = fixture(t, { review: inReview })
  const found = await candidates({ repo: REPO }, { ...deps, read: github(openPrs) })
  assert.equal(found.trackerFailures, undefined)
  for (const [key, state] of [
    [KEY_A, 'In Review'],
    [KEY_B, 'Checking'],
  ]) {
    const scans = calls.filter((call) => call.key === key && call.variables.filter)
    assert.ok(scans.length > 0)
    for (const { variables } of scans)
      assert.match(JSON.stringify(variables.filter), new RegExp(state))
  }
  const seen = JSON.stringify([found.candidates, found.skipped])
  assert.match(seen, /A-1/)
  assert.match(seen, /B-1/)
})

for (const [name, options] of [
  ['an unreachable API', { down: [KEY_A] }],
  ['no key', { env: { B_LINEAR_API_KEY: KEY_B } }],
]) {
  test(`candidates still cover team B when team A has ${name}`, async (t) => {
    const { deps } = fixture(t, { review: inReview, ...options })
    const read = github(openPrs)
    const found = await candidates({ repo: REPO }, { ...deps, read })
    assert.equal(found.trackerFailures.length, 1)
    assert.match(found.trackerFailures[0], /^team A: /)
    assert.match(deps.warnings.join('\n'), /team A: /)
    assert.doesNotMatch(deps.warnings.join('\n'), /fake-key/)
    assert.equal(found.skippable, false)
    assert.match(JSON.stringify([found.candidates, found.skipped]), /B-1/)
    const config = loadSkillConfig({ env: deps.env, bindTeam: false })
    assert.equal(await claimedPrNumbers(deps.adapter, config, REPO), null)
  })
}

test('candidates fail when no team can be read', async (t) => {
  const { deps } = fixture(t, { down: [KEY_A, KEY_B] })
  await assert.rejects(
    candidates({ repo: REPO }, { ...deps, read: github(openPrs) }),
    /team A: .*team B: /,
  )
})

test('a PR attached to a ticket of either team is claimed', async (t) => {
  const { deps } = fixture(t, { review: inReview })
  const config = loadSkillConfig({ env: KEYS, bindTeam: false })
  assert.deepEqual([...(await claimedPrNumbers(deps.adapter, config, REPO))].sort(), [1, 2])
})

const notes = buildNotes([{ severity: 'P3', title: 'One', evidence: 'x', file: 'a.mjs', line: 1 }])
const notesRow = {
  id: 1,
  user: { login: 'verify' },
  created_at: '2026-10-01T00:00:00Z',
  body: notesComment({ head: HEAD, notes, tickets: {} }).body,
}
const notesGithub = (id) =>
  github([pr(7, id, merged)], (_command, args) => {
    if (args[1] === 'user') return { login: 'verify' }
    if (args[1].includes('/comments?')) return [[notesRow]]
    return args[1] === '--method' ? { html_url: `${prUrl(7)}#issuecomment-1` } : undefined
  })

test('a follow-up of B-1 is filed in team B', async (t) => {
  const { calls, deps } = fixture(t)
  const result = await followUp(
    { pr: 7, repo: REPO, all: true },
    { ...deps, read: notesGithub('B-1') },
  )
  assert.equal(result.ok, true, JSON.stringify(result))
  assert.deepEqual(keysOf(calls), [KEY_B])
  assert.ok(calls.some(({ variables }) => variables.team === 'Beta'))
  const [{ variables }] = mutations(calls)
  assert.deepEqual(
    [variables.input.stateId, variables.input.labelIds],
    ['state-Inbox', ['label-plan-me']],
  )
})

test('a follow-up whose team has no key names the team and files nothing', async (t) => {
  const { calls, deps } = fixture(t, { env: { A_LINEAR_API_KEY: KEY_A } })
  const result = await followUp(
    { pr: 7, repo: REPO, all: true },
    { ...deps, read: notesGithub('B-1') },
  )
  assert.equal(result.ok, false)
  assert.match(result.detail, /team B/)
  assert.deepEqual(calls, [])
})

test('the verify gate starts with one usable key and names the gap with none', (t) => {
  fixture(t)
  const lines = (env) => evaluateBossVerifyGate({ argv: ['--safety-net-minutes', 'x'], env }).lines
  assert.match(lines({ B_LINEAR_API_KEY: KEY_B })[0], /safety-net-minutes/)
  assert.match(lines({})[0], /A_LINEAR_API_KEY/)
})
