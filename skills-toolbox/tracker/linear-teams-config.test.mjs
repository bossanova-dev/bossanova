import assert from 'node:assert/strict'
import { writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import {
  isConfiguredForPlanning,
  isConfiguredForRepo,
  loadSkillConfig,
  resolveTrackerTeam,
  trackerReadiness,
} from '../skill-config.mjs'
import { entryForPath, linearTeamEntries } from './linear-teams.mjs'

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

function repo(t, linear = { teams: [TEAM_A, TEAM_B] }) {
  const dir = tempDir('linear-teams-config-', t)
  writeFileSync(
    path.join(dir, '.boss-skills.json'),
    JSON.stringify({ adapters: { tracker: 'linear' }, trackerConfig: { linear } }),
  )
  return dir
}

test('an invalid teams block is refused without repeating a pasted key @repos.AC309204', (t) => {
  const secret = 'lin_api_FAKEFAKEFAKE'
  const load = (linear) => {
    try {
      loadSkillConfig({ cwd: repo(t, linear), env: {} })
    } catch (error) {
      return error.message
    }
    return null
  }
  for (const apiKeyEnv of ['LINEAR_API_KEY', 'UPLOADS_LINEAR_API_KEY', 'LINEAR_API_KEY_2'])
    assert.equal(load({ teams: [{ ...TEAM_A, apiKeyEnv }] }), null)
  for (const apiKeyEnv of [
    secret,
    'PATH',
    'ANTHROPIC_API_KEY',
    '',
    7,
    `${'X'.repeat(60)}_LINEAR_API_KEY`,
  ]) {
    const message = load({ teams: [{ ...TEAM_A, apiKeyEnv }] })
    assert.match(message, /teams\[0\]\.apiKeyEnv/)
    assert.doesNotMatch(message, /FAKE|PATH|ANTHROPIC|XXXX/)
  }
  const { apiKeyEnv: _env, ...keyless } = TEAM_A
  for (const [linear, pattern] of [
    [{ teams: [] }, /non-empty array/],
    [{ teams: {} }, /non-empty array/],
    [{ teams: ['A'] }, /teams\[0\] must be an object/],
    [{ teams: [keyless] }, /apiKeyEnv/],
    [{ teams: [{ ...TEAM_A, team: ' ' }] }, /teams\[0\]\.team /],
    [{ teams: [{ ...TEAM_A, teamKey: 'A-1' }] }, /teams\[0\]\.teamKey/],
    [{ teams: [TEAM_A, { ...TEAM_B, teamKey: 'a' }] }, /teams\[1\]\.teamKey.*more than once/],
    [{ teams: [TEAM_A, { ...TEAM_B, paths: ['apps/a/'] }] }, /teams\[1\]\.paths.*more than once/],
    [{ teams: [{ ...TEAM_A, paths: ['../x'] }] }, /inside the repository/],
    [{ teams: [{ ...TEAM_A, states: { planned: '' } }] }, /teams\[0\]\.states/],
    [{ teams: [{ ...TEAM_A, labels: 'x' }] }, /teams\[0\]\.labels/],
    [{ teams: [TEAM_A], team: 'Alpha' }, /shared team/],
    [{ teams: [TEAM_A], teamKey: 'A' }, /shared team/],
  ])
    assert.match(String(load(linear)), pattern)
  const pasted = load({ teams: [{ ...TEAM_A, apiKey: secret }] })
  assert.match(pasted, /apiKey is unknown/)
  assert.doesNotMatch(pasted, /FAKE/)
})

test('shared values are defaults an entry overrides per role', (t) => {
  const shared = { states: { planned: 'Shared', done: 'Shipped' }, mcpServer: 'shared-linear' }
  const cwd = repo(t, { ...shared, teams: [TEAM_A, TEAM_B] })
  const [alpha, beta] = linearTeamEntries(loadSkillConfig({ cwd, env: {} }))
  assert.deepEqual([alpha.states.planned, alpha.states.done], ['Shared', 'Shipped'])
  assert.deepEqual([beta.states.planned, beta.states.done], ['Ready', 'Shipped'])
  assert.equal(beta.states.inProgress, 'In Progress')
  assert.deepEqual([alpha.mcpServer, beta.mcpServer], ['shared-linear', 'beta-linear'])
  assert.equal(entryForPath([{ ...TEAM_A, paths: ['.'] }], 'any/where').teamKey, 'A')
})

test('readiness and team resolution read the list of teams', (t) => {
  const cwd = repo(t)
  const config = loadSkillConfig({ cwd, env: {} })
  assert.equal(isConfiguredForRepo(config), true)
  assert.equal(isConfiguredForPlanning(config), true)
  assert.equal(trackerReadiness(config, { planning: true }), 'ready')
  const listed = resolveTrackerTeam(config)
  assert.equal(listed.configured, true)
  assert.equal(listed.team, null)
  assert.deepEqual(listed.teams, [
    { team: 'Alpha', teamKey: 'A' },
    { team: 'Beta', teamKey: 'B' },
  ])
  assert.equal(resolveTrackerTeam(config, { teamFlag: 'b' }).team, 'Beta')
  const unknown = resolveTrackerTeam(config, { teamFlag: 'Gamma' })
  assert.equal(unknown.configured, false)
  assert.equal(unknown.reason, 'unknown-team')
  const bound = loadSkillConfig({ cwd, env: { BOSS_TRACKER_TEAM: 'A' } })
  assert.equal(resolveTrackerTeam(bound).team, 'Alpha')
  assert.equal(resolveTrackerTeam(bound, { teamFlag: 'B' }).team, 'Beta')
})
