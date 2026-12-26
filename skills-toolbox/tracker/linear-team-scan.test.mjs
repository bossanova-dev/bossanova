import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { evaluateBossBuildGate, runBossBuildGate } from '../cron-gates/boss-build.mjs'
import { runCappedBossBuildGate } from '../cron-gates/boss-build-capped.mjs'
import { evaluateBossPlanGate } from '../cron-gates/boss-plan.mjs'
import { loadSkillConfig } from '../skill-config.mjs'
import { resolveTrackerAdapter } from './adapter.mjs'
import { runCli } from './cli.mjs'

const KEY_A = 'fake-key-alpha'
const KEY_B = 'fake-key-beta'
const KEYS = { A_LINEAR_API_KEY: KEY_A, B_LINEAR_API_KEY: KEY_B }
const TEAM_A = { team: 'Alpha', teamKey: 'A', apiKeyEnv: 'A_LINEAR_API_KEY' }
const TEAM_B = {
  team: 'Beta',
  teamKey: 'B',
  apiKeyEnv: 'B_LINEAR_API_KEY',
  states: { planned: 'Ready', unplanned: 'Inbox', inReview: 'Checking' },
}
const ROOT = process.cwd()
const PAGE = { hasNextPage: false, endCursor: null }
const nodes = (list = []) => ({ nodes: list, pageInfo: PAGE })

function issue(identifier, extra = {}) {
  return {
    id: `uuid-${identifier}`,
    identifier,
    title: `Work on ${identifier}`,
    description: 'Do the thing.',
    priority: 2,
    prioritySortOrder: 0,
    estimate: 1,
    createdAt: '2026-01-01T00:00:00.000Z',
    dueDate: null,
    state: { name: 'Planned', type: 'unstarted' },
    parent: null,
    project: null,
    comments: nodes(),
    labels: nodes(),
    attachments: nodes(),
    relations: nodes(),
    inverseRelations: nodes(),
    ...extra,
  }
}

function fixture(t, issues, { teams = [TEAM_A, TEAM_B], env = KEYS, linear } = {}) {
  const cwd = tempDir('linear-team-scan-', t)
  execFileSync('git', ['init', '-q', cwd])
  writeFileSync(
    path.join(cwd, '.boss-skills.json'),
    JSON.stringify({
      adapters: { tracker: 'linear' },
      trackerConfig: { linear: linear ?? { teams } },
    }),
  )
  const calls = []
  const fetchImpl = async (_url, { headers, body }) => {
    const { query, variables = {} } = JSON.parse(body)
    const filter = JSON.stringify(variables.filter ?? {})
    const team = Object.keys(issues).find((name) => filter.includes(`"${name}"`))
    calls.push({ key: headers.Authorization, team, id: variables.id, filter })
    if (variables.id) return answer({ issue: issue(variables.id) })
    const found = issues[team] ?? []
    if (found instanceof Error) throw found
    const first = /\bfirst: 1\b/.test(query) ? 1 : variables.first
    return answer({ issues: nodes(found.slice(0, first)) })
  }
  const answer = (data) => ({ ok: true, status: 200, json: async () => ({ data }) })
  process.chdir(cwd)
  t.after(() => process.chdir(ROOT))
  let clock = Date.parse('2026-01-01T00:00:00Z')
  const run = async (...argv) => {
    let stdout = ''
    let stderr = ''
    const code = await runCli(argv, {
      env,
      write: (text) => (stdout += text),
      errWrite: (text) => (stderr += text),
      resolveAdapter: (options) => resolveTrackerAdapter({ ...options, fetchImpl }),
      now: () => (clock += 1000),
    })
    assert.doesNotMatch(stdout + stderr, /fake-key/)
    return { code, stdout, stderr, rows: stdout.startsWith('[') ? JSON.parse(stdout) : null }
  }
  const gateInputs = () => ({
    config: loadSkillConfig({ cwd, env, bindTeam: false }),
    tracker: resolveTrackerAdapter({ env, fetchImpl, bindTeam: false }),
  })
  return { cwd, calls, run, gateInputs }
}

const ids = (rows) => rows.map((row) => row.identifier)
const both = { Alpha: [issue('A-1'), issue('A-2')], Beta: [issue('B-1'), issue('B-2')] }
const down = () => Object.assign(new Error('connect refused'), { code: 'ECONNREFUSED' })

for (const [verb, stage] of [
  ['list-planned', 'build'],
  ['list-unplanned', 'plan'],
]) {
  test(`${verb}: taking the first row every time serves both teams`, async (t) => {
    const { run } = fixture(t, both)
    const served = []
    for (let i = 0; i < 6; i++) {
      const { code, rows } = await run(verb)
      assert.equal(code, 0)
      served.push(rows[0].teamKey)
      assert.equal((await run('use-team', rows[0].identifier, '--stage', stage)).code, 0)
    }
    assert.deepEqual(served, ['A', 'B', 'A', 'B', 'A', 'B'])
  })
}

test('a team owed a turn gets it at any depth, and passes only with nothing eligible @repos.AC309202', async (t) => {
  const { run } = fixture(t, {
    Alpha: [issue('A-1'), issue('A-2')],
    Beta: [issue('B-1'), issue('B-2')],
  })
  // The worker takes the first row it can use, and records the team of that one only.
  const take = async (unusable) => {
    const row = (await run('list-planned')).rows.find((row) => !unusable.has(row.identifier))
    await run('use-team', row.identifier, '--stage', 'build')
    return row.identifier
  }
  const taken = []
  for (let i = 0; i < 4; i++) taken.push(await take(new Set(['A-1'])))
  assert.deepEqual(taken, ['A-2', 'B-1', 'A-2', 'B-1'])
  assert.equal(await take(new Set(['A-1', 'A-2'])), 'B-1')
})

test('a refused plan unit does not cost its team the turn', async (t) => {
  const { run } = fixture(t, both)
  const [head] = (await run('list-unplanned')).rows
  await run('use-team', head.identifier, '--stage', 'plan')
  const retry = await run('list-unplanned', '--passed', head.identifier)
  assert.equal(retry.rows[0].identifier, 'A-2')
})

test('the stages keep separate turns @repos.AC309202', async (t) => {
  const { run } = fixture(t, both)
  await run('use-team', 'A-1', '--stage', 'build')
  assert.equal((await run('list-planned')).rows[0].teamKey, 'B')
  assert.equal((await run('list-unplanned')).rows[0].teamKey, 'A')
})

test('a list keeps each team whole and in its own order, and ignores the bound team', async (t) => {
  const { run, calls } = fixture(t, {
    Alpha: [issue('A-1', { priority: 4 }), issue('A-2', { priority: 1 })],
    Beta: [issue('B-1')],
  })
  await run('use-team', 'A')
  const { rows } = await run('list-planned')
  assert.deepEqual(ids(rows), ['A-2', 'A-1', 'B-1'])
  assert.deepEqual(
    rows.map((row) => [row.team, row.teamKey, row.blockerVerdict, typeof row.rank]),
    [
      ['Alpha', 'A', 'unblocked', 'object'],
      ['Alpha', 'A', 'unblocked', 'object'],
      ['Beta', 'B', 'unblocked', 'object'],
    ],
  )
  assert.deepEqual(
    new Set(calls.map((call) => `${call.team} ${call.key}`)),
    new Set([`Alpha ${KEY_A}`, `Beta ${KEY_B}`]),
  )
  assert.match(calls.find((call) => call.team === 'Beta').filter, /"Ready"/)
  assert.doesNotMatch(calls.find((call) => call.team === 'Alpha').filter, /"Ready"/)
})

test('--limit bounds each team, so none is cut out, and --team narrows to one team', async (t) => {
  const { run, calls } = fixture(t, both)
  assert.deepEqual(ids((await run('list-planned', '--limit', '1')).rows), ['A-1', 'B-1'])
  calls.length = 0
  for (const name of ['b', 'Beta'])
    assert.deepEqual(ids((await run('list-planned', '--team', name)).rows), ['B-1', 'B-2'])
  assert.deepEqual([...new Set(calls.map((call) => call.key))], [KEY_B])
  const unknown = await run('list-planned', '--team', 'Gamma')
  assert.equal(unknown.code, 2)
  assert.equal(unknown.stdout, '')
  assert.match(unknown.stderr, /^list-planned: .*Gamma.*A, B.*\n$/)
})

test('a missing key or a failing team is named and hides nobody else', async (t) => {
  for (const [issues, env] of [
    [both, { B_LINEAR_API_KEY: KEY_B }],
    [{ ...both, Alpha: down() }, KEYS],
  ])
    for (const verb of ['list-planned', 'list-unplanned']) {
      const { run, calls } = fixture(t, issues, { env })
      const { code, rows, stderr } = await run(verb)
      assert.equal(code, 0)
      assert.deepEqual(ids(rows), ['B-1', 'B-2'])
      assert.equal(stderr.split('\n').filter((line) => /team A\b/.test(line)).length, 1)
      assert.ok(calls.every((call) => (call.team === 'Alpha' ? KEY_A : KEY_B) === call.key))
    }
})

test('a list exits 2 only when every team failed', async (t) => {
  const { run } = fixture(t, both, { env: {} })
  const { code, stdout, stderr } = await run('list-planned')
  assert.equal(code, 2)
  assert.equal(stdout, '')
  assert.match(stderr, /A_LINEAR_API_KEY/)
  assert.match(stderr, /B_LINEAR_API_KEY/)
})

test('a one-team repository gets no team fields @repos.AC309205', async (t) => {
  const { run } = fixture(
    t,
    { Alpha: [issue('A-1')] },
    { linear: { team: 'Alpha', teamKey: 'A' }, env: { LINEAR_API_KEY: KEY_A } },
  )
  const { rows } = await run('list-planned')
  assert.deepEqual(ids(rows), ['A-1'])
  assert.equal('team' in rows[0] || 'teamKey' in rows[0], false)
})

test('units a run was refused are left out of the merged plan list, up to its limit', async (t) => {
  const { run } = fixture(t, both)
  assert.deepEqual(ids((await run('list-unplanned', '--passed', 'A-1,B-1')).rows), ['A-2', 'B-2'])
  const spent = await run('list-unplanned', '--passed', 'A-1,B-1,A-2')
  assert.deepEqual(spent.rows, [])
  assert.equal(spent.stderr.match(/the limit for one run/g).length, 1)
})

test('an epic is offered as its parent only when that parent can be claimed', async (t) => {
  const child = (id, parent) =>
    issue(id, {
      parent: {
        identifier: parent,
        priority: 2,
        dueDate: null,
        state: { type: 'unstarted' },
        labels: nodes(),
        comments: nodes(),
      },
    })
  const { run } = fixture(t, {
    Alpha: [child('A-1', 'X-9'), child('A-2', 'X-9')],
    Beta: [child('B-1', 'B-9'), child('B-2', 'B-9')],
  })
  const { rows } = await run('list-unplanned')
  assert.deepEqual(
    rows.map((row) => [row.kind, row.identifier, row.teamKey]),
    [
      ['issue', 'A-1', 'A'],
      ['issue', 'A-2', 'A'],
      ['epic', 'B-9', 'B'],
    ],
  )
})

async function gateResult(run) {
  let stderr = ''
  let code
  await run({ exit: (value) => (code = value), stderr: { write: (text) => (stderr += text) } })
  assert.doesNotMatch(stderr, /fake-key/)
  return { code, stderr }
}

test('the build gate opens for work in either team, and names a broken one @repos.AC309202', async (t) => {
  const cases = [
    [{ Alpha: [], Beta: [issue('B-1')] }, KEYS, 0, /^$/],
    [{ Alpha: [issue('A-1')], Beta: [] }, KEYS, 0, /^$/],
    [{ Alpha: [], Beta: [issue('B-1')] }, { B_LINEAR_API_KEY: KEY_B }, 0, /team A\b/],
    [{ Alpha: down(), Beta: [issue('B-1')] }, KEYS, 0, /team A\b/],
    [{ Alpha: [], Beta: [] }, KEYS, 1, /^boss-build gate: .*team A\b.*team B\b.*\n$/],
    [{ Alpha: [], Beta: [] }, { A_LINEAR_API_KEY: KEY_A }, 69, /^boss-build gate: .*team B\b.*\n$/],
    [{ Alpha: down(), Beta: down() }, KEYS, 69, /^boss-build gate: .*team A\b.*team B\b.*\n$/],
  ]
  for (const [issues, env, expected, message] of cases) {
    const { gateInputs } = fixture(t, issues, { env })
    const { code, stderr } = await gateResult((io) =>
      runBossBuildGate([], { ...gateInputs(), ...io }),
    )
    assert.equal(code, expected)
    assert.match(stderr, message)
  }
})

test('the capped build gate reads the open PR limit once for all teams', async (t) => {
  const { gateInputs, calls } = fixture(t, both)
  let reads = 0
  const at = (count) => async () => {
    reads++
    return { prs: Array.from({ length: count }, (_, index) => index + 1), truncated: false }
  }
  const open = await gateResult((io) =>
    runCappedBossBuildGate([], { ...gateInputs(), ...io, listOpenPrs: at(0) }),
  )
  assert.deepEqual([open.code, reads], [0, 1])
  calls.length = 0
  const full = await gateResult((io) =>
    runCappedBossBuildGate([], { ...gateInputs(), ...io, listOpenPrs: at(8) }),
  )
  assert.deepEqual([full.code, reads, calls.length], [1, 2, 0])
})

test('the plan gate follows the same rules', async (t) => {
  const warnings = []
  const evaluate = (issues, env) =>
    evaluateBossPlanGate({
      ...fixture(t, issues, { env }).gateInputs(),
      stderr: { write: (text) => warnings.push(text) },
    })
  assert.deepEqual(await evaluate({ Alpha: down(), Beta: [issue('B-1')] }), {
    hasWork: true,
    reason: null,
  })
  assert.match(warnings.join(''), /^boss-plan gate: team A\b.*\n$/)
  assert.equal((await evaluate({ Alpha: [], Beta: [] })).hasWork, false)
  await assert.rejects(evaluate({ Alpha: [], Beta: [] }, { A_LINEAR_API_KEY: KEY_A }), /team B\b/)
})

test('a gate still refuses an argument it does not know', async (t) => {
  await assert.rejects(
    evaluateBossBuildGate({ ...fixture(t, both).gateInputs(), argv: ['--bogus'] }),
    /--bogus/,
  )
})

test('fetch-candidates reads every team, and each requested ticket from its own team', async (t) => {
  const { run, cwd, calls } = fixture(t, both)
  const read = async (...flags) => {
    calls.length = 0
    const result = await run('fetch-candidates', '--out-file', 'c.json', ...flags)
    const rows = result.code === 0 ? JSON.parse(readFileSync(path.join(cwd, 'c.json'), 'utf8')) : []
    return { ...result, found: rows.map((row) => `${row.teamKey} ${row.identifier} ${row.source}`) }
  }
  assert.deepEqual((await read()).found, [
    'A A-1 state',
    'A A-2 state',
    'B B-1 state',
    'B B-2 state',
  ])
  assert.match(calls.find((call) => call.team === 'Beta').filter, /Ready.*Checking/)
  assert.doesNotMatch(calls.find((call) => call.team === 'Alpha').filter, /Ready/)
  assert.deepEqual((await read('--team', 'A', '--id', 'B-7')).found, [
    'A A-1 state',
    'A A-2 state',
    'B B-7 id',
  ])
  assert.equal(calls.find((call) => call.id === 'B-7').key, KEY_B)
  assert.equal((await read('--team', 'Gamma')).code, 2)
  const unknown = await read('--id', 'X-1')
  assert.equal(unknown.code, 2)
  assert.match(unknown.stderr, /prefix X\b/)
  assert.equal(calls.length, 0)
})

test('fetch-candidates tolerates a broken team unless the call needs it', async (t) => {
  const { run } = fixture(t, both, { env: { A_LINEAR_API_KEY: KEY_A } })
  const fetch = (...flags) => run('fetch-candidates', '--out-file', 'c.json', ...flags)
  const partial = await fetch('--id', 'A-1')
  assert.equal(partial.code, 0)
  assert.match(partial.stderr, /team B\b/)
  assert.deepEqual(JSON.parse(partial.stdout).failedTeams, ['B'])
  assert.equal((await fetch('--id', 'B-1')).code, 2)
  assert.equal((await fetch('--team', 'B')).code, 2)
})
