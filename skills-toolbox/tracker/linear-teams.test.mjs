import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import '../../scripts/test-infra/undeclared-api-url.mjs'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { loadSkillConfig, trackerConfigFor } from '../skill-config.mjs'
import { TRACKER_CREDENTIALS_MISSING, assertConforms } from './adapter-core.mjs'
import { resolveTrackerAdapter, trackerCredentialGap } from './adapter.mjs'
import { runCli } from './cli.mjs'
import { main as childrenMain } from './linear-children.mjs'
import { runLinearOperation } from './linear-operations.mjs'
import { createRoutedLinearAdapter } from './linear-routed.mjs'
import { readServedTeams } from './linear-team-binding.mjs'
import {
  childProcessEnv,
  linearTeamEntries,
  scopeConfigToTeam,
  scopeEnvToTeam,
} from './linear-teams.mjs'
import { runOperation } from './operation-runner.mjs'

const KEY_A = 'fake-key-alpha'
const KEY_B = 'fake-key-beta'
const AMBIENT = 'fake-key-ambient'
const KEYS = { A_LINEAR_API_KEY: KEY_A, B_LINEAR_API_KEY: KEY_B, LINEAR_API_KEY: AMBIENT }
const TEAM_A = { team: 'Alpha', teamKey: 'A', apiKeyEnv: 'A_LINEAR_API_KEY', paths: ['apps/a'] }
const TEAM_B = {
  team: 'Beta',
  teamKey: 'B',
  apiKeyEnv: 'B_LINEAR_API_KEY',
  paths: ['apps/b', './apps/a/shared/'],
  states: { planned: 'Ready' },
  labels: { epic: 'saga' },
  mcpServer: 'beta-linear',
}
const UUID = '11111111-2222-4333-8444-555555555555'
const PIPELINE = ['agent-build', 'needs-human', 'agent-plan', 'agent-question', 'epic', 'saga']

function repo(t, linear = { teams: [TEAM_A, TEAM_B] }) {
  const dir = tempDir('linear-teams-', t)
  execFileSync('git', ['init', '-q', dir])
  writeFileSync(
    path.join(dir, '.boss-skills.json'),
    JSON.stringify({ adapters: { tracker: 'linear' }, trackerConfig: { linear } }),
  )
  return dir
}

function fakeLinear(override = {}) {
  const calls = []
  const fetchImpl = async (_url, { headers, body }) => {
    const { query, variables = {} } = JSON.parse(body)
    const name = query.match(/^\s*(?:query|mutation)\s+(\w+)/)?.[1]
    calls.push({ key: headers.Authorization, name, id: variables.id, variables })
    const team = headers.Authorization === KEY_A ? 'A' : 'B'
    const id = String(variables.id ?? `${team}-1`)
    const page = { hasNextPage: false, endCursor: null }
    const issue = {
      id: `uuid-${id}`,
      identifier: id,
      title: 't',
      description: 'd',
      state: { name: 'Todo', type: 'unstarted' },
      parent: null,
      team: { id: `team-${team}`, states: { nodes: [{ id: 's', name: 'Todo' }] } },
      labels: { nodes: [], pageInfo: page },
      attachments: { nodes: [], pageInfo: page },
      relations: { nodes: [], pageInfo: page },
      inverseRelations: { nodes: [], pageInfo: page },
      comments: { nodes: [], pageInfo: page },
      children: { nodes: [], pageInfo: page },
      history: { nodes: [], pageInfo: page },
    }
    const answers = {
      Preflight: () => ({
        viewer: { id: 'v' },
        teams: {
          nodes: [{ id: `team-${team}`, name: team === 'A' ? 'Alpha' : 'Beta', key: team }],
          pageInfo: page,
        },
      }),
      PreflightLabels: () => ({
        issueLabels: { nodes: PIPELINE.map((label) => ({ name: label })), pageInfo: page },
      }),
      CreateTeam: () => ({
        teams: { nodes: [{ id: `team-${team}`, states: { nodes: [{ id: 's', name: 'Todo' }] } }] },
      }),
      IssueCreate: () => ({
        issueCreate: { success: true, issue: { id: 'n', identifier: `${team}-9`, url: 'u' } },
      }),
      CreateComment: () => ({ commentCreate: { success: true, comment: { id: 'c', url: 'u' } } }),
      UpdateComment: () => ({ commentUpdate: { success: true, comment: { id: 'c', url: 'u' } } }),
      UpdateIssue: () => ({ issueUpdate: { success: true, issue } }),
      ...override,
    }
    const data = answers[name]
      ? answers[name]({ team, variables })
      : { issue, issues: { nodes: [], pageInfo: page } }
    return { ok: true, status: 200, json: async () => ({ data }) }
  }
  return { calls, fetchImpl }
}
const keysUsed = (calls) => [...new Set(calls.map((call) => call.key))]
const adapterIn = (cwd, env, fetchImpl) =>
  createRoutedLinearAdapter({ config: loadSkillConfig({ cwd, env }), env, fetchImpl })

async function refusal(run) {
  let error
  try {
    await run()
  } catch (caught) {
    error = caught
  }
  assert.ok(error, 'expected a refusal')
  assert.doesNotMatch(error.message, /\n|fake-key/)
  return error
}

async function cli(t, argv, { cwd, env, ...io }) {
  let stdout = ''
  let stderr = ''
  const previous = process.cwd()
  process.chdir(cwd)
  t.after(() => process.chdir(previous))
  const code = await runCli(argv, {
    env,
    write: (text) => (stdout += text),
    errWrite: (text) => (stderr += text),
    ...io,
  })
  process.chdir(previous)
  assert.doesNotMatch(stdout + stderr, /fake-key/)
  return { code, stdout, stderr }
}

test('each operation reads and writes with the key of the team its ticket names @repos.AC309201', async (t) => {
  const cwd = repo(t)
  for (const [team, key, other] of [
    ['A', KEY_A, 'B'],
    ['B', KEY_B, 'A'],
  ]) {
    const { calls, fetchImpl } = fakeLinear()
    const deps = { env: { ...KEYS, BOSS_TRACKER_TEAM: other }, fetchImpl, cwd }
    const id = `${team}-1`
    await runLinearOperation('get-issue', { id }, deps)
    await runLinearOperation('read-comments', { issueId: id.toLowerCase() }, deps)
    await runLinearOperation('update-issue', { id, state: 'Todo' }, deps)
    await runLinearOperation('write-comment', { issueId: id, body: 'see B-7 and A-7' }, deps)
    await runLinearOperation(
      'create-issue',
      { title: 't', description: 'd', state: 'Todo', parentId: id, team },
      deps,
    )
    assert.ok(calls.length >= 7)
    assert.deepEqual(keysUsed(calls), [key])
    const created = calls.find((call) => call.name === 'CreateTeam')
    assert.equal(created.variables.team, team === 'A' ? 'Alpha' : 'Beta')
  }
})

test('the routed adapter sends each ticket to its own workspace and keeps batch order', async (t) => {
  const { calls, fetchImpl } = fakeLinear()
  const adapter = adapterIn(repo(t), KEYS, fetchImpl)
  assertConforms(adapter)
  for (const [id, key] of [
    ['A-1', KEY_A],
    ['B-1', KEY_B],
  ]) {
    calls.length = 0
    await adapter.readIssueState(id)
    await adapter.readDescription(id)
    await adapter.readClaimComments(id)
    await adapter.readIssueSnapshot(id)
    const written = await adapter.applyIssueWrites({ issueId: id, stateName: 'Todo' })
    assert.equal(written.issue.identifier, id)
    assert.ok(calls.length >= 5)
    assert.deepEqual(keysUsed(calls), [key])
  }
  calls.length = 0
  const rows = await adapter.readBlockers(['B-1', 'A-1', 'B-2'])
  assert.deepEqual(
    rows.map((row) => row.id),
    ['B-1', 'A-1', 'B-2'],
  )
  for (const call of calls) assert.equal(call.key, call.id.startsWith('A') ? KEY_A : KEY_B)
  const graph = await adapter.readBlockerGraph({ ids: ['A-1', 'B-1'], maxNodes: 5 })
  assert.deepEqual(
    graph.nodes.map((node) => node.identifier),
    ['A-1', 'B-1'],
  )
  assert.equal(graph.complete, true)
  const capped = await adapter.readBlockerGraph({ ids: ['A-1', 'B-1'], maxNodes: 1 })
  assert.equal(capped.complete, false)
  assert.equal(capped.nodes.length, 1)
})

test('listing children uses the key of the parent ticket', async (t) => {
  const cwd = repo(t)
  const argsFile = path.join(cwd, 'args.json')
  for (const [parentId, key] of [
    ['A-1', KEY_A],
    ['B-1', KEY_B],
  ]) {
    writeFileSync(argsFile, JSON.stringify({ parentId }))
    const { calls, fetchImpl } = fakeLinear()
    const io = { env: KEYS, fetchImpl, cwd, write: () => {}, errWrite: assert.fail }
    assert.equal(await childrenMain(['list-children', '--args-file', argsFile], io), 0)
    assert.deepEqual(keysUsed(calls), [key])
  }
})

test('a prefix no team owns, or two workspaces in one call, is refused before any request @repos.AC309203', async (t) => {
  const cwd = repo(t)
  const { calls, fetchImpl } = fakeLinear()
  const env = { ...KEYS, BOSS_TRACKER_TEAM: 'A' }
  const deps = { env, fetchImpl, cwd }
  const adapter = adapterIn(cwd, env, fetchImpl)
  for (const run of [
    () => runLinearOperation('write-comment', { issueId: 'ZZZ-1', body: 'x' }, deps),
    () => runLinearOperation('append-dependency', { id: 'A-1', blockedBy: ['ZZZ-1'] }, deps),
    () => adapter.readIssueState('ZZZ-1'),
    () => adapter.readBlockers(['A-1', 'ZZZ-1']),
    () => adapter.applyIssueWrites({ issueId: 'ZZZ-1', comment: 'x' }),
  ]) {
    const error = await refusal(run)
    assert.match(error.message, /ZZZ/)
    assert.match(error.message, /A, B/)
  }
  for (const run of [
    () => runLinearOperation('append-dependency', { id: 'A-1', blockedBy: ['B-1'] }, deps),
    () => adapter.applyIssueWrites({ issueId: 'A-1', addBlockedBy: ['B-1'] }),
  ])
    assert.match((await refusal(run)).message, /A and B/)
  assert.deepEqual(calls, [])
})

test('a missing key names its team and never borrows another key', async (t) => {
  const cwd = repo(t)
  for (const value of [undefined, '', '  ', 'fake-key\ninner']) {
    const { calls, fetchImpl } = fakeLinear()
    const env = { ...KEYS, B_LINEAR_API_KEY: value }
    const adapter = adapterIn(cwd, env, fetchImpl)
    for (const run of [
      () => runLinearOperation('get-issue', { id: 'B-1' }, { env, fetchImpl, cwd }),
      () => adapter.readIssueState('B-1'),
      () => adapter.readBlockers(['A-1', 'B-1']),
    ]) {
      const error = await refusal(run)
      assert.equal(error.code, TRACKER_CREDENTIALS_MISSING)
      assert.match(error.message, /B_LINEAR_API_KEY.*team B/)
    }
    assert.deepEqual(calls, [])
    assert.equal(
      scopeEnvToTeam(env, linearTeamEntries(loadSkillConfig({ cwd }))[1]).LINEAR_API_KEY,
      '',
    )
    await adapter.readIssueState('A-1')
    assert.deepEqual(keysUsed(calls), [KEY_A])
  }
})

test('a call that names no ticket needs a bound team', async (t) => {
  const cwd = repo(t)
  const { calls, fetchImpl } = fakeLinear()
  const attempt = (env) => {
    const adapter = adapterIn(cwd, env, fetchImpl)
    return [
      () => runLinearOperation('update-comment', { id: UUID, body: 'x' }, { env, fetchImpl, cwd }),
      () => adapter.readIssueState(UUID),
      () => adapter.hasWork({ state: 'Todo' }),
      () => adapter.selectCandidates({ states: ['Todo'] }),
    ]
  }
  for (const run of attempt(KEYS)) assert.match((await refusal(run)).message, /use-team/)
  assert.deepEqual(calls, [])
  const env = { ...KEYS, BOSS_TRACKER_TEAM: 'b' }
  await runLinearOperation('update-comment', { id: UUID, body: 'x' }, { env, fetchImpl, cwd })
  await adapterIn(cwd, env, fetchImpl).selectCandidates({ states: ['Todo'] })
  assert.deepEqual(keysUsed(calls), [KEY_B])
  assert.equal(calls.at(-1).variables.filter.team.name.eq, 'Beta')
  await adapterIn(cwd, KEYS, fetchImpl).selectCandidates({ states: ['Todo'], team: 'Alpha' })
  assert.equal(calls.at(-1).key, KEY_A)
})

test('one entry may use LINEAR_API_KEY itself and still keeps its own key after rescoping', (t) => {
  const cwd = repo(t, { teams: [{ ...TEAM_A, apiKeyEnv: 'LINEAR_API_KEY' }, TEAM_B] })
  const [alpha, beta] = linearTeamEntries(loadSkillConfig({ cwd, env: {} }))
  const env = { LINEAR_API_KEY: KEY_A, B_LINEAR_API_KEY: KEY_B }
  const scoped = { ...scopeEnvToTeam(env, beta), EXTRA: '1' }
  assert.equal(scoped.LINEAR_API_KEY, KEY_B)
  assert.equal(scopeEnvToTeam(scoped, alpha).LINEAR_API_KEY, KEY_A)
  const child = childProcessEnv(scoped)
  assert.deepEqual(
    { ...child },
    { LINEAR_API_KEY: KEY_A, B_LINEAR_API_KEY: KEY_B, BOSS_TRACKER_TEAM: 'B', EXTRA: '1' },
  )
  const missing = childProcessEnv(scopeEnvToTeam({ B_LINEAR_API_KEY: KEY_B }, beta))
  assert.equal('LINEAR_API_KEY' in missing, false)
})

test('a command helper runs with the injected environment, and inherits this one without it', (t) => {
  const root = tempDir('linear-teams-helper-', t)
  writeFileSync(
    path.join(root, 'helper.mjs'),
    'const { BOSS_TRACKER_TEAM = null, LINEAR_API_KEY = null, HOME = null } = process.env;' +
      'console.log(JSON.stringify({ BOSS_TRACKER_TEAM, key: LINEAR_API_KEY !== null, HOME }))',
  )
  const op = { transport: 'command', command: { helper: 'helper.mjs', verb: 'x' } }
  const run = (env) => runOperation(op, {}, { toolboxRoot: () => root, env }).result
  assert.deepEqual(run({ BOSS_TRACKER_TEAM: 'B', HOME: '/h' }), {
    BOSS_TRACKER_TEAM: 'B',
    key: false,
    HOME: '/h',
  })
  assert.equal(run(undefined).HOME, process.env.HOME ?? null)
  assert.equal(run(process.env).HOME, process.env.HOME ?? null)
})

test('the command line refuses an unknown prefix and an unset key in the real helper', async (t) => {
  const cwd = repo(t)
  const argsFile = path.join(cwd, 'args.json')
  const argv = ['invoke-operation', 'getIssue', '--args-file', argsFile]
  writeFileSync(argsFile, JSON.stringify({ id: 'ZZZ-1' }))
  const unknown = await cli(t, argv, { cwd, env: { ...KEYS } })
  assert.equal(unknown.code, 2)
  assert.equal(unknown.stdout, '')
  assert.match(unknown.stderr, /^[^\n]*prefix ZZZ[^\n]*\n$/)
  writeFileSync(argsFile, JSON.stringify({ id: 'B-1' }))
  const unset = await cli(t, argv, {
    cwd,
    env: { LINEAR_API_KEY: AMBIENT, A_LINEAR_API_KEY: KEY_A },
  })
  assert.equal(unset.code, 2)
  assert.match(unset.stderr, /^[^\n]*B_LINEAR_API_KEY is not set[^\n]*\n$/)
})

test('a bound run keeps its own team when two teams share a name', async (t) => {
  const cwd = repo(t, {
    teams: [
      { ...TEAM_A, team: 'Shared' },
      { ...TEAM_B, team: 'Shared' },
    ],
  })
  const env = { ...KEYS, BOSS_AGENT_SESSION_ID: 'run-1' }
  const { calls, fetchImpl } = fakeLinear()
  assert.equal((await cli(t, ['use-team', 'B-1'], { cwd, env })).code, 0)
  const input = { title: 't', description: 'd', state: 'Todo', team: 'Shared' }
  await runLinearOperation('create-issue', input, { env, fetchImpl, cwd })
  assert.deepEqual(keysUsed(calls), [KEY_B])

  // The real create-issue helper reaches the key check of the bound team.
  writeFileSync(path.join(cwd, 'body.md'), 'd')
  const create = ['--title', 't', '--body-file', 'body.md', '--state-role', 'unplanned']
  const filed = await cli(t, ['create-issue', ...create], {
    cwd,
    env: { ...env, B_LINEAR_API_KEY: '' },
  })
  assert.equal(filed.code, 2)
  assert.match(filed.stderr, /B_LINEAR_API_KEY is not set/)

  calls.length = 0
  const read = await cli(t, ['fetch-candidates', '--out-file', 'c.json', '--team', 'Shared'], {
    cwd,
    env,
    resolveAdapter: (options) => resolveTrackerAdapter({ ...options, fetchImpl }),
  })
  assert.equal(read.code, 0, read.stderr)
  assert.deepEqual(keysUsed(calls), [KEY_B])

  // With no team chosen the name settles nothing, so it is still refused.
  assert.equal((await cli(t, ['use-team', '--clear'], { cwd, env })).code, 0)
  const unbound = await refusal(() =>
    runLinearOperation('create-issue', input, { env, fetchImpl, cwd }),
  )
  assert.match(unbound.message, /use a team key \(A, B\)/)
})

test('a marker scan reads every workspace whatever team the run chose, or fails', async (t) => {
  const marked = (identifier) => ({
    identifier,
    title: 't',
    description: 'Notes: x',
    createdAt: '2026-01-01T00:00:00.000Z',
    completedAt: null,
    canceledAt: null,
    state: { type: 'unstarted' },
  })
  const { calls, fetchImpl } = fakeLinear({
    Marked: ({ team }) => ({
      issues: {
        nodes: [marked(`${team}-1`), marked('A-9')],
        pageInfo: { hasNextPage: false, endCursor: null },
      },
    }),
  })
  const cwd = repo(t)
  const scan = async (env) =>
    cli(t, ['fetch-marked', '--prefix', 'Notes: ', '--out-file', 'marked.json'], {
      cwd,
      env,
      resolveAdapter: (options) => resolveTrackerAdapter({ ...options, fetchImpl }),
    })
  const found = () =>
    JSON.parse(readFileSync(path.join(cwd, 'marked.json'), 'utf8')).map((row) => row.identifier)
  for (const pinned of [undefined, 'B']) {
    const out = await scan({ ...KEYS, BOSS_TRACKER_TEAM: pinned })
    assert.equal(out.code, 0, out.stderr)
    assert.deepEqual(found(), ['A-1', 'A-9', 'B-1'])
  }
  assert.deepEqual(keysUsed(calls).sort(), [KEY_A, KEY_B])

  rmSync(path.join(cwd, 'marked.json'))
  const partial = await scan({ ...KEYS, B_LINEAR_API_KEY: '' })
  assert.equal(partial.code, 2)
  assert.equal(partial.stdout, '')
  assert.match(partial.stderr, /team B\b.*B_LINEAR_API_KEY/)
  assert.equal(existsSync(path.join(cwd, 'marked.json')), false)

  const shared = repo(t, { teams: [TEAM_A, { ...TEAM_B, apiKeyEnv: 'A_LINEAR_API_KEY' }] })
  calls.length = 0
  await adapterIn(shared, KEYS, fetchImpl).selectMarked({ markerPrefix: 'Notes: ' })
  assert.equal(calls.length, 1)
})

test('use-team --filing chooses where new tickets go, whatever an earlier run chose', async (t) => {
  const env = { ...KEYS, BOSS_AGENT_SESSION_ID: 'run-1' }
  const rootB = { ...TEAM_B, paths: ['.'] }
  for (const [teams, expected] of [
    [[TEAM_A, TEAM_B], 'A'],
    [[TEAM_A, rootB], 'B'],
  ]) {
    const cwd = repo(t, { teams })
    await cli(t, ['use-team', expected === 'A' ? 'B' : 'A'], { cwd, env })
    const out = await cli(t, ['use-team', '--filing'], { cwd, env })
    assert.equal(out.code, 0, out.stderr)
    assert.equal(JSON.parse(out.stdout).teamKey, expected)
    const { calls, fetchImpl } = fakeLinear()
    const input = { title: 't', description: 'd', state: 'Todo' }
    await runLinearOperation('create-issue', input, { env, fetchImpl, cwd })
    assert.deepEqual(keysUsed(calls), [expected === 'A' ? KEY_A : KEY_B])
    assert.deepEqual(readServedTeams('build', { cwd }), {})
  }
  const cwd = repo(t)
  const pinned = await cli(t, ['use-team', '--filing'], {
    cwd,
    env: { ...env, BOSS_TRACKER_TEAM: 'B' },
  })
  assert.equal(JSON.parse(pinned.stdout).teamKey, 'B')
  for (const argv of [['A'], ['--path', 'apps/a'], ['--stage', 'build'], ['--clear']]) {
    const out = await cli(t, ['use-team', '--filing', ...argv], { cwd, env })
    assert.equal(out.code, 64, argv.join(' '))
  }
  const solo = repo(t, { team: 'Solo', teamKey: 'SO' })
  const one = await cli(t, ['use-team', '--filing'], { cwd: solo, env })
  assert.equal(JSON.parse(one.stdout).team, 'Solo')
  assert.equal(existsSync(path.join(solo, '.git/boss-tracker-team')), false)
})

test('use-team binds the run, and later loads are scoped to that team', async (t) => {
  const cwd = repo(t)
  const env = { ...KEYS, BOSS_AGENT_SESSION_ID: 'run-1' }
  const unbound = loadSkillConfig({ cwd, env })
  assert.equal('team' in trackerConfigFor(unbound), false)
  assert.equal(linearTeamEntries(unbound).length, 2)

  const chosen = await cli(t, ['use-team', 'B-12', '--stage', 'build'], { cwd, env, now: () => 0 })
  assert.equal(chosen.code, 0, chosen.stderr)
  const printed = JSON.parse(chosen.stdout)
  assert.deepEqual(Object.keys(printed), ['team', 'teamKey', 'states', 'labels', 'mcpServer'])
  assert.equal(printed.team, 'Beta')
  assert.equal(printed.states.planned, 'Ready')
  assert.equal(printed.states.unplanned, 'Backlog')
  assert.equal(printed.labels.epic, 'saga')
  assert.equal(printed.mcpServer, 'beta-linear')
  const file = path.join(cwd, '.git/boss-tracker-team/run-1.json')
  assert.deepEqual(JSON.parse(readFileSync(file, 'utf8')), { teamKey: 'B' })
  assert.deepEqual(readServedTeams('build', { cwd }), { B: '1970-01-01T00:00:00.000Z' })
  assert.deepEqual(readServedTeams('plan', { cwd }), {})

  const config = loadSkillConfig({ cwd, env })
  assert.equal(trackerConfigFor(config).team, 'Beta')
  assert.equal(trackerConfigFor(config).states.planned, 'Ready')
  assert.equal('team' in trackerConfigFor(loadSkillConfig({ cwd, env, bindTeam: false })), false)
  const alpha = trackerConfigFor(scopeConfigToTeam(config, linearTeamEntries(config)[0]))
  assert.equal(alpha.states.planned, 'Todo')
  assert.equal(alpha.labels.epic, 'epic')
  assert.equal('team' in trackerConfigFor(loadSkillConfig({ cwd, env: KEYS })), false)
  const pinned = loadSkillConfig({ cwd, env: { ...env, BOSS_TRACKER_TEAM: 'A' } })
  assert.equal(trackerConfigFor(pinned).teamKey, 'A')
})

test('use-team picks by key and by the longest folder, and refuses what it cannot match', async (t) => {
  const cwd = repo(t)
  mkdirSync(path.join(cwd, 'apps/a/shared'), { recursive: true })
  for (const [argv, teamKey] of [
    [['a'], 'A'],
    [['Beta'], 'B'],
    [['--path', 'apps/a/main.go'], 'A'],
    [['--path', 'apps/a/shared/x'], 'B'],
    [['--path', path.join(cwd, 'apps/b')], 'B'],
  ]) {
    const out = await cli(t, ['use-team', ...argv], { cwd, env: KEYS })
    assert.equal(out.code, 0, out.stderr)
    assert.equal(JSON.parse(out.stdout).teamKey, teamKey)
  }
  for (const [argv, code] of [
    [['ZZZ-1'], 2],
    [['nobody'], 2],
    [['--path', 'apps/ab'], 2],
    [['--path', '../elsewhere'], 2],
    [[], 64],
    [['A', 'B'], 64],
    [['A', '--path', 'apps/a'], 64],
    [['A', '--stage', 'verify'], 64],
    [['A', '--unknown'], 64],
  ]) {
    const out = await cli(t, ['use-team', ...argv], { cwd, env: KEYS })
    assert.equal(out.code, code, argv.join(' '))
    assert.equal(out.stdout, '')
    assert.match(out.stderr, /^use-team: [^\n]+\n$/)
  }
  const conflict = await cli(t, ['use-team', 'A'], {
    cwd,
    env: { ...KEYS, BOSS_TRACKER_TEAM: 'B' },
  })
  assert.equal(conflict.code, 2)
})

test('a linked worktree has its own binding and shares the served record', async (t) => {
  const cwd = repo(t)
  const git = (...args) => execFileSync('git', ['-C', cwd, ...args])
  git(
    '-c',
    'user.name=t',
    '-c',
    'user.email=t@example.com',
    '-c',
    'commit.gpgsign=false',
    'commit',
    '-q',
    '--allow-empty',
    '-m',
    'x',
  )
  const linked = path.join(tempDir('linear-teams-linked-', t), 'wt')
  git('worktree', 'add', '-q', '--detach', linked)
  writeFileSync(
    path.join(linked, '.boss-skills.json'),
    readFileSync(path.join(cwd, '.boss-skills.json')),
  )
  const out = await cli(t, ['use-team', 'A', '--stage', 'plan'], { cwd: linked, env: KEYS })
  assert.equal(out.code, 0, out.stderr)
  assert.equal(trackerConfigFor(loadSkillConfig({ cwd: linked, env: KEYS })).teamKey, 'A')
  assert.equal('team' in trackerConfigFor(loadSkillConfig({ cwd, env: KEYS })), false)
  assert.deepEqual(Object.keys(readServedTeams('plan', { cwd })), ['A'])
})

test('a binding that names no configured team is an error use-team can repair', async (t) => {
  const cwd = repo(t)
  mkdirSync(path.join(cwd, '.git/boss-tracker-team'))
  const file = path.join(cwd, '.git/boss-tracker-team/local.json')
  for (const [text, pattern] of [
    ['{"teamKey":"GONE"}', /GONE.*not configured/],
    ['not json', /use-team again/],
  ]) {
    writeFileSync(file, text)
    assert.throws(() => loadSkillConfig({ cwd, env: KEYS }), pattern)
    const out = await cli(t, ['use-team', 'A'], { cwd, env: KEYS })
    assert.equal(out.code, 0, out.stderr)
    assert.equal(trackerConfigFor(loadSkillConfig({ cwd, env: KEYS })).teamKey, 'A')
  }
  assert.throws(
    () => loadSkillConfig({ cwd, env: { BOSS_TRACKER_TEAM: 'GONE' } }),
    /BOSS_TRACKER_TEAM/,
  )
})

test('a one-team repository prints its team from use-team and ignores the team variable @repos.AC309205', async (t) => {
  const cwd = repo(t, { team: 'Solo', teamKey: 'SO' })
  const env = { LINEAR_API_KEY: KEY_A, BOSS_TRACKER_TEAM: 'ELSE' }
  const out = await cli(t, ['use-team', 'ZZZ-1', '--stage', 'build'], { cwd, env })
  assert.equal(out.code, 0, out.stderr)
  assert.equal(JSON.parse(out.stdout).team, 'Solo')
  assert.equal(existsSync(path.join(cwd, '.git/boss-tracker-team')), false)
  const { calls, fetchImpl } = fakeLinear()
  await runLinearOperation('get-issue', { id: 'ZZZ-1' }, { env, fetchImpl, cwd })
  assert.deepEqual(keysUsed(calls), [KEY_A])
})

test('use-team --clear forgets the chosen team, so preflight checks every team again', async (t) => {
  const cwd = repo(t)
  const env = { ...KEYS, BOSS_AGENT_SESSION_ID: 'run-1' }
  const { fetchImpl } = fakeLinear()
  const checked = async () =>
    (await runLinearOperation('preflight', {}, { env, fetchImpl, cwd })).teamResults.map(
      (result) => result.teamKey,
    )
  assert.equal((await cli(t, ['use-team', 'B'], { cwd, env })).code, 0)
  assert.deepEqual(await checked(), ['B'])
  for (const state of ['bound', 'already clear']) {
    const out = await cli(t, ['use-team', '--clear'], { cwd, env })
    assert.equal(out.code, 0, `${state}: ${out.stderr}`)
  }
  assert.deepEqual(await checked(), ['A', 'B'])
  for (const argv of [['A'], ['--path', 'apps/a'], ['--stage', 'build']]) {
    const out = await cli(t, ['use-team', '--clear', ...argv], { cwd, env })
    assert.equal(out.code, 64, argv.join(' '))
  }
})

test('preflight checks only the bound team', async (t) => {
  const cwd = repo(t)
  const { calls, fetchImpl } = fakeLinear()
  const env = { B_LINEAR_API_KEY: KEY_B, LINEAR_API_KEY: AMBIENT, BOSS_TRACKER_TEAM: 'B' }
  const result = await runLinearOperation('preflight', {}, { env, fetchImpl, cwd })
  assert.deepEqual(result.teamResults, [{ teamKey: 'B', team: 'Beta', ok: true, reason: null }])
  assert.deepEqual(
    result.teams.map((team) => team.name),
    ['Beta'],
  )
  assert.deepEqual(keysUsed(calls), [KEY_B])
  const unset = { ...env, BOSS_TRACKER_TEAM: 'A' }
  const error = await refusal(() =>
    runLinearOperation('preflight', {}, { env: unset, fetchImpl, cwd }),
  )
  assert.match(error.message, /team A.*A_LINEAR_API_KEY/)
})

test('an unbound preflight names each broken team and fails only when none is usable', async (t) => {
  const cwd = repo(t)
  const run = (env, override) => {
    const { calls, fetchImpl } = fakeLinear(override)
    return { calls, result: runLinearOperation('preflight', {}, { env, fetchImpl, cwd }) }
  }
  const missingKey = run({ A_LINEAR_API_KEY: KEY_A, LINEAR_API_KEY: AMBIENT })
  const partial = await missingKey.result
  assert.deepEqual(
    partial.teamResults.map(({ teamKey, ok }) => [teamKey, ok]),
    [
      ['A', true],
      ['B', false],
    ],
  )
  assert.match(partial.teamResults[1].reason, /B_LINEAR_API_KEY/)
  assert.deepEqual(keysUsed(missingKey.calls), [KEY_A])

  const page = { hasNextPage: false }
  const unlabelled = await run(KEYS, {
    PreflightLabels: ({ team }) => ({
      issueLabels: {
        nodes: PIPELINE.filter((label) => team === 'A' || label !== 'saga').map((name) => ({
          name,
        })),
        pageInfo: page,
      },
    }),
  }).result
  assert.equal(unlabelled.teamResults[0].ok, true)
  assert.match(unlabelled.teamResults[1].reason, /labels: saga/)

  const elsewhere = run(KEYS, {
    Preflight: () => ({
      viewer: { id: 'v' },
      teams: { nodes: [{ id: 'x', name: 'Other', key: 'O' }], pageInfo: page },
    }),
  })
  const none = await refusal(() => elsewhere.result)
  assert.match(none.message, /team A:.*cannot see.*team B:.*cannot see/)
  const wrongPrefix = await run(KEYS, {
    Preflight: ({ team }) => ({
      viewer: { id: 'v' },
      teams: {
        nodes: [{ id: 'x', name: team === 'A' ? 'Alpha' : 'Beta', key: 'A' }],
        pageInfo: page,
      },
    }),
  }).result
  assert.match(wrongPrefix.teamResults[1].reason, /key A, not B/)
})

test('the credential gap is per team', (t) => {
  const cwd = repo(t)
  const gap = (env) =>
    trackerCredentialGap({ tracker: 'linear', env, config: loadSkillConfig({ cwd, env }) })
  assert.equal(gap({ A_LINEAR_API_KEY: KEY_A }), null)
  assert.match(gap({ LINEAR_API_KEY: AMBIENT }), /A_LINEAR_API_KEY.*B_LINEAR_API_KEY/)
  assert.match(gap({ A_LINEAR_API_KEY: KEY_A, BOSS_TRACKER_TEAM: 'B' }), /^B_LINEAR_API_KEY/)
})

test('two teams of one workspace share a key and can be linked', async (t) => {
  const shared = [TEAM_A, { ...TEAM_B, apiKeyEnv: 'A_LINEAR_API_KEY' }]
  const cwd = repo(t, { teams: shared })
  const { calls, fetchImpl } = fakeLinear()
  const adapter = adapterIn(cwd, KEYS, fetchImpl)
  const result = await adapter.applyIssueWrites({ issueId: 'A-1', addBlockedBy: ['B-1'] })
  assert.deepEqual(
    calls.slice(0, 2).map((call) => call.id),
    ['A-1', 'B-1'],
  )
  assert.deepEqual(keysUsed(calls), [KEY_A])
  assert.equal(result.issue.identifier, 'A-1')
})

test('a declared apiUrl with an empty LINEAR_API_ENDPOINT stops every team before any request', async (t) => {
  const apiUrl = 'https://issues.example.com/graphql'
  const cwd = repo(t, { apiUrl, teams: [TEAM_A, TEAM_B] })
  const { calls, fetchImpl } = fakeLinear()
  const config = loadSkillConfig({ cwd, env: KEYS })
  const refused = /trackerConfig\.linear\.apiUrl.*LINEAR_API_ENDPOINT/
  assert.throws(() => createRoutedLinearAdapter({ config, env: KEYS, fetchImpl }), refused)
  await assert.rejects(runLinearOperation('preflight', {}, { env: KEYS, fetchImpl, cwd }), refused)
  assert.deepEqual(calls, [])
  const seen = new Set()
  const spy = (url, init) => (seen.add(String(url)), fetchImpl(url, init))
  const env = { ...KEYS, LINEAR_API_ENDPOINT: 'https://proxy.example.com/graphql' }
  await createRoutedLinearAdapter({ config, env, fetchImpl: spy }).readDescription('A-1')
  await runLinearOperation('preflight', {}, { env, fetchImpl: spy, cwd })
  assert.deepEqual([...seen], ['https://proxy.example.com/graphql'])
})
