import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { evaluateBlockerRows } from '../build/blocker-verdict.mjs'
import { runCli as runAdmission } from '../build/named-admission.mjs'
import { main as epicMain, upsertProgress } from '../epic/epic-cli.mjs'
import { createEpicState } from '../epic/epic-driver.mjs'
import { runInit } from '../epic/epic-run.mjs'
import { routeSelectedIssue } from '../plan/plan-child-fanout.mjs'
import { loadSkillConfig } from '../skill-config.mjs'
import { configForTicket } from './linear-teams.mjs'

const TOOLBOX = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const KEYS = { A_LINEAR_API_KEY: 'fake-key-alpha', B_LINEAR_API_KEY: 'fake-key-beta' }
const TEAM_A = { team: 'Alpha', teamKey: 'A', apiKeyEnv: 'A_LINEAR_API_KEY' }
const TEAM_B = {
  team: 'Beta',
  teamKey: 'B',
  apiKeyEnv: 'B_LINEAR_API_KEY',
  states: { planned: 'Ready', unplanned: 'Inbox', inReview: 'Checking', done: 'Shipped' },
  labels: { agentBuild: 'build-me', agentPlan: 'plan-me', needsHuman: 'ask-us' },
}
const TEAM_C = { ...TEAM_B, team: 'Gamma', teamKey: 'C' }
const TEAM_D = { ...TEAM_A, team: 'Delta', teamKey: 'D', apiKeyEnv: 'B_LINEAR_API_KEY' }

function repository(t) {
  const cwd = tempDir('linear-team-callers-', t)
  execFileSync('git', ['init', '-q', cwd])
  writeFileSync(
    path.join(cwd, '.boss-skills.json'),
    JSON.stringify({
      adapters: { tracker: 'linear' },
      trackerConfig: { linear: { teams: [TEAM_A, TEAM_B, TEAM_C, TEAM_D] } },
    }),
  )
  const file = (name, value) => {
    const target = path.join(cwd, name)
    writeFileSync(target, JSON.stringify(value))
    return target
  }
  const run = (helper, ...args) => {
    const env = { PATH: process.env.PATH, HOME: cwd, ...KEYS }
    const child = spawnSync(process.execPath, [path.join(TOOLBOX, helper), ...args], {
      cwd,
      env,
      encoding: 'utf8',
    })
    return { code: child.status, stdout: child.stdout, stderr: child.stderr }
  }
  return { cwd, file, run, config: loadSkillConfig({ cwd, env: KEYS }) }
}

const now = '2026-01-01T00:00:00Z'
const ticket = (id, stateName, label, extra = {}) => ({
  id,
  title: `Work ${id}`,
  priority: 2,
  createdAt: now,
  stateName,
  stateType: 'unstarted',
  labels: [label],
  blockedBy: [],
  ...extra,
})
const A1 = ticket('A-1', 'Todo', 'agent-build')
const B1 = ticket('B-1', 'Ready', 'build-me')

const schedule = async (config, tickets, ...args) => {
  const result = await epicMain(
    ['schedule', '--tickets-file', 't', '--planned-state', 'Todo', ...args],
    {
      readJson: () => tickets,
      config,
      env: {},
    },
  )
  return { ...result, out: result.exitCode === 0 ? JSON.parse(result.stdout) : null }
}

test('an epic is scheduled by the state and label names of its own team', async (t) => {
  const { config } = repository(t)
  assert.deepEqual((await schedule(config, [A1])).out.ready, ['A-1'])
  assert.deepEqual((await schedule(config, [B1])).out.ready, ['B-1'])
})

test('an epic may span teams that share a key and every name', async (t) => {
  const { config } = repository(t)
  const { out } = await schedule(config, [B1, { ...B1, id: 'C-1' }])
  assert.deepEqual(out.ready, ['B-1', 'C-1'])
})

test('an epic whose open tickets need two workspaces is refused before it starts', async (t) => {
  const { config } = repository(t)
  const { exitCode, stderr } = await schedule(config, [A1, B1])
  assert.notEqual(exitCode, 0)
  assert.match(stderr, /A and B.*different keys/)
  await assert.rejects(
    runInit(
      { 'tickets-file': 't', 'planned-state': 'Todo', epic: 'A-9' },
      {
        readJson: () => [A1, B1],
        config,
        env: {},
        writeState: () => assert.fail('no run state may be written'),
      },
    ),
    /A and B.*different keys/,
  )
})

test('an epic is refused when teams of one workspace spell its names differently', async (t) => {
  const { config } = repository(t)
  const { exitCode, stderr } = await schedule(config, [B1, { ...A1, id: 'D-1' }])
  assert.notEqual(exitCode, 0)
  assert.match(stderr, /B and D.*different state or label names/)
})

test('a finished ticket of another workspace does not stop an epic', async (t) => {
  const { config } = repository(t)
  const { out } = await schedule(config, [B1, { ...A1, stateName: 'Done', stateType: 'completed' }])
  assert.deepEqual(out.ready, ['B-1'])
})

test('an epic comment is updated with the environment of its parent ticket', async (t) => {
  const { config } = repository(t)
  const seen = []
  const command = (verb) => ({ command: { helper: 'tracker/fake.mjs', verb } })
  const state = createEpicState({ runId: 'run', epicId: 'B-9', tickets: [B1] })
  const upsert = (marker) =>
    upsertProgress(
      { state, now: () => now },
      {
        config,
        env: KEYS,
        adapter: {
          forTeam: () => assert.fail('operations run in a child, not in this adapter'),
          operationMap: {
            readComments: command('readComments'),
            writeComment: command('writeComment'),
            updateComment: command('updateComment'),
          },
        },
        runOperation: (op, args, deps) => {
          seen.push([op.command.verb, deps?.env?.BOSS_TRACKER_TEAM])
          if (op.command.verb === 'readComments')
            return { transport: 'command', result: marker ? [{ id: 'c1', body: marker }] : [] }
          written = args.body ?? written
          return { transport: 'command', result: { id: 'c1' } }
        },
      },
    )
  let written = ''
  await upsert('')
  await upsert(written)
  assert.deepEqual(seen, [
    ['readComments', 'B'],
    ['writeComment', 'B'],
    ['readComments', 'B'],
    ['updateComment', 'B'],
  ])
})

test('a named ticket is admitted by its own team, and written with it', async (t) => {
  const { file, config } = repository(t)
  const labels = (names) => names.map((name) => ({ name }))
  const check = (identifier, names) =>
    runAdmission(
      [
        'check',
        file('issue.json', {
          id: `uuid-${identifier}`,
          identifier,
          labels: labels(names),
          description: 'x',
        }),
      ],
      { config, env: {} },
    )
  assert.equal((await check('B-1', ['build-me'])).out.route, 'admissible')
  assert.equal((await check('A-1', ['agent-build'])).out.route, 'admissible')
  assert.notEqual((await check('A-1', ['build-me'])).out.route, 'admissible')
  assert.notEqual((await check('Z-1', ['agent-build'])).code, 0)

  const teams = []
  const adapter = {
    applyIssueWrites: async () => assert.fail('the unrouted adapter must not write'),
    forTeam: (team) => ({
      applyIssueWrites: async () => {
        teams.push(team)
        return { outcome: 'ok' }
      },
    }),
  }
  const issue = { id: 'uuid-1', identifier: 'B-1', labels: labels(['ask-us']), description: 'x' }
  const applied = await runAdmission(['apply', file('issue.json', issue)], {
    config,
    env: {},
    adapter,
  })
  assert.equal(applied.code, 0, JSON.stringify(applied.out))
  assert.deepEqual(teams, ['B'])
})

test("a blocker in its team's review state clears a dependent only of that team", async (t) => {
  const { config } = repository(t)
  const url = 'https://github.com/example/project/pull/12'
  const review = (name) => ({
    id: 'X',
    state: { name, type: 'started' },
    attachments: { nodes: [{ url }] },
  })
  const verdicts = async (stateName) => {
    const { rows } = await evaluateBlockerRows({
      ids: ['A-1', 'B-1'],
      mode: 'selection',
      config,
      tracker: {
        readBlockers: async (ids) =>
          ids.map((id) => ({
            id,
            description: '## Key changes\nEdit `src/child.mjs`.',
            blockers: [review(stateName)],
          })),
      },
      prLookup: async () => ({
        state: 'OPEN',
        isDraft: false,
        green: true,
        files: ['src/root.mjs'],
      }),
    })
    return rows.map((row) => row.softCleared.length > 0)
  }
  assert.deepEqual(await verdicts('In Review'), [true, false])
  assert.deepEqual(await verdicts('Checking'), [false, true])
})

test('no-change decide takes its state names from the ticket, and refuses to guess', (t) => {
  const { file, run } = repository(t)
  const decide = (...args) =>
    run(
      'build/no-change-disposition.mjs',
      'decide',
      '--base',
      'HEAD',
      '--claim-verdict',
      'WON',
      '--current-state',
      'Inbox',
      '--acceptance',
      file('acceptance.json', {}),
      ...args,
    )
  const unknown = decide()
  assert.equal(unknown.code, 69)
  assert.match(unknown.stdout + unknown.stderr, /use-team/)
  assert.notEqual(decide('--issue-id', 'B-1').code, 69)
})

test('a parent is routed by its own team, and each child by the child’s', (t) => {
  const { config } = repository(t)
  const issue = (id, status, labels) => ({ id, title: id, status, statusType: 'unstarted', labels })
  const route = (parent, children) => routeSelectedIssue({ parent, children, config })
  const parent = issue('B-1', 'Inbox', ['plan-me'])
  assert.equal(route(parent, [issue('B-2', 'Inbox', ['plan-me'])]).verdict, 'epic-batch')
  assert.equal(route(parent, [issue('D-2', 'Backlog', ['agent-plan'])]).verdict, 'epic-batch')
  assert.equal(route(parent, [issue('B-2', 'Inbox', ['agent-plan'])]).labelledCount, 0)
  assert.equal(route(parent, [issue('Z-2', 'Inbox', ['plan-me'])]).labelledCount, 0)
})

test('label merging swaps in the pipeline labels of the ticket’s team', (t) => {
  const { file, run } = repository(t)
  const merge = (identifier, names) => {
    const issue = { id: `uuid-${identifier}`, identifier, labels: names.map((name) => ({ name })) }
    return run(
      'plan/plan-label-merge.mjs',
      '--current',
      file('issue.json', issue),
      '--metadata',
      file('draft.json', { labels: [] }),
    )
  }
  const labels = (...args) => JSON.parse(merge(...args).stdout).labels
  assert.deepEqual(labels('B-1', ['plan-me', 'keep']), ['keep', 'build-me'])
  assert.deepEqual(labels('A-1', ['agent-plan', 'keep']), ['keep', 'agent-build'])
})

test('a ticket of another tracker is not looked up among the Linear teams', (t) => {
  const { config } = repository(t)
  const other = { ...config, adapters: { ...config.adapters, tracker: 'github' } }
  assert.equal(configForTicket(other, 'GH-12'), other)
  assert.throws(() => configForTicket(config, 'GH-12'), /ticket prefix GH/)
})
